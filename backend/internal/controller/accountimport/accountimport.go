// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package accountimport takes an account's data export as a person uploads it,
// checks it at once, and brings it in from a queue that every instance of the
// server works, so an import outlives a restart. What a file may bring in is
// the crud controller's to say.
package accountimport

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/bigwork"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// MaxPerDay is account.maxImportsPerDay: how many imports one account may
// start in any 24 hours; 0 is no cap.
var MaxPerDay = DefaultMaxPerDay

// DefaultMaxPerDay is the cap a server starts with.
const DefaultMaxPerDay = 2

const (
	// window is the stretch MaxPerDay counts over.
	window = 24 * time.Hour
	// uploads is how many uploads an instance holds at once: one being
	// checked and one coming in. Each may be entity.AccountImportMaxUpload.
	uploads = 2
)

// roomWait is how long a request waits for its turn; a test's is shorter.
var roomWait = 30 * time.Second

// What an upload the server will not take is answered.
const (
	msgNotGzip  = "Upload the .json.gz file that Export my data downloads"
	msgNoExport = "Upload the .json.gz file of an export"
	msgCorrupt  = "The file is not a readable .json.gz file; download it again with Export my data"
	msgCut      = "The upload was cut short; try again"
	msgBusy     = "An import is already running; you'll see here and get an email when it's done"
	msgOneFile  = "Your last file is still being checked; try again in a minute"
	msgChanged  = "What this file would do here, or tell your agents, has changed since you read it. Import it again, and read what it says"
	msgNoRoom   = "The server is working on other exports and imports; try again in a minute"
)

// askForMore is what to do about a file over the server's limit.
const askForMore = "Write to the people who run this server: they can let it take larger ones"

// msgTooLarge is what an upload over entity.AccountImportMaxUpload is answered.
func msgTooLarge() string {
	return fmt.Sprintf("This server takes imports of up to %d MB, and this file is larger. %s", entity.AccountImportMaxMB, askForMore)
}

func msgUnpacksLarge() string {
	return fmt.Sprintf("The file unpacks to more than %d MB, the most this server takes. %s", entity.AccountImportMaxUnpacked()>>20, askForMore)
}

// gzipMagic starts every gzip file.
var gzipMagic = []byte{0x1f, 0x8b}

// Controller takes imports and runs them.
type Controller interface {
	// Upload checks a file against its account: what it would bring in, what
	// it leaves as it is, and what it leaves out and why, for the person to
	// approve. Only once Confirm says they did is it queued: the import
	// itself runs later, on whichever instance claims it. A file or account
	// that cannot take it now is an *entity.AccountImportError, and a file
	// the account's rules refuse an *entity.AccountImportRefused.
	Upload(ctx context.Context, u entity.AccountImportUpload) (entity.AccountImportJob, error)
	// Text is the text at of the AgentTexts of a check, which answered
	// Approved, of the same file sent again: nothing of it was kept.
	Text(ctx context.Context, u entity.AccountImportUpload, at int) (string, error)
	// Last is the newest import of a file, entity.ErrNotFound without one: of
	// the account's own, or of an add-on's kind, for who may import it.
	Last(ctx context.Context, req entity.DataFileRequest) (entity.AccountImportJob, error)
	// StopFiles fetches no more files for the account's own imports, and answers
	// Last.
	StopFiles(ctx context.Context, userID, personID int64) (entity.AccountImportJob, error)
	// Run works the queue until ctx ends.
	Run(ctx context.Context)
}

// Importer is the crud controller's import.
type Importer interface {
	CheckAccountImport(ctx context.Context, req entity.AccountImportRequest) (entity.AccountImported, error)
	ImportAccountData(ctx context.Context, req entity.AccountImportRequest) (entity.AccountImported, error)
	// Those of the add-ons' own kinds of files.
	MayImportDataFile(ctx context.Context, req entity.DataFileRequest) error
	CheckDataFile(ctx context.Context, req entity.DataFileImportRequest) (entity.AccountImported, error)
	ImportDataFile(ctx context.Context, req entity.DataFileImportRequest) (entity.AccountImported, error)
	DataFileNames(kind string) (entity.DataFileNames, bool)
	DataFileImported(ctx context.Context, req entity.DataFileImportRequest, n entity.AccountImported, failed error)
}

// Files is what fetches the files of imports.
type Files interface {
	Now(ctx context.Context, userID, jobID int64) (entity.AccountImportFilesNow, error)
	Stop(ctx context.Context, userID int64) error
}

// Params are a controller's dependencies.
type Params struct {
	Repository base.Repository
	Importer   Importer
	// Read is an unpacked file read into an export, nil when it is none.
	Read func(io.Reader) *entity.AccountExport
	// ReadDataFile is Read of an add-on's file.
	ReadDataFile func(io.Reader) *entity.DataFile
	// Store keeps the uploads that wait for a worker, where no public route
	// reads.
	Store storage.Service
	// NextID makes the jobs' ids.
	NextID func() int64
	// Email tells a person, by their id, how their import ended.
	Email func(ctx context.Context, personID int64, subject, body string) error
	// Emit counts an import, for telemetry.
	Emit func(ctx context.Context, e entity.CRUDEvent)
	// Closed says whether an account is closed, which nothing is imported
	// into; nil closes none.
	Closed func(userID int64) bool
	// OneWriter is whether the database takes one writer at a time, as SQLite
	// does: whoever approves an import is told what that costs the others.
	OneWriter bool
	// Files fetches the files of an import once it is done.
	Files Files
	// Work is the server's one place for a whole account's data, which an
	// export takes too; nil makes one.
	Work *bigwork.Turns
}

// noteOneWriter is what an import does to a server whose database takes one
// writer.
const noteOneWriter = "This server keeps its data in SQLite, which takes one change at a time. While the import is written, all other changes on this server wait: a few seconds for most files, up to half a minute for the largest. A change that waits longer than 5 seconds fails and has to be made again. Import when nobody else, and no agent, is busy here."

// noteOlder is what an import of an older server's file leaves behind.
const noteOlder = "This file comes from an older version of AgentRQ. It has none of your events, triggers, workflows and skills, not what your tasks start when they are done, not all settings of your workspaces, not the color, lifetime and tasks of your Pano docs, and no webhooks. Teams and projects have a file of their own, which only an updated server makes. Better wait until the old server is updated, export there again and import that file instead. If you import this one now, a later file still brings in what is missing, but a task that comes in now gets nothing more from it than what it starts when it is done, and only if you have not changed it here by then. A Pano doc that comes in now gets nothing more from it: it stays yellow, with this server's usual lifetime."

// noteUnlinked is what a file from before exports had links does without.
const noteUnlinked = "This file comes from AgentRQ v0.36.0 or before. It does not say what your tasks wait for, nor every task your Pano docs are linked to, what color they have and how long they live: they come in yellow and with this server's usual lifetime. No later file changes that. To keep it all, update the old server first and export there again."

type controller struct {
	Params
	// room holds an upload each, and Work the one file being checked or
	// imported: either is most of the memory an import takes.
	room *bigwork.Turns
	// uploading are the accounts with an upload in, one each: no account
	// takes all the room.
	uploading sync.Map
	// kick wakes the worker for a job just queued.
	kick chan struct{}
}

// New returns the controller on p.
func New(p Params) Controller {
	if p.Closed == nil {
		p.Closed = func(int64) bool { return false }
	}
	if p.Work == nil {
		p.Work = bigwork.New(1)
	}
	return &controller{Params: p, room: bigwork.New(uploads), kick: make(chan struct{}, 1)}
}

// checked takes u and hands then the upload, with what it would bring in: its
// place, which holds the upload in memory, is given up after that. The texts
// for agents may be most of the file, so then has only what keep keeps of them.
func (c *controller) checked(ctx context.Context, u entity.AccountImportUpload, keep func(n entity.AccountImported) []entity.AccountImportText, then func(gz []byte, n entity.AccountImported) error) error {
	// Before any of the file is read.
	if u.Size > int64(entity.AccountImportMaxUpload()) {
		return tooLarge()
	}
	if err := c.mayImport(ctx, u, time.Now().UTC()); err != nil {
		return err
	}
	if _, there := c.uploading.LoadOrStore(u.UserID, true); there {
		return &entity.AccountImportError{Status: http.StatusConflict, Message: msgOneFile}
	}
	defer c.uploading.Delete(u.UserID)
	leave, err := enter(ctx, c.room)
	if err != nil {
		return err
	}
	defer leave()
	gz, err := readUpload(u)
	if err != nil {
		return c.refused(ctx, u, err)
	}
	imported, err := c.check(ctx, u, gz, keep)
	if err != nil {
		return c.refused(ctx, u, err)
	}
	return then(gz, imported)
}

func (c *controller) Text(ctx context.Context, u entity.AccountImportUpload, at int) (text string, err error) {
	one := func(n entity.AccountImported) []entity.AccountImportText {
		if at < 0 || at >= len(n.AgentTexts) {
			return nil
		}
		return []entity.AccountImportText{{Text: strings.Clone(n.AgentTexts[at].Text)}}
	}
	err = c.checked(ctx, u, one, func(_ []byte, n entity.AccountImported) error {
		switch {
		case n.Approval != u.Approved:
			return &entity.AccountImportError{Status: http.StatusConflict, Message: msgChanged}
		case len(n.AgentTexts) == 0:
			return entity.ErrNotFound
		}
		text = n.AgentTexts[0].Text
		return nil
	})
	return text, err
}

func (c *controller) Upload(ctx context.Context, u entity.AccountImportUpload) (job entity.AccountImportJob, err error) {
	shown := func(n entity.AccountImported) []entity.AccountImportText {
		if u.Confirm {
			return nil // they were
		}
		return inline(n.AgentTexts)
	}
	err = c.checked(ctx, u, shown, func(gz []byte, n entity.AccountImported) (err error) {
		job, err = c.take(ctx, u, gz, n)
		return err
	})
	return job, err
}

// take answers what the upload would bring in, or queues it once that is
// approved.
func (c *controller) take(ctx context.Context, u entity.AccountImportUpload, gz []byte, imported entity.AccountImported) (entity.AccountImportJob, error) {
	if !u.Confirm {
		// Nothing is kept of a file not yet approved.
		j := entity.AccountImportJob{Status: entity.AccountImportChecked, AccountImportResult: entity.AccountImportResult{Imported: imported}}
		if imported.Older {
			j.Notes = append(j.Notes, noteOlder)
		}
		if imported.Unlinked && !imported.Older {
			j.Notes = append(j.Notes, noteUnlinked)
		}
		if c.OneWriter {
			j.Notes = append(j.Notes, noteOneWriter)
		}
		return j, nil
	}
	if imported.Approval != u.Approved {
		return entity.AccountImportJob{}, &entity.AccountImportError{Status: http.StatusConflict, Message: msgChanged}
	}
	j := entity.AccountImportJob{
		Approved: u.Approved,
		ID:       c.NextID(), Kind: u.Kind, Of: u.Of, UserID: u.UserID, PersonID: u.PersonID, Status: entity.AccountImportQueued, CreatedAt: time.Now().UTC(),
	}
	if err := c.queueStored(ctx, j, gz); err != nil {
		return entity.AccountImportJob{}, err
	}
	return j, nil
}

func (c *controller) Last(ctx context.Context, req entity.DataFileRequest) (entity.AccountImportJob, error) {
	if req.Kind != addon.AccountFileKind {
		if err := c.Importer.MayImportDataFile(ctx, req); err != nil {
			return entity.AccountImportJob{}, err
		}
	}
	m, err := c.Repository.LastAccountImportJob(ctx, base.FileOf{UserID: req.UserID, Kind: req.Kind, ThingID: req.Of})
	j := mapper.FromAccountImportJobModelToEntity(m)
	// Whatever became of this one, an earlier one's may still be under way.
	if err == nil && req.Kind == addon.AccountFileKind {
		j.FilesNow, err = c.Files.Now(ctx, j.UserID, j.ID)
	}
	return j, err
}

func (c *controller) StopFiles(ctx context.Context, userID, personID int64) (entity.AccountImportJob, error) {
	if err := c.Files.Stop(ctx, userID); err != nil {
		return entity.AccountImportJob{}, err
	}
	return c.Last(ctx, entity.DataFileRequest{Kind: addon.AccountFileKind, UserID: userID, PersonID: personID})
}

// inline is texts with those a check's answer has room for, in their order,
// and the others marked. All are copies: each is a part of the file, which would
// stay with it.
func inline(texts []entity.AccountImportText) []entity.AccountImportText {
	left := entity.AccountImportMaxInlineText
	out := make([]entity.AccountImportText, len(texts))
	for i, t := range texts {
		out[i] = entity.AccountImportText{Kind: t.Kind, Title: strings.Clone(t.Title)}
		if size := entity.ShownSize(t.Text); size <= left {
			out[i].Text = strings.Clone(t.Text)
			left -= size
		} else {
			out[i].Apart = true
		}
	}
	return out
}

// enter takes a place in room, and answers what gives it up again.
func enter(ctx context.Context, room *bigwork.Turns) (leave func(), err error) {
	leave, ok := room.Take(ctx, roomWait)
	if !ok {
		return nil, &entity.AccountImportError{Status: http.StatusConflict, Message: msgNoRoom}
	}
	return leave, nil
}

// check holds gz to the server's limits, then to the account's rules, and keeps
// of the texts for agents what keep does, before the next file has its place.
func (c *controller) check(ctx context.Context, u entity.AccountImportUpload, gz []byte, keep func(entity.AccountImported) []entity.AccountImportText) (n entity.AccountImported, err error) {
	leave, err := enter(ctx, c.Work)
	if err != nil {
		return entity.AccountImported{}, err
	}
	defer leave()
	defer bigwork.Lighter()()
	defer func() { n.AgentTexts = keep(n) }()
	if err := fits(gz); err != nil {
		return entity.AccountImported{}, err
	}
	if u.Kind != addon.AccountFileKind {
		return c.Importer.CheckDataFile(ctx, entity.DataFileImportRequest{DataFileRequest: dataFileOf(u), File: unpack(gz, c.ReadDataFile), SHA256: sum(gz)})
	}
	return c.Importer.CheckAccountImport(ctx, entity.AccountImportRequest{UserID: u.UserID, PersonID: u.PersonID, File: unpack(gz, c.Read)})
}

func dataFileOf(u entity.AccountImportUpload) entity.DataFileRequest {
	return entity.DataFileRequest{Kind: u.Kind, Of: u.Of, UserID: u.UserID, PersonID: u.PersonID}
}

// sum is gz's SHA-256, in hex.
func sum(gz []byte) string {
	h := sha256.Sum256(gz)
	return hex.EncodeToString(h[:])
}

// queue stores j for a worker, unless another upload's was stored since
// mayImport asked.
func (c *controller) queue(ctx context.Context, j entity.AccountImportJob) error {
	created, err := c.Repository.CreateAccountImportJob(ctx, mapper.FromAccountImportJobEntityToModel(j))
	switch {
	case err != nil:
		return err
	case !created:
		return busy()
	}
	c.count(ctx, entity.AccountImportOutcomeQueued, j.Kind, j.UserID)
	select {
	case c.kick <- struct{}{}:
	default: // one waiting is enough
	}
	return nil
}

// mayImport refuses who may not import an add-on's file, and a file whose last
// import is under way, or past its cap, saying when the next is taken: once all
// but one less than the cap of those in the window have aged out.
func (c *controller) mayImport(ctx context.Context, u entity.AccountImportUpload, now time.Time) error {
	most := MaxPerDay
	if u.Kind != addon.AccountFileKind {
		if err := c.Importer.MayImportDataFile(ctx, dataFileOf(u)); err != nil {
			return err
		}
		names, _ := c.Importer.DataFileNames(u.Kind)
		most = names.PerDay
	}
	of := base.FileOf{UserID: u.UserID, Kind: u.Kind, ThingID: u.Of}
	active, err := c.Repository.HasAccountImportJob(ctx, of)
	switch {
	case err != nil:
		return err
	case active:
		return busy()
	case most <= 0:
		return nil
	}
	times, err := c.Repository.AccountImportJobTimes(ctx, of, now.Add(-window))
	if err != nil || len(times) < most {
		return err
	}
	return &entity.AccountImportError{
		Status:  http.StatusTooManyRequests,
		Message: fmt.Sprintf("You can import %s a day", plural(most, "time")),
		RetryAt: times[len(times)-most].Add(window),
	}
}

func busy() error {
	return &entity.AccountImportError{Status: http.StatusConflict, Message: msgBusy}
}

func tooLarge() error {
	return &entity.AccountImportError{Status: http.StatusRequestEntityTooLarge, Message: msgTooLarge()}
}

func unreadable(message string) error {
	return &entity.AccountImportError{Status: http.StatusUnprocessableEntity, Message: message}
}

// readUpload is an upload as it came, u.Size long when that is not negative.
func readUpload(u entity.AccountImportUpload) ([]byte, error) {
	r, size := u.File, u.Size
	start := make([]byte, len(gzipMagic))
	if n, _ := io.ReadFull(r, start); !bytes.Equal(start[:n], gzipMagic) {
		if u.Kind != addon.AccountFileKind {
			return nil, unreadable(msgNoExport)
		}
		return nil, unreadable(msgNotGzip)
	}
	var gz bytes.Buffer
	// Grown once: doubled as it fills, it would take twice the room.
	gz.Grow(int(max(size, 0)) + bytes.MinRead)
	gz.Write(start)
	switch _, err := gz.ReadFrom(io.LimitReader(r, int64(entity.AccountImportMaxUpload()+1-len(start)))); {
	case err != nil:
		return nil, &entity.AccountImportError{Status: http.StatusBadRequest, Message: msgCut}
	case gz.Len() > entity.AccountImportMaxUpload():
		return nil, tooLarge()
	}
	return gz.Bytes(), nil
}

// fits unpacks gz to nowhere, so one that is broken, or unpacks to more than
// an import takes, is refused before any of it is kept.
func fits(gz []byte) error {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return unreadable(msgCorrupt)
	}
	switch n, err := io.Copy(io.Discard, io.LimitReader(zr, int64(entity.AccountImportMaxUnpacked())+1)); {
	case err != nil:
		return unreadable(msgCorrupt)
	case n > int64(entity.AccountImportMaxUnpacked()):
		return unreadable(msgUnpacksLarge())
	}
	return nil
}

// unpack has read read gz, which fits.
func unpack[F any](gz []byte, read func(io.Reader) *F) *F {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil
	}
	return read(zr)
}

// refused counts err when it is the file's fault, and is err.
func (c *controller) refused(ctx context.Context, u entity.AccountImportUpload, err error) error {
	var file *entity.AccountImportError
	var rules *entity.AccountImportRefused
	if errors.As(err, &rules) || errors.As(err, &file) && file.Message != msgNoRoom {
		c.count(ctx, entity.AccountImportOutcomeRefused, u.Kind, u.UserID)
	}
	return err
}

// plural is n of what, with an s when it is not one.
func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// count counts the import of an account's file: an add-on counts its own.
func (c *controller) count(ctx context.Context, outcome, kind string, userID int64) {
	if kind != addon.AccountFileKind {
		return
	}
	c.Emit(ctx, entity.CRUDEvent{
		Action: entity.ActionAccountImport, SubAction: outcome, UserID: userID,
		ResourceType: entity.ResourceUser, ResourceID: userID, Actor: entity.ActorHuman,
	})
}

// Tally counts what an export writes, for what an import would take of it.
type Tally struct {
	records, messages, skillFiles, triggers, steps, schedules int
	// text is that of the triggers, steps and schedules, as an import shows it.
	text int
	// events have what each adds to a text that publishes it.
	events map[int64]int
	// sections are those larger than an import takes.
	sections []string
}

// Add counts part of an export. Events come before what publishes them.
func (t *Tally) Add(part *entity.AccountExport) {
	t.records += part.Records()
	t.messages += part.Messages()
	t.skillFiles += len(part.SkillFiles)
	t.triggers += len(part.Triggers)
	t.steps += len(part.WorkflowSteps)
	for _, e := range part.Events {
		if t.events == nil {
			t.events = map[int64]int{}
		}
		t.events[e.ID] = entity.ShownSize(e.PayloadGuidelines)
	}
	for _, task := range part.Tasks {
		if task.Status == "cron" {
			t.schedules++
			t.text += entity.ShownSize(task.Body) + t.events[task.EventID]
		}
	}
	for _, w := range part.Triggers {
		t.text += entity.ShownSize(w.Body) + t.events[w.EmitEventID]
	}
	for _, w := range part.WorkflowSteps {
		t.text += entity.ShownSize(w.Body) + t.events[w.EmitEventID]
	}
	for _, name := range slices.Sorted(maps.Keys(part.Sections)) {
		if len(part.Sections[name].Data) > entity.AccountImportMaxSectionBytes {
			t.sections = append(t.sections, name)
		}
	}
}

// TooLargeToImport is what an import would not take of the export counted, a
// file of size bytes that unpacks to unpacked: a sentence each, in plain
// ASCII.
func (t *Tally) TooLargeToImport(size, unpacked int) []addon.DataNote {
	var notes []addon.DataNote
	whole := func(over bool, is, most string) {
		if over {
			notes = append(notes, addon.DataNote{Text: fmt.Sprintf("This file cannot be imported: it %s, and an import takes %s", is, most)})
		}
	}
	mb := func(n int) string { return fmt.Sprintf("%d MB", n>>20) }
	if why := entity.AccountImportTooLarge(size, unpacked); why != "" {
		notes = append(notes, addon.DataNote{Text: why})
	}
	whole(t.messages > entity.AccountImportMaxMessages, fmt.Sprintf("has %d messages", t.messages), fmt.Sprintf("up to %d", entity.AccountImportMaxMessages))
	whole(t.records > entity.AccountImportMaxRecords, fmt.Sprintf("has %d records beside its messages", t.records), fmt.Sprintf("up to %d", entity.AccountImportMaxRecords))
	if t.skillFiles > entity.AccountImportMaxSkillFiles {
		notes = append(notes, addon.DataNote{Text: fmt.Sprintf("An import would leave out some skills of this file: they have %d files, and an import takes up to %d", t.skillFiles, entity.AccountImportMaxSkillFiles)})
	}
	some := func(n, most int, what string) {
		if n > most {
			notes = append(notes, addon.DataNote{Text: fmt.Sprintf("An import would leave out some %s of this file: it has %d, and an import takes up to %d", what, n, most)})
		}
	}
	some(t.triggers, entity.AccountImportMaxTriggers, "triggers")
	some(t.steps, entity.AccountImportMaxSteps, "workflow steps")
	some(t.schedules, entity.AccountImportMaxSchedules, "schedules")
	if t.text > entity.AccountImportMaxShownText {
		notes = append(notes, addon.DataNote{Text: fmt.Sprintf("An import would leave out some triggers, workflows or schedules of this file: their texts are more than %s together", mb(entity.AccountImportMaxShownText))})
	}
	for _, name := range t.sections {
		notes = append(notes, addon.DataNote{Text: fmt.Sprintf("An import would leave out the %s of this file: they are larger than %s", name, mb(entity.AccountImportMaxSectionBytes))})
	}
	return notes
}

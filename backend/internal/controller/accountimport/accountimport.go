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
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/bigwork"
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
	msgNotGzip = "Upload the .json.gz file that Export my data downloads"
	msgCorrupt = "The file is not a readable .json.gz file; download it again with Export my data"
	msgCut     = "The upload was cut short; try again"
	msgBusy    = "An import is already running; you'll see here and get an email when it's done"
	msgOneFile = "Your last file is still being checked; try again in a minute"
	msgChanged = "What this file would run here has changed since you read it. Import it again, and read what it runs"
	msgNoRoom  = "The server is working on other exports and imports; try again in a minute"
)

// MsgTooLarge is what an upload over entity.AccountImportMaxUpload is
// answered.
var MsgTooLarge = fmt.Sprintf("Imports take up to %d MB; this file is larger", entity.AccountImportMaxUpload>>20)

var msgUnpacksLarge = fmt.Sprintf("The file unpacks to more than %d MB, the most an import takes", entity.AccountImportMaxUnpacked>>20)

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
	// Last is the account's newest import, entity.ErrNotFound without one.
	Last(ctx context.Context, userID int64) (entity.AccountImportJob, error)
	// Run works the queue until ctx ends.
	Run(ctx context.Context)
}

// Importer is the crud controller's import.
type Importer interface {
	CheckAccountImport(ctx context.Context, req entity.AccountImportRequest) (entity.AccountImported, error)
	ImportAccountData(ctx context.Context, req entity.AccountImportRequest) (entity.AccountImported, error)
}

// Params are a controller's dependencies.
type Params struct {
	Repository base.Repository
	Importer   Importer
	// Read is an unpacked file read into an export, nil when it is none.
	Read func(io.Reader) *entity.AccountExport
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
	// Work is the server's one place for a whole account's data, which an
	// export takes too; nil makes one.
	Work *bigwork.Turns
}

// noteOneWriter is what an import does to a server whose database takes one
// writer.
const noteOneWriter = "This server keeps its data in SQLite, which takes one change at a time. While the import is written, all other changes on this server wait: a few seconds for most files, up to half a minute for the largest. A change that waits longer than 5 seconds fails and has to be made again. Import when nobody else, and no agent, is busy here."

// noteOlder is what an import of an older server's file leaves behind.
const noteOlder = "This file comes from an older version of AgentRQ. It has none of your events, triggers, workflows and skills, not what your tasks start when they are done, not all settings of your workspaces, and no teams, projects or webhooks. Better wait until the old server is updated, export there again and import that file instead. If you import this one now, a later file still brings in what is missing, but a task that comes in now gets nothing more from it than what it starts when it is done, and only if you have not changed it here by then."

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

func (c *controller) Upload(ctx context.Context, u entity.AccountImportUpload) (entity.AccountImportJob, error) {
	// Before any of the file is read.
	if u.Size > entity.AccountImportMaxUpload {
		return entity.AccountImportJob{}, tooLarge()
	}
	if err := c.mayImport(ctx, u.UserID, time.Now().UTC()); err != nil {
		return entity.AccountImportJob{}, err
	}
	if _, there := c.uploading.LoadOrStore(u.UserID, true); there {
		return entity.AccountImportJob{}, &entity.AccountImportError{Status: http.StatusConflict, Message: msgOneFile}
	}
	defer c.uploading.Delete(u.UserID)
	leave, err := enter(ctx, c.room)
	if err != nil {
		return entity.AccountImportJob{}, err
	}
	defer leave()
	gz, err := readUpload(u.File, u.Size)
	if err != nil {
		return entity.AccountImportJob{}, c.refused(ctx, u, err)
	}
	imported, err := c.check(ctx, u, gz)
	if err != nil {
		return entity.AccountImportJob{}, c.refused(ctx, u, err)
	}
	if !u.Confirm {
		// Nothing is kept of a file not yet approved.
		j := entity.AccountImportJob{Status: entity.AccountImportChecked, AccountImportResult: entity.AccountImportResult{Imported: imported}}
		if imported.Older {
			j.Notes = append(j.Notes, noteOlder)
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
		ID:       c.NextID(), UserID: u.UserID, PersonID: u.PersonID, Status: entity.AccountImportQueued, CreatedAt: time.Now().UTC(), File: gz,
	}
	if err := c.queue(ctx, j); err != nil {
		return entity.AccountImportJob{}, err
	}
	j.File = nil
	return j, nil
}

func (c *controller) Last(ctx context.Context, userID int64) (entity.AccountImportJob, error) {
	j, err := c.Repository.LastAccountImportJob(ctx, userID)
	return mapper.FromAccountImportJobModelToEntity(j), err
}

// enter takes a place in room, and answers what gives it up again.
func enter(ctx context.Context, room *bigwork.Turns) (leave func(), err error) {
	leave, ok := room.Take(ctx, roomWait)
	if !ok {
		return nil, &entity.AccountImportError{Status: http.StatusServiceUnavailable, Message: msgNoRoom}
	}
	return leave, nil
}

// check holds gz to the server's limits, then to the account's rules.
func (c *controller) check(ctx context.Context, u entity.AccountImportUpload, gz []byte) (entity.AccountImported, error) {
	leave, err := enter(ctx, c.Work)
	if err != nil {
		return entity.AccountImported{}, err
	}
	defer leave()
	defer bigwork.Lighter()()
	if err := fits(gz); err != nil {
		return entity.AccountImported{}, err
	}
	return c.Importer.CheckAccountImport(ctx, entity.AccountImportRequest{UserID: u.UserID, PersonID: u.PersonID, File: c.unpack(gz)})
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
	c.count(ctx, entity.AccountImportOutcomeQueued, j.UserID)
	select {
	case c.kick <- struct{}{}:
	default: // one waiting is enough
	}
	return nil
}

// mayImport refuses an account whose import is under way, or past its cap,
// saying when the next is taken: once all but MaxPerDay-1 of those in the
// window have aged out.
func (c *controller) mayImport(ctx context.Context, userID int64, now time.Time) error {
	active, err := c.Repository.HasAccountImportJob(ctx, userID)
	switch {
	case err != nil:
		return err
	case active:
		return busy()
	case MaxPerDay <= 0:
		return nil
	}
	times, err := c.Repository.AccountImportJobTimes(ctx, userID, now.Add(-window))
	if err != nil || len(times) < MaxPerDay {
		return err
	}
	return &entity.AccountImportError{
		Status:  http.StatusTooManyRequests,
		Message: fmt.Sprintf("You can import %s a day", plural(MaxPerDay, "time")),
		RetryAt: times[len(times)-MaxPerDay].Add(window),
	}
}

func busy() error {
	return &entity.AccountImportError{Status: http.StatusConflict, Message: msgBusy}
}

func tooLarge() error {
	return &entity.AccountImportError{Status: http.StatusRequestEntityTooLarge, Message: MsgTooLarge}
}

func unreadable(message string) error {
	return &entity.AccountImportError{Status: http.StatusUnprocessableEntity, Message: message}
}

// readUpload is an upload as it came, size long when that is not negative.
func readUpload(r io.Reader, size int64) ([]byte, error) {
	start := make([]byte, len(gzipMagic))
	if n, _ := io.ReadFull(r, start); !bytes.Equal(start[:n], gzipMagic) {
		return nil, unreadable(msgNotGzip)
	}
	var gz bytes.Buffer
	// Grown once: doubled as it fills, it would take twice the room.
	gz.Grow(int(max(size, 0)) + bytes.MinRead)
	gz.Write(start)
	switch _, err := gz.ReadFrom(io.LimitReader(r, entity.AccountImportMaxUpload+1-int64(len(start)))); {
	case err != nil:
		return nil, &entity.AccountImportError{Status: http.StatusBadRequest, Message: msgCut}
	case gz.Len() > entity.AccountImportMaxUpload:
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
	switch n, err := io.Copy(io.Discard, io.LimitReader(zr, entity.AccountImportMaxUnpacked+1)); {
	case err != nil:
		return unreadable(msgCorrupt)
	case n > entity.AccountImportMaxUnpacked:
		return unreadable(msgUnpacksLarge)
	}
	return nil
}

// unpack reads gz, which fits.
func (c *controller) unpack(gz []byte) *entity.AccountExport {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil
	}
	return c.Read(zr)
}

// refused counts err when it is the file's fault, and is err.
func (c *controller) refused(ctx context.Context, u entity.AccountImportUpload, err error) error {
	var file *entity.AccountImportError
	var rules *entity.AccountImportRefused
	if errors.As(err, &rules) || errors.As(err, &file) && file.Status != http.StatusServiceUnavailable {
		c.count(ctx, entity.AccountImportOutcomeRefused, u.UserID)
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

func (c *controller) count(ctx context.Context, outcome string, userID int64) {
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
func (t *Tally) TooLargeToImport(size, unpacked int) []string {
	var notes []string
	whole := func(over bool, is, most string) {
		if over {
			notes = append(notes, fmt.Sprintf("This file cannot be imported: it %s, and an import takes %s", is, most))
		}
	}
	mb := func(n int) string { return fmt.Sprintf("%d MB", n>>20) }
	whole(size > entity.AccountImportMaxUpload, "is larger than "+mb(entity.AccountImportMaxUpload), "no more")
	whole(unpacked > entity.AccountImportMaxUnpacked, "unpacks to more than "+mb(entity.AccountImportMaxUnpacked), "no more")
	whole(t.messages > entity.AccountImportMaxMessages, fmt.Sprintf("has %d messages", t.messages), fmt.Sprintf("up to %d", entity.AccountImportMaxMessages))
	whole(t.records > entity.AccountImportMaxRecords, fmt.Sprintf("has %d records beside its messages", t.records), fmt.Sprintf("up to %d", entity.AccountImportMaxRecords))
	if t.skillFiles > entity.AccountImportMaxSkillFiles {
		notes = append(notes, fmt.Sprintf("An import would leave out some skills of this file: they have %d files, and an import takes up to %d", t.skillFiles, entity.AccountImportMaxSkillFiles))
	}
	some := func(n, most int, what string) {
		if n > most {
			notes = append(notes, fmt.Sprintf("An import would leave out some %s of this file: it has %d, and an import takes up to %d", what, n, most))
		}
	}
	some(t.triggers, entity.AccountImportMaxTriggers, "triggers")
	some(t.steps, entity.AccountImportMaxSteps, "workflow steps")
	some(t.schedules, entity.AccountImportMaxSchedules, "schedules")
	if t.text > entity.AccountImportMaxShownText {
		notes = append(notes, fmt.Sprintf("An import would leave out some triggers, workflows or schedules of this file: their texts are more than %s together", mb(entity.AccountImportMaxShownText)))
	}
	for _, name := range t.sections {
		notes = append(notes, fmt.Sprintf("An import would leave out the %s of this file: they are larger than %s", name, mb(entity.AccountImportMaxSectionBytes)))
	}
	return notes
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// PanoController is an account's Pano: markdown docs every workspace of the
// account can write, read, comment on and attach files to, and the person can
// too from the interface. A request's WorkspaceID is who is writing: the
// workspace (a fork's parent, for a fork), or 0 for the person.
type PanoController interface {
	ListPanoDocs(ctx context.Context, req entity.ListPanoDocsRequest) (*entity.ListPanoDocsResponse, error)
	// DeleteExpiredPanoDocs deletes every doc of any account that has
	// expired, and returns how many it deleted.
	DeleteExpiredPanoDocs(ctx context.Context) (int, error)
	GetPanoDoc(ctx context.Context, req entity.GetPanoDocRequest) (*entity.GetPanoDocResponse, error)
	// GetPanoFile reads a file of one of the account's docs, for a reader
	// that has no public link to it.
	GetPanoFile(ctx context.Context, req entity.GetPanoFileRequest) (*entity.GetAttachmentResponse, error)
	SavePanoDoc(ctx context.Context, req entity.SavePanoDocRequest) (*entity.SavePanoDocResponse, error)
	// EditPanoDoc changes part of a doc's markdown, all or none of the ops.
	EditPanoDoc(ctx context.Context, req entity.EditPanoDocRequest) (*entity.SavePanoDocResponse, error)
	DeletePanoDoc(ctx context.Context, req entity.DeletePanoDocRequest) error
	AddPanoComment(ctx context.Context, req entity.AddPanoCommentRequest) (*entity.AddPanoCommentResponse, error)
	AttachPanoFiles(ctx context.Context, req entity.AttachPanoFilesRequest) (*entity.AttachPanoFilesResponse, error)
	// SyncPanoTask recounts the ticked items of the docs linked to a task
	// whose status changed, and returns the account and the ids of the docs
	// linked to it, whose items and tasks now read differently.
	SyncPanoTask(ctx context.Context, taskID int64) (userID int64, docIDs []int64, err error)
	// BackfillPanoDocTasks links every doc to the tasks its checklist items
	// were assigned to before links were stored, and returns how many it
	// added.
	BackfillPanoDocTasks(ctx context.Context) (int64, error)
}

// Limits on what a Pano doc holds. Anything over one is refused, never cut,
// so the caller can decide what to leave out. A file is capped so that it fits,
// base64, in one 4 MB request.
const (
	PanoMaxTitleChars    = 200
	PanoMaxMarkdownBytes = 256 << 10
	PanoMaxFileBytes     = 2 << 20
	PanoMaxFiles         = 100
	PanoMaxCommentBytes  = 16 << 10
	panoExcerptChars     = 280
	panoMaxFilenameBytes = 255
	// DefaultPanoMaxTTLDays is pano.maxTtlDays when it is not set.
	DefaultPanoMaxTTLDays = 365
	// panoSweepBatch is how many expired docs one sweep query takes.
	panoSweepBatch = 100
	// panoBackfillBatch is how many docs one backfill query takes.
	panoBackfillBatch = 100
)

// PanoMaxTTLDays is the longest a doc may live, from pano.maxTtlDays.
var PanoMaxTTLDays = DefaultPanoMaxTTLDays

// PanoDefaultTTLDays is how long a new doc lives when its writer does not
// say, from pano.defaultTtlDays, or PanoMaxTTLDays when that is not set.
var PanoDefaultTTLDays = DefaultPanoMaxTTLDays

// panoStale is the refusal of a write made without, or on a stale, version:
// it names the current one, and what to do about it.
func panoStale(sent, current int64) error {
	if sent == 0 {
		return &entity.PanoError{Conflict: true, Message: fmt.Sprintf("updating a Pano doc needs the version you read, and none was sent: read the doc, apply your change to it and save with its version (now %d)", current)}
	}
	return &entity.PanoError{Conflict: true, Message: fmt.Sprintf("the Pano doc changed since you read it (you sent version %d, it is now %d): read it again, apply your change to the new content and save again with the new version", sent, current)}
}

func panoRefuse(format string, a ...any) error {
	return &entity.PanoError{Message: fmt.Sprintf(format, a...)}
}

// panoLinkedName is a linked file's name: one plain path segment, so a link
// to it in the markdown is the name itself.
var panoLinkedName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// The places a markdown doc names a file: an inline link or image, a
// reference definition, and an HTML src or href.
var (
	panoInlineLink    = regexp.MustCompile(`\]\(\s*<?([^)\s>]+)`)
	panoReferenceLink = regexp.MustCompile(`(?m)^ {0,3}\[[^\]]+\]:\s*<?([^\s>]+)`)
	panoHTMLLink      = regexp.MustCompile(`(?i)\b(?:src|href)\s*=\s*["']([^"']+)["']`)
)

// panoLinks is every target the markdown links to, as a file name: without
// a leading "./", a query or a fragment, and percent-decoded.
func panoLinks(markdown string) map[string]bool {
	links := map[string]bool{}
	for _, re := range []*regexp.Regexp{panoInlineLink, panoReferenceLink, panoHTMLLink} {
		for _, m := range re.FindAllStringSubmatch(markdown, -1) {
			target := strings.TrimPrefix(m[1], "./")
			if i := strings.IndexAny(target, "?#"); i >= 0 {
				target = target[:i]
			}
			if decoded, err := url.PathUnescape(target); err == nil {
				target = decoded
			}
			links[target] = true
		}
	}
	return links
}

// panoAuthor checks the writing workspace belongs to the account. The person
// (workspace 0) needs no check.
func (c *controller) panoAuthor(ctx context.Context, userID string, workspaceID int64) (int64, error) {
	uid := monoflake.IDFromBase62(userID).Int64()
	if uid == 0 {
		return 0, fmt.Errorf("invalid request")
	}
	if workspaceID == 0 {
		return uid, nil
	}
	ok, err := c.CheckWorkspaceAccess(ctx, workspaceID, userID)
	if err != nil {
		return 0, fmt.Errorf("check workspace access: %w", err)
	}
	if !ok {
		return 0, base.ErrNotFound
	}
	return uid, nil
}

// emitPanoEvent counts a Pano write, by the person or an agent, and is what
// tells open boards to read the Pano again.
func (c *controller) emitPanoEvent(ctx context.Context, action entity.Action, uid, workspaceID, docID int64) {
	actor := entity.ActorHuman
	if workspaceID != 0 {
		actor = entity.ActorAgent
	}
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       action,
		UserID:       uid,
		WorkspaceID:  workspaceID,
		ResourceType: entity.ResourcePano,
		ResourceID:   docID,
		Actor:        actor,
	})
}

func (c *controller) ListPanoDocs(ctx context.Context, req entity.ListPanoDocsRequest) (*entity.ListPanoDocsResponse, error) {
	uid, err := c.panoAuthor(ctx, req.UserID, 0)
	if err != nil {
		return nil, err
	}
	docs, err := c.repository.ListPanoDocs(ctx, uid, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	// A card's excerpt shows its assigned items with their tasks' status
	// now, as a read of the doc does.
	ids := make([]int64, len(docs))
	for i, d := range docs {
		ids[i] = d.ID
	}
	linked, err := c.repository.ListPanoDocTasks(ctx, uid, ids)
	if err != nil {
		return nil, err
	}
	tasks := map[int64][]base.PanoTaskStatus{}
	for _, t := range linked {
		tasks[t.DocID] = append(tasks[t.DocID], t)
	}
	out := make([]entity.PanoDoc, len(docs))
	for i, d := range docs {
		out[i] = fromModelPanoDoc(d)
		out[i].Excerpt = panoOverlay(d.Excerpt, tasks[d.ID])
	}
	return &entity.ListPanoDocsResponse{Docs: out}, nil
}

func (c *controller) GetPanoDoc(ctx context.Context, req entity.GetPanoDocRequest) (*entity.GetPanoDocResponse, error) {
	uid, err := c.panoAuthor(ctx, req.UserID, req.WorkspaceID)
	if err != nil {
		return nil, err
	}
	d, err := c.repository.GetPanoDoc(ctx, uid, req.ID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	doc := fromModelPanoDoc(d)
	tasks, err := c.repository.ListPanoDocTasks(ctx, uid, []int64{d.ID})
	if err != nil {
		return nil, err
	}
	doc.Markdown = panoOverlay(d.Markdown, tasks)
	doc.Tasks = make([]entity.PanoDocTask, len(tasks))
	for i, t := range tasks {
		doc.Tasks[i] = entity.PanoDocTask{TaskID: t.TaskID, WorkspaceID: t.WorkspaceID, Status: t.Status}
	}
	files, err := c.repository.ListPanoFiles(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	doc.Files = []entity.PanoFile{}
	if req.IncludeAttachments {
		doc.Attachments = []entity.PanoFile{}
	}
	for _, f := range files {
		switch {
		case f.Linked:
			doc.Files = append(doc.Files, c.fromModelPanoFile(f))
		case req.IncludeAttachments:
			doc.Attachments = append(doc.Attachments, c.fromModelPanoFile(f))
		}
	}
	if req.IncludeComments {
		comments, err := c.repository.ListPanoComments(ctx, d.ID)
		if err != nil {
			return nil, err
		}
		doc.Comments = make([]entity.PanoComment, len(comments))
		for i, cm := range comments {
			doc.Comments[i] = entity.PanoComment{ID: cm.ID, CreatedAt: cm.CreatedAt, WorkspaceID: cm.WorkspaceID, Body: cm.Body}
		}
	}
	return &entity.GetPanoDocResponse{Doc: doc}, nil
}

func (c *controller) GetPanoFile(ctx context.Context, req entity.GetPanoFileRequest) (*entity.GetAttachmentResponse, error) {
	uid, err := c.panoAuthor(ctx, req.UserID, 0)
	if err != nil {
		return nil, err
	}
	if _, err := c.repository.GetPanoDoc(ctx, uid, req.DocID, time.Now().UTC()); err != nil {
		return nil, err
	}
	files, err := c.repository.ListPanoFiles(ctx, req.DocID)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if f.ID != req.FileID {
			continue
		}
		data, err := c.panoStorage.LoadRaw(f.StorageID)
		if err != nil {
			return nil, fmt.Errorf("load pano file: %w", err)
		}
		return &entity.GetAttachmentResponse{Data: data, Filename: f.Filename, MimeType: f.MimeType}, nil
	}
	return nil, base.ErrNotFound
}

// SavePanoDoc writes a doc, and the linked files sent with it. Every file
// sent must be named by a link in the markdown, and a linked file the
// markdown no longer names is dropped: a Pano file is always reachable from
// its doc.
func (c *controller) SavePanoDoc(ctx context.Context, req entity.SavePanoDocRequest) (*entity.SavePanoDocResponse, error) {
	return c.savePanoDoc(ctx, req, audit.PanoSave)
}

// savePanoDoc is SavePanoDoc, audited as action: a save, or an edit.
func (c *controller) savePanoDoc(ctx context.Context, req entity.SavePanoDocRequest, action audit.Action) (*entity.SavePanoDocResponse, error) {
	uid, err := c.panoAuthor(ctx, req.UserID, req.WorkspaceID)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(req.Title)
	switch {
	case title == "":
		return nil, panoRefuse("a Pano doc needs a title")
	case utf8.RuneCountInString(title) > PanoMaxTitleChars:
		return nil, panoRefuse("the title is longer than %d characters", PanoMaxTitleChars)
	case strings.TrimSpace(req.Markdown) == "":
		return nil, panoRefuse("a Pano doc needs markdown")
	case len(req.Markdown) > PanoMaxMarkdownBytes:
		return nil, panoRefuse("the markdown is %d bytes, over the %d byte limit", len(req.Markdown), PanoMaxMarkdownBytes)
	case !utf8.ValidString(req.Markdown):
		return nil, panoRefuse("the markdown is not valid UTF-8")
	case req.TTLDays < 0 || req.TTLDays > PanoMaxTTLDays:
		return nil, panoRefuse("ttlDays must be between 1 and %d", PanoMaxTTLDays)
	}
	color, known := entity.ParsePanoColor(req.Color)
	if req.Color != "" && !known {
		return nil, panoRefuse("color must be one of %s", strings.Join(entity.PanoColors, ", "))
	}
	links := panoLinks(req.Markdown)
	panoA2UILinks(req.Markdown, links)
	uploads, err := decodePanoUploads(req.Files, true)
	if err != nil {
		return nil, err
	}
	sent := map[string]bool{}
	for _, u := range uploads {
		if sent[u.filename] {
			return nil, panoRefuse("%s is sent twice", u.filename)
		}
		sent[u.filename] = true
		if !links[u.filename] {
			return nil, panoRefuse("%s is not linked from the markdown: link it, as [%s](%s) or ![%s](%s), or send it with attach", u.filename, u.filename, u.filename, u.filename, u.filename)
		}
	}

	now := time.Now().UTC()
	create := req.ID == 0
	d := model.PanoDoc{ID: req.ID, CreatedAt: now, UserID: uid, CreatedByWorkspaceID: req.WorkspaceID}
	var existing []model.PanoFile
	if !create {
		if d, err = c.repository.GetPanoDoc(ctx, uid, req.ID, now); err != nil {
			return nil, err
		}
		if req.Version != d.Version {
			return nil, panoStale(req.Version, d.Version)
		}
		if existing, err = c.repository.ListPanoFiles(ctx, d.ID); err != nil {
			return nil, err
		}
	} else {
		d.ID = c.idgen.NextID()
		d.Version = 1
	}
	var drop []int64
	var dropped []string
	var linked []model.PanoFile
	kept := 0
	for _, f := range existing {
		if !f.Linked {
			kept++
			continue
		}
		if sent[f.Filename] || !links[f.Filename] {
			drop = append(drop, f.ID)
			dropped = append(dropped, f.StorageID)
			continue
		}
		linked = append(linked, f)
		kept++
	}
	if kept+len(uploads) > PanoMaxFiles {
		return nil, panoRefuse("a Pano doc holds at most %d files", PanoMaxFiles)
	}
	files := map[string]bool{}
	for _, f := range linked {
		files[f.Filename] = true
	}
	for _, u := range uploads {
		files[u.filename] = true
	}
	if err := checkPanoA2UI(ctx, req.Markdown, files); err != nil {
		return nil, err
	}

	// The items assigned to tasks are written with each task's status now,
	// and the doc is linked to those tasks.
	assigned, err := c.repository.ListPanoTaskStatuses(ctx, uid, panoAssignedTaskIDs(req.Markdown))
	if err != nil {
		return nil, err
	}
	panoUnticked(req.Markdown, assigned)
	markdown := panoOverlay(req.Markdown, assigned)
	taskLinks := make([]model.PanoDocTask, len(assigned))
	for i, t := range assigned {
		taskLinks[i] = model.PanoDocTask{ID: c.idgen.NextID(), CreatedAt: now, UserID: uid, DocID: d.ID, TaskID: t.TaskID, WorkspaceID: t.WorkspaceID, Unticked: t.Unticked}
	}

	d.Title = title
	d.Markdown = markdown
	d.Excerpt = panoExcerpt(markdown)
	d.ChecklistDone, d.ChecklistTotal = panoChecklist(markdown)
	d.SizeBytes = len(markdown)
	d.UpdatedAt = now
	d.UpdatedByWorkspaceID = req.WorkspaceID
	// A save restarts the doc's clock, for as long as it asks or as long as
	// it already lived, capped by the configured maximum.
	d.TTLDays = min(cmp.Or(req.TTLDays, d.TTLDays, PanoDefaultTTLDays), PanoMaxTTLDays)
	d.ExpiresAt = now.AddDate(0, 0, d.TTLDays)
	if req.Color != "" {
		d.Color = uint8(color)
	}
	add, err := c.storePanoUploads(uid, d.ID, req.WorkspaceID, true, now, uploads)
	written := make([]string, len(add))
	for i, f := range add {
		written[i] = f.StorageID
	}
	if err != nil {
		c.purgePano(written)
		return nil, err
	}
	if err := c.repository.SavePanoDoc(ctx, d, create, add, drop, taskLinks); err != nil {
		c.purgePano(written)
		if errors.Is(err, base.ErrVersionConflict) {
			// Another write got in between the read and this one.
			current := d.Version
			if latest, gerr := c.repository.GetPanoDoc(ctx, uid, d.ID, now); gerr == nil {
				current = latest.Version
			}
			return nil, panoStale(req.Version, current)
		}
		return nil, err
	}
	if !create {
		d.Version++
	}
	c.purgePano(dropped)

	event := entity.ActionPanoUpdate
	if create {
		event = entity.ActionPanoCreate
	}
	c.emitPanoEvent(ctx, event, uid, req.WorkspaceID, d.ID)
	auditPano(ctx, action, req.WorkspaceID, d.ID).Bool("created", create).Msg("Pano doc saved")
	c.linkPanoDocToAgentTask(ctx, uid, d.ID, now)
	doc := fromModelPanoDoc(d)
	doc.Markdown = markdown
	doc.Files = []entity.PanoFile{}
	for _, f := range append(linked, add...) {
		doc.Files = append(doc.Files, c.fromModelPanoFile(f))
	}
	return &entity.SavePanoDocResponse{Doc: doc}, nil
}

// EditPanoDoc applies the ops to the doc's markdown in order, and saves the
// result as SavePanoDoc does: the same version check, limits and linked
// files. An op that cannot apply refuses the whole edit.
func (c *controller) EditPanoDoc(ctx context.Context, req entity.EditPanoDocRequest) (*entity.SavePanoDocResponse, error) {
	uid, err := c.panoAuthor(ctx, req.UserID, req.WorkspaceID)
	if err != nil {
		return nil, err
	}
	d, err := c.repository.GetPanoDoc(ctx, uid, req.ID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	// Checked before the ops: against a stale doc they would fail with a
	// misleading "not found".
	if req.Version != d.Version {
		return nil, panoStale(req.Version, d.Version)
	}
	if len(req.Ops) == 0 {
		return nil, panoRefuse("edit needs at least one op")
	}
	// The ops apply to the markdown as a read returns it, with each assigned
	// item showing its task's status now.
	tasks, err := c.repository.ListPanoDocTasks(ctx, uid, []int64{d.ID})
	if err != nil {
		return nil, err
	}
	markdown := panoOverlay(d.Markdown, tasks)
	for i, op := range req.Ops {
		switch op.Op {
		case "append":
			if op.Text == "" {
				return nil, panoRefuse("op %d: append needs text", i+1)
			}
			markdown += op.Text
		case "replace":
			if op.OldString == "" {
				return nil, panoRefuse("op %d: replace needs an oldString", i+1)
			}
			switch n, start, end := panoFind(markdown, op.OldString); n {
			case 1:
				markdown = markdown[:start] + op.NewString + markdown[end:]
			case 0:
				return nil, panoRefuse("op %d: oldString is not in the markdown, nothing was changed%s", i+1, panoClosest(markdown, op.OldString))
			default:
				return nil, panoRefuse("op %d: oldString occurs %d times, it must occur once: add the text around it, nothing was changed", i+1, n)
			}
		case "replaceSection":
			var err error
			if markdown, err = panoReplaceSection(markdown, op.Section, op.Markdown); err != nil {
				return nil, panoRefuse("op %d: nothing was changed: %s", i+1, err.(*entity.PanoError).Message)
			}
		default:
			return nil, panoRefuse("op %d: op must be append, replace or replaceSection", i+1)
		}
	}
	return c.savePanoDoc(ctx, entity.SavePanoDocRequest{UserID: req.UserID, WorkspaceID: req.WorkspaceID, ID: req.ID, Version: req.Version, Title: d.Title, Markdown: markdown}, audit.PanoEdit)
}

// auditPano starts the audit line of a write to a doc, with its ids, and the
// workspace whose agent wrote it (none for a person): a doc's title, text
// and comments never go in the trail.
func auditPano(ctx context.Context, action audit.Action, workspaceID, docID int64) *zerolog.Event {
	e := audit.SuccessFromContext(ctx, action).Str("pano_doc_id", monoflake.ID(docID).String())
	if workspaceID != 0 {
		e = e.Str("workspace_id", monoflake.ID(workspaceID).String())
	}
	return e
}

// panoTaskLink is a link to a task, titled or not.
var panoTaskLink = regexp.MustCompile(`\]\((/workspaces/[0-9A-Za-z]+/tasks/[0-9A-Za-z]+)(?: "[^"\n]*")?\)`)

// panoFind is how often old occurs in the markdown, and where when once. The
// server rewrites an assigned item's status, and its box, as its task moves,
// so a task link's title in old, and the box of an item whose line links a
// task, match whatever the markdown has now: a writer quoting the doc as it
// read it still finds the item. An old longer than a doc can be is matched as
// is, sparing a regexp of that size.
func panoFind(markdown, old string) (n, start, end int) {
	if len(old) > PanoMaxMarkdownBytes || !panoTaskLink.MatchString(old) {
		if n = strings.Count(markdown, old); n == 1 {
			start = strings.Index(markdown, old)
			end = start + len(old)
		}
		return n, start, end
	}
	var b strings.Builder
	for i, line := range strings.Split(old, "\n") {
		if i > 0 {
			b.WriteString("\n")
		}
		if item := panoTaskItem.FindStringSubmatchIndex(line); item != nil && panoTaskLink.MatchString(line) {
			b.WriteString(regexp.QuoteMeta(line[:item[2]]) + "[ xX]")
			line = line[item[3]:]
		}
		last := 0
		for _, m := range panoTaskLink.FindAllStringSubmatchIndex(line, -1) {
			b.WriteString(regexp.QuoteMeta(line[last:m[0]]) + `\]\(` + regexp.QuoteMeta(line[m[2]:m[3]]) + `(?: "[^"\n]*")?\)`)
			last = m[1]
		}
		b.WriteString(regexp.QuoteMeta(line[last:]))
	}
	at := regexp.MustCompile(b.String()).FindAllStringIndex(markdown, -1)
	if len(at) == 1 {
		return 1, at[0][0], at[0][1]
	}
	return len(at), 0, 0
}

// panoClosest names, for each line of old the markdown lacks (three at
// most), the markdown's line sharing the most words with it, cut short:
// enough to retry a replace without reading the doc again.
func panoClosest(markdown, old string) string {
	lines := strings.Split(markdown, "\n")
	words := make([]map[string]bool, len(lines))
	for i, line := range lines {
		words[i] = panoWords(line)
	}
	var b strings.Builder
	missing := 0
	for _, want := range strings.Split(old, "\n") {
		if strings.TrimSpace(want) == "" {
			continue
		}
		if n, _, _ := panoFind(markdown, want); n > 0 {
			continue
		}
		if missing++; missing > 3 {
			break
		}
		wanted := panoWords(want)
		best, score := -1, 0.0
		for i, w := range words {
			common := 0
			for x := range wanted {
				if w[x] {
					common++
				}
			}
			if s := 2 * float64(common) / float64(len(wanted)+len(w)); s > score {
				best, score = i, s
			}
		}
		if best >= 0 {
			fmt.Fprintf(&b, "; closest to %q is line %d: %q", panoShort(want), best+1, panoShort(lines[best]))
		}
	}
	return b.String()
}

// panoWords is the set of a line's words, leaving out a checklist item's
// marker and box and a task link's title, which every item shares or the
// server rewrites.
func panoWords(line string) map[string]bool {
	if item := panoTaskItem.FindStringIndex(line); item != nil {
		line = line[item[1]:]
	}
	words := map[string]bool{}
	for _, w := range strings.Fields(panoTaskLink.ReplaceAllString(line, "](${1})")) {
		words[w] = true
	}
	return words
}

// panoShort is s cut to 160 bytes, on a character boundary.
func panoShort(s string) string {
	cut := 160
	if len(s) <= cut {
		return s
	}
	for !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func (c *controller) DeletePanoDoc(ctx context.Context, req entity.DeletePanoDocRequest) error {
	uid, err := c.panoAuthor(ctx, req.UserID, req.WorkspaceID)
	if err != nil {
		return err
	}
	storageIDs, err := c.repository.DeletePanoDoc(ctx, uid, req.ID)
	if err != nil {
		return err
	}
	c.purgePano(storageIDs)
	c.emitPanoEvent(ctx, entity.ActionPanoDelete, uid, req.WorkspaceID, req.ID)
	auditPano(ctx, audit.PanoDelete, req.WorkspaceID, req.ID).Msg("Pano doc deleted")
	return nil
}

func (c *controller) AddPanoComment(ctx context.Context, req entity.AddPanoCommentRequest) (*entity.AddPanoCommentResponse, error) {
	uid, err := c.panoAuthor(ctx, req.UserID, req.WorkspaceID)
	if err != nil {
		return nil, err
	}
	body := strings.TrimSpace(req.Body)
	switch {
	case body == "":
		return nil, panoRefuse("a comment needs text")
	case len(body) > PanoMaxCommentBytes:
		return nil, panoRefuse("the comment is %d bytes, over the %d byte limit", len(body), PanoMaxCommentBytes)
	case !utf8.ValidString(body):
		return nil, panoRefuse("the comment is not valid UTF-8")
	}
	cm := model.PanoComment{ID: c.idgen.NextID(), CreatedAt: time.Now().UTC(), DocID: req.ID, WorkspaceID: req.WorkspaceID, Body: body}
	if err := c.repository.AddPanoComment(ctx, uid, cm); err != nil {
		return nil, err
	}
	c.emitPanoEvent(ctx, entity.ActionPanoComment, uid, req.WorkspaceID, req.ID)
	auditPano(ctx, audit.PanoComment, req.WorkspaceID, req.ID).Str("comment_id", monoflake.ID(cm.ID).String()).Msg("Pano comment added")
	return &entity.AddPanoCommentResponse{Comment: entity.PanoComment{ID: cm.ID, CreatedAt: cm.CreatedAt, WorkspaceID: cm.WorkspaceID, Body: cm.Body}}, nil
}

// AttachPanoFiles adds attachments to a doc: files listed with it that need
// no link, like a task's attachments.
func (c *controller) AttachPanoFiles(ctx context.Context, req entity.AttachPanoFilesRequest) (*entity.AttachPanoFilesResponse, error) {
	uid, err := c.panoAuthor(ctx, req.UserID, req.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if len(req.Files) == 0 {
		return nil, panoRefuse("attach needs at least one file")
	}
	uploads, err := decodePanoUploads(req.Files, false)
	if err != nil {
		return nil, err
	}
	if _, err := c.repository.GetPanoDoc(ctx, uid, req.ID, time.Now().UTC()); err != nil {
		return nil, err
	}
	existing, err := c.repository.ListPanoFiles(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	if len(existing)+len(uploads) > PanoMaxFiles {
		return nil, panoRefuse("a Pano doc holds at most %d files", PanoMaxFiles)
	}
	add, err := c.storePanoUploads(uid, req.ID, req.WorkspaceID, false, time.Now().UTC(), uploads)
	written := make([]string, len(add))
	for i, f := range add {
		written[i] = f.StorageID
	}
	if err != nil {
		c.purgePano(written)
		return nil, err
	}
	if err := c.repository.AddPanoFiles(ctx, uid, req.ID, add); err != nil {
		c.purgePano(written)
		return nil, err
	}
	c.emitPanoEvent(ctx, entity.ActionPanoAttach, uid, req.WorkspaceID, req.ID)
	auditPano(ctx, audit.PanoAttach, req.WorkspaceID, req.ID).Int("files", len(add)).Msg("Pano files attached")
	out := make([]entity.PanoFile, len(add))
	for i, f := range add {
		out[i] = c.fromModelPanoFile(f)
	}
	return &entity.AttachPanoFilesResponse{Attachments: out}, nil
}

// DeleteExpiredPanoDocs deletes expired docs a batch at a time, until none
// is left. Every backend instance sweeps: a doc another one deleted first is
// skipped, not an error.
func (c *controller) DeleteExpiredPanoDocs(ctx context.Context) (int, error) {
	deleted := 0
	for {
		docs, err := c.repository.ListExpiredPanoDocs(ctx, time.Now().UTC(), panoSweepBatch)
		if err != nil {
			return deleted, err
		}
		for _, d := range docs {
			storageIDs, err := c.repository.DeletePanoDoc(ctx, d.UserID, d.ID)
			if errors.Is(err, base.ErrNotFound) {
				continue
			}
			if err != nil {
				return deleted, err
			}
			c.purgePano(storageIDs)
			// The server's own sweep: the doc's owner is named, as no one acts.
			auditPano(ctx, audit.PanoExpire, 0, d.ID).Str("user_id", monoflake.ID(d.UserID).String()).Msg("Pano doc expired")
			deleted++
		}
		if len(docs) < panoSweepBatch {
			return deleted, nil
		}
	}
}

// panoUpload is an upload checked and decoded.
type panoUpload struct {
	filename string
	mimeType string
	content  []byte
}

// decodePanoUploads checks each file's name and size and decodes it. A
// linked file's name must be one that a markdown link can name.
func decodePanoUploads(files []entity.PanoUpload, linked bool) ([]panoUpload, error) {
	out := make([]panoUpload, len(files))
	for i, f := range files {
		name := strings.TrimSpace(f.Filename)
		switch {
		case name == "":
			return nil, panoRefuse("every file needs a filename")
		case linked && !panoLinkedName.MatchString(name):
			return nil, panoRefuse("%q cannot be linked: a linked file's name is letters, digits, '.', '_' and '-', up to 128 characters", name)
		case len(name) > panoMaxFilenameBytes:
			return nil, panoRefuse("the filename %q is longer than %d bytes", name, panoMaxFilenameBytes)
		}
		content, err := base64.StdEncoding.DecodeString(f.Data)
		if err != nil {
			return nil, panoRefuse("%s: data is not base64", name)
		}
		if len(content) > PanoMaxFileBytes {
			return nil, panoRefuse("%s is %d bytes, over the %d byte limit", name, len(content), PanoMaxFileBytes)
		}
		mimeType := strings.TrimSpace(f.MimeType)
		if mimeType == "" {
			mimeType = mime.TypeByExtension(filepath.Ext(name))
		}
		if mimeType == "" {
			mimeType = http.DetectContentType(content)
		}
		out[i] = panoUpload{filename: name, mimeType: mimeType, content: content}
	}
	return out, nil
}

// storePanoUploads writes each upload to a fresh blob of the doc. On an error
// it returns the files it did write, for the caller to purge.
func (c *controller) storePanoUploads(uid, docID, workspaceID int64, linked bool, now time.Time, uploads []panoUpload) ([]model.PanoFile, error) {
	files := make([]model.PanoFile, 0, len(uploads))
	for _, u := range uploads {
		f := model.PanoFile{
			ID:          c.idgen.NextID(),
			CreatedAt:   now,
			DocID:       docID,
			WorkspaceID: workspaceID,
			Linked:      linked,
			Filename:    u.filename,
			MimeType:    u.mimeType,
			SizeBytes:   len(u.content),
			StorageID:   panoStorageID(uid, docID, c.idgen.NextID()),
		}
		if _, err := storage.SaveBlob(c.panoStorage, f.StorageID, base64.StdEncoding.EncodeToString(u.content), storage.SafeContentType(u.mimeType)); err != nil {
			return files, fmt.Errorf("store pano file %s: %w", u.filename, err)
		}
		files = append(files, f)
	}
	return files, nil
}

// panoStorageID keys a Pano blob as u-<owner>/pano-<doc>/<blob>. The blob id
// is fresh on every write, so a replaced blob is purged only after the new
// one is saved.
func panoStorageID(uid, docID, blobID int64) string {
	return "u-" + monoflake.ID(uid).String() + "/pano-" + monoflake.ID(docID).String() + "/" + monoflake.ID(blobID).String()
}

// purgePano deletes blobs whose rows are gone, or were never written. Best
// effort, like purge.
func (c *controller) purgePano(storageIDs []string) {
	for _, id := range storageIDs {
		if id != "" {
			_ = c.panoStorage.Delete(id)
		}
	}
}

// panoTaskItem is a task-list item: a list marker, then [ ] or [x].
var panoTaskItem = regexp.MustCompile(`^[ \t]*(?:[-*+]|\d{1,9}[.)])[ \t]+\[([ xX])\](?:[ \t]|$)`)

// panoChecklist counts the markdown's task-list items, and the checked ones,
// outside fenced code, where they render as text. The board mirrors this
// count when it checks one off, so the two must agree.
func panoChecklist(markdown string) (done, total int) {
	lines := strings.Split(markdown, "\n")
	panoItems(lines, func(i int, item []int) {
		total++
		if lines[i][item[2]:item[3]] != " " {
			done++
		}
	})
	return done, total
}

// panoAssignee ends a checklist item assigned to a task: a link to the task,
// titled with its status, as the web app writes it, and with manual after it
// when the item is ticked by hand.
var panoAssignee = regexp.MustCompile(`\]\((/workspaces/([0-9A-Za-z]+)/tasks/([0-9A-Za-z]+))(?: "([a-z ]*)")?\)[ \t]*$`)

// panoTitle is what an assigned item's link title says: the status its writer
// saw, and whether the item is ticked by hand.
func panoTitle(title string) (status string, manual bool) {
	for _, w := range strings.Fields(title) {
		if w == "manual" {
			manual = true
		} else if status == "" {
			status = w
		}
	}
	return status, manual
}

// panoDone is whether a task's status is completed; done is its older name.
func panoDone(status string) bool {
	return status == "completed" || status == "done"
}

// panoAssigneeName is the text of an assignee's link, up to panoAssignee:
// what the board's ASSIGNEE strips with it.
var panoAssigneeName = regexp.MustCompile(`[ \t]*→ \[@[^\]\n]*\]$`)

// panoItems calls fn with each checklist item of the lines, outside fenced
// code, and the index of its box in the item's match.
func panoItems(lines []string, fn func(i int, item []int)) {
	panoOutside(lines, func(i int) {
		if item := panoTaskItem.FindStringSubmatchIndex(lines[i]); item != nil {
			fn(i, item)
		}
	})
}

// panoOutside calls fn with the index of each line outside fenced code.
func panoOutside(lines []string, fn func(i int)) {
	fence := ""
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " ")
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:3]
			continue
		}
		fn(i)
	}
}

// panoAssignedTaskIDs is the ids of the tasks the markdown's checklist items
// are assigned to, once each.
func panoAssignedTaskIDs(markdown string) []int64 {
	seen := map[int64]bool{}
	var ids []int64
	lines := strings.Split(markdown, "\n")
	panoItems(lines, func(i int, _ []int) {
		m := panoAssignee.FindStringSubmatch(lines[i])
		if m == nil {
			return
		}
		if id := monoflake.IDFromBase62(m[3]).Int64(); id != 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	})
	return ids
}

// panoTaskPath is the web app's path of a task, which an assigned item links.
func panoTaskPath(workspaceID, taskID int64) string {
	return "/workspaces/" + monoflake.ID(workspaceID).String() + "/tasks/" + monoflake.ID(taskID).String()
}

// panoOverlay gives every checklist item assigned to one of tasks that task's
// status, ticked once it is completed, unless the task is Unticked. However
// many items one task has, all of them follow it. An item ticked by hand
// keeps its box. An item assigned to a task that is not in tasks, such as a
// deleted one, loses its assignee and becomes the writer's own.
func panoOverlay(markdown string, tasks []base.PanoTaskStatus) string {
	byPath := make(map[string]base.PanoTaskStatus, len(tasks))
	for _, t := range tasks {
		byPath[panoTaskPath(t.WorkspaceID, t.TaskID)] = t
	}
	lines := strings.Split(markdown, "\n")
	panoItems(lines, func(i int, item []int) {
		line := lines[i]
		link := panoAssignee.FindStringSubmatchIndex(line)
		if link == nil {
			return
		}
		path := line[link[2]:link[3]]
		t, ok := byPath[path]
		if !ok {
			if m := panoAssigneeName.FindStringIndex(line[:link[0]+1]); m != nil {
				lines[i] = line[:m[0]]
			}
			return
		}
		title := t.Status
		box := " "
		if link[8] >= 0 {
			if _, manual := panoTitle(line[link[8]:link[9]]); manual {
				title += " manual"
				box = strings.ToLower(line[item[2]:item[3]])
			}
		}
		if title == t.Status && panoDone(t.Status) && !t.Unticked {
			box = "x"
		}
		lines[i] = line[:item[2]] + box + line[item[3]:link[0]] + `](` + path + ` "` + title + `")`
	})
	return strings.Join(lines, "\n")
}

// panoUnticked marks Unticked each of tasks, all completed, that an item of
// the markdown leaves unticked while its link says it is completed: its writer
// saw the task completed and unticked it. An item ticked by hand is not
// counted.
func panoUnticked(markdown string, tasks []base.PanoTaskStatus) {
	held := map[string]bool{}
	lines := strings.Split(markdown, "\n")
	panoItems(lines, func(i int, item []int) {
		m := panoAssignee.FindStringSubmatch(lines[i])
		if m == nil || lines[i][item[2]:item[3]] != " " {
			return
		}
		if status, manual := panoTitle(m[4]); panoDone(status) && !manual {
			held[m[1]] = true
		}
	})
	for i, t := range tasks {
		tasks[i].Unticked = panoDone(t.Status) && held[panoTaskPath(t.WorkspaceID, t.TaskID)]
	}
}

// linkPanoDocToAgentTask links a doc an agent wrote to the task it is on: the
// one ongoing task of the workspace that wrote it. With several ongoing it is
// not linked, as a missing link costs less than a wrong one. Best effort: the
// doc is saved either way.
func (c *controller) linkPanoDocToAgentTask(ctx context.Context, uid, docID int64, now time.Time) {
	workspaceID := entity.GetAgentWorkspace(ctx)
	if workspaceID == 0 {
		return
	}
	ids, err := c.repository.ListOngoingAgentTaskIDs(ctx, uid, workspaceID, 2)
	if err != nil || len(ids) != 1 {
		return
	}
	added, err := c.repository.LinkPanoDocTasks(ctx, []model.PanoDocTask{{ID: c.idgen.NextID(), CreatedAt: now, UserID: uid, DocID: docID, TaskID: ids[0], WorkspaceID: workspaceID}})
	if err == nil && added > 0 {
		c.emitPanoEvent(ctx, entity.ActionPanoLink, uid, workspaceID, docID)
	}
}

func (c *controller) SyncPanoTask(ctx context.Context, taskID int64) (int64, []int64, error) {
	t, err := c.repository.SystemGetTask(ctx, taskID)
	if err != nil {
		return 0, nil, err
	}
	ids, err := c.repository.ListPanoDocIDsOfTask(ctx, t.UserID, taskID)
	if err != nil {
		return t.UserID, nil, err
	}
	// Items unticked by hand stay so only while the task stays completed.
	if len(ids) > 0 && !panoDone(t.Status) {
		if err := c.repository.ClearPanoUnticked(ctx, t.UserID, taskID); err != nil {
			return t.UserID, nil, err
		}
	}
	linked, err := c.syncPanoDocs(ctx, t.UserID, ids)
	return t.UserID, linked, err
}

// syncPanoDocs recounts the ticked items of an account's docs, as their tasks
// now stand, and returns those of ids that still exist.
func (c *controller) syncPanoDocs(ctx context.Context, uid int64, ids []int64) ([]int64, error) {
	now := time.Now().UTC()
	var linked []int64
	for _, id := range ids {
		d, err := c.repository.GetPanoDoc(ctx, uid, id, now)
		if errors.Is(err, base.ErrNotFound) {
			continue
		}
		if err != nil {
			return linked, err
		}
		tasks, err := c.repository.ListPanoDocTasks(ctx, uid, []int64{id})
		if err != nil {
			return linked, err
		}
		if done, _ := panoChecklist(panoOverlay(d.Markdown, tasks)); done != d.ChecklistDone {
			if err := c.repository.SetPanoChecklistDone(ctx, uid, id, done); err != nil {
				return linked, err
			}
		}
		linked = append(linked, id)
	}
	return linked, nil
}

// BackfillPanoDocTasks reads the docs a page at a time and links each to the
// account's tasks its checklist items are assigned to.
func (c *controller) BackfillPanoDocTasks(ctx context.Context) (int64, error) {
	var added int64
	var after int64
	for {
		docs, err := c.repository.ListPanoDocsNamingTasks(ctx, after, panoBackfillBatch)
		if err != nil {
			return added, err
		}
		for _, d := range docs {
			after = d.ID
			tasks, err := c.repository.ListPanoTaskStatuses(ctx, d.UserID, panoAssignedTaskIDs(d.Markdown))
			if err != nil {
				return added, err
			}
			links := make([]model.PanoDocTask, len(tasks))
			for i, t := range tasks {
				links[i] = model.PanoDocTask{ID: c.idgen.NextID(), CreatedAt: d.UpdatedAt, UserID: d.UserID, DocID: d.ID, TaskID: t.TaskID, WorkspaceID: t.WorkspaceID}
			}
			n, err := c.repository.LinkPanoDocTasks(ctx, links)
			if err != nil {
				return added, err
			}
			added += n
		}
		if len(docs) < panoBackfillBatch {
			return added, nil
		}
	}
}

// panoExcerpt is the opening of a doc's markdown, shown on its card.
func panoExcerpt(markdown string) string {
	s := strings.TrimSpace(markdown)
	if utf8.RuneCountInString(s) <= panoExcerptChars {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:panoExcerptChars])) + "…"
}

func fromModelPanoDoc(d model.PanoDoc) entity.PanoDoc {
	return entity.PanoDoc{
		ID:                   d.ID,
		CreatedAt:            d.CreatedAt,
		UpdatedAt:            d.UpdatedAt,
		Title:                d.Title,
		Excerpt:              d.Excerpt,
		CreatedByWorkspaceID: d.CreatedByWorkspaceID,
		UpdatedByWorkspaceID: d.UpdatedByWorkspaceID,
		TTLDays:              d.TTLDays,
		ExpiresAt:            d.ExpiresAt,
		Color:                entity.PanoColor(d.Color),
		ChecklistDone:        d.ChecklistDone,
		ChecklistTotal:       d.ChecklistTotal,
		Version:              d.Version,
	}
}

func (c *controller) fromModelPanoFile(f model.PanoFile) entity.PanoFile {
	return entity.PanoFile{
		ID:          f.ID,
		CreatedAt:   f.CreatedAt,
		WorkspaceID: f.WorkspaceID,
		Filename:    f.Filename,
		MimeType:    f.MimeType,
		SizeBytes:   f.SizeBytes,
		URL:         storage.PublicURL(c.panoStorage, f.StorageID),
	}
}

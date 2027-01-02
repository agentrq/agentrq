// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/datatypes"
)

// defaultWorkspaceSelfLearningLoopNote is the note a workspace created without
// one starts with. Like the supervisor's, it is the same for every account.
// The web create form shows a copy (frontend/src/utils/workspaceForm.js), and a
// frontend test fails when the two differ.
const defaultWorkspaceSelfLearningLoopNote = `Just before marking the task as completed:

**Self-learning loop**
- Look back over the task for what a future task would be better off knowing, and save it to this workspace's memory or skills:
  - A correction from the human (style, format, workflow, "stop doing X"): record the preference, so the next task starts already knowing it.
  - A mistake, something you struggled with, or a more efficient way you found: record what to do.
  - A memory or skill you relied on that turned out wrong, incomplete or outdated: fix it now.
- Learn only from the default branch, never your unmerged changes. Steps to repeat (posting to X or YouTube) go in a skill, not memory.
- Update the memory or skill that already covers the topic rather than adding a near-duplicate, and rewrite any older note the new lesson contradicts.
- Keep memory small: the rule, not the story, a line or two linked from the memory index. If nothing was learned, save nothing.`

// defaultInputSendDelaySeconds is a new workspace's composer send delay, so a
// message can still be edited or taken back before it reaches the agent.
const defaultInputSendDelaySeconds = 5

func (c *controller) CreateWorkspace(ctx context.Context, req entity.CreateWorkspaceRequest) (*entity.CreateWorkspaceResponse, error) {
	userID := monoflake.IDFromBase62(req.UserID).Int64()
	if c.limiter != nil && !c.limiter.AllowWorkspace(userID) {
		return nil, fmt.Errorf("rate limit exceeded")
	}

	now := time.Now()
	workingDirectory, err := normalizeWorkingDirectory(req.Workspace.WorkingDirectory)
	if err != nil {
		return nil, err
	}

	id := c.idgen.NextID()
	// No folder given: the agent's machine makes one of its own for it.
	if workingDirectory == "" {
		workingDirectory = DefaultWorkingDirectory(id)
	}

	m := model.Workspace{
		ID:                    id,
		CreatedAt:             now,
		UpdatedAt:             now,
		UserID:                userID,
		Name:                  req.Workspace.Name,
		Description:           req.Workspace.Description,
		AllowAllCommands:      req.Workspace.AllowAllCommands,
		ClearContextDefault:   true,
		SelfLearningLoopNote:  req.Workspace.SelfLearningLoopNote,
		InputSendDelaySeconds: req.Workspace.InputSendDelaySeconds,
		WorkingDirectory:      workingDirectory,
	}
	if entity.ByAccountServer(ctx) && m.IsSupervisor() {
		return nil, entity.ErrPersonNamesSupervisor
	}
	if m.InputSendDelaySeconds == 0 {
		m.InputSendDelaySeconds = defaultInputSendDelaySeconds
	}
	// Only at creation: clearing the note later in settings is how a
	// workspace opts out, and an update must not bring it back.
	if strings.TrimSpace(m.SelfLearningLoopNote) == "" {
		m.SelfLearningLoopNote = defaultWorkspaceSelfLearningLoopNote
	}

	if req.Workspace.NotificationSettings != nil {
		b, _ := json.Marshal(req.Workspace.NotificationSettings)
		m.NotificationSettings = datatypes.JSON(b)
	}
	if req.Workspace.Icon != "" {
		icon, err := c.image.ResizeBase64(req.Workspace.Icon, 32, 32)
		if err == nil {
			m.Icon = icon
		}
		// If resize fails (invalid format or malicious string), we don't store it.
	}
	created, err := c.repository.CreateWorkspace(ctx, m)
	if err != nil {
		return nil, fmt.Errorf("create workspace: %w", err)
	}
	auditedFor(ctx, audit.WorkspaceCreate, created.UserID).Str("workspace_id", monoflake.ID(created.ID).String()).Msg("workspace created")
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionWorkspaceCreate,
		WorkspaceID:  created.ID,
		UserID:       created.UserID,
		ResourceType: entity.ResourceWorkspace,
		ResourceID:   created.ID,
		Actor:        entity.ActorHuman,
	})
	return &entity.CreateWorkspaceResponse{
		Workspace: modelMapper.FromWorkspaceModelToWorkspaceEntity(created),
	}, nil
}

func (c *controller) GetWorkspace(ctx context.Context, req entity.GetWorkspaceRequest) (*entity.GetWorkspaceResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	m, err := c.repository.GetWorkspace(ctx, req.ID, uid)
	if req.FollowMerge && errors.Is(err, base.ErrNotFound) {
		var into int64
		if into, err = c.repository.MergedInto(ctx, req.ID, uid); err == nil {
			m, err = c.repository.GetWorkspace(ctx, into, uid)
		}
	}
	if err != nil {
		return nil, err
	}
	w := modelMapper.FromWorkspaceModelToWorkspaceEntity(m)
	asking, noAnswer := c.liveAgents(ctx, uid)
	w.AgentAsking = asking[w.ID]
	setNoAnswer(&w, noAnswer)
	if !req.TeamTexts {
		return &entity.GetWorkspaceResponse{Workspace: w}, nil
	}
	if c.addOns.WorkspaceTexts == nil {
		return &entity.GetWorkspaceResponse{Workspace: w}, nil
	}
	// The add-ons' texts only add to the page: a failed read leaves them out.
	texts, err := c.addOns.WorkspaceTexts(ctx, m.ContentID())
	if err != nil {
		zlog.Warn().Err(err).Int64("workspaceID", m.ID).Msg("could not read the workspace's team texts")
	}
	for _, t := range texts {
		w.TeamTexts = append(w.TeamTexts, entity.WorkspaceTeamText{
			TeamID: t.GroupID, TeamName: t.GroupName, TeamWorkspaceID: t.SourceID, Name: t.SourceName,
			Mission: t.Mission, SelfLearningLoopNote: t.SelfLearningLoopNote,
			MissionInUse: t.MissionInUse, SelfLearningLoopNoteInUse: t.SelfLearningLoopNoteInUse,
		})
	}
	return &entity.GetWorkspaceResponse{Workspace: w}, nil
}

func (c *controller) CheckWorkspaceAccess(ctx context.Context, id int64, userID string) (bool, error) {
	uid := monoflake.IDFromBase62(userID).Int64()
	return c.repository.CheckWorkspaceAccess(ctx, id, uid)
}

// HasObject is whether an account has an object of its top level.
func (c *controller) HasObject(ctx context.Context, kind addon.ObjectType, id int64, userID string) (bool, error) {
	return c.repository.HasObject(ctx, kind, id, monoflake.IDFromBase62(userID).Int64(), time.Now().UTC())
}

// IsSupervisorWorkspace reports whether a workspace is the user's supervisor or
// a fork of it, as it is now.
func (c *controller) IsSupervisorWorkspace(ctx context.Context, id int64, userID string) (bool, error) {
	return c.repository.IsSupervisorWorkspace(ctx, id, monoflake.IDFromBase62(userID).Int64())
}

func (c *controller) ListWorkspaces(ctx context.Context, req entity.ListWorkspacesRequest) (*entity.ListWorkspacesResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	ms, err := c.repository.ListWorkspaces(ctx, uid, req.IncludeArchived)
	if err != nil {
		return nil, err
	}
	hasArchived := slices.ContainsFunc(ms, func(m model.Workspace) bool { return m.ArchivedAt != nil })
	if !req.IncludeArchived {
		if hasArchived, err = c.repository.HasArchivedWorkspaces(ctx, uid); err != nil {
			return nil, err
		}
	}
	workspaces := make([]entity.Workspace, len(ms))
	for i, m := range ms {
		workspaces[i] = modelMapper.FromWorkspaceModelToWorkspaceEntity(m)
	}
	if err := c.withForkInfo(ctx, workspaces); err != nil {
		return nil, err
	}
	if len(workspaces) > 0 {
		asking, noAnswer := c.liveAgents(ctx, uid)
		for i := range workspaces {
			workspaces[i].AgentAsking = asking[workspaces[i].ID]
			setNoAnswer(&workspaces[i], noAnswer)
		}
	}
	return &entity.ListWorkspacesResponse{Workspaces: workspaces, HasArchived: hasArchived}, nil
}

// endSlackToken ends the token of the workspace's Slack link, which is about
// to be deleted with it.
func (c *controller) endSlackToken(ctx context.Context, workspaceID int64) {
	if c.slackLinks != nil {
		c.slackLinks.End(ctx, func(l entity.SlackLink) bool { return l.WorkspaceID == workspaceID })
	}
}

func (c *controller) DeleteWorkspace(ctx context.Context, req entity.DeleteWorkspaceRequest) error {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	m, err := c.repository.GetWorkspace(ctx, req.ID, uid)
	if err != nil {
		return err
	}
	if err := c.refuseForkOrParent(ctx, m); err != nil {
		return err
	}

	c.endSlackToken(ctx, req.ID)
	// Read while it is there to say what was merged into it.
	kept := c.fileIDs(ctx, uid, req.ID)
	files, err := c.repository.DeleteWorkspace(ctx, req.ID, uid)
	if err != nil {
		return err
	}
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionWorkspaceDelete,
		WorkspaceID:  req.ID,
		UserID:       uid,
		ResourceType: entity.ResourceWorkspace,
		ResourceID:   req.ID,
		Actor:        entity.ActorHuman,
	})
	c.deleteFilesUnder(ctx, uid, req.ID, func() []int64 { return kept }, modelMapper.FromTaskAttachmentModelsToTaskFileEntities(files))
	return nil
}

// fileIDs are the ids a file of the workspace may be kept under: its own,
// every former one of the user's, as an id reset told to skip a file leaves it
// there and its task may have moved since, and those of the workspaces merged
// into one of theirs, whose files stay where they were.
func (c *controller) fileIDs(ctx context.Context, userID, workspaceID int64) []int64 {
	ids := []int64{workspaceID}
	resets, err := c.repository.ListWorkspaceIDResets(ctx, time.Time{})
	if err != nil {
		zlog.Warn().Err(err).Int64("workspaceID", workspaceID).Msg("could not read the id resets: a file one left behind stays")
	}
	for _, r := range resets {
		if r.UserID == userID {
			ids = append(ids, r.OldID)
		}
	}
	merged, err := c.repository.MergedWorkspaceIDs(ctx, userID, 0)
	if err != nil {
		zlog.Warn().Err(err).Int64("workspaceID", workspaceID).Msg("could not read the merged workspaces: a file of one may stay")
	}
	return append(ids, merged...)
}

// ResetWorkspaceID gives a workspace a new id, the one way to revoke its MCP
// tokens: each names the id and nothing else. The attachment files kept under
// it are copied to the new id first, and the old ones deleted only once the
// rows have moved, so a failure leaves the workspace as it was. A file that
// cannot be copied stops the reset, unless the owner asks to skip such files:
// a leaked token can then be revoked whatever state the files are in.
func (c *controller) ResetWorkspaceID(ctx context.Context, req entity.ResetWorkspaceIDRequest) (*entity.ResetWorkspaceIDResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	m, err := c.repository.GetWorkspace(ctx, req.ID, uid)
	if err != nil {
		return nil, err
	}
	var forkIDs []int64
	if m.ForkOfID == 0 {
		forks, err := c.repository.ListForks(ctx, m.ID, uid)
		if err != nil {
			return nil, err
		}
		for _, f := range forks {
			forkIDs = append(forkIDs, f.ID)
		}
	}

	newID := c.idgen.NextID()
	copied, seen, err := c.copyWorkspaceAttachments(ctx, m, forkIDs, newID, req.SkipUncopiedFiles)
	if err != nil {
		return nil, err
	}
	moved, err := c.repository.ResetWorkspaceID(ctx, m.ID, newID, uid)
	if err != nil {
		c.deleteAttachments(newID, copied)
		return nil, err
	}
	c.deleteAttachments(m.ID, append(copied, c.copyLateAttachments(m, newID, moved, seen)...))
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionWorkspaceResetID,
		WorkspaceID:  newID,
		UserID:       uid,
		ResourceType: entity.ResourceWorkspace,
		ResourceID:   newID,
		Actor:        entity.ActorHuman,
	})
	return &entity.ResetWorkspaceIDResponse{ID: newID, ForkIDs: forkIDs}, nil
}

// skipBudget is how long a reset that skips files spends on ones that fail
// before it leaves the rest untried: a store that hangs would otherwise keep a
// leaked token working for as long as there are files. It takes two failures in
// a row too: one stall on a healthy store would cost every file after it.
const skipBudget = 30 * time.Second

// attachmentFile names one file of a workspace: entries that share it share
// the file, whatever type each names.
type attachmentFile struct {
	taskID int64
	id     string
}

// copyWorkspaceAttachments copies the attachment files kept under a workspace's id,
// its own tasks' and its forks', to newID and returns those it copied, and
// all it saw listed. A fork keeps none: its files are kept under its parent.
// With skip, a file that cannot be copied is left behind.
func (c *controller) copyWorkspaceAttachments(ctx context.Context, m model.Workspace, forkIDs []int64, newID int64, skip bool) ([]model.TaskAttachment, map[attachmentFile]bool, error) {
	seen := map[attachmentFile]bool{}
	if m.ForkOfID != 0 {
		return nil, seen, nil
	}
	var copied []model.TaskAttachment
	refused := 0
	var refusal error
	var failing time.Duration
	failed := 0 // in a row
	for _, id := range append([]int64{m.ID}, forkIDs...) {
		atts, err := c.repository.GetWorkspaceAttachments(ctx, id)
		if err != nil {
			c.deleteAttachments(newID, copied)
			return nil, nil, err
		}
		for _, a := range atts {
			// The first entry is the one the file was saved with.
			f := attachmentFile{a.TaskID, a.ID}
			if seen[f] {
				continue
			}
			seen[f] = true
			start, ok, err := time.Now(), false, error(errStorageTooSlow)
			if !skip || failed < 2 || failing < skipBudget {
				ok, err = c.copyAttachment(m.ID, newID, a)
			}
			switch {
			case err == nil:
				failing, failed = 0, 0
				if ok {
					copied = append(copied, a)
				}
			case skip:
				// A refusal is an answer, as of a file that is missing.
				if !storage.Refused(err) {
					failing += time.Since(start)
					failed++
				}
				zlog.Warn().Err(err).Str("key", svclog.Mark(storage.AttachmentKey(m.ID, a.TaskID, a.ID))).
					Msg("workspace id reset: a file that could not be copied is left behind")
			case !ok && storage.Refused(err):
				refused, refusal = refused+1, err
			default:
				c.deleteAttachments(newID, copied)
				return nil, nil, fmt.Errorf("%w: %w", entity.ErrFilesNotCopied, err)
			}
		}
	}
	// A bucket without s3:ListBucket refuses to say a file is missing. A read
	// refused for any other reason stops the reset, or its link moves alone.
	// Such a bucket cannot tell us which of the two a refusal was.
	if refused > 0 {
		if err := storage.RefusalMeansMissing(c.storage, storage.AttachmentPrefix(newID)+"probe"); err != nil {
			c.deleteAttachments(newID, copied)
			return nil, nil, fmt.Errorf("%w: %w: %w", entity.ErrFilesNotCopied, refusal, err)
		}
		zlog.Warn().Int64("workspaceID", m.ID).Int("files", refused).Msg("workspace id reset: files the bucket refused are taken for missing")
	}
	return copied, seen, nil
}

// copyLateAttachments copies the files of moved that were attached since seen
// was listed, and returns those it copied. The rows have moved by now, so one
// that fails is logged and the rest are still copied.
func (c *controller) copyLateAttachments(m model.Workspace, newID int64, moved []model.TaskAttachment, seen map[attachmentFile]bool) []model.TaskAttachment {
	var copied []model.TaskAttachment
	for _, a := range moved {
		f := attachmentFile{a.TaskID, a.ID}
		if m.ForkOfID != 0 || seen[f] {
			continue
		}
		seen[f] = true
		switch ok, err := c.copyAttachment(m.ID, newID, a); {
		case err == nil:
			if ok {
				copied = append(copied, a)
			}
		case !ok && storage.Refused(err) && storage.RefusalMeansMissing(c.storage, storage.AttachmentPrefix(newID)+"probe") == nil:
			zlog.Warn().Int64("workspaceID", newID).Int64("taskID", a.TaskID).Str("attachmentID", svclog.Mark(a.ID)).
				Msg("workspace id reset: a file attached meanwhile, refused by the bucket, is taken for missing")
		default:
			zlog.Error().Err(err).Int64("workspaceID", newID).Int64("taskID", a.TaskID).Str("attachmentID", svclog.Mark(a.ID)).
				Msg("workspace id reset: a file attached meanwhile was not copied")
		}
	}
	return copied
}

// copyAttachment copies one file from a workspace's id to another's, and
// reports whether there was one to copy: true with an error when it was read
// and could not be saved. A file from before keys named the
// workspace is kept under its bare id, which the new id finds the same way.
func (c *controller) copyAttachment(fromID, toID int64, a model.TaskAttachment) (bool, error) {
	// An id a client made up has no file, and a store's error for one, such
	// as a key too long, would fail every reset.
	if !storage.ServerID(a.ID) {
		return false, nil
	}
	data, err := c.storage.LoadRaw(storage.AttachmentKey(fromID, a.TaskID, a.ID))
	if storage.NoFile(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := storage.SaveAttachment(c.storage, toID, a.TaskID, a.ID, base64.StdEncoding.EncodeToString(data), a.MimeType); err != nil {
		// A disk that filled up keeps a part of it. A store that timed out is
		// not waited for twice.
		if !errors.Is(err, context.DeadlineExceeded) {
			_ = c.storage.Delete(storage.AttachmentKey(toID, a.TaskID, a.ID))
		}
		return true, err
	}
	return true, nil
}

// deleteAttachments deletes the files of atts kept under workspaceID.
func (c *controller) deleteAttachments(workspaceID int64, atts []model.TaskAttachment) {
	for _, a := range atts {
		_ = c.storage.Delete(storage.AttachmentKey(workspaceID, a.TaskID, a.ID))
	}
}

func (c *controller) ArchiveWorkspace(ctx context.Context, req entity.ArchiveWorkspaceRequest) error {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	m, err := c.repository.GetWorkspace(ctx, req.ID, uid)
	if err != nil {
		return err
	}
	if err := c.refuseForkOrParent(ctx, m); err != nil {
		return err
	}
	now := time.Now()
	m.ArchivedAt = &now
	updated, err := c.repository.ArchiveWorkspace(ctx, m)
	if err == nil {
		if c.turns != nil {
			c.turns.EndWorkspaceTurns(context.WithoutCancel(ctx), updated.ID, req.UserID)
		}
		c.emitEvent(ctx, entity.CRUDEvent{
			Action:       entity.ActionWorkspaceUpdate,
			WorkspaceID:  updated.ID,
			UserID:       updated.UserID,
			ResourceType: entity.ResourceWorkspace,
			ResourceID:   updated.ID,
			Actor:        entity.ActorHuman,
		})
	}
	return err
}

func (c *controller) UnarchiveWorkspace(ctx context.Context, req entity.UnarchiveWorkspaceRequest) error {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	m, err := c.repository.GetWorkspace(ctx, req.ID, uid)
	if err != nil {
		return err
	}
	updated := m
	// Only an archive read here is cleared: one made since would be undone with
	// no time recorded, and approvals from before it would still count.
	if m.ArchivedAt != nil {
		now := time.Now()
		m.ArchivedAt, m.UnarchivedAt = nil, &now
		updated, err = c.repository.UpdateWorkspace(ctx, m, "ArchivedAt", "UnarchivedAt")
	}
	if err == nil {
		c.emitEvent(ctx, entity.CRUDEvent{
			Action:       entity.ActionWorkspaceUpdate,
			WorkspaceID:  updated.ID,
			UserID:       updated.UserID,
			ResourceType: entity.ResourceWorkspace,
			ResourceID:   updated.ID,
			Actor:        entity.ActorHuman,
		})
	}
	return err
}

// DefaultWorkingDirectory is a new workspace's folder when none is given.
// agentrqd expands the ~ and makes the folder on the first launch.
func DefaultWorkingDirectory(id int64) string {
	return "~/.agentrq/" + monoflake.ID(id).String()
}

// workingDirectoryMaxBytes is the longest path Linux takes.
const workingDirectoryMaxBytes = 4096

// normalizeWorkingDirectory validates the optional working directory a workspace
// hands to its agent, returning the value to store.
//
// The server cannot check that the directory exists: the agent usually runs on
// a different machine, so the path is only meaningful there. What it can do is
// refuse values that cannot be a directory anywhere.
//
// An absolute path is required because a relative one silently means whatever
// the agent's shell happened to start in, which is the kind of setting that
// appears to work and then does something else entirely. `~` is accepted since
// the agent expands it, and it is what a person naturally types.
func normalizeWorkingDirectory(dir string) (string, error) {
	trimmed := strings.TrimSpace(dir)
	if len(trimmed) > workingDirectoryMaxBytes {
		return "", fmt.Errorf("working directory must not be longer than %d bytes", workingDirectoryMaxBytes)
	}
	if trimmed == "" {
		// The field is optional; blank means "wherever the agent already is".
		return "", nil
	}

	for _, r := range trimmed {
		// A newline would be a header or log injection anywhere this is echoed,
		// and no filesystem accepts a control character in a path.
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("working directory must not contain control characters")
		}
	}

	if !isAbsolutePath(trimmed) {
		return "", fmt.Errorf("working directory must be an absolute path, got %q", trimmed)
	}
	return trimmed, nil
}

// isAbsolutePath covers the shapes an absolute path takes on the platforms an
// agent might run on, rather than only the one this server happens to run on.
func isAbsolutePath(p string) bool {
	switch {
	case strings.HasPrefix(p, "/"): // POSIX
		return true
	case p == "~" || strings.HasPrefix(p, "~/"): // home, expanded by the agent
		return true
	case strings.HasPrefix(p, `\\`): // Windows UNC share
		return true
	case len(p) >= 3 && isDriveLetter(p[0]) && p[1] == ':' && (p[2] == '\\' || p[2] == '/'):
		return true // Windows drive, C:\ or C:/
	default:
		return false
	}
}

func isDriveLetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// validInputSendDelaySeconds are the only values the composer's send-delay
// selector may offer; anything else is rejected rather than silently clamped.
var validInputSendDelaySeconds = map[int]bool{0: true, 3: true, 5: true, 10: true, 15: true, 30: true, 60: true}

// setUnless sets a stored setting to v, unless the update keeps it.
func setUnless[T any](keep bool, stored *T, v T) {
	if !keep {
		*stored = v
	}
}

func (c *controller) UpdateWorkspace(ctx context.Context, req entity.UpdateWorkspaceRequest) (*entity.UpdateWorkspaceResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if !validInputSendDelaySeconds[req.Workspace.InputSendDelaySeconds] {
		return nil, fmt.Errorf("invalid inputSendDelaySeconds: %d", req.Workspace.InputSendDelaySeconds)
	}
	if err := checkChannelSwitches(req.ChannelSwitches); err != nil {
		return nil, err
	}
	workingDirectory, err := normalizeWorkingDirectory(req.Workspace.WorkingDirectory)
	if err != nil {
		return nil, err
	}
	m, err := c.repository.GetWorkspace(ctx, req.Workspace.ID, uid)
	if err != nil {
		return nil, err
	}
	if m.ArchivedAt != nil {
		return nil, fmt.Errorf("cannot update archived workspace")
	}
	before := m

	w, keep := req.Workspace, req.Keep
	setUnless(keep.Name, &m.Name, w.Name)
	setUnless(keep.Description, &m.Description, w.Description)
	setUnless(keep.AllowAllCommands, &m.AllowAllCommands, w.AllowAllCommands)
	setUnless(keep.ClearContextDefault, &m.ClearContextDefault, w.ClearContextDefault)
	setUnless(keep.SelfLearningLoopNote, &m.SelfLearningLoopNote, w.SelfLearningLoopNote)
	setUnless(keep.InputSendDelaySeconds, &m.InputSendDelaySeconds, w.InputSendDelaySeconds)
	setUnless(keep.WorkingDirectory, &m.WorkingDirectory, workingDirectory)
	if w.NotificationSettings != nil {
		m.NotificationSettings = changedNotifications(m.NotificationSettings, *w.NotificationSettings, keep.Notifications, req.ChannelSwitches)
	}
	if req.Workspace.AutoAllowedTools != nil {
		b, _ := json.Marshal(req.Workspace.AutoAllowedTools)
		m.AutoAllowedTools = datatypes.JSON(b)
	}
	if req.Workspace.Icon != "" {
		icon, err := c.image.ResizeBase64(req.Workspace.Icon, 32, 32)
		if err == nil {
			m.Icon = icon
		}
		// If resize fails, we don't update/store the icon.
	}
	m.UpdatedAt = time.Now()
	// The name says which workspace is the supervisor, and so whose allow-all
	// refuseAllowAll leaves to the person.
	if entity.ByAccountServer(ctx) && before.IsSupervisor() != m.IsSupervisor() {
		return nil, entity.ErrPersonNamesSupervisor
	}
	if err := c.refuseInheritedChange(ctx, before, m); err != nil {
		return nil, err
	}

	changed := changedSettings(before, m)
	var updated model.Workspace
	if slices.Contains(changed, "NotificationSettings") {
		// Merged again with what is stored at the write: a switch turned by
		// another request since the read stays turned.
		merge := func(stored datatypes.JSON) datatypes.JSON {
			return changedNotifications(stored, *w.NotificationSettings, keep.Notifications, req.ChannelSwitches)
		}
		updated, err = c.repository.UpdateWorkspaceNotifications(ctx, m, merge, changed...)
	} else {
		updated, err = c.repository.UpdateWorkspace(ctx, m, changed...)
	}
	if err != nil {
		return nil, err
	}
	e := auditedFor(ctx, audit.WorkspaceUpdate, updated.UserID).Str("workspace_id", monoflake.ID(updated.ID).String())
	if slices.Contains(changed, "AllowAllCommands") {
		e = e.Bool("allow_all", updated.AllowAllCommands)
	}
	e.Msg("workspace changed")
	var forkIDs []int64
	if updated.ForkOfID == 0 {
		// Best effort: the forks have the settings already, and this only
		// lets their running servers hear of it.
		forks, _ := c.repository.ListForks(ctx, updated.ID, updated.UserID)
		for _, f := range forks {
			forkIDs = append(forkIDs, f.ID)
		}
	}
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionWorkspaceUpdate,
		WorkspaceID:  updated.ID,
		UserID:       updated.UserID,
		ResourceType: entity.ResourceWorkspace,
		ResourceID:   updated.ID,
		Actor:        entity.ActorHuman,
	})
	return &entity.UpdateWorkspaceResponse{
		Workspace: modelMapper.FromWorkspaceModelToWorkspaceEntity(updated),
		ForkIDs:   forkIDs,
	}, nil
}

// changedNotifications is the stored notification settings with what a change
// carried: a switch, or the channels, left out stays as stored. A change that
// names channel switches turns those alone.
func changedNotifications(stored datatypes.JSON, sent entity.NotificationSettings, keep entity.KeptNotifications, switches map[string]bool) datatypes.JSON {
	var s entity.NotificationSettings
	// Nothing stored, or nothing readable, is every switch off.
	_ = json.Unmarshal(stored, &s)
	setUnless(keep.TaskCreated, &s.TaskCreated, sent.TaskCreated)
	setUnless(keep.TaskStatusUpdated, &s.TaskStatusUpdated, sent.TaskStatusUpdated)
	setUnless(keep.TaskReceivedMessage, &s.TaskReceivedMessage, sent.TaskReceivedMessage)
	setUnless(keep.WorkspaceArchived, &s.WorkspaceArchived, sent.WorkspaceArchived)
	setUnless(keep.WorkspaceUnarchived, &s.WorkspaceUnarchived, sent.WorkspaceUnarchived)
	setUnless(keep.AgentNeedsInput, &s.AgentNeedsInput, sent.AgentNeedsInput)
	if switches == nil {
		setUnless(keep.Channels, &s.Channels, sent.Channels)
	} else {
		s.Channels = switchedChannels(s.Channels, sent.Channels, switches)
	}
	b, _ := json.Marshal(s)
	return datatypes.JSON(b)
}

// The most one save switches. Each switch is looked up in the stored list with
// the workspace's row locked.
const (
	maxChannelSwitches = 32
	maxChannelName     = 64
)

func checkChannelSwitches(switches map[string]bool) error {
	if len(switches) > maxChannelSwitches {
		return entity.ErrChannelSwitches
	}
	for name := range switches {
		if len(name) > maxChannelName {
			return entity.ErrChannelSwitches
		}
	}
	return nil
}

// switchedChannels is the channels after some were turned on or off: those
// stored, or, where none are, those the change holds.
func switchedChannels(stored, sent []string, switches map[string]bool) []string {
	channels := stored
	if channels == nil {
		channels = slices.Clone(sent)
	}
	for _, name := range slices.Sorted(maps.Keys(switches)) {
		// A switch turned stores a list, even an empty one: no list at all
		// reads as email on the settings page.
		if channels == nil {
			channels = []string{}
		}
		switch has := slices.Contains(channels, name); {
		case switches[name] && !has:
			channels = append(channels, name)
		case !switches[name] && has:
			channels = slices.DeleteFunc(channels, func(c string) bool { return c == name })
		}
	}
	return channels
}

// changedSettings names the settings that differ between a workspace as read
// and as asked for: the only ones an update writes, so that it puts back
// nothing that changed, and was not asked for, in between.
//
// The JSON ones are compared as read, not as text: Postgres reorders and pads
// it. No channels at all is not the same as none stored, which reads as email.
func changedSettings(before, after model.Workspace) []string {
	was, is := modelMapper.FromWorkspaceModelToWorkspaceEntity(before), modelMapper.FromWorkspaceModelToWorkspaceEntity(after)
	var changed []string
	for _, f := range []struct {
		column  string
		changed bool
	}{
		{"Name", before.Name != after.Name},
		{"Description", before.Description != after.Description},
		{"AllowAllCommands", before.AllowAllCommands != after.AllowAllCommands},
		{"ClearContextDefault", before.ClearContextDefault != after.ClearContextDefault},
		{"SelfLearningLoopNote", before.SelfLearningLoopNote != after.SelfLearningLoopNote},
		{"InputSendDelaySeconds", before.InputSendDelaySeconds != after.InputSendDelaySeconds},
		{"WorkingDirectory", before.WorkingDirectory != after.WorkingDirectory},
		{"NotificationSettings", !reflect.DeepEqual(was.NotificationSettings, is.NotificationSettings)},
		{"AutoAllowedTools", !slices.Equal(was.AutoAllowedTools, is.AutoAllowedTools)},
		{"Icon", before.Icon != after.Icon},
	} {
		if f.changed {
			changed = append(changed, f.column)
		}
	}
	return changed
}

// AllowWorkspaceTool adds a rule to the tools a workspace's agent uses without
// asking, and returns all of them as they now stand.
func (c *controller) AllowWorkspaceTool(ctx context.Context, req entity.AllowWorkspaceToolRequest) ([]string, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	m, err := c.repository.GetWorkspace(ctx, req.WorkspaceID, uid)
	if err != nil {
		return nil, err
	}
	// A fork's tools are its parent's: allowing one from a fork allows it in
	// the parent, which writes it to every fork.
	updated, err := c.repository.AllowWorkspaceTool(ctx, cmp.Or(m.ForkOfID, m.ID), uid, req.Rule)
	if err != nil {
		return nil, err
	}
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionWorkspaceUpdate,
		WorkspaceID:  req.WorkspaceID,
		UserID:       uid,
		ResourceType: entity.ResourceWorkspace,
		ResourceID:   req.WorkspaceID,
		Actor:        entity.ActorHuman,
	})
	return modelMapper.FromWorkspaceModelToWorkspaceEntity(updated).AutoAllowedTools, nil
}

// statsWindow resolves a range selector into the [start, end] unix window the
// statistics queries run over.
//
// Shared by the per-workspace and account-wide endpoints deliberately: the two
// dashboards offer the same range buttons, and "this week" meaning one thing on
// one screen and something else on the other is the kind of discrepancy nobody
// reports as a bug, they just stop trusting the numbers.
//
// now is a parameter so the calendar cases can be tested at a fixed date.
func statsWindow(rng string, from, to int64, now time.Time) (startTime, endTime int64) {
	endTime = now.Unix()

	switch rng {
	case "1d":
		startTime = now.AddDate(0, 0, -1).Unix()
	case "7d":
		startTime = now.AddDate(0, 0, -7).Unix()
	case "30d":
		startTime = now.AddDate(0, 0, -30).Unix()
	case "week":
		// Full current week, Monday through Sunday, regardless of today's weekday
		daysSinceMonday := int(now.Weekday()) - 1
		if daysSinceMonday < 0 {
			daysSinceMonday = 6
		}
		start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, -daysSinceMonday)
		startTime = start.Unix()
		endTime = start.AddDate(0, 0, 7).Unix() - 1
	case "month":
		// Full current month, 1st through the last day, regardless of today's date
		start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		startTime = start.Unix()
		endTime = start.AddDate(0, 1, 0).Unix() - 1
	case "custom":
		startTime = from
		if to > 0 {
			endTime = to
		}
	default:
		// Default to 7d
		startTime = now.AddDate(0, 0, -7).Unix()
	}
	return startTime, endTime
}

func (c *controller) GetDetailedWorkspaceStats(ctx context.Context, req entity.GetWorkspaceStatsRequest) (*entity.GetDetailedWorkspaceStatsResponse, error) {
	startTime, endTime := statsWindow(req.Range, req.From, req.To, time.Now())

	uid := monoflake.IDFromBase62(req.UserID).Int64()
	// Verify user ownership to prevent IDOR
	m, err := c.repository.GetWorkspace(ctx, req.ID, uid)
	if err != nil {
		return nil, err
	}

	// A fork's are its parent's: it has none of its own.
	stats, err := c.repository.GetDetailedWorkspaceStats(ctx, cmp.Or(m.ForkOfID, req.ID), startTime, endTime)
	if err != nil {
		return nil, err
	}

	res := modelMapper.FromDetailedStatsModelToGetDetailedWorkspaceStatsResponseEntity(stats)
	return &res, nil
}

// GetDetailedUserStats is the account-wide counterpart: the same statistics
// summed across every workspace the caller owns.
//
// There is no ownership check because there is nothing to check against — the
// scope is the caller's own ID, taken from the session by the handler, so the
// query cannot be pointed at anyone else's data.
func (c *controller) GetDetailedUserStats(ctx context.Context, req entity.GetUserStatsRequest) (*entity.GetDetailedUserStatsResponse, error) {
	startTime, endTime := statsWindow(req.Range, req.From, req.To, time.Now())

	// No zero-check on uid: the handler rejects an unusable session before it
	// gets here, and a zero would in any case scope the query to a user that
	// owns nothing rather than widening it.
	uid := monoflake.IDFromBase62(req.UserID).Int64()

	res, err := c.repository.GetDetailedUserStats(ctx, uid, startTime, endTime)
	if err != nil {
		return nil, err
	}

	// The repository deals in raw IDs; base62 is the API's currency.
	out := entity.GetDetailedUserStatsResponse{
		Summary:    modelMapper.FromStatsSummaryModelToWorkspaceStatsSummaryEntity(res.Summary),
		Timeseries: modelMapper.FromStatsTimeseriesModelToWorkspaceStatsTimeseriesEntity(res.Timeseries),
		Heatmap:    modelMapper.FromStatsHeatmapModelToWorkspaceStatsHeatmapEntity(res.Heatmap),
		Workspaces: make([]entity.WorkspaceStatsBreakdown, 0, len(res.Workspaces)),
	}
	for _, row := range res.Workspaces {
		out.Workspaces = append(out.Workspaces, entity.WorkspaceStatsBreakdown{
			WorkspaceID:    monoflake.ID(row.WorkspaceID).String(),
			Name:           row.Name,
			TasksCompleted: row.TasksCompleted,
			Messages:       row.Messages,
		})
	}
	return &out, nil
}

// setNoAnswer marks a workspace whose agent does not answer.
func setNoAnswer(w *entity.Workspace, quiet map[int64]quietAgent) {
	if q, ok := quiet[w.ID]; ok {
		w.NoAnswerSessionID, w.NoAnswerSince, w.NoAnswerTaskIDs = q.session, &q.since, q.tasks
	}
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"path"
	"slices"
	"time"

	"github.com/mustafaturan/monoflake"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// idEpoch is what an id the server gives counts its milliseconds from.
var idEpoch = time.Unix(1717200000, 0)

// serverMinted reports whether the server gave id to the file written at
// saved. Any other was chosen by a caller, before the server named every file.
func serverMinted(id string, saved time.Time) bool {
	n := monoflake.IDFromBase62(id)
	at := idEpoch.Add(time.Duration(n.Int64()>>23) * time.Millisecond)
	return n.String() == id && at.Sub(saved).Abs() <= flatClockSlack
}

// flatClockSlack is how much later than a file was written the row that wrote
// it may say it was made.
const flatClockSlack = time.Hour

// idTime is when the server gave the id of a row, or false for a number it
// never gave.
func idTime(id int64) (time.Time, bool) {
	since := time.Duration(id>>23) * time.Millisecond
	if since < 24*time.Hour {
		return time.Time{}, false
	}
	return idEpoch.Add(since), true
}

// agentParents is from when a task an agent made can have files and a parent
// that is not its schedule.
var agentParents = time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)

// flatClaim is who names one flat file: the account of the earliest row that
// does, and whether another's does too.
type flatClaim struct {
	userID int64
	made   time.Time // when the row was made
	parent time.Time // when the task it is a run of was made, if it is one
	shared bool
}

// owner is whose the file written at saved is, 0 when that cannot be told.
func (c flatClaim) owner(id string, saved time.Time) int64 {
	late := saved.Add(flatClockSlack)
	switch {
	// A caller's id two accounts used names the file of whoever saved last.
	case c.shared && !serverMinted(id, saved):
		return 0
	// The row that wrote the file is as old as it.
	case !c.made.After(late):
		return c.userID
	// A scheduled run holds its template's files, and may be all that is left
	// of it. A parent can be a caller's word, so it counts only while no
	// other account names the file.
	case !c.shared && !c.parent.IsZero() && !c.parent.After(late):
		return c.userID
	}
	// This row only names it.
	return 0
}

// ClaimFlatAttachments records whose each of files is, for those not yet
// recorded: the account of the earliest task or message that names it. A file
// none names is nobody's. A record is never changed, so what a row written
// later says, or the deletion of the first, moves no file to another account.
func (r *repository) ClaimFlatAttachments(ctx context.Context, files []model.FlatFile) error {
	var recorded []string
	if err := r.conn(ctx).Model(&model.FlatAttachment{}).Pluck("id", &recorded).Error; err != nil {
		return err
	}
	saved := map[string]time.Time{}
	for _, f := range files {
		saved[f.ID] = f.Saved
	}
	for _, id := range recorded {
		delete(saved, id)
	}
	if len(saved) == 0 {
		return nil
	}

	claims := map[string]flatClaim{}
	for _, q := range []*gorm.DB{
		r.conn(ctx).Unscoped().Model(&model.Task{}).Select("id, parent_id, user_id, created_by, created_at, attachments"),
		r.conn(ctx).Unscoped().Model(&model.Message{}).Select("messages.id, tasks.user_id, messages.created_at, messages.attachments").
			Joins("JOIN tasks ON tasks.id = messages.task_id"),
	} {
		if err := claimRows(q, saved, claims); err != nil {
			return err
		}
	}

	// Before anything records them, so a start cut short does it again.
	queued, err := r.removeQueuedFlat(ctx, saved, claims)
	if err != nil {
		return err
	}

	records := make([]model.FlatAttachment, 0, len(saved))
	nobody := -queued // those go, so are not kept
	// In one order, so two servers starting at once never wait for each other.
	for _, id := range slices.Sorted(maps.Keys(saved)) {
		at := saved[id]
		c, named := claims[id]
		rec := model.FlatAttachment{ID: id}
		if named {
			rec.UserID = c.owner(id, at)
		}
		if rec.UserID == 0 {
			nobody++
		}
		records = append(records, rec)
	}
	if nobody > 0 {
		zlog.Warn().Int("files", nobody).
			Msg("Older attachments that no account can be told for are kept and not shown: they are the rows of flat_attachments with user_id 0")
	}
	// Another instance may have recorded one since: its record stands.
	return r.conn(ctx).Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(records, 200).Error
}

// removeQueuedFlat queues the flat files no row names whose removal a deleted
// account still awaits. It was queued under the task's key, which used to
// remove the flat file along with it.
func (r *repository) removeQueuedFlat(ctx context.Context, wanted map[string]time.Time, claims map[string]flatClaim) (int, error) {
	var keys []string
	err := r.conn(ctx).Model(&model.DeletedFile{}).Where("store = ?", model.FileStoreAttachments).Pluck("storage_key", &keys).Error
	if err != nil {
		return 0, err
	}
	ids := map[string]bool{}
	for _, key := range keys {
		id := path.Base(key)
		if _, unrecorded := wanted[id]; unrecorded {
			if _, named := claims[id]; !named {
				ids[id] = true
			}
		}
	}
	return len(ids), keepFiles(r.conn(ctx), time.Now().UTC(), map[string][]string{model.FileStoreAttachments: slices.Sorted(maps.Keys(ids))})
}

// claimRows adds to claims what the rows q reads name of wanted.
func claimRows(q *gorm.DB, wanted map[string]time.Time, claims map[string]flatClaim) error {
	rows, err := q.Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var row struct {
			ID, ParentID, UserID   int64
			CreatedBy, Attachments string
			CreatedAt              time.Time
		}
		if err := q.ScanRows(rows, &row); err != nil {
			return err
		}
		var atts []storedAttachment
		if json.Unmarshal([]byte(row.Attachments), &atts) != nil {
			continue // none, or not a list
		}
		for _, a := range atts {
			if _, ok := wanted[a.ID]; !ok {
				continue
			}
			// A schedule that ran once had its date moved to the run, and
			// its id still says when it was made.
			made := row.CreatedAt
			if t, ok := idTime(row.ID); ok && t.Before(made) {
				made = t
			}
			parent, _ := idTime(row.ParentID)
			// A run is dated on the whole minute it was scheduled for.
			if row.CreatedBy == "agent" && !made.Before(agentParents) && !row.CreatedAt.Equal(row.CreatedAt.Truncate(time.Minute)) {
				parent = time.Time{} // not a scheduler's to say
			}
			c, named := claims[a.ID]
			shared := c.shared || named && c.userID != row.UserID
			if !named || made.Before(c.made) {
				c = flatClaim{userID: row.UserID, made: made, parent: parent}
			}
			c.shared = shared
			claims[a.ID] = c
		}
	}
	return rows.Err()
}

// FlatAttachmentOwner is the account whose the file kept flat under id is, 0
// for nobody's or one not recorded.
func (r *repository) FlatAttachmentOwner(ctx context.Context, id string) (int64, error) {
	var f model.FlatAttachment
	err := r.conn(ctx).Where("id = ?", id).Take(&f).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, nil
	}
	return f.UserID, err
}

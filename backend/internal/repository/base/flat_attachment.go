// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"time"

	"github.com/mustafaturan/monoflake"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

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

// flatClaim is who names one flat file: the account of the earliest row that
// does, and whether another's does too.
type flatClaim struct {
	userID int64
	at     time.Time
	shared bool
}

// owner is whose the file written at saved is, 0 when that cannot be told.
func (c flatClaim) owner(id string, saved time.Time) int64 {
	switch {
	// A caller's id two accounts used names the file of whoever saved last.
	case c.shared && !serverMinted(id, saved):
		return 0
	// The row that wrote the file is as old as it: this one only names it.
	case c.at.After(saved.Add(flatClockSlack)):
		return 0
	}
	return c.userID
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
		r.conn(ctx).Unscoped().Model(&model.Task{}).Select("user_id, created_at, attachments"),
		r.conn(ctx).Unscoped().Model(&model.Message{}).Select("tasks.user_id, messages.created_at, messages.attachments").
			Joins("JOIN tasks ON tasks.id = messages.task_id"),
	} {
		if err := claimRows(q, saved, claims); err != nil {
			return err
		}
	}

	// Before anything records them, so a start cut short does it again.
	if err := r.removeQueuedFlat(ctx, saved, claims); err != nil {
		return err
	}

	records := make([]model.FlatAttachment, 0, len(saved))
	for id, at := range saved {
		c, named := claims[id]
		rec := model.FlatAttachment{ID: id}
		if named {
			rec.UserID = c.owner(id, at)
		}
		records = append(records, rec)
	}
	// Another instance may have recorded one since: its record stands.
	return r.conn(ctx).Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(records, 200).Error
}

// removeQueuedFlat queues the flat files no row names whose removal a deleted
// account still awaits. It was queued under the task's key, which used to
// remove the flat file along with it.
func (r *repository) removeQueuedFlat(ctx context.Context, wanted map[string]time.Time, claims map[string]flatClaim) error {
	var keys []string
	err := r.conn(ctx).Model(&model.DeletedFile{}).Where("store = ?", model.FileStoreAttachments).Pluck("storage_key", &keys).Error
	if err != nil {
		return err
	}
	var ids []string
	for _, key := range keys {
		id := path.Base(key)
		if _, unrecorded := wanted[id]; unrecorded {
			if _, named := claims[id]; !named {
				ids = append(ids, id)
			}
		}
	}
	return keepFiles(r.conn(ctx), time.Now().UTC(), map[string][]string{model.FileStoreAttachments: ids})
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
			UserID      int64
			CreatedAt   time.Time
			Attachments string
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
			c, named := claims[a.ID]
			shared := c.shared || named && c.userID != row.UserID
			if !named || row.CreatedAt.Before(c.at) {
				c = flatClaim{userID: row.UserID, at: row.CreatedAt}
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

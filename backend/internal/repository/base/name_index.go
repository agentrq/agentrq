// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"fmt"
	"slices"

	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// nameIndex is the unique index that keeps a name to one row of an account.
type nameIndex struct {
	model any
	name  string
}

// nameIndexes were first made over the name alone, under the name they still
// have, so one account's name was taken for everybody. AutoMigrate leaves an
// index that exists as it is.
var nameIndexes = []nameIndex{
	{&model.Event{}, "idx_events_name_user_id"},
	{&model.Workflow{}, "idx_workflows_name_user_id"},
}

// nameIndexColumns are what each covers, as the models have it.
var nameIndexColumns = []string{"name", "user_id"}

// numberedName is how a second row of one name is renamed, as freeTakenKeys
// renames an event's or a workflow's.
var numberedName = takenKey{size: 129, sep: "_"}

// The columns of a table's unique index, in order; none when there is no such
// index.
const (
	sqliteUniqueIndexColumns = "SELECT c.name FROM pragma_index_list(?) AS l, pragma_index_info(l.name) AS c " +
		"WHERE l.name = ? AND l.\"unique\" = 1 ORDER BY c.seqno"
	postgresUniqueIndexColumns = "SELECT a.attname FROM pg_index x JOIN pg_class i ON i.oid = x.indexrelid " +
		"JOIN pg_attribute a ON a.attrelid = i.oid " +
		"WHERE x.indrelid = to_regclass(?) AND i.relname = ? AND x.indisunique AND x.indisvalid ORDER BY a.attnum"
)

// MakeNameIndexes makes each of nameIndexes that is missing or has its first
// form, and leaves the others alone: making one again keeps everybody waiting
// who writes to its table. It runs before AutoMigrate, which makes the tables
// that are not there yet, their indexes with them, but fails for good on two
// rows of one name.
func MakeNameIndexes(conn *gorm.DB) error {
	for _, x := range nameIndexes {
		if !conn.Migrator().HasTable(x.model) {
			continue
		}
		if err := x.make(conn); err != nil {
			return fmt.Errorf("index %s: %w", x.name, err)
		}
	}
	return nil
}

func (x nameIndex) make(conn *gorm.DB) error {
	made, err := x.made(conn)
	if err != nil || made {
		return err
	}
	var renamed []renamedRow
	err = conn.Transaction(func(tx *gorm.DB) error {
		table := clause.Table{Name: tableName(tx, x.model)}
		// Nobody writes a row between the look for two of one name and the new
		// index. SQLite has one writer, which a DSN of the operator's own lets
		// a transaction be only from its first write: one that reads first
		// fails at once while another writes.
		var lock *gorm.DB
		if tx.Dialector.Name() == "postgres" {
			lock = tx.Exec("LOCK TABLE ? IN ACCESS EXCLUSIVE MODE", table)
		} else {
			lock = tx.Exec("UPDATE ? SET id = id WHERE 0", table)
		}
		if lock.Error != nil {
			return lock.Error
		}
		// Another server starting on the same SQLite file may have made it.
		if made, err := x.made(tx); err != nil || made {
			return err
		}
		if err := tx.Exec("DROP INDEX IF EXISTS ?", clause.Column{Name: x.name}).Error; err != nil {
			return err
		}
		if renamed, err = numberSecondNames(tx, x.model); err != nil {
			return err
		}
		return tx.Migrator().CreateIndex(x.model, x.name)
	})
	if err != nil {
		return err
	}
	for _, r := range renamed {
		zlog.Warn().Str("table", tableName(conn, x.model)).Int64("id", r.id).Str("from", r.from).Str("to", r.to).
			Msg("migrate: an account had two rows of one name; the newer is renamed")
	}
	return nil
}

// made is whether the index is there as the model has it.
func (x nameIndex) made(conn *gorm.DB) (bool, error) {
	found := conn.Raw(sqliteUniqueIndexColumns, tableName(conn, x.model), x.name)
	if conn.Dialector.Name() == "postgres" {
		found = conn.Raw(postgresUniqueIndexColumns, tableName(conn, x.model), x.name)
	}
	var columns []string
	err := found.Scan(&columns).Error
	return slices.Equal(columns, nameIndexColumns), err
}

// renamedRow is a row numberSecondNames renamed.
type renamedRow struct {
	id       int64
	from, to string
}

// numberSecondNames gives every row of m whose account has an older one of
// its name a free name, numbered. The oldest keeps it: it is the one the name
// reaches, such as the event an agent publishes.
func numberSecondNames(tx *gorm.DB, m any) ([]renamedRow, error) {
	var twice []struct {
		UserID int64
		Name   string
		Oldest int64
	}
	if err := tx.Model(freshModel(m)).Select("user_id, name, MIN(id) AS oldest").
		Group("user_id, name").Having("COUNT(*) > 1").Order("oldest").Scan(&twice).Error; err != nil {
		return nil, err
	}
	var renamed []renamedRow
	for _, t := range twice {
		var ids []int64
		if err := tx.Model(freshModel(m)).Where("user_id = ? AND name = ? AND id <> ?", t.UserID, t.Name, t.Oldest).
			Order("id").Pluck("id", &ids).Error; err != nil {
			return nil, err
		}
		n := 2
		for _, id := range ids {
			to := ""
			for held := int64(1); held > 0; n++ {
				to = numberedName.numbered(t.Name, n)
				if err := tx.Model(freshModel(m)).Where("user_id = ? AND name = ?", t.UserID, to).Count(&held).Error; err != nil {
					return nil, err
				}
			}
			if err := tx.Model(freshModel(m)).Where("id = ?", id).UpdateColumn("name", to).Error; err != nil {
				return nil, err
			}
			renamed = append(renamed, renamedRow{id, t.Name, to})
		}
	}
	return renamed, nil
}

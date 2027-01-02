// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"fmt"
	"maps"
	"strings"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/column"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/tasklatency"
	"gorm.io/gorm"
)

// Root's new id has rows of its own when a release from before the root
// account had one id ran in between: it gave root another, and root worked
// under it. A row of the old id whose unique key the new id holds already is
// dealt with before the move, or the move fails and the server never starts.

// takenKey is a table with a unique key naming an account.
type takenKey struct {
	model any
	// by are the key's other columns, but for a renamed row's name.
	by []string
	// size, when set, is that of the name column: the moved row is kept under
	// a free name, numbered after sep and ending in ext, that the server takes
	// for a name of its kind. Without it the new id's row is kept and the
	// moved one dropped, as for a setting.
	size int
	sep  string
	ext  string
	// last gives the free name to the new id's row instead. The old id's is
	// what root used until this start, so a name it is called by, such as the
	// event an agent publishes, goes on reaching it.
	last bool
}

// takenKeys are those tables, but for the rollups, whose counts are added up.
// A test fails on a unique key left out.
var takenKeys = []takenKey{
	{model: &model.AccountSetting{}, by: []string{"name"}},
	{model: &model.AccountDeletion{}},
	{model: &model.AccountImport{}},
	{model: &model.MailingDelivery{}, by: []string{"mailing_id"}},
	{model: &model.AgentTokenNumber{}},
	{model: &model.AccountLeaver{}, by: []string{"member_user_id"}},
	{model: &model.AccountMove{}},
	{model: &model.GitLabConnection{}},
	{model: &model.GitHubInstallation{}, by: []string{"installation_id"}},
	{model: &model.SiteShare{}, by: []string{"origin"}},
	{model: &model.SiteShareEnd{}, by: []string{"origin", "browser_id", "workspace_id"}},
	{model: &model.SiteBrowser{}, by: []string{"browser_id"}},
	{model: &model.Event{}, size: 129, sep: "_", last: true},
	{model: &model.Workflow{}, size: 129, sep: "_", last: true},
	{model: &model.Hook{}, size: 64, sep: "-", last: true},
	{model: &model.Preset{}, by: []string{"workspace_id"}, size: 64, sep: "-"},
	{model: &model.Memory{}, by: []string{"workspace_id"}, size: 32, sep: "-", ext: ".md"},
	{model: &model.Skill{}, by: []string{"workspace_id", "team_workspace_id"}, size: 64, sep: "-"},
}

// freeTakenKeys leaves oldID no row that would take a unique key of newID's
// once it has newID's id. An error names the table.
func freeTakenKeys(tx *gorm.DB, oldID, newID int64) error {
	for _, k := range takenKeys {
		if _, err := k.free(tx, oldID, newID); err != nil {
			return inTable(tx, k.model, err)
		}
	}
	for _, table := range telemetryRollupTables {
		if err := addAccountTelemetry(tx, table, oldID, newID); err != nil {
			return fmt.Errorf("%s: %w", table, err)
		}
	}
	for _, table := range []string{hourlyTaskLatencies, dailyTaskLatencies, monthlyTaskLatencies} {
		if err := addAccountLatencies(tx, table, oldID, newID); err != nil {
			return fmt.Errorf("%s: %w", table, err)
		}
	}
	return nil
}

// inTable is err, naming the table of m.
func inTable(tx *gorm.DB, m any, err error) error {
	if table := tableName(tx, m); table != "" {
		return fmt.Errorf("%s: %w", table, err)
	}
	return err
}

// tableName is the table of m, one of the server's models; "" for no model.
func tableName(tx *gorm.DB, m any) string {
	stmt := &gorm.Statement{DB: tx}
	if err := stmt.Parse(m); err != nil {
		return ""
	}
	return stmt.Schema.Table
}

// free is what it does for one table, and answers the rows it renamed.
func (k takenKey) free(tx *gorm.DB, oldID, newID int64) (renamed []model.RenamedRow, err error) {
	var rows []map[string]any
	if err := tx.Unscoped().Model(freshModel(k.model)).Where(map[string]any{"user_id": oldID}).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		same := map[string]any{}
		for _, c := range k.by {
			same[c] = row[c]
		}
		taken := func(ids []int64, name any) (bool, error) {
			where := maps.Clone(same)
			where["user_id"] = ids
			if k.size > 0 {
				where["name"] = name
			}
			var n int64
			err := tx.Unscoped().Model(freshModel(k.model)).Where(where).Count(&n).Error
			return n > 0, err
		}
		held, err := taken([]int64{newID}, row["name"])
		if err != nil {
			return nil, err
		}
		if !held {
			continue
		}
		if k.size == 0 {
			where := maps.Clone(same)
			where["user_id"] = oldID
			if err := tx.Unscoped().Where(where).Delete(freshModel(k.model)).Error; err != nil {
				return nil, err
			}
			tellDropped(tx, k.model, same)
			continue
		}
		from := fmt.Sprint(row["name"])
		to := from
		for n := 2; held; n++ {
			to = k.numbered(from, n)
			if held, err = taken([]int64{oldID, newID}, to); err != nil {
				return nil, err
			}
		}
		id := row["id"]
		if k.last {
			where := maps.Clone(same)
			where["user_id"], where["name"] = newID, from
			var ids []int64
			if err := tx.Unscoped().Model(freshModel(k.model)).Where(where).Pluck("id", &ids).Error; err != nil {
				return nil, err
			}
			id = ids[0]
		}
		if err := tx.Unscoped().Model(freshModel(k.model)).Where(map[string]any{"id": id}).UpdateColumn("name", to).Error; err != nil {
			return nil, err
		}
		tellRenamed(tx, k.model, id, from, to)
		rowID, _ := id.(int64)
		renamed = append(renamed, model.RenamedRow{Table: tableName(tx, k.model), ID: rowID, From: from, To: to})
	}
	return renamed, nil
}

// tellRenamed and tellDropped log what a move did to one of the rows,
// once it is committed. They name a row by its key alone, never its contents.
func tellRenamed(tx *gorm.DB, m, id any, from, to string) {
	table := tableName(tx, m)
	addon.AfterCommit(tx, func(context.Context) {
		zlog.Info().Str("table", table).Interface("id", id).Str("from", from).Str("to", to).Msg("both accounts had a row of one name; one is renamed")
	})
}

func tellDropped(tx *gorm.DB, m any, key map[string]any) {
	table := tableName(tx, m)
	addon.AfterCommit(tx, func(context.Context) {
		zlog.Info().Str("table", table).Fields(key).Msg("both accounts had a row of one key; one is dropped")
	})
}

// numbered is name with sep and n before its ending, cut to fit.
func (k takenKey) numbered(name string, n int) string {
	suffix := fmt.Sprintf("%s%d%s", k.sep, n, k.ext)
	stem := column.Fit(strings.TrimSuffix(name, k.ext), k.size-len(suffix))
	return strings.TrimRight(stem, k.sep) + suffix
}

// addAccountTelemetry adds oldID's rollup rows into newID's of the same
// period and dimensions, and moves the rest.
func addAccountTelemetry(tx *gorm.DB, table string, oldID, newID int64) error {
	// The WHERE is also what lets SQLite parse ON CONFLICT after a SELECT.
	if err := tx.Exec("INSERT INTO "+table+" (period_start, user_id, workspace_id, action, sub_action_id, actor, count) "+
		"SELECT period_start, ?, workspace_id, action, sub_action_id, actor, count FROM "+table+" WHERE user_id = ? "+
		"ON CONFLICT (period_start, user_id, workspace_id, action, sub_action_id, actor) "+
		"DO UPDATE SET count = "+table+".count + excluded.count", newID, oldID).Error; err != nil {
		return err
	}
	return tx.Table(table).Where(map[string]any{"user_id": oldID}).Delete(&model.HourlyTelemetry{}).Error
}

// addAccountLatencies is addAccountTelemetry for the latency rollups, whose
// histograms are not added up in SQL. A row with none to add to is left for
// the move.
func addAccountLatencies(tx *gorm.DB, table string, oldID, newID int64) error {
	// The rows both ids hold are found by a join: a list of one id's periods
	// would pass the databases' limits on parameters.
	var src []model.TaskLatencyRollup
	if err := tx.Raw("SELECT o.* FROM "+table+" o JOIN "+table+" n "+
		"ON n.period_start = o.period_start AND n.workspace_id = o.workspace_id AND n.metric = o.metric "+
		"WHERE o.user_id = ? AND n.user_id = ?", oldID, newID).Scan(&src).Error; err != nil {
		return err
	}
	for _, row := range src {
		where := map[string]any{"user_id": newID, "period_start": row.PeriodStart, "workspace_id": row.WorkspaceID, "metric": row.Metric}
		var into model.TaskLatencyRollup
		if err := tx.Table(table).Where(where).Take(&into).Error; err != nil {
			return err
		}
		stats := tasklatency.Decode(into.Count, into.Sum, into.Min, into.Max, into.Histogram)
		stats.Merge(tasklatency.Decode(row.Count, row.Sum, row.Min, row.Max, row.Histogram))
		if err := tx.Table(table).Where(where).Updates(map[string]any{
			"count": stats.Count, "sum": stats.Sum, "min": stats.Min, "max": stats.Max, "histogram": tasklatency.EncodeHist(stats.Hist),
		}).Error; err != nil {
			return err
		}
		where["user_id"] = oldID
		if err := tx.Table(table).Where(where).Delete(&model.HourlyTaskLatency{}).Error; err != nil {
			return err
		}
	}
	return nil
}

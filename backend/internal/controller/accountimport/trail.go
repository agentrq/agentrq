// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accountimport

import (
	"context"
	"errors"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
)

// Why an import failed, in its audit line.
const (
	reasonFailed         = "failed"
	reasonRefused        = "refused"
	reasonGivenUp        = "given_up"
	reasonAccountDeleted = "account_deleted"
)

// line is e about j: ids, counts and its file's sum, never a text, a name or an
// address. A file's refusal quotes the file, so its reasons are not in one.
func line(e *zerolog.Event, j entity.AccountImportJob) *zerolog.Event {
	if j.Kind != addon.AccountFileKind {
		e = e.Str("kind", j.Kind).Str("of", monoflake.ID(j.Of).String())
	}
	return e.Str("job_id", monoflake.ID(j.ID).String()).Str("sha256", j.File.Sum)
}

// fileLine is line about j's file in the store, which it names by the mark of
// its key: so does the line of a clean-up, which knows no job.
func fileLine(ctx context.Context, a audit.Action, j entity.AccountImportJob) *zerolog.Event {
	return line(audit.SuccessFromContext(ctx, a), j).Str("file", svclog.Mark(j.File.Key)).Int64("size", j.File.Size)
}

func approvedLine(ctx context.Context, j entity.AccountImportJob) {
	a := audit.AccountImportApprove
	if j.Kind != addon.AccountFileKind {
		a = audit.AccountDataFileImportApprove
	}
	line(audit.SuccessFromContext(ctx, a), j).Msg("import approved")
}

// endedLine is how j ended, for failed or nil.
func endedLine(ctx context.Context, j entity.AccountImportJob, failed error) {
	a := audit.AccountImport
	if j.Kind != addon.AccountFileKind {
		a = audit.AccountDataFileImport
	}
	if failed != nil {
		reason := reasonFailed
		var refused *entity.AccountImportRefused
		switch {
		case errors.As(failed, &refused):
			reason = reasonRefused
		case errors.Is(failed, errGivenUp):
			reason = reasonGivenUp
		case errors.Is(failed, base.ErrNoAccount):
			reason = reasonAccountDeleted
		}
		line(audit.FailureFromContext(ctx, a, reason), j).Int("attempt", j.Attempts).Msg("import ended")
		return
	}
	n := j.Imported
	line(audit.SuccessFromContext(ctx, a), j).
		Int("workspaces", n.Workspaces).Int("tasks", n.Tasks).Int("messages", n.Messages).Int("memories", n.Memories).
		Int("presets", n.Presets).Int("pano_docs", n.PanoDocs).Int("settings", n.Settings).
		Int("events", n.Events).Int("triggers", n.Triggers).Int("workflows", n.Workflows).Int("skills", n.Skills).
		Int("completed_tasks", len(n.CompletedTasks)).Int("completed_workspaces", len(n.CompletedWorkspaces)).
		Int("sections", len(n.AddOns)).Int("unchanged", n.Unchanged).Int("held_tasks", n.HeldTasks).Int("held_pano_docs", n.HeldPanoDocs).Int("skipped", len(n.Skipped)).
		Msg("import ended")
}

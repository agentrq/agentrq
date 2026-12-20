// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/gofiber/fiber/v3"
)

// importProgressEvery is the most often an import's progress is written.
const importProgressEvery = 100 * time.Millisecond

// importRun runs an import, telling progress when it is set, and returns the
// answer's body and status.
type importRun func(ctx context.Context, progress entity.ImportProgress) ([]byte, int)

// importSkills imports skills from GitHub or GitLab into the account. What was
// left out comes back in the report with a reason, not as a failure.
func (h *handler) importSkills() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToImportSkillsRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = c.Locals("user_id").(string)
		return answerImport(c, func(ctx context.Context, progress entity.ImportProgress) ([]byte, int) {
			rq.Progress = progress
			rs, err := h.crud.ImportSkills(ctx, *rq)
			if err != nil {
				return skillErrorBody(err)
			}
			return mapper.FromImportSkillsResponseEntityToHTTPResponse(rs), http.StatusOK
		})
	}
}

// importTeamWorkspaceSkills imports skills into a team workspace, answered
// as importSkills answers.
func (h *handler) importTeamWorkspaceSkills() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToImportTeamSkillsRequestEntity(c)
		if rq == nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		rq.UserID = sessionUser(c)
		return answerImport(c, func(ctx context.Context, progress entity.ImportProgress) ([]byte, int) {
			rq.Progress = progress
			rs, err := h.teamSkills.ImportTeamSkills(ctx, *rq)
			if err != nil {
				return teamErrorBody(err)
			}
			return mapper.FromImportTeamSkillsResponseEntityToHTTPResponse(rs), http.StatusOK
		})
	}
}

// answerImport answers an import as JSON or, when the request accepts an
// event stream, as `progress` events, {"done", "total"} files stored, ending
// in a `result` event, {"status", "body"}: the answer JSON would have given.
// The stream is the request's own answer, so it reaches the browser from
// whichever instance runs the import.
func answerImport(c fiber.Ctx, run importRun) error {
	ctx, cancel := newContext(c)
	if !strings.Contains(c.Get(fiber.HeaderAccept), _mimeEventStream) {
		defer cancel()
		body, status := run(ctx, nil)
		return c.Status(status).Send(body)
	}
	c.Set(_headerContentType, _mimeEventStream)
	c.Set("Cache-Control", "no-cache")
	c.Set("X-Accel-Buffering", "no")
	c.RequestCtx().SetBodyStreamWriter(func(w *bufio.Writer) {
		defer cancel()
		streamImport(ctx, w, run, importProgressEvery)
	})
	return nil
}

// streamImport runs an import, writing its progress at most once every
// interval, but always the first and the last, and then its answer. A client
// that has gone does not stop the import, as it does not stop one answered as
// JSON: the import finishes, and the writes fail.
func streamImport(ctx context.Context, w *bufio.Writer, run importRun, every time.Duration) {
	var last time.Time
	body, status := run(ctx, func(done, total int) {
		if done != 0 && done != total && time.Since(last) < every {
			return
		}
		last = time.Now()
		writeFrame(w, fmt.Appendf(nil, "event: progress\ndata: {\"done\":%d,\"total\":%d}\n\n", done, total))
	})
	// The body is compact JSON, so it fits on one data line.
	writeFrame(w, fmt.Appendf(nil, "event: result\ndata: {\"status\":%d,\"body\":%s}\n\n", status, body))
}

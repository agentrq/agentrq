// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamapi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/audit"
)

// auditTrail captures zlog for the test and reads back its audit lines.
type auditTrail struct {
	t   *testing.T
	buf *bytes.Buffer
}

func captureAudit(t *testing.T) *auditTrail {
	t.Helper()
	old := log.Logger
	audit.ResetRefusalLimits()
	t.Cleanup(func() { log.Logger = old })
	buf := &bytes.Buffer{}
	log.Logger = zerolog.New(buf)
	return &auditTrail{t: t, buf: buf}
}

// lines are the audit lines written so far, decoded.
func (a *auditTrail) lines() []map[string]any {
	a.t.Helper()
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(a.buf.Bytes()))
	for sc.Scan() {
		var line map[string]any
		if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
			a.t.Fatalf("not JSON: %q", sc.Text())
		}
		if line["audit"] == float64(1) {
			out = append(out, line)
		}
	}
	return out
}

// one is the only audit line written so far, which must hold want.
func (a *auditTrail) one(want map[string]any) map[string]any {
	a.t.Helper()
	lines := a.lines()
	if len(lines) != 1 {
		a.t.Fatalf("%d audit lines, want 1:\n%s", len(lines), a.buf.String())
	}
	for k, v := range want {
		if lines[0][k] != v {
			a.t.Errorf("%s = %v, want %v:\n%s", k, lines[0][k], v, a.buf.String())
		}
	}
	return lines[0]
}

// do sends a request to app.
func do(t *testing.T, app *fiber.App, method, path string) {
	t.Helper()
	if _, err := app.Test(httptest.NewRequest(method, path, nil)); err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
}

// A team route audits what it did only when it did it, naming the path's ids.
func TestAuditedTeamRoute(t *testing.T) {
	var err error
	h := &handler{p: withHost(Params{})}
	app := fiber.New()
	app.Delete("/teams/:teamId/members/:userId", func(c fiber.Ctx) error {
		c.Locals("user_id", "0000000000A")
		return c.Next()
	}, h.auditedTeamRoute(teamentity.AuditTeamMemberRemove, teamPathMember, auditMember, func(fiber.Ctx, []int64) ([]byte, error) {
		return nil, err
	}))

	trail := captureAudit(t)
	do(t, app, http.MethodDelete, "/teams/00000000003/members/00000000004")
	trail.one(map[string]any{"action": "team.member_remove", "outcome": "success", "user_id": "0000000000A", "team_id": "00000000003", "target_user_id": "00000000004"})

	// A refused change is audited as refused: a non-member probing a team
	// is answered 404 like a missing one, and the trail keeps it.
	trail.buf.Reset()
	err = addon.ErrNotFound
	do(t, app, http.MethodDelete, "/teams/00000000003/members/00000000004")
	trail.one(map[string]any{"action": "team.member_remove", "outcome": "failure", "reason": "not_found", "user_id": "0000000000A", "team_id": "00000000003"})

	// A server error is no refusal.
	trail.buf.Reset()
	err = errors.New("database is down")
	do(t, app, http.MethodDelete, "/teams/00000000003/members/00000000004")
	if lines := trail.lines(); len(lines) != 0 {
		t.Errorf("a server error was audited as a refusal: %v", lines)
	}
}

// Every path an audited team route reads names each of its ids.
func TestTeamAuditFieldsMatchTheirPaths(t *testing.T) {
	for _, pair := range [][2][]string{
		{teamPathTeam, auditTeam}, {teamPathMember, auditMember}, {teamPathInvitation, auditInvitation},
		{teamPathShare, auditWorkspace}, {teamPathShare, auditPanoDoc},
	} {
		if len(pair[0]) != len(pair[1]) {
			t.Errorf("path %v has %d ids, audited as %v", pair[0], len(pair[0]), pair[1])
		}
	}
}

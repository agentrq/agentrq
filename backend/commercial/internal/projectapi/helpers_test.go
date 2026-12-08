// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

type teamConn struct{ db *gorm.DB }

func (c teamConn) Conn(context.Context) *gorm.DB { return c.db }
func (c teamConn) Close(context.Context)         {}

// keepNothing keeps no team skills: these routes' tests share none.
type keepNothing struct{}

func (keepNothing) KeepTeamSkills(context.Context, base.TeamSkillsLeaving) (base.TeamSkillCopies, []string, error) {
	return base.TeamSkillCopies{}, nil, nil
}
func (keepNothing) PurgeSkillBlobs([]string) {}

type teamIDSequence struct{ n int64 }

func (s *teamIDSequence) NextID() int64 { s.n++; return 5000 + s.n }

var (
	aliceID = monoflake.ID(1).String()
	bobID   = monoflake.ID(2).String()
	daveID  = monoflake.ID(3).String()
	wsID    = monoflake.ID(100).String()
)

// call sends a request as user and returns the status and the decoded body.
func call(t *testing.T, app *fiber.App, user, method, path, body string) (int, map[string]any) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "/api/v1"+path, rd)
	req.Header.Set("X-Test-User", user)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

func expectStatus(t *testing.T, what string, got, want int, body map[string]any) {
	t.Helper()
	if got != want {
		t.Errorf("%s answered %d (%v), want %d", what, got, body, want)
	}
}

func errorMessage(body map[string]any) string {
	e, _ := body["error"].(map[string]any)
	s, _ := e["message"].(string)
	return s
}

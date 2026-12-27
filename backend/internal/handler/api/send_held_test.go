// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	crudctrl "github.com/agentrq/agentrq/backend/internal/controller/crud"
	mcpctrl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

type sendHeldCrud struct {
	crudctrl.Controller
	response *entity.SendHeldMessageResponse
	err      error
	got      []entity.SendHeldMessageRequest
	denied   bool
	writing  func() // called while the write is made
}

func (c *sendHeldCrud) SendHeldMessage(_ context.Context, req entity.SendHeldMessageRequest) (*entity.SendHeldMessageResponse, error) {
	c.got = append(c.got, req)
	if c.writing != nil {
		c.writing()
	}
	return c.response, c.err
}

func (c *sendHeldCrud) CheckWorkspaceAccess(context.Context, int64, string) (bool, error) {
	return !c.denied, nil
}

func askSignedIn(t *testing.T, h func() fiber.Handler, route, path, body string) (int, string) {
	t.Helper()
	app := fiber.New()
	app.Post(route, func(c fiber.Ctx) error {
		signedin.Set(c, monoflake.ID(99).String(), monoflake.ID(100).String())
		return h()(c)
	})
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestSendHeldMessage(t *testing.T) {
	const route = "/w/:id/tasks/:taskID/messages/:messageID/send"
	id := func(n int64) string { return monoflake.ID(n).String() }
	path := "/w/" + id(1) + "/tasks/" + id(2) + "/messages/" + id(3) + "/send"
	ask := func(crud *sendHeldCrud, srv *fakeWorkspaceServer, path string) (int, string) {
		h := &handler{crud: crud, mcpManager: &fakeMCPManager{server: srv}}
		return askSignedIn(t, h.sendHeldMessage, route, path, "")
	}

	t.Run("the message is given, off the hand-over since before the write", func(t *testing.T) {
		srv := &fakeWorkspaceServer{}
		var during []int64
		crud := &sendHeldCrud{response: &entity.SendHeldMessageResponse{
			Task:    entity.Task{ID: 2, Title: "Work"},
			Message: &entity.Message{ID: 3, Text: "do this"}, Reopened: true,
		}, writing: func() { during = slices.Clone(srv.sendings) }}
		code, body := ask(crud, srv, path)
		if code != http.StatusOK || !strings.Contains(body, `"Work"`) {
			t.Fatalf("answered %d %s", code, body)
		}
		want := entity.SendHeldMessageRequest{WorkspaceID: 1, TaskID: 2, MessageID: 3, UserID: id(100)}
		if len(crud.got) != 1 || crud.got[0] != want {
			t.Fatalf("asked %+v", crud.got)
		}
		told := []string{"task 2 message 3 reopened=true, off the hand-over [3]"}
		if !slices.Equal(during, []int64{3}) || !slices.Equal(srv.held, told) || len(srv.sendings) != 0 {
			t.Fatalf("off the hand-over %v during the write and %v after, given %q", during, srv.sendings, srv.held)
		}
	})

	t.Run("one sent already is handed to nobody", func(t *testing.T) {
		srv := &fakeWorkspaceServer{}
		if code, _ := ask(&sendHeldCrud{response: &entity.SendHeldMessageResponse{}}, srv, path); code != http.StatusOK || len(srv.held) != 0 {
			t.Fatalf("answered %d, given %q", code, srv.held)
		}
	})

	t.Run("another account's workspace", func(t *testing.T) {
		crud := &sendHeldCrud{denied: true}
		if code, _ := ask(crud, &fakeWorkspaceServer{}, path); code != http.StatusForbidden || len(crud.got) != 0 {
			t.Fatalf("answered %d", code)
		}
	})

	t.Run("an id that is none", func(t *testing.T) {
		crud := &sendHeldCrud{}
		if code, _ := ask(crud, &fakeWorkspaceServer{}, "/w/"+id(1)+"/tasks/"+id(2)+"/messages/0/send"); code != http.StatusUnprocessableEntity || len(crud.got) != 0 {
			t.Fatalf("answered %d", code)
		}
	})

	t.Run("a failure", func(t *testing.T) {
		if code, _ := ask(&sendHeldCrud{err: errors.New("down")}, &fakeWorkspaceServer{}, path); code != http.StatusInternalServerError {
			t.Fatalf("answered %d", code)
		}
	})
}

// Send now ends the running turn alone, Stop keeps what waits undelivered.
func TestStopTaskKeepWaiting(t *testing.T) {
	const route = "/w/:id/tasks/:taskID/stop"
	path := "/w/" + monoflake.ID(1).String() + "/tasks/" + monoflake.ID(2).String() + "/stop"
	for body, want := range map[string]struct {
		code             int
		stopped, endings []int64
	}{
		"":                      {code: 200, stopped: []int64{2}},
		`{"keepWaiting":false}`: {code: 200, stopped: []int64{2}},
		`{"keepWaiting":true}`:  {code: 200, endings: []int64{2}},
		`{"keepWaiting":`:       {code: 400},
	} {
		srv := &fakeWorkspaceServer{stopOutcome: mcpctrl.StopOutcome{Stopped: true}}
		h := &handler{crud: &sendHeldCrud{}, mcpManager: &fakeMCPManager{server: srv}}
		code, _ := askSignedIn(t, h.stopTask, route, path, body)
		if code != want.code || !slices.Equal(srv.stopped, want.stopped) || !slices.Equal(srv.turnsEnded, want.endings) {
			t.Errorf("%q answered %d, stopped %v, turns ended %v", body, code, srv.stopped, srv.turnsEnded)
		}
	}
}

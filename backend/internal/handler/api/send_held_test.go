// Copyright 2027 Contextual, Inc. https://agentrq.com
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
}

func (c *sendHeldCrud) SendHeldMessage(_ context.Context, req entity.SendHeldMessageRequest) (*entity.SendHeldMessageResponse, error) {
	c.got = append(c.got, req)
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

	t.Run("the message is written to wait, and the hand-over told", func(t *testing.T) {
		srv := &fakeWorkspaceServer{}
		crud := &sendHeldCrud{response: &entity.SendHeldMessageResponse{Task: entity.Task{ID: 2, Title: "Work"}}}
		code, body := ask(crud, srv, path)
		if code != http.StatusOK || !strings.Contains(body, `"Work"`) {
			t.Fatalf("answered %d %s", code, body)
		}
		want := entity.SendHeldMessageRequest{WorkspaceID: 1, TaskID: 2, MessageID: 3, UserID: id(100)}
		if len(crud.got) != 1 || crud.got[0] != want || srv.handOvers != 1 {
			t.Fatalf("asked %+v, %d hand-overs", crud.got, srv.handOvers)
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
		srv := &fakeWorkspaceServer{}
		if code, _ := ask(&sendHeldCrud{err: errors.New("down")}, srv, path); code != http.StatusInternalServerError || srv.handOvers != 0 {
			t.Fatalf("answered %d, %d hand-overs", code, srv.handOvers)
		}
	})
}

// Send now ends the running turn alone, by a route an older server does not
// have, so that it cannot take it for a Stop.
func TestStopAndEndTurnRoutes(t *testing.T) {
	ids := "/" + monoflake.ID(1).String() + "/tasks/" + monoflake.ID(2).String()
	for name, c := range map[string]struct {
		endTurn          bool
		stopped, endings []int64
	}{
		"stop":     {stopped: []int64{2}},
		"end-turn": {endTurn: true, endings: []int64{2}},
	} {
		srv := &fakeWorkspaceServer{stopOutcome: mcpctrl.StopOutcome{Stopped: true}}
		h := &handler{crud: &sendHeldCrud{}, mcpManager: &fakeMCPManager{server: srv}}
		code, _ := askSignedIn(t, func() fiber.Handler { return h.stopTask(c.endTurn) }, "/w/:id/tasks/:taskID/"+name, "/w"+ids+"/"+name, "")
		if code != 200 || !slices.Equal(srv.stopped, c.stopped) || !slices.Equal(srv.turnsEnded, c.endings) {
			t.Errorf("%s answered %d, stopped %v, turns ended %v", name, code, srv.stopped, srv.turnsEnded)
		}
	}
}

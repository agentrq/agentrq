// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// mockCrudGetTaskPeople answers exactly GetTaskPeople.
type mockCrudGetTaskPeople struct {
	crud.Controller
	get func(entity.GetTaskPeopleRequest) (*entity.GetTaskPeopleResponse, error)
}

func (m *mockCrudGetTaskPeople) GetTaskPeople(_ context.Context, req entity.GetTaskPeopleRequest) (*entity.GetTaskPeopleResponse, error) {
	return m.get(req)
}

// The people of a task are read for the account's task, named by their ids,
// and a deleted one only says that they were a member.
func TestGetTaskPeople(t *testing.T) {
	const person, account = 100, 200
	get := func(path string, answer func(entity.GetTaskPeopleRequest) (*entity.GetTaskPeopleResponse, error)) (int, string) {
		t.Helper()
		h := &handler{crud: &mockCrudGetTaskPeople{get: answer}}
		app := fiber.New()
		app.Get(_routePathTaskPeople, func(c fiber.Ctx) error {
			signedin.Set(c, monoflake.ID(person).String(), monoflake.ID(account).String())
			return h.getTaskPeople()(c)
		})
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil))
		if err != nil {
			t.Fatalf("the request failed: %v", err)
		}
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	path := "/workspaces/" + monoflake.ID(1).String() + "/tasks/" + monoflake.ID(44).String() + "/people"

	var got entity.GetTaskPeopleRequest
	status, body := get(path, func(req entity.GetTaskPeopleRequest) (*entity.GetTaskPeopleResponse, error) {
		got = req
		return &entity.GetTaskPeopleResponse{People: []entity.TaskPerson{{ID: 3, Name: "Ada", Picture: "p.png"}, {ID: 5, Former: true}}}, nil
	})
	if want := (entity.GetTaskPeopleRequest{UserID: monoflake.ID(account).String(), WorkspaceID: 1, TaskID: 44}); got != want {
		t.Errorf("the controller was asked %+v, want %+v", got, want)
	}
	want := `{"people":[{"id":"` + monoflake.ID(3).String() + `","name":"Ada","picture":"p.png"},{"id":"` + monoflake.ID(5).String() + `","former":true}]}`
	if status != http.StatusOK || body != want {
		t.Errorf("answered %d %s, want 200 %s", status, body, want)
	}

	if status, _ := get("/workspaces/0/tasks/"+monoflake.ID(44).String()+"/people", nil); status != http.StatusUnprocessableEntity {
		t.Errorf("no workspace answered %d, want 422", status)
	}
	if status, _ := get(path, func(entity.GetTaskPeopleRequest) (*entity.GetTaskPeopleResponse, error) {
		return nil, base.ErrNotFound
	}); status != http.StatusNotFound {
		t.Errorf("unknown task answered %d, want 404", status)
	}
}

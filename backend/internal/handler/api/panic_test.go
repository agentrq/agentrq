// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

type panickingImport struct{ crud.Controller }

func (panickingImport) ImportSkills(context.Context, entity.ImportSkillsRequest) (*entity.ImportSkillsResponse, error) {
	panic("boom")
}

// A streamed import runs on the stream writer's goroutine, which Fiber's
// recover does not reach.
func TestAPanicInAStreamedImportFailsThatImport(t *testing.T) {
	app := skillApp(panickingImport{})
	var got string
	recoverytest.Want(t, "api: importing skills", func() {
		_, got = streamed(t, app, "/skills/import", `{"url":"https://github.com/o/r"}`)
	})
	if !strings.Contains(got, "event: result\ndata: {\"status\":500,\"body\":{\"error\":{") {
		t.Errorf("the stream does not say the import failed: %q", got)
	}
}

type panickingWatch struct{ auth.Authenticator }

func (panickingWatch) Watch(context.Context, func(context.Context) (auth.Identity, error)) <-chan struct{} {
	panic("boom")
}

// The live stream's writer is on a goroutine of its own too: its stream ends.
func TestAPanicInAnEventStreamEndsThatStream(t *testing.T) {
	h := &handler{bus: eventbus.New(), crud: &errPathCrud{access: true}, authn: panickingWatch{}}
	app := fiber.New()
	app.Get("/workspaces/:id/events", func(c fiber.Ctx) error {
		signedin.Set(c, errPathUser, errPathUser)
		return h.sseEvents()(c)
	})
	recoverytest.Want(t, "api: streaming a workspace's events", func() {
		res, err := app.Test(httptest.NewRequest(http.MethodGet, "/workspaces/"+errPathWorkspace+"/events", nil))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadAll(res.Body); err != nil {
			t.Error(err)
		}
	})
}

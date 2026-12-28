// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

type confirmCrud struct {
	crud.Controller
	asked []entity.ConfirmMachineRequest
	err   error
}

func (m *confirmCrud) ConfirmMachine(_ context.Context, req entity.ConfirmMachineRequest) error {
	m.asked = append(m.asked, req)
	return m.err
}

func TestConfirmAMachine(t *testing.T) {
	ctrl := &confirmCrud{}
	person := "user-1"
	h := &handler{crud: ctrl}
	app := fiber.New()
	app.Use(func(ctx fiber.Ctx) error {
		signedin.Set(ctx, person, "user-1")
		return ctx.Next()
	})
	app.Post(_routePathMachineConfirm, h.confirmMachine())
	path, body := "/machines/"+machine11+"/confirm", `{"connectedFrom":"192.0.2.7"}`
	want := entity.ConfirmMachineRequest{UserID: "user-1", MachineID: machine11, ConnectedFrom: "192.0.2.7"}

	if status, got := post(t, app, path, body); status != http.StatusNoContent || !slices.Equal(ctrl.asked, []entity.ConfirmMachineRequest{want}) {
		t.Errorf("%d %s, asked %+v", status, got, ctrl.asked)
	}
	if status, _ := post(t, app, path, `{`); status != http.StatusUnprocessableEntity || len(ctrl.asked) != 1 {
		t.Errorf("no payload: %d", status)
	}
	ctrl.err = crud.ErrNoUpdateOffered
	if status, _ := post(t, app, path, body); status < http.StatusBadRequest {
		t.Errorf("refused by the controller: %d", status)
	}
	// Somebody else's yes is what the hold keeps out.
	person = "user-2"
	if status, _ := post(t, app, path, body); status != http.StatusForbidden || len(ctrl.asked) != 2 {
		t.Errorf("another person: %d", status)
	}
}

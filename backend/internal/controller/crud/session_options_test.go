// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"errors"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// The model or effort last typed into a Claude Code is kept on its session,
// which is the person's own; one that names no session or no person is refused.
func TestRecordSessionOptions(t *testing.T) {
	env := newTestController(t)
	uid := monoflake.IDFromBase62(testUserBase62).Int64()
	env.repo.EXPECT().RecordSessionOptions(gomock.Any(), int64(77), uid, "sonnet", "").Return(nil)
	if err := env.controller.RecordSessionOptions(t.Context(), entity.RecordSessionOptionsRequest{
		UserID: testUserBase62, SessionID: monoflake.ID(77).String(), Model: "sonnet",
	}); err != nil {
		t.Fatal(err)
	}
	for _, rq := range []entity.RecordSessionOptionsRequest{
		{SessionID: monoflake.ID(77).String(), Model: "sonnet"},
		{UserID: testUserBase62, Model: "sonnet"},
	} {
		if err := env.controller.RecordSessionOptions(t.Context(), rq); err == nil {
			t.Errorf("%+v was recorded", rq)
		}
	}
}

// Whether a session's agent asks is kept on the reporting machine's session,
// and names its workspace for the pages to be told; one with none names none.
func TestRecordSessionAsking(t *testing.T) {
	env := newTestController(t)
	env.repo.EXPECT().RecordSessionAsking(gomock.Any(), int64(9), int64(11), true).Return(model.Session{ID: 9, WorkspaceID: 7}, nil)
	env.repo.EXPECT().RecordSessionAsking(gomock.Any(), int64(10), int64(11), false).Return(model.Session{ID: 10}, nil)
	env.repo.EXPECT().RecordSessionAsking(gomock.Any(), int64(12), int64(11), true).Return(model.Session{}, errors.New("database is down"))

	rs, err := env.controller.RecordSessionAsking(t.Context(), entity.RecordSessionAskingRequest{MachineID: 11, SessionID: 9, Asking: true})
	if err != nil || rs.WorkspaceID != monoflake.ID(7).String() {
		t.Errorf("rs, err = %+v, %v", rs, err)
	}
	rs, err = env.controller.RecordSessionAsking(t.Context(), entity.RecordSessionAskingRequest{MachineID: 11, SessionID: 10})
	if err != nil || rs.WorkspaceID != "" {
		t.Errorf("rs, err = %+v, %v", rs, err)
	}
	if _, err := env.controller.RecordSessionAsking(t.Context(), entity.RecordSessionAskingRequest{MachineID: 11, SessionID: 12, Asking: true}); err == nil {
		t.Error("a failed record was not said")
	}
}

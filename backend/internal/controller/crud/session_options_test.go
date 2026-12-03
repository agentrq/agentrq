// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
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

// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

type stubTerminalCounter struct {
	got []entity.RecordTerminalViewRequest
}

func (s *stubTerminalCounter) RecordTerminalView(_ context.Context, req entity.RecordTerminalViewRequest) {
	s.got = append(s.got, req)
}

// The hook the terminal socket calls, and the two things it can get wrong:
// which id goes where, and which end of the visit it is.
func TestCountTerminalViewCarriesTheAttachThrough(t *testing.T) {
	for _, tc := range []struct {
		name string
		open bool
	}{
		{name: "attach", open: true},
		{name: "detach", open: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &stubTerminalCounter{}
			at := machine.Attachment{MachineID: 11, PersonID: 4, AccountID: 3, WorkspaceID: 70, ViewerName: "Ada"}

			countTerminalView(rec, tc.open)(httptest.NewRequest(http.MethodGet, "/x", nil), 500, at)

			if len(rec.got) != 1 {
				t.Fatalf("counted %d times, want 1", len(rec.got))
			}
			got := rec.got[0]
			if got.UserID != 3 || got.WorkspaceID != 70 {
				t.Errorf("scope = user %d / workspace %d", got.UserID, got.WorkspaceID)
			}
			// The session comes from the socket, not the attachment — mixing
			// it up with the machine id is the mistake this guards.
			if got.SessionID != 500 {
				t.Errorf("sessionID = %d, want 500", got.SessionID)
			}
			if got.Open != tc.open {
				t.Errorf("open = %v, want %v", got.Open, tc.open)
			}
		})
	}
}

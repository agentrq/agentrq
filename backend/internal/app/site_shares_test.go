// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestBrowserTicketAuth(t *testing.T) {
	tokens := newTestTokenService(t)
	authFn := browserTicketAuth(tokens)
	user := monoflake.ID(7).String()

	ticket, _ := tokens.CreateBrowserTicket(user)
	if id, err := authFn(httptest.NewRequest("GET", "/api/v1/browser/connect?ticket="+ticket, nil)); id != 7 || err != nil {
		t.Fatalf("auth = %d, %v", id, err)
	}

	terminal, _ := tokens.CreateTerminalTicket(user, "500")
	unreadable, _ := tokens.CreateBrowserTicket("")
	for name, q := range map[string]string{"none": "", "terminal ticket": terminal, "no subject": unreadable} {
		if _, err := authFn(httptest.NewRequest("GET", "/api/v1/browser/connect?ticket="+q, nil)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

type siteShareRecorder struct {
	got []entity.RecordSiteShareRequest
}

func (r *siteShareRecorder) RecordSiteShare(_ context.Context, req entity.RecordSiteShareRequest) {
	r.got = append(r.got, req)
}

func TestCountSiteShare(t *testing.T) {
	rec := &siteShareRecorder{}
	countSiteShare(rec, true)(7, 70, "https://a.com")
	countSiteShare(rec, false)(7, 71, "https://a.com")
	want := []entity.RecordSiteShareRequest{{UserID: 7, WorkspaceID: 70, Shared: true}, {UserID: 7, WorkspaceID: 71}}
	if len(rec.got) != 2 || rec.got[0] != want[0] || rec.got[1] != want[1] {
		t.Fatalf("recorded %+v, want %+v", rec.got, want)
	}
}

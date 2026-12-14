// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package internalapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/gofiber/fiber/v3"
)

// A signed CRUD call hands the event to apply and answers 204; a body it
// cannot read, or for another account than the signed one, is a 400 that
// says why and applies nothing; an unsigned or badly signed one is refused
// before it, per the protocol.
func TestCRUD(t *testing.T) {
	auth := clusterauth.New(clusterauth.Params{Secret: "internalapi-test-secret-0123456789ab", From: "proxy:rp-0"})
	var got []entity.ClusterCRUDRequest
	var refused []clusterauth.Reason
	app := fiber.New()
	_, routes := New(Params{Router: app, Auth: auth, InstanceID: "agentrq-0",
		OnRefuse: func(r clusterauth.Reason) { refused = append(refused, r) },
	})
	CRUD(routes, func(rq entity.ClusterCRUDRequest) { got = append(got, rq) })
	send := func(account, body string, sign func(http.Header)) (int, string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, CRUDPath, strings.NewReader(body))
		for k, v := range auth.Sign(context.Background(), http.MethodPost, CRUDPath, account, []byte(body)) {
			req.Header[k] = v
		}
		if sign != nil {
			sign(req.Header)
		}
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	valid := `{"account":"42","origin":"agentrq-1","action":23,"workspaceId":"7","resourceType":3,"resourceId":"9"}`
	if code, _ := send("42", valid, nil); code != http.StatusNoContent {
		t.Errorf("signed call = %d", code)
	}
	if len(got) != 1 || got[0].Origin != "agentrq-1" || got[0].Event.UserID != 42 || got[0].Event.WorkspaceID != 7 || got[0].Event.ResourceID != 9 {
		t.Errorf("applied %+v", got)
	}
	for _, tc := range []struct{ name, account, body, want string }{
		{"no account signed", "", valid, `{"error":"cluster_account_mismatch"}`},
		{"another account than signed", "43", valid, `{"error":"cluster_account_mismatch"}`},
		{"no origin", "42", `{"account":"42","action":23,"resourceType":3,"resourceId":"9"}`, `{"error":"cluster_event_invalid"}`},
		{"not json", "42", `nope`, `{"error":"cluster_event_invalid"}`},
	} {
		if code, body := send(tc.account, tc.body, nil); code != http.StatusBadRequest || body != tc.want {
			t.Errorf("%s = %d %s", tc.name, code, body)
		}
	}
	if code, _ := send("42", valid, func(h http.Header) { h.Del(clusterauth.HeaderSignature) }); code != http.StatusUnauthorized {
		t.Errorf("unsigned = %d", code)
	}
	if code, _ := send("42", valid, func(h http.Header) {
		h.Set(clusterauth.HeaderSignature, "v1="+strings.Repeat("0", 64))
	}); code != http.StatusUnauthorized {
		t.Errorf("badly signed = %d", code)
	}
	if code, _ := send("42", valid, func(h http.Header) { h.Set(clusterauth.HeaderProtocol, "2") }); code != http.StatusBadRequest {
		t.Errorf("another protocol = %d", code)
	}
	if len(got) != 1 {
		t.Errorf("a refused call applied: %+v", got)
	}
	if len(refused) != 3 {
		t.Errorf("refusals counted %v", refused)
	}
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
)

func TestFromHTTPBodyToSecretValueRequest(t *testing.T) {
	if v := FromHTTPBodyToSecretValueRequest([]byte(`{"name":"A","value":"v"}`)); v == nil || v.Name != "A" || v.Value != "v" {
		t.Fatalf("got %+v", v)
	}
	if v := FromHTTPBodyToSecretValueRequest([]byte(`{`)); v != nil {
		t.Fatalf("a bad body = %+v, want nil", v)
	}
}

func TestSecretResponsesCarryNoValue(t *testing.T) {
	at := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	uses := []entity.SecretUse{{Kind: entity.SecretUseHookRegistration, ID: 9, Name: "CI"}}
	s := entity.Secret{ID: 5, Name: "GH_SECRET", UsedBy: uses, CreatedAt: at, UpdatedAt: at}
	use := `{"kind":"hookRegistration","id":"` + monoflake.ID(9).String() + `","name":"CI"}`
	one := `{"id":"` + monoflake.ID(5).String() + `","name":"GH_SECRET","usedBy":[` + use + `],"createdAt":"2026-12-08T12:00:00Z","updatedAt":"2026-12-08T12:00:00Z"}`
	if got := string(FromSecretEntityToHTTPResponse(s)); got != one {
		t.Errorf("one = %s", got)
	}
	if got := string(FromSecretEntitiesToHTTPResponse([]entity.Secret{s})); got != `{"secrets":[`+one+`]}` {
		t.Errorf("list = %s", got)
	}
	if got := string(FromSecretEntitiesToHTTPResponse(nil)); got != `{"secrets":[]}` {
		t.Errorf("empty list = %s", got)
	}
	r := entity.SecretRequest{Name: "GH_SECRET", Message: "for CI", WorkspaceID: 1, TaskID: 2, ExpiresAt: at, Exists: true, UsedBy: uses}
	ws, task := monoflake.ID(1).String(), monoflake.ID(2).String()
	if got := string(FromSecretRequestEntityToHTTPResponse(r)); got != `{"name":"GH_SECRET","message":"for CI","workspaceId":"`+ws+`","taskId":"`+task+`","expiresAt":"2026-12-08T12:00:00Z","exists":true,"usedBy":[`+use+`]}` {
		t.Errorf("request = %s", got)
	}
	if got := string(FromSecretRequestAnswerToHTTPResponse(r, true)); got != `{"name":"GH_SECRET","agentWaiting":true,"workspaceId":"`+ws+`","taskId":"`+task+`"}` {
		t.Errorf("answer = %s", got)
	}
}

func TestFromErrorToHTTPResponse_ASecretRefusal(t *testing.T) {
	for kind, want := range map[entity.SecretErrorKind]int{
		entity.SecretInvalid:  http.StatusUnprocessableEntity,
		entity.SecretLimit:    http.StatusUnprocessableEntity,
		entity.SecretConflict: http.StatusConflict,
	} {
		body, status := FromErrorToHTTPResponse(&entity.SecretError{Kind: kind, Message: "said why"})
		if status != want || !strings.Contains(string(body), "said why") {
			t.Errorf("kind %v answered %d %s, want %d", kind, status, body, want)
		}
	}
}

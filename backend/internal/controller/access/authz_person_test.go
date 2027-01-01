// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package access

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
)

type stillThere struct{ auth.Authenticator }

func (stillThere) Identify(_ context.Context, who auth.Identity) (auth.Identity, error) {
	return who, nil
}

// A no to an open connection is audited as the person's, naming the account.
func TestARefusalOnAnotherAccountIsAuditedAsThePersons(t *testing.T) {
	audit.ResetRefusalLimits()
	old := zlog.Logger
	var logged bytes.Buffer
	zlog.Logger = zerolog.New(&logged)
	t.Cleanup(func() { zlog.Logger = old })
	person, account := monoflake.ID(5).String(), monoflake.ID(9).String()
	checker := authz.New(&addon.Authz{Check: func(context.Context, addon.AuthzRequest) (bool, error) { return false, nil }}, 0)
	recheck := AsPerson(checker, stillThere{}, httptest.NewRequest(http.MethodGet, "/", nil),
		auth.Identity{PersonID: person, Account: account}, "scope", []authz.Object{{}})

	if err := recheck(t.Context()); !errors.Is(err, authz.ErrForbidden) {
		t.Fatalf("a no: %v", err)
	}
	if !strings.Contains(logged.String(), `"user_id":"`+person+`","account_id":"`+account+`"`) {
		t.Errorf("logged %s, want the person and the account", logged.String())
	}
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hook

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// A refused request to a hook URL is audited with why; the service that sent
// it is told nothing. An accepted one is audited as a success
// (TestAudit_AcceptedHookRequest).
func TestReceiveAuditsEveryRefusal(t *testing.T) {
	old := log.Logger
	t.Cleanup(func() { log.Logger = old })
	var buf bytes.Buffer
	log.Logger = zerolog.New(&buf)
	var seen bytes.Buffer
	lines := func() []map[string]any {
		seen.Write(buf.Bytes())
		var out []map[string]any
		sc := bufio.NewScanner(bytes.NewReader(buf.Bytes()))
		for sc.Scan() {
			var l map[string]any
			if json.Unmarshal(sc.Bytes(), &l) == nil && l["audit"] == float64(1) {
				out = append(out, l)
			}
		}
		buf.Reset()
		return out
	}

	ctx := context.Background()
	f := qSetup(t)
	f.receive(t)
	if got := lines(); len(got) != 1 || got[0]["outcome"] != "success" {
		t.Errorf("an accepted request was audited as %v, want one success", got)
	}

	unknown := f.incoming(f.token)
	unknown.RegistrationID = 999
	_, _ = f.c.Receive(ctx, unknown)
	_, _ = f.c.Receive(ctx, f.incoming("wrongtkn"))
	for range maxTokenFailures {
		_, _ = f.c.Receive(ctx, f.incoming("wrongtkn"))
	}
	got := lines()
	want := []struct{ reason, registration, user string }{
		{"unknown_registration", monoflake.ID(999).String(), ""},
		{"invalid_token", monoflake.ID(f.reg.ID).String(), monoflake.ID(user).String()},
	}
	if len(got) < len(want)+1 {
		t.Fatalf("%d audit lines: %v", len(got), got)
	}
	for i, w := range want {
		l := got[i]
		if l["action"] != "account.hook.request.receive" || l["outcome"] != "failure" || l["actor"] != "service" || l["request_source"] != "webhook" ||
			l["reason"] != w.reason || l["registration_id"] != w.registration || l["ip"] != "203.0.113.9" {
			t.Errorf("line %d = %v, want %s for %s", i, l, w.reason, w.registration)
		}
		if w.user != "" && l["user_id"] != w.user {
			t.Errorf("line %d names user %v, want the hook's owner %s", i, l["user_id"], w.user)
		}
	}
	if last := got[len(got)-1]; last["reason"] != "rate_limited" {
		t.Errorf("the throttled try = %v", last)
	}
	if bytes.Contains(seen.Bytes(), []byte("wrongtkn")) || seen.Len() == 0 {
		t.Error("the token sent reached the log")
	}
}

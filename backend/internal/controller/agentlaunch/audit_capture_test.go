// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
)

// auditLog captures the audit lines written while a test runs.
type auditLog struct{ buf bytes.Buffer }

func auditCapture(t *testing.T) *auditLog {
	t.Helper()
	l := &auditLog{}
	old := log.Logger
	log.Logger = zerolog.New(&l.buf)
	t.Cleanup(func() { log.Logger = old })
	return l
}

// only checks the one audit line written since the last check: a success of
// action a carrying every field of want, nil for a field it must not carry.
func (l *auditLog) only(t *testing.T, a audit.Action, want map[string]any) {
	t.Helper()
	var lines []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(l.buf.Bytes()))
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) == nil && m["audit"] == float64(1) {
			lines = append(lines, m)
		}
	}
	l.buf.Reset()
	if len(lines) != 1 {
		t.Fatalf("wrote %d audit lines, want one %s: %v", len(lines), a, lines)
	}
	got := lines[0]
	if got["action"] != string(a) || got["outcome"] != "success" {
		t.Errorf("wrote %v, want a %s success", got, a)
	}
	for k, v := range want {
		if fmt.Sprint(got[k]) != fmt.Sprint(v) {
			t.Errorf("%s: %s is %v, want %v", a, k, got[k], v)
		}
	}
}

// none checks that no audit line was written since the last check.
func (l *auditLog) none(t *testing.T) {
	t.Helper()
	if bytes.Contains(l.buf.Bytes(), []byte(`"audit":1`)) {
		t.Errorf("wrote an audit line: %s", l.buf.String())
	}
	l.buf.Reset()
}

// auditCtx is a request by actor from source, for the account userID.
func auditCtx(actor, source, userID string) context.Context {
	return audit.ContextWithClient(context.Background(), audit.Client{Actor: actor, RequestSource: source, UserID: userID, IP: "203.0.113.7"})
}

// auditBy is what auditCtx's client writes on a line, with more.
func auditBy(actor, source, userID string, more map[string]any) map[string]any {
	out := map[string]any{"actor": actor, "request_source": source, "user_id": userID, "ip": "203.0.113.7"}
	for k, v := range more {
		out[k] = v
	}
	return out
}

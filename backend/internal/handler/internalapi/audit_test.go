// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package internalapi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

// A release is audited as the proxy's, with the account and what was ended;
// a refused one never reached the release and writes nothing.
func TestAReleaseIsAudited(t *testing.T) {
	old := zlog.Logger
	t.Cleanup(func() { zlog.Logger = old })
	var buf bytes.Buffer
	zlog.Logger = zerolog.New(&buf)
	lines := func() []map[string]any {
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

	app, auth, _ := releaseApp(t)
	if code, _ := postRelease(t, app, auth, "/internal/v1/accounts/42/release", "43"); code != http.StatusBadRequest {
		t.Fatalf("mismatch = %d", code)
	}
	if got := lines(); len(got) != 0 {
		t.Errorf("a refused release wrote %v", got)
	}

	if code, _ := postRelease(t, app, auth, "/internal/v1/accounts/482467435371298817/release", "482467435371298817"); code != http.StatusOK {
		t.Fatalf("release = %d", code)
	}
	got := lines()
	if len(got) != 1 {
		t.Fatalf("lines %v", got)
	}
	want := map[string]any{"action": "cluster.account_release", "outcome": "success", "actor": "service", "request_source": "internal",
		"user_id": monoflake.ID(482467435371298817).String(), "acp_links": float64(2), "mcp_servers": float64(1)}
	for k, v := range want {
		if got[0][k] != v {
			t.Errorf("%s = %v, want %v", k, got[0][k], v)
		}
	}
	if ip, _ := got[0]["ip"].(string); ip == "" {
		t.Errorf("no ip: %v", got[0])
	}
}

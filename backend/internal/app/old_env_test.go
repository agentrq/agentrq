// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bytes"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

// A var set under its old name is named with its new one, never its value.
func TestWarnOldEnv(t *testing.T) {
	for val, want := range map[string]int{"": 0, testTokenKey: 1} {
		t.Setenv(oldKeyEnv, val)
		var buf bytes.Buffer
		old := zlog.Logger
		zlog.Logger = zerolog.New(&buf)
		warnOldEnv()
		zlog.Logger = old
		got := buf.String()
		if strings.Count(got, "\n") != want || strings.Contains(got, testTokenKey) || want == 1 && !strings.Contains(got, oldKeyEnv+" was renamed to "+newKeyEnv) {
			t.Errorf("old name set to %q: logged %q", val, got)
		}
	}
}

// The shipped config reads a renamed env var under both names; one it doesn't
// read would be ignored without a word.
func TestTheShippedConfigReadsRenamedEnv(t *testing.T) {
	for _, name := range []string{"AGENTRQ_NODE_ID", "MONOFLAKE_NODE"} {
		t.Run(name, func(t *testing.T) {
			setConfigEnv(t)
			t.Setenv("AGENTRQ_NODE_ID", "")
			t.Setenv("MONOFLAKE_NODE", "")
			t.Setenv(name, "42")
			var idgen struct{ Node string }
			if err := bundledConfig(t).Populate("idgen", &idgen); err != nil || idgen.Node != "42" {
				t.Fatalf("idgen.node = %q (%v), want 42", idgen.Node, err)
			}
		})
	}
}

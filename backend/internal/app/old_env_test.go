// Copyright 2027 Contextual, Inc. https://agentrq.com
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

// A var set under its old name is named with its new one, never its value. The
// encryption key's old name is taken without a word.
func TestWarnOldEnv(t *testing.T) {
	for _, tc := range []struct {
		name, val, want string
	}{
		{"MONOFLAKE_NODE", "", ""},
		{"MONOFLAKE_NODE", "4711", "MONOFLAKE_NODE was renamed to AGENTRQ_NODE_ID"},
		{oldKeyEnv, testTokenKey, ""},
	} {
		t.Run(tc.name+"="+tc.val, func(t *testing.T) {
			t.Setenv(tc.name, tc.val)
			var buf bytes.Buffer
			old := zlog.Logger
			zlog.Logger = zerolog.New(&buf)
			warnOldEnv()
			zlog.Logger = old
			got := buf.String()
			if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) || tc.val != "" && strings.Contains(got, tc.val) {
				t.Errorf("logged %q", got)
			}
		})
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

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package security

import (
	"strings"
	"testing"
)

func TestNewsToken(t *testing.T) {
	token := NewsToken("secret", 42)
	if id, ok := NewsAccount("secret", token); !ok || id != 42 {
		t.Fatal(id, ok)
	}
	// Safe in a link as it is.
	if strings.ContainsAny(token, "+/=&?# ") {
		t.Fatal(token)
	}
	_, signature, _ := strings.Cut(token, ".")
	other, _, _ := strings.Cut(NewsToken("secret", 43), ".")
	for _, bad := range []string{"", ".", "x", other + "." + signature, token + "x", NewsToken("other", 42), NewsToken("secret", 0)} {
		if id, ok := NewsAccount("secret", bad); ok {
			t.Errorf("%q is taken as %d", bad, id)
		}
	}
}

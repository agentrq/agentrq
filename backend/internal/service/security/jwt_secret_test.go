// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package security

import (
	"strings"
	"testing"
)

func TestUsableJWTSecret(t *testing.T) {
	want := map[string]bool{
		"": false, " \t\n": false, "change-me": false, "...": false,
		"agentrq-secret-of-my-own":            true,
		"q0Zl3m1yR7u0b0o3pB2x8mJ5c6Vt9wXk4aE": true,
	}
	for _, secret := range publishedJWTSecrets {
		if secret != strings.ToLower(secret) {
			t.Errorf("%q is not in lower case, so it matches nothing", secret)
		}
		want[secret], want[strings.ToUpper(secret)], want[" "+secret+"\n"] = false, false, false
	}
	for secret, want := range want {
		if got := UsableJWTSecret(secret); got != want {
			t.Errorf("UsableJWTSecret(%q) = %v, want %v", secret, got, want)
		}
	}
}

// It is kept in the database, so without the key no guess at a secret can be
// checked against it.
func TestSecretFingerprint(t *testing.T) {
	a := SecretFingerprint("key-1", "own-1")
	if len(a) != 24 || a != SecretFingerprint("key-1", "own-1") {
		t.Errorf("fingerprint: %q", a)
	}
	for _, other := range []string{SecretFingerprint("key-1", "own-2"), SecretFingerprint("key-2", "own-1"), SecretFingerprint("own-1", "key-1")} {
		if other == a {
			t.Errorf("the same fingerprint for another key or secret: %q", a)
		}
	}
	// Its first 8 characters are the encryption key's alone.
	if same := SecretFingerprint("key-1", "own-2"); same[:8] != a[:8] {
		t.Errorf("one key, %q and %q", a, same)
	}
	if other := SecretFingerprint("key-2", "own-1"); other[:8] == a[:8] {
		t.Errorf("two keys, %q and %q", a, other)
	}
}

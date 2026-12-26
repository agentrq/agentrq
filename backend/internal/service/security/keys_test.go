// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package security

import "testing"

const (
	currentKey = "a-key-the-server-is-moving-to-ab"
	otherKey   = "a-key-the-server-is-moving-off-a"
)

func TestKeys(t *testing.T) {
	both := Keys{Current: currentKey, Other: otherKey}
	val, nonce, err := both.Encrypt("secret")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Decrypt(val, currentKey, nonce); err != nil || got != "secret" {
		t.Errorf("written with the current key: %q, %v", got, err)
	}
	old, oldNonce, err := Encrypt("older", otherKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		keys       Keys
		val, nonce string
		want       string
		fails      bool
	}{
		{"current", both, val, nonce, "secret", false},
		{"other", both, old, oldNonce, "older", false},
		{"no other", Keys{Current: currentKey}, old, oldNonce, "", true},
		{"neither", Keys{Current: otherKey, Other: "0123456789abcdef0123456789abcdef"}, val, nonce, "", true},
		{"a bad other", Keys{Current: otherKey, Other: "short"}, val, nonce, "", true},
	} {
		got, err := tc.keys.Decrypt(tc.val, tc.nonce)
		if got != tc.want || (err != nil) != tc.fails {
			t.Errorf("%s: %q, %v", tc.name, got, err)
		}
	}
}

func TestIsPublishedKey(t *testing.T) {
	for _, key := range publishedKeys {
		if len(key) != 32 {
			t.Errorf("%q could not be a key", key)
		}
		if !IsPublishedKey(key) {
			t.Errorf("%q", key)
		}
	}
	if IsPublishedKey(currentKey) {
		t.Error("a key of one's own")
	}
}

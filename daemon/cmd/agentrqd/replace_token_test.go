// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"testing"

	"github.com/agentrq/agentrq/daemon/internal/secret"
)

// A renewed token takes the place of the one it renews, never that of a later
// enrolment.
func TestReplaceToken(t *testing.T) {
	tokens, err := secret.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := replaceToken(tokens, "p", "first", "second"); err == nil {
		t.Error("stored for a profile that holds none")
	}
	if err := tokens.Set("p", "first"); err != nil {
		t.Fatal(err)
	}
	if err := replaceToken(tokens, "p", "first", "second"); err != nil {
		t.Fatal(err)
	}
	if err := replaceToken(tokens, "p", "first", "third"); err == nil {
		t.Error("replaced a token that was no longer this one")
	}
	if held, err := tokens.Get("p"); err != nil || held != "second" {
		t.Errorf("holds %q, %v", held, err)
	}
}

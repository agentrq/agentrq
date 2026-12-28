// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/link"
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

// failingStore fails each Set the test names, keeping what it was given where
// the failure came after the write.
type failingStore struct {
	held    string
	fails   map[string]error
	written bool
}

func (s *failingStore) Get(string) (string, error) { return s.held, nil }
func (s *failingStore) Set(_, token string) error {
	if s.fails[token] == nil || s.written {
		s.held = token
	}
	return s.fails[token]
}
func (s *failingStore) Delete(string) error { return nil }
func (s *failingStore) Describe() string    { return "a test" }

// A token not safely stored is a failure that leaves the old one stored. Where
// that cannot be told, the server must not give the new one up.
func TestReplaceTokenThatCannotBeStored(t *testing.T) {
	full := errors.New("no space left")
	for name, tc := range map[string]struct {
		store   *failingStore
		unknown bool
		holds   string
	}{
		"not written":                       {&failingStore{fails: map[string]error{"new": full}}, false, "old"},
		"written, not synced, old put back": {&failingStore{written: true, fails: map[string]error{"new": full}}, false, "old"},
		"old put back, not synced":          {&failingStore{written: true, fails: map[string]error{"new": full, "old": full}}, false, "old"},
		"old cannot be put back":            {&failingStore{fails: map[string]error{"new": full, "old": full}, written: false}, false, "old"},
	} {
		tc.store.held = "old"
		err := replaceToken(tc.store, "p", "old", "new")
		if !errors.Is(err, full) || errors.Is(err, link.ErrKeptUnknown) != tc.unknown || tc.store.held != tc.holds {
			t.Errorf("%s: %v, holds %q", name, err, tc.store.held)
		}
	}
	// The new one stays stored: which is, is not known.
	stuck := &stuckStore{held: "old"}
	if err := replaceToken(stuck, "p", "old", "new"); !errors.Is(err, link.ErrKeptUnknown) || stuck.held != "new" {
		t.Errorf("stuck: %v, holds %q", err, stuck.held)
	}
}

// stuckStore writes the first token it is given and nothing after it.
type stuckStore struct {
	held string
	sets int
}

func (s *stuckStore) Get(string) (string, error) { return s.held, nil }
func (s *stuckStore) Set(_, token string) error {
	s.sets++
	if s.sets == 1 {
		s.held = token
	}
	return errors.New("input/output error")
}
func (s *stuckStore) Delete(string) error { return nil }
func (s *stuckStore) Describe() string    { return "a test" }

// One command writes the folder's tokens at a time.
func TestLockState(t *testing.T) {
	dir := t.TempDir()
	tokens, err := secret.NewFileStore(filepath.Join(dir, "tokens"))
	if err != nil {
		t.Fatal(err)
	}
	if err := tokens.Set("p", "first"); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockState(dir)
	if err != nil {
		t.Fatal(err)
	}
	kept := make(chan error, 1)
	go func() { kept <- keepToken(&store{dir: dir, tokens: tokens}, "p", "first", "renewed") }()
	select {
	case err := <-kept:
		t.Fatalf("wrote while another held the folder: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	// The one holding it enrolled the profile again: what was renewed is gone.
	if err := tokens.Set("p", "enrolled"); err != nil {
		t.Fatal(err)
	}
	unlock()
	if err := <-kept; !errors.Is(err, link.ErrKeptUnknown) {
		t.Errorf("after it: %v", err)
	}
	if held, err := tokens.Get("p"); err != nil || held != "enrolled" {
		t.Errorf("holds %q, %v", held, err)
	}
	file := filepath.Join(dir, "a file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := lockState(filepath.Join(file, "under it")); err == nil {
		t.Error("locked a folder that cannot be made")
	}
}

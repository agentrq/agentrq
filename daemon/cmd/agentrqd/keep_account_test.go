// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/agentrq/agentrq/daemon/internal/config"
)

// The account a machine was moved to is stored beside what the profile has. One
// enrolled again meanwhile is that enrolment's.
func TestKeepAccount(t *testing.T) {
	dir := t.TempDir()
	st := &store{dir: dir, path: filepath.Join(dir, "config.json")}
	p := config.Profile{ID: "p", Label: "Home", ServerURL: "https://a.example", MachineID: "m1", UserID: "u1"}
	if err := st.save(config.File{Profiles: []config.Profile{p, {ID: "q", Label: "Other", UserID: "u1"}}}); err != nil {
		t.Fatal(err)
	}
	stored := func() config.File {
		t.Helper()
		f, err := st.load()
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	if err := keepAccount(st, p, "u2"); err != nil {
		t.Fatal(err)
	}
	want := p
	want.UserID = "u2"
	if f := stored(); f.Profiles[0] != want || f.Profiles[1].UserID != "u1" {
		t.Errorf("stored %+v", f.Profiles)
	}
	other := p
	other.MachineID = "m0"
	if err := keepAccount(st, other, "u3"); !errors.Is(err, errEnrolledAgain) {
		t.Errorf("a profile enrolled again: %v", err)
	}
	if err := keepAccount(st, config.Profile{ID: "gone"}, "u3"); !errors.Is(err, config.ErrNoProfile) {
		t.Errorf("a profile that is gone: %v", err)
	}
	if stored().Profiles[0] != want {
		t.Error("a refused one was stored")
	}
	if err := os.WriteFile(st.path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := keepAccount(st, p, "u3"); err == nil {
		t.Error("stored over a file that cannot be read")
	}
	if err := keepAccount(&store{dir: filepath.Join(st.path, "under it")}, p, "u3"); err == nil {
		t.Error("stored in a folder that cannot be made")
	}
}

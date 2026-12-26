// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package rekey

import (
	"context"
	"errors"
	"regexp"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/sealed"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

// devDatabase answers Read with its tables and settings.
type devDatabase struct {
	sealed.Repository
	sealed.Tx
	tables   []string
	settings []sealed.Row
	err      error
}

func (d devDatabase) Read(_ context.Context, fn func(sealed.Tx) error) error { return fn(d) }
func (d devDatabase) Tables() ([]string, error)                              { return d.tables, d.err }
func (d devDatabase) Rows(sealed.Column) ([]sealed.Row, error)               { return d.settings, nil }

func TestDevKey(t *testing.T) {
	const kept = "a-key-kept-from-an-earlier-run-x"
	value, nonce, err := security.Encrypt("{}", kept)
	if err != nil {
		t.Fatal(err)
	}
	config := model.AppConfiguration{}.TableName()
	migrated := []string{config, "users"}
	stored := []sealed.Row{{Value: value, Nonce: nonce}}
	boom := errors.New("boom")
	for name, c := range map[string]struct {
		db     devDatabase
		unused bool
		err    error
		kept   string
		want   string // "new" is a key of its own
		fails  bool
	}{
		"no tables":                      {want: "new"},
		"no tables, a key kept":          {kept: kept, want: kept},
		"migrated, never started":        {db: devDatabase{tables: migrated}, unused: true, want: "new"},
		"never started, a key kept":      {db: devDatabase{tables: migrated}, unused: true, kept: kept, want: kept},
		"its own settings":               {db: devDatabase{tables: migrated, settings: stored}, kept: kept, want: kept},
		"settings under another key":     {db: devDatabase{tables: migrated, settings: stored}, kept: "another-key-than-the-one-kept-xx"},
		"settings and no key kept":       {db: devDatabase{tables: migrated, settings: stored}},
		"accounts and no settings":       {db: devDatabase{tables: migrated}, kept: kept},
		"from before the config":         {db: devDatabase{tables: []string{"users"}}, unused: true, kept: kept},
		"the tables cannot be read":      {db: devDatabase{err: boom}, fails: true},
		"whether it ran cannot be found": {db: devDatabase{tables: migrated}, err: boom, fails: true},
		"an error beside a yes":          {db: devDatabase{tables: migrated}, unused: false, err: boom, kept: kept, fails: true},
	} {
		unused := func(context.Context) (bool, error) { return c.unused, c.err }
		got, err := DevKey(context.Background(), c.db, unused, c.kept)
		if (err != nil) != c.fails {
			t.Errorf("%s: %v", name, err)
		}
		if c.want == "new" {
			if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(got) || got == kept {
				t.Errorf("%s: no new key, %d characters", name, len(got))
			}
		} else if got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

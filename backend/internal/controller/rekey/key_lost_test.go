// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package rekey

import (
	"context"
	"errors"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/repository/sealed"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

// startDatabase answers with whether a config is stored, and the Slack tokens.
type startDatabase struct {
	sealed.Repository
	sealed.Tx
	stored            bool
	links             []sealed.Row
	holdsErr, readErr error
}

func (d startDatabase) Holds(context.Context) (bool, error)                    { return d.stored, d.holdsErr }
func (d startDatabase) Read(_ context.Context, fn func(sealed.Tx) error) error { return fn(d) }
func (d startDatabase) Rows(c sealed.Column) ([]sealed.Row, error) {
	if c.Table != "slack_workspace_links" {
		return nil, d.readErr
	}
	return d.links, d.readErr
}

func TestCheckKeyLost(t *testing.T) {
	link := func(key string) sealed.Row {
		value, nonce, err := security.Encrypt("token", key)
		if err != nil {
			t.Fatal(err)
		}
		return sealed.Row{Key: []any{int64(1)}, Value: value, Nonce: nonce}
	}
	own, builtIn := link(newKey(t)), link(security.BuiltInKey)
	boom := errors.New("boom")
	for name, c := range map[string]struct {
		db   startDatabase
		want error
	}{
		"nothing sealed":               {startDatabase{}, nil},
		"a link with no token":         {startDatabase{links: []sealed.Row{{Key: []any{int64(1)}}}}, nil},
		"all under the built-in key":   {startDatabase{links: []sealed.Row{builtIn}}, nil},
		"one of them damaged":          {startDatabase{links: []sealed.Row{builtIn, own}}, nil},
		"all under a key of its own":   {startDatabase{links: []sealed.Row{own}}, ErrKeyLost},
		"the config says so itself":    {startDatabase{links: []sealed.Row{own}, stored: true}, nil},
		"whether it has one fails":     {startDatabase{holdsErr: boom}, boom},
		"what is sealed can't be read": {startDatabase{readErr: boom}, boom},
	} {
		if err := CheckKeyLost(context.Background(), c.db); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

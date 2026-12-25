// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accountids

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

type records struct {
	resets []model.AccountIDReset
	err    error
}

func (r records) ListAccountIDResets(_ context.Context, since time.Time) ([]model.AccountIDReset, error) {
	if !since.IsZero() {
		return nil, errors.New("asked for part of the record")
	}
	return r.resets, r.err
}

func TestOnlyARecordedIDIsMapped(t *testing.T) {
	const old = int64(482467435371298817)
	b62 := func(id int64) string { return monoflake.ID(id).String() }
	ids, err := Load(context.Background(), records{resets: []model.AccountIDReset{{OldID: old, NewID: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]int64{old: 1, 1: 1, old + 1: old + 1, 0: 0, -old: -old} {
		if got := ids.Current(id); got != want {
			t.Errorf("Current(%d) = %d, want %d", id, got, want)
		}
	}
	// A made-up subject, one that only decodes to the former id included,
	// stays what it is.
	for id, want := range map[string]string{b62(old): b62(1), b62(1): b62(1), b62(old + 1): b62(old + 1), "": "", "0" + b62(old): "0" + b62(old), "482467435371298817": "482467435371298817"} {
		if got := ids.CurrentBase62(id); got != want {
			t.Errorf("CurrentBase62(%q) = %q, want %q", id, got, want)
		}
	}
	if got := ids.Former(1); !slices.Equal(got, []int64{old}) || len(ids.Former(old)) != 0 {
		t.Errorf("Former(1) = %v, Former(old) = %v", got, ids.Former(old))
	}
	if got := ids.All(); !slices.Equal(got, []entity.FormerAccount{{Former: old, Account: 1}}) {
		t.Errorf("All() = %+v", got)
	}
}

func TestARecordThatCannotBeReadIsAnError(t *testing.T) {
	down := errors.New("the database is down")
	if _, err := Load(context.Background(), records{err: down}); !errors.Is(err, down) {
		t.Errorf("err = %v", err)
	}
}

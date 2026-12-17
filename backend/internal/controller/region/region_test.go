// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package region

import (
	"context"
	"errors"
	"reflect"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/region"
)

type store struct {
	recorded                       string
	accounts                       bool
	readErr, recordErr, accountErr error
	calls                          int
}

func (s *store) Recorded(context.Context) (string, error) { s.calls++; return s.recorded, s.readErr }
func (s *store) HasAccounts(context.Context) (bool, error) {
	s.calls++
	return s.accounts, s.accountErr
}
func (s *store) Record(_ context.Context, id string) error {
	s.calls++
	if s.recordErr == nil {
		s.recorded = id
	}
	return s.recordErr
}

func in(current string) region.Config {
	return region.Config{Current: current, List: []region.Region{{ID: "us", Name: "United States"}, {ID: "eu", Name: "Europe"}}}
}

// With no regions nothing is read, written or told, whatever AGENTRQ_REGION is.
func TestWithoutRegionsNothingHappens(t *testing.T) {
	for _, current := range []string{"", "ap"} {
		s := &store{recorded: "us", accounts: true}
		c := New(s)
		if err := c.Start(context.Background(), region.Config{Current: current}); err != nil {
			t.Fatal(err)
		}
		if got := c.Regions(); s.calls != 0 || got.Current != "" || len(got.List) != 0 {
			t.Fatalf("%q: %d calls, %+v", current, s.calls, got)
		}
	}
}

func TestStart(t *testing.T) {
	failing := errors.New("db down")
	for name, tc := range map[string]struct {
		store    store
		config   region.Config
		want     error
		recorded string
	}{
		"the first start":                    {store{}, in("us"), nil, "us"},
		"accounts older than the regions":    {store{accounts: true}, in("us"), nil, "us"},
		"the same region":                    {store{recorded: "us", accounts: true}, in("us"), nil, "us"},
		"another region, no accounts":        {store{recorded: "us"}, in("eu"), nil, "eu"},
		"another region, with accounts":      {store{recorded: "us", accounts: true}, in("eu"), ErrChanged, "us"},
		"a list without the own region":      {store{}, in("ap"), region.ErrNotListed, ""},
		"the recorded region cannot be read": {store{readErr: failing}, in("us"), failing, ""},
		"the accounts cannot be read":        {store{recorded: "us", accountErr: failing}, in("eu"), failing, "us"},
		"the region cannot be recorded":      {store{recordErr: failing}, in("us"), failing, ""},
	} {
		t.Run(name, func(t *testing.T) {
			c := New(&tc.store)
			err := c.Start(context.Background(), tc.config)
			if err == nil {
				err = c.Record(context.Background())
			}
			if !errors.Is(err, tc.want) || tc.store.recorded != tc.recorded {
				t.Fatalf("Start = %v, recorded %q; want %v, %q", err, tc.store.recorded, tc.want, tc.recorded)
			}
			want := entity.Regions{}
			if tc.want == nil || tc.store.recordErr != nil {
				want = entity.Regions{Current: tc.config.Current, List: []entity.Region{{ID: "us", Name: "United States"}, {ID: "eu", Name: "Europe"}}}
			}
			if got := c.Regions(); !reflect.DeepEqual(got, want) {
				t.Errorf("Regions = %+v, want %+v", got, want)
			}
		})
	}
}

// A server with no regions forgets the one it was in while nobody has an
// account: those who sign up from then on never belonged to it.
func TestRecordWithoutRegions(t *testing.T) {
	failing := errors.New("db down")
	for name, tc := range map[string]struct {
		store    store
		want     error
		recorded string
	}{
		"never in one":                       {store{}, nil, ""},
		"no accounts":                        {store{recorded: "us"}, nil, ""},
		"accounts keep theirs":               {store{recorded: "us", accounts: true}, nil, "us"},
		"the recorded region cannot be read": {store{recorded: "us", readErr: failing}, failing, "us"},
		"the accounts cannot be read":        {store{recorded: "us", accountErr: failing}, failing, "us"},
	} {
		t.Run(name, func(t *testing.T) {
			c := New(&tc.store)
			if err := c.Start(context.Background(), region.Config{Current: "eu"}); err != nil {
				t.Fatal(err)
			}
			if err := c.Record(context.Background()); !errors.Is(err, tc.want) || tc.store.recorded != tc.recorded {
				t.Fatalf("Record = %v, recorded %q; want %v, %q", err, tc.store.recorded, tc.want, tc.recorded)
			}
		})
	}
}

// Starting checks, and leaves recording to once the server listens.
func TestStartRecordsNothing(t *testing.T) {
	s := &store{}
	if err := New(s).Start(context.Background(), in("us")); err != nil || s.recorded != "" {
		t.Fatalf("Start = %v, recorded %q", err, s.recorded)
	}
}

// A save is checked like a start, and records nothing.
func TestCheckRecordsNothing(t *testing.T) {
	s := &store{}
	if err := New(s).Check(context.Background(), in("us")); err != nil || s.recorded != "" {
		t.Fatalf("Check = %v, recorded %q", err, s.recorded)
	}
}

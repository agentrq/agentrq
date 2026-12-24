// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package deletedaccounts

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

var (
	errDown = errors.New("database unavailable")
	now     = time.Date(2027, 12, 24, 10, 0, 0, 0, time.FixedZone("local", 3*3600))
)

// fakeRepo holds when each account was deleted.
type fakeRepo struct {
	mu        sync.Mutex
	deletedAt map[int64]time.Time
	fail      map[string]error
	purged    []int64
	// uncleared are the accounts whose data is still there.
	uncleared []int64
	// goneFirst is an account another instance purges between the list and
	// the purge.
	goneFirst int64
}

func (r *fakeRepo) list(keep func(time.Time) bool) []int64 {
	ids := []int64{}
	for id, at := range r.deletedAt {
		if keep(at) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func (r *fakeRepo) ListAccountsDeletedSince(_ context.Context, since time.Time) ([]int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.list(func(at time.Time) bool { return !at.Before(since) }), r.fail["since"]
}

func (r *fakeRepo) ListAccountsToClear(_ context.Context, since time.Time) ([]int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append(r.list(func(at time.Time) bool { return !at.Before(since) }), r.uncleared...), r.fail["clear"]
}

func (r *fakeRepo) ListAccountsDeletedBefore(_ context.Context, before time.Time) ([]int64, error) {
	return r.list(func(at time.Time) bool { return !at.After(before) }), r.fail["before"]
}

func (r *fakeRepo) PurgeDeletedAccount(_ context.Context, id int64, before time.Time) (bool, error) {
	if err := r.fail["purge"]; err != nil && id == 1 {
		return false, err
	}
	if id == r.goneFirst || r.deletedAt[id].After(before) {
		return false, nil
	}
	r.purged = append(r.purged, id)
	return true, nil
}

// set records a deletion, and what listing them answers from then on.
func (r *fakeRepo) set(id int64, at time.Time, fail error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deletedAt[id] = at
	r.fail = map[string]error{"since": fail}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func captureLog(t *testing.T) *syncBuffer {
	t.Helper()
	buf, old := &syncBuffer{}, zlog.Logger
	zlog.Logger = zerolog.New(buf)
	t.Cleanup(func() { zlog.Logger = old })
	return buf
}

func ago(d time.Duration) time.Time { return now.Add(-d) }

const day = 24 * time.Hour

func newTest(r *fakeRepo) Controller {
	return New(Params{Repository: r, Retention: 365 * day, Now: func() time.Time { return now }})
}

func TestParseRetention(t *testing.T) {
	for in, want := range map[string]time.Duration{"": 365 * day, "1y": 365 * day, "7y": 7 * 365 * day, "90d": 90 * day, "30d": 30 * day, "720h": 30 * day} {
		if got, err := ParseRetention(in); err != nil || got != want {
			t.Errorf("ParseRetention(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"29d", "0d", "-1y", "1w", "soon", "293y", "12"} {
		if _, err := ParseRetention(in); !errors.Is(err, ErrRetention) || !strings.HasPrefix(err.Error(), "account.deletedRetention: ") {
			t.Errorf("ParseRetention(%q) = %v, want it refused by name", in, err)
		}
	}
}

func TestHas(t *testing.T) {
	r := &fakeRepo{deletedAt: map[int64]time.Time{1: ago(day), 2: ago(30 * day), 3: ago(31 * day)}}
	c := newTest(r)
	if c.Has(key(1)) {
		t.Error("known before it was loaded")
	}
	if err := c.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	// 3's tokens have all run out.
	for id, want := range map[int64]bool{1: true, 2: true, 3: false, 4: false} {
		if got := c.Has(key(id)); got != want {
			t.Errorf("Has(%d) = %v, want %v", id, got, want)
		}
	}
	c.Add(4)
	r.fail = map[string]error{"since": errDown}
	if err := c.Load(context.Background()); !errors.Is(err, errDown) {
		t.Errorf("a failed load: %v", err)
	}
	r.fail = nil
	if err := c.Load(context.Background()); err != nil || !c.Has(key(4)) || !c.Has(key(1)) || c.Has("") {
		t.Errorf("an account added here was forgotten by a load, or no account is one: %v", err)
	}
}

func TestRun(t *testing.T) {
	r := &fakeRepo{goneFirst: 3, uncleared: []int64{7}, deletedAt: map[int64]time.Time{
		1: ago(400 * day), 2: ago(365 * day), 3: ago(500 * day), 4: ago(364 * day), 5: ago(day), 6: ago(7 * day), 7: ago(8 * day), 8: ago(600 * day),
	}}
	logs := captureLog(t)
	c := newTest(r)
	var cleared []int64
	removed := 0
	work := Work{Clear: func(_ context.Context, id int64) error {
		cleared = append(cleared, id)
		if id == 5 || id == 8 {
			return errDown
		}
		return nil
	}, RemoveFiles: func(context.Context) error {
		removed = len(cleared)
		return errDown
	}}
	c.Run(context.Background(), work)
	if !slices.Equal(cleared, []int64{5, 6, 7, 1, 2, 3, 8}) {
		t.Errorf("cleared %v, want those deleted in the last week, the one never cleared, then each to purge", cleared)
	}
	if removed != len(cleared) {
		t.Errorf("the files were removed after %d accounts were cleared, want them last: clearing finds more", removed)
	}
	if !slices.Equal(r.purged, []int64{1, 2}) {
		t.Errorf("purged %v, want those older than the retention whose data is gone", r.purged)
	}
	// One audit line for each row this instance removed, and only those.
	if got := logs.String(); strings.Count(got, `"account.expire"`) != 2 || !strings.Contains(got, `"user_id":"`+key(1)+`"`) || strings.Contains(got, `"user_id":"`+key(3)+`"`) {
		t.Errorf("logged %s", got)
	}

	// One that fails does not stop the others, nor does a failed listing.
	r.purged, r.fail = nil, map[string]error{"purge": errDown, "clear": errDown}
	c.Run(context.Background(), work)
	if !slices.Equal(r.purged, []int64{2}) {
		t.Errorf("purged %v past a failure, want 2", r.purged)
	}
	r.purged, r.fail = nil, map[string]error{"before": errDown}
	c.Run(context.Background(), work)
	if len(r.purged) != 0 {
		t.Errorf("purged %v with no list to go by", r.purged)
	}
}

// On a clock of the test's own: an account deleted on another instance is
// heard of at the next refresh and what it holds here closed, once; the job
// runs soon after the start and at 00:30 UTC, and all of it stops with the
// server.
func TestStart(t *testing.T) {
	logs := captureLog(t)
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRepo{deletedAt: map[int64]time.Time{}}
		ctx, cancel := context.WithCancel(t.Context())
		c := New(Params{Repository: r, Retention: 365 * day})
		var ran []string
		var mu sync.Mutex
		var closed []int64
		c.Add(1) // nothing is open before the start
		c.Start(ctx, Work{
			Clear:       func(context.Context, int64) error { return nil },
			RemoveFiles: func(context.Context) error { ran = append(ran, time.Now().UTC().Format("15:04")); return nil },
			Close:       func(id int64) { mu.Lock(); defer mu.Unlock(); closed = append(closed, id) },
		})
		r.set(8, time.Now(), nil)
		if synctest.Wait(); c.Has(key(8)) {
			t.Error("heard of before the refresh")
		}
		time.Sleep(refreshEvery)
		if synctest.Wait(); !c.Has(key(8)) {
			t.Error("another instance's deletion was not heard of")
		}
		r.set(9, time.Now(), errDown)
		time.Sleep(refreshEvery)
		if synctest.Wait(); !c.Has(key(8)) || !strings.Contains(logs.String(), "could not read the deleted accounts") {
			t.Errorf("a failed refresh forgot an account, or went unsaid: %s", logs)
		}
		r.set(9, time.Now(), nil)
		c.Add(2)
		c.Add(2)
		time.Sleep(day)
		synctest.Wait()
		slices.Sort(closed)
		if !slices.Equal(closed, []int64{2, 8, 9}) {
			t.Errorf("closed what %v held, want each account once", closed)
		}
		if !slices.Equal(ran, []string{"00:05", "00:30"}) {
			t.Errorf("ran at %v, want soon after the start and at 00:30", ran)
		}
		cancel()
		synctest.Wait()
	})
}

func TestStartWithAScheduleThatDoesNotParse(t *testing.T) {
	logs := captureLog(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	New(Params{Daily: "never"}).Start(ctx, Work{})
	if !strings.Contains(logs.String(), "could not schedule") {
		t.Error("went unsaid")
	}
}

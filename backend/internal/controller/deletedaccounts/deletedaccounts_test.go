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
	// uncleared are the accounts whose data is still there.
	uncleared []int64
	// clearedBefore is what the last listing asked for.
	clearedBefore time.Time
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

func (r *fakeRepo) ListAccountsToClear(_ context.Context, since, clearedBefore time.Time) ([]int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clearedBefore = clearedBefore
	return append(r.list(func(at time.Time) bool { return !at.Before(since) }), r.uncleared...), r.fail["clear"]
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
	return New(Params{Repository: r, Now: func() time.Time { return now }})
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
	r := &fakeRepo{uncleared: []int64{7}, deletedAt: map[int64]time.Time{5: ago(day), 6: ago(7 * day), 7: ago(400 * day), 8: ago(8 * day)}}
	logs := captureLog(t)
	c := newTest(r)
	var cleared []int64
	removed := -1
	work := Work{Clear: func(_ context.Context, id int64) error {
		cleared = append(cleared, id)
		if id == 5 {
			return errDown
		}
		return nil
	}, RemoveFiles: func(context.Context) error {
		removed = len(cleared)
		return errDown
	}, EraseAdmins: func(context.Context) error { return errDown }}
	c.Run(context.Background(), work)
	if !slices.Equal(cleared, []int64{5, 6, 7}) {
		t.Errorf("cleared %v, want those deleted in the last week and the one never cleared, past a failure", cleared)
	}
	if !r.clearedBefore.Equal(ago(30 * day)) {
		t.Errorf("asked again for those cleared before %v, want a month ago", r.clearedBefore)
	}
	if removed != 3 {
		t.Errorf("the files were removed after %d accounts were cleared, want them last: clearing finds more", removed)
	}
	for _, says := range []string{"clearing a deleted account failed", "removing the files deleted accounts left failed", "erasing the deleted admins' addresses failed"} {
		if !strings.Contains(logs.String(), says) {
			t.Errorf("logged %s, want %q", logs, says)
		}
	}

	// A failed listing keeps no file waiting.
	r.uncleared, r.deletedAt, removed = nil, nil, -1
	r.fail = map[string]error{"clear": errDown}
	c.Run(context.Background(), work)
	if removed != 3 || !strings.Contains(logs.String(), "listing the accounts to clear failed") {
		t.Errorf("files removed: %d; logged %s", removed, logs)
	}
}

// Told to stop, a run clears no further account, leaves the rest of its work
// for the next, and logs no failure for it.
func TestRunEndsWithTheServer(t *testing.T) {
	r := &fakeRepo{uncleared: []int64{5, 6}, deletedAt: map[int64]time.Time{5: ago(day), 6: ago(day)}}
	logs := captureLog(t)
	ctx, stop := context.WithCancel(context.Background())
	var cleared []int64
	late := func(context.Context) error {
		t.Error("more was done after the stop")
		return nil
	}
	newTest(r).Run(ctx, Work{Clear: func(ctx context.Context, id int64) error {
		cleared = append(cleared, id)
		stop()
		return ctx.Err()
	}, RemoveFiles: late, EraseAdmins: late})
	if len(cleared) != 1 || strings.Contains(logs.String(), "failed") {
		t.Errorf("cleared %v; logged %s", cleared, logs)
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
		c := New(Params{Repository: r})
		var ran []string
		var mu sync.Mutex
		var closed []int64
		c.Add(1) // nothing is open before the start
		c.Start(ctx, Work{
			Clear:       func(context.Context, int64) error { return nil },
			EraseAdmins: func(context.Context) error { return nil },
			RemoveFiles: func(context.Context) error {
				mu.Lock()
				defer mu.Unlock()
				ran = append(ran, time.Now().UTC().Format("15:04"))
				return nil
			},
			Close: func(id int64) { mu.Lock(); defer mu.Unlock(); closed = append(closed, id) },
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

// A store that cannot be read does not hide what the server recorded itself.
func TestLoadKeepsWhatWasRead(t *testing.T) {
	r := &fakeRepo{deletedAt: map[int64]time.Time{1: ago(day)}, fail: map[string]error{"since": errors.New("store down")}}
	c := newTest(r)
	if err := c.Load(context.Background()); err == nil {
		t.Error("the failure went unsaid")
	}
	if !c.Has(key(1)) {
		t.Error("a recorded deletion was dropped")
	}
}

// Start's work is done only once what a deleted account had open is closed.
func TestTheStopWaitsForAnAccountBeingClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRepo{deletedAt: map[int64]time.Time{}}
		ctx, cancel := context.WithCancel(t.Context())
		c := New(Params{Repository: r})
		release := make(chan struct{})
		var closed []int64
		done := c.Start(ctx, Work{Close: func(id int64) { <-release; closed = append(closed, id) }})
		r.set(8, time.Now(), nil)
		time.Sleep(refreshEvery)
		cancel()
		synctest.Wait()
		select {
		case <-done:
			t.Error("done while an account was still being closed")
		default:
		}
		c.Add(9) // known, and closed by nobody any more
		close(release)
		<-done
		if !slices.Equal(closed, []int64{8}) || !c.Has(key(9)) {
			t.Errorf("closed %v, want 8 alone; 9 known: %v", closed, c.Has(key(9)))
		}
	})
}

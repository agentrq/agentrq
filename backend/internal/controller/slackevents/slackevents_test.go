// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slackevents

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

const errDown err = "database down"

// fakeRepo keeps claims in a map.
type fakeRepo struct {
	mu       sync.Mutex
	claims   map[string]time.Time
	claimErr error
	sweepErr error
	sweeps   chan time.Time
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{claims: map[string]time.Time{}, sweeps: make(chan time.Time, 8)}
}

func (f *fakeRepo) Claim(_ context.Context, c model.SlackEventClaim) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.claimErr != nil {
		return false, f.claimErr
	}
	if _, ok := f.claims[c.EventID]; ok {
		return false, nil
	}
	f.claims[c.EventID] = c.ClaimedAt
	return true, nil
}

func (f *fakeRepo) Sweep(_ context.Context, before time.Time) (int64, error) {
	select {
	case f.sweeps <- before:
	default:
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return 1, f.sweepErr
}

// logs captures zerolog output at every level.
type logs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func captureLogs(t *testing.T) *logs {
	t.Helper()
	l := &logs{}
	old, oldLevel := zlog.Logger, zerolog.GlobalLevel()
	zlog.Logger = zerolog.New(l)
	zerolog.SetGlobalLevel(zerolog.DebugLevel)
	t.Cleanup(func() { zlog.Logger = old; zerolog.SetGlobalLevel(oldLevel) })
	return l
}

func TestAnErrorReadsAsItsText(t *testing.T) {
	if ErrClaim.Error() != "slack: claim an event" {
		t.Errorf("ErrClaim = %q", ErrClaim.Error())
	}
}

func TestNewTakesTheDefaults(t *testing.T) {
	c := New(Params{Repository: newFakeRepo()}).(*controller)
	if c.keep != DefaultKeep || c.sweepEvery != DefaultSweepEvery || c.now == nil {
		t.Errorf("controller = %+v", c)
	}
	if DefaultKeep < 5*time.Minute*10 {
		t.Errorf("DefaultKeep %v leaves no wide margin over Slack's five minutes of retries", DefaultKeep)
	}
}

// A retried event is run by its first delivery only, and the retries are
// logged at debug with Slack's count and reason.
func TestARetriedEventIsClaimedOnce(t *testing.T) {
	l := captureLogs(t)
	at := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	repo := newFakeRepo()
	c := New(Params{Repository: repo, Now: func() time.Time { return at }})
	ctx := context.Background()

	if first, err := c.Claim(ctx, entity.SlackEventDelivery{EventID: "Ev1"}); err != nil || !first {
		t.Fatalf("first delivery = %v, %v", first, err)
	}
	for n := 1; n <= 3; n++ {
		if first, err := c.Claim(ctx, entity.SlackEventDelivery{EventID: "Ev1", RetryNum: n, RetryReason: "http_timeout"}); err != nil || first {
			t.Fatalf("retry %d = %v, %v", n, first, err)
		}
	}
	if got := repo.claims["Ev1"]; !got.Equal(at) {
		t.Errorf("claimed at %v, want %v", got, at)
	}
	out := l.String()
	if strings.Count(out, "duplicate delivery") != 3 || !strings.Contains(out, `"retryNum":3`) ||
		!strings.Contains(out, `"retryReason":"http_timeout"`) || !strings.Contains(out, `"level":"debug"`) {
		t.Errorf("logs = %s", out)
	}
}

func TestAnEventWithNoIDIsAlwaysRun(t *testing.T) {
	repo := newFakeRepo()
	repo.claimErr = errDown // never reached
	c := New(Params{Repository: repo})
	for range 2 {
		if first, err := c.Claim(context.Background(), entity.SlackEventDelivery{}); err != nil || !first {
			t.Fatalf("claim = %v, %v", first, err)
		}
	}
}

func TestAClaimThatFailsIsAnError(t *testing.T) {
	repo := newFakeRepo()
	repo.claimErr = errDown
	first, err := New(Params{Repository: repo}).Claim(context.Background(), entity.SlackEventDelivery{EventID: "Ev9"})
	if first || !errors.Is(err, ErrClaim) || !errors.Is(err, errDown) {
		t.Fatalf("claim = %v, %v", first, err)
	}
	if err.Error() != "slack: claim an event Ev9: database down" {
		t.Errorf("error = %q", err)
	}
}

// Start sweeps what is older than Keep on every tick, logs a failed sweep,
// and stops with its context.
func TestStartSweepsOldClaimsUntilStopped(t *testing.T) {
	l := captureLogs(t)
	at := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	repo := newFakeRepo()
	c := New(Params{Repository: repo, Keep: time.Hour, SweepEvery: 5 * time.Millisecond, Now: func() time.Time { return at }})
	ctx, cancel := context.WithCancel(context.Background())
	c.Start(ctx)

	for range 2 {
		select {
		case before := <-repo.sweeps:
			if !before.Equal(at.Add(-time.Hour)) {
				t.Fatalf("swept before %v", before)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no sweep")
		}
	}
	repo.mu.Lock()
	repo.sweepErr = errDown
	repo.mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(l.String(), "sweeping old event claims failed") {
		if time.Now().After(deadline) {
			t.Fatalf("no failure logged: %s", l.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(l.String(), `"swept":1`) {
		t.Errorf("logs = %s", l.String())
	}

	cancel()
	time.Sleep(20 * time.Millisecond)
	for len(repo.sweeps) > 0 {
		<-repo.sweeps
	}
	time.Sleep(30 * time.Millisecond)
	if n := len(repo.sweeps); n != 0 {
		t.Errorf("%d sweeps after the stop", n)
	}
}

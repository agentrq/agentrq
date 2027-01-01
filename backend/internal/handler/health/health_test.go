// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package health

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func probe(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
	if got := rr.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("%s Cache-Control = %q, want no-store", path, got)
	}
	return rr
}

func TestLivenessChecksNothingButTheProcess(t *testing.T) {
	pinged := false
	h := New(func(context.Context) error { pinged = true; return errors.New("database unavailable") })

	rr := probe(t, h, LivePath)
	if rr.Code != http.StatusOK || rr.Body.String() != "ok" {
		t.Errorf("liveness = %d %q, want 200 ok", rr.Code, rr.Body.String())
	}
	if pinged {
		t.Error("liveness pinged the database")
	}
}

func TestLivenessStaysUpWhileDraining(t *testing.T) {
	h := New(func(context.Context) error { return nil })
	h.Drain()

	if rr := probe(t, h, LivePath); rr.Code != http.StatusOK {
		t.Errorf("liveness while draining = %d, want 200", rr.Code)
	}
}

func TestReadinessPingsTheDatabaseWithADeadline(t *testing.T) {
	var deadline bool
	h := New(func(ctx context.Context) error {
		_, deadline = ctx.Deadline()
		return nil
	})

	rr := probe(t, h, ReadyPath)
	if rr.Code != http.StatusOK || rr.Body.String() != "ok" {
		t.Errorf("readiness = %d %q, want 200 ok", rr.Code, rr.Body.String())
	}
	if !deadline {
		t.Error("the ping had no deadline")
	}
}

func TestReadinessFailsWhenTheDatabaseIsUnavailable(t *testing.T) {
	h := New(func(context.Context) error { return errors.New("connection refused on 10.0.0.7:5432") })

	rr := probe(t, h, ReadyPath)
	if rr.Code != http.StatusServiceUnavailable || rr.Body.String() != "unavailable" {
		t.Errorf("readiness = %d %q, want 503 unavailable with no detail", rr.Code, rr.Body.String())
	}
}

func TestReadinessFailsOnceDrainingWithoutAPing(t *testing.T) {
	pinged := false
	h := New(func(context.Context) error { pinged = true; return nil })
	h.Drain()

	rr := probe(t, h, ReadyPath)
	if rr.Code != http.StatusServiceUnavailable || rr.Body.String() != "draining" {
		t.Errorf("readiness = %d %q, want 503 draining", rr.Code, rr.Body.String())
	}
	if pinged {
		t.Error("a draining instance still pinged the database")
	}
}

// While the instance waits for its database it is not ready, and says why,
// without a ping; it stays alive, so nothing restarts it.
func TestReadinessWhileWaiting(t *testing.T) {
	pings, waiting := 0, true
	h := New(func(context.Context) error { pings++; return nil })
	h.WaitWhile(func() bool { return waiting })

	rr := probe(t, h, ReadyPath)
	if rr.Code != http.StatusServiceUnavailable || rr.Body.String() != "waiting for database" || pings != 0 {
		t.Errorf("readiness = %d %q after %d pings", rr.Code, rr.Body.String(), pings)
	}
	if rr := probe(t, h, LivePath); rr.Code != http.StatusOK {
		t.Errorf("liveness = %d, want 200", rr.Code)
	}
	waiting = false
	if rr := probe(t, h, ReadyPath); rr.Code != http.StatusOK || pings != 1 {
		t.Errorf("readiness = %d after %d pings", rr.Code, pings)
	}
}

// One missed answer is a slow one; from the second in a row on, each is told,
// and none once the database answers again.
func TestWatchDatabase(t *testing.T) {
	old := watchInterval
	watchInterval = time.Millisecond
	t.Cleanup(func() { watchInterval = old })
	answers := []bool{true, false, true, false, false, false, true, false}
	asked := 0
	var toldAt []int
	var h *Handler
	ctx, cancel := context.WithCancel(t.Context())
	h = New(func(context.Context) error {
		if want := asked > 0 && !answers[asked-1]; h.Away() != want {
			t.Errorf("after ask %d: away = %v", asked, !want)
		}
		asked++
		if asked >= len(answers) {
			cancel()
		}
		if asked <= len(answers) && !answers[asked-1] {
			return errors.New("away")
		}
		return nil
	})
	h.WatchDatabase(ctx, func() { toldAt = append(toldAt, asked) })
	if !slices.Equal(toldAt, []int{5, 6}) {
		t.Errorf("told at %v, want 5 and 6", toldAt)
	}

	// Waiting for its database, the server does not ask it.
	ctx, cancel = context.WithCancel(t.Context())
	h = New(func(context.Context) error { t.Error("asked"); return nil })
	h.WaitWhile(func() bool { return true })
	told := 0
	h.WatchDatabase(ctx, func() { told++; cancel() })
	if told != 1 {
		t.Errorf("told %d times", told)
	}
}

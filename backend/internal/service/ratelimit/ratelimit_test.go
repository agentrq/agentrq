// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package ratelimit

import (
	"sync"
	"testing"
	"time"
)

func TestLimiter_AllowWorkspace(t *testing.T) {
	l := New(10)
	userID := int64(42)

	if !l.AllowWorkspace(userID) {
		t.Error("expected first request to be allowed")
	}

	if l.AllowWorkspace(userID) {
		t.Error("expected second request within 1s to be blocked")
	}

	time.Sleep(1050 * time.Millisecond)

	if !l.AllowWorkspace(userID) {
		t.Error("expected request after 1s window to be allowed again")
	}
}

func TestLimiter_AllowWorkspace_MinuteLimit(t *testing.T) {
	l := New(10)
	userID := int64(4242)

	// Max 2 per minute:
	if !l.AllowWorkspace(userID) {
		t.Error("expected 1st workspace creation to be allowed")
	}

	time.Sleep(1050 * time.Millisecond)

	if !l.AllowWorkspace(userID) {
		t.Error("expected 2nd workspace creation to be allowed")
	}

	time.Sleep(1050 * time.Millisecond)

	if l.AllowWorkspace(userID) {
		t.Error("expected 3rd workspace creation within the same minute to be blocked")
	}
}

func TestLimiter_AllowTask(t *testing.T) {
	l := New(10)
	userID := int64(43)

	if !l.AllowTask(userID) {
		t.Error("expected first task to be allowed")
	}

	if l.AllowTask(userID) {
		t.Error("expected second task request within 1s to be blocked")
	}

	time.Sleep(1050 * time.Millisecond)

	if !l.AllowTask(userID) {
		t.Error("expected task request after 1s window to be allowed again")
	}
}

func TestLimiter_AllowTask_MinuteLimit(t *testing.T) {
	userID := int64(4343)

	lim := &limiter{
		workspaceRequests: make(map[int64]*rotatingBucket),
		taskRequests:      make(map[int64]*rotatingBucket),
		messageRequests:   make(map[int64]*rotatingBucket),
	}
	rb := &rotatingBucket{
		LastUpdate: time.Now().Unix(),
	}
	for i := 0; i < 10; i++ {
		rb.Buckets[i%60]++
	}
	lim.taskRequests[userID] = rb

	if lim.AllowTask(userID) {
		t.Error("expected 11th task within the same minute to be blocked")
	}
}

func TestLimiter_AllowMessage_SecondAndMinuteWindow(t *testing.T) {
	l := New(10)
	userID := int64(100)

	// 5 requests allowed per second
	for i := 0; i < 5; i++ {
		if !l.AllowMessage(userID) {
			t.Errorf("expected request %d to be allowed", i+1)
		}
	}

	if l.AllowMessage(userID) {
		t.Error("expected 6th request within 1s to be blocked")
	}

	// Wait 1 second to clear the second bucket
	time.Sleep(1050 * time.Millisecond)

	// Now we can send another 5 requests
	for i := 0; i < 5; i++ {
		if !l.AllowMessage(userID) {
			t.Errorf("expected request %d to be allowed in the next second", i+6)
		}
	}
}

func TestLimiter_AllowMessage_MinuteLimit(t *testing.T) {
	l := &limiter{
		workspaceRequests: make(map[int64]*rotatingBucket),
		taskRequests:      make(map[int64]*rotatingBucket),
		messageRequests:   make(map[int64]*rotatingBucket),
	}
	userID := int64(101)

	// Setup a simulated rotatingBucket with 60 requests sent in the last minute (across different buckets)
	mb := &rotatingBucket{
		LastUpdate: time.Now().Unix(),
	}
	for i := 0; i < 60; i++ {
		mb.Buckets[i%60]++
	}
	l.messageRequests[userID] = mb

	// A new message should be blocked because the sum is 60
	if l.AllowMessage(userID) {
		t.Error("expected request to be blocked due to minute-level rate limit")
	}
}

func TestLimiter_ThreadSafety(t *testing.T) {
	l := New(10)
	var wg sync.WaitGroup
	numWorkers := 50
	requestsPerWorker := 100

	for i := 0; i < numWorkers; i++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			userID := int64(workerID % 5) // distribute workers across 5 distinct users

			for j := 0; j < requestsPerWorker; j++ {
				_ = l.AllowWorkspace(userID)
				_ = l.AllowTask(userID)
				_ = l.AllowMessage(userID)
			}
		}(i)
	}

	wg.Wait()
}

// The telemetry route is called from the browser on a click, so its ceiling is
// what stops a page from inflating the counters it feeds. Driven through
// allow() with a synthetic clock: proving a per-minute cap through the real one
// would mean sleeping through most of a minute.
func TestTelemetryAllowsTenPerMinute(t *testing.T) {
	rb := &rotatingBucket{}

	// One per second for ten seconds: all ten fit the minute's budget.
	for i := 0; i < 10; i++ {
		if !allow(rb, int64(i), 2, 10) {
			t.Fatalf("call %d within the minute should be allowed", i+1)
		}
	}

	if allow(rb, 10, 2, 10) {
		t.Error("the 11th call within the same minute must be blocked")
	}

	// Once the first second ages out of the rolling window its slot frees up,
	// so the cap throttles rather than locks the user out for good.
	if !allow(rb, 60, 2, 10) {
		t.Error("a call after the window rolled should be allowed again")
	}
}

// A burst is allowed because one interaction can be two metrics — a shortcut
// that also switches view — while the per-second ceiling still bounds a loop.
func TestTelemetryAllowsABurstInOneSecondButNotBeyondIt(t *testing.T) {
	rb := &rotatingBucket{}

	for i := 0; i < 5; i++ {
		if !allow(rb, 100, 5, 60) {
			t.Fatalf("call %d in the same second should be allowed", i+1)
		}
	}
	if allow(rb, 100, 5, 60) {
		t.Error("a sixth call in the same second must be blocked")
	}
}

// The budget has to fit ordinary interface use. Ten a minute was sized for two
// rare local-AI events; shortcuts, searches and copies pass that without
// trying, and being short here loses reports silently.
func TestTelemetryBudgetFitsAMinuteOfInterfaceUse(t *testing.T) {
	rb := &rotatingBucket{}

	// Synthetic timestamps, because the limiter reads the real clock: a loop
	// calling AllowTelemetry lands entirely inside one second and would measure
	// the burst ceiling instead of the minute budget.
	allowed := 0
	for second := 0; second < 30; second++ {
		for i := 0; i < 2; i++ {
			if allow(rb, int64(100+second), 5, 60) {
				allowed++
			}
		}
	}

	if allowed < 60 {
		t.Errorf("a minute of interface use should fit: only %d of 60 reports allowed", allowed)
	}
}

func TestLimiterExposesTelemetryBucketSeparately(t *testing.T) {
	l := New(10)
	userID := int64(9911)

	if !l.AllowTelemetry(userID) {
		t.Error("expected the first telemetry report to be allowed")
	}
	// Spending the telemetry budget must not spend the task budget with it.
	if !l.AllowTask(userID) {
		t.Error("telemetry reports should not consume the task allowance")
	}
}

func TestLimiter_AllowSkillImport(t *testing.T) {
	l := New(10)
	if !l.AllowSkillImport(7) || l.AllowSkillImport(7) {
		t.Fatal("want one import a second")
	}
	if !l.AllowSkillImport(8) {
		t.Error("each user has their own budget")
	}
}

func TestLimiter_AllowProject(t *testing.T) {
	l := New(10)
	if !l.AllowProject(7) || l.AllowProject(7) {
		t.Fatal("want one project a second")
	}
	if !l.AllowProject(8) {
		t.Error("each user has their own budget")
	}
}

func TestLimiter_AllowIssue(t *testing.T) {
	l := New(10)
	if !l.AllowIssue(7) || l.AllowIssue(7) {
		t.Fatal("want one issue a second")
	}
	if !l.AllowIssue(8) {
		t.Error("each user has their own budget")
	}
	if !l.AllowTask(7) {
		t.Error("issues have a budget of their own, apart from tasks'")
	}
}

// projects.maxCreatesPerMinute is the minute's budget of projects and, apart,
// of issues: two creations a second ago fill a budget of 2, not one of 10.
func TestLimiter_CreatesPerMinuteIsTheSetting(t *testing.T) {
	spent := func(l Limiter) Limiter {
		now := time.Now().Unix()
		for _, m := range []map[int64]*rotatingBucket{l.(*limiter).projectRequests, l.(*limiter).issueRequests} {
			rb := &rotatingBucket{LastUpdate: now - 1}
			rb.Buckets[(now-1)%60] = 2
			m[7] = rb
		}
		return l
	}
	if l := spent(New(2)); l.AllowProject(7) || l.AllowIssue(7) {
		t.Error("a third creation in a minute passed a budget of 2")
	}
	if l := spent(New(10)); !l.AllowProject(7) || !l.AllowIssue(7) {
		t.Error("a third creation in a minute was refused a budget of 10")
	}
}

// 0 is no limit: not even one a second.
func TestLimiter_NoCreateLimitAtZero(t *testing.T) {
	l := New(0)
	for i := 0; i < 100; i++ {
		if !l.AllowProject(7) || !l.AllowIssue(7) {
			t.Fatalf("creation %d refused with no limit", i+1)
		}
	}
}

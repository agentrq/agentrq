// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"runtime"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// raceLink is a connection that runs during as a verdict reaches it, which is
// while that verdict is in flight, and then reports what during returned.
type raceLink struct {
	*fakeLink
	during func() bool
}

func (l *raceLink) DeliverVerdict(ctx context.Context, requestID, behavior string) bool {
	l.fakeLink.DeliverVerdict(ctx, requestID, behavior)
	return l.during()
}

// raceServer is an approvalServer that connections can attach to, and counts
// the cards it posts.
func raceServer(t *testing.T, autoAllowed []string) (*WorkspaceServer, *approvalTelemetry, *int) {
	ps, rec := approvalServer(t, autoAllowed)
	ps.bus = eventbus.New()
	ps.updateMessageMetadata = func(context.Context, int64, int64, any) error { return nil }
	cards := 0
	ps.reply = func(context.Context, string, string, []entity.Attachment, any) (int64, error) {
		cards++
		return int64(700 + cards), nil
	}
	return ps, rec, &cards
}

// An agent that reconnects and asks again while its answer is failing on the
// old connection waits for that and gets the answer.
func TestResentWhileItsAnswerIsInFlight(t *testing.T) {
	ctx := context.Background()
	const requestID = "req-r"
	for name, tc := range map[string]struct {
		allowed []string // tools allowed by rule
		answer  string   // what the person answers, "" when the rule does
		taken   bool     // whether the old connection took the answer
		want    []string // what the last connection is sent
	}{
		"allowed by rule":        {allowed: []string{"Read"}, want: []string{"req-r=allow"}},
		"allowed by a person":    {answer: "allow", want: []string{"req-r=allow"}},
		"denied by a person":     {answer: "deny", want: []string{"req-r=deny"}},
		"taken, allowed by rule": {allowed: []string{"Read"}, taken: true},
		"taken, denied":          {answer: "deny", taken: true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ps, rec, cards := raceServer(t, tc.allowed)
				middle, last := attachLink(ps, "sess-2"), attachLink(ps, "sess-3")
				ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "sess-1"}, during: func() bool {
					for _, sess := range []string{"sess-2", "sess-3"} {
						go ps.HandleCustomNotification(ctx, sess, permissionNotification(requestID, "Read"))
						synctest.Wait()
					}
					return tc.taken
				}})
				ps.HandleCustomNotification(ctx, "sess-1", permissionNotification(requestID, "Read"))
				asked := *cards
				if tc.answer != "" {
					_ = ps.SendPermissionVerdict(ctx, 42, requestID, tc.answer)
				}
				time.Sleep(time.Second)
				synctest.Wait()

				if _, _, got := last.recorded(); !slices.Equal(got, tc.want) {
					t.Errorf("the last connection got %v, want %v", got, tc.want)
				}
				if _, _, got := middle.recorded(); len(got) != 0 {
					t.Errorf("the connection left meanwhile got %v, want nothing", got)
				}
				if *cards != asked {
					t.Errorf("the person was asked %d times, want %d", *cards, asked)
				}
				if waits := ps.askedBy(requestID); waits != "" {
					t.Errorf("the request still waits on %q", waits)
				}
				if n := rec.count("permission_manual_allow") + rec.count("permission_manual_deny"); tc.answer != "" && n != 1 {
					t.Errorf("one decision was counted %d times (all: %v)", n, rec.snapshot())
				}
			})
		})
	}
}

// The POST that asks again may drop while it waits: the agent has its stream
// and still gets the answer.
func TestResentThenDroppedStillGetsItsAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ps, _, _ := raceServer(t, nil)
		fresh := &ctxLink{fakeLink: &fakeLink{id: "sess-2"}}
		ps.AttachAgentLink(fresh)
		ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "sess-1"}, during: func() bool {
			ctx, drop := context.WithCancel(context.Background())
			go ps.HandleCustomNotification(ctx, "sess-2", permissionNotification("req-q", "Read"))
			synctest.Wait()
			drop()
			return false
		}})
		ctx := context.Background()
		ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-q", "Read"))
		_ = ps.SendPermissionVerdict(ctx, 42, "req-q", "deny")
		synctest.Wait()
		if _, _, got := fresh.recorded(); !slices.Equal(got, []string{"req-q=deny"}) {
			t.Errorf("the new connection got %v, want the deny", got)
		}
	})
}

// ctxLink is a connection that takes nothing under a context that ended.
type ctxLink struct{ *fakeLink }

func (l *ctxLink) DeliverVerdict(ctx context.Context, requestID, behavior string) bool {
	return ctx.Err() == nil && l.fakeLink.DeliverVerdict(ctx, requestID, behavior)
}

// A push stream that opens while the answer is failing for want of one gets the
// answer: its client keeps its session id, so it never asks again.
func TestStreamOpenedWhileItsAnswerFails(t *testing.T) {
	ctx := context.Background()
	for name, taken := range map[string]bool{"not taken": false, "taken": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ps, _, _ := raceServer(t, nil)
				link := &raceLink{fakeLink: &fakeLink{id: "sess-1"}}
				first := true
				link.during = func() bool {
					if !first {
						return true
					}
					first = false
					go ps.streamOpened(ctx, "sess-1")
					synctest.Wait()
					return taken
				}
				ps.AttachAgentLink(link)
				ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-s", "Read"))
				_ = ps.SendPermissionVerdict(ctx, 42, "req-s", "deny")
				synctest.Wait()

				want := []string{"req-s=deny"}
				if !taken {
					want = append(want, "req-s=deny")
				}
				if _, _, got := link.recorded(); !slices.Equal(got, want) {
					t.Errorf("the connection was sent %v, want %v", got, want)
				}
				if waits := ps.askedBy("req-s"); waits != "" {
					t.Errorf("the request still waits on %q", waits)
				}
			})
		})
	}
}

// A push stream that drops while it waits is let go at once: its client is
// refused a new one until then.
func TestStreamDroppedWhileItWaitsIsLetGo(t *testing.T) {
	ctx := context.Background()
	synctest.Test(t, func(t *testing.T) {
		ps, _, _ := raceServer(t, nil)
		link := &raceLink{fakeLink: &fakeLink{id: "sess-1"}}
		returned, first := false, true
		link.during = func() bool {
			if !first {
				return true
			}
			first = false
			streamCtx, drop := context.WithCancel(ctx)
			done := make(chan struct{})
			go func() {
				defer close(done)
				ps.streamOpened(streamCtx, "sess-1")
			}()
			synctest.Wait()
			drop()
			synctest.Wait()
			select {
			case <-done:
				returned = true
			default:
			}
			return false
		}
		ps.AttachAgentLink(link)
		ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-d", "Read"))
		_ = ps.SendPermissionVerdict(ctx, 42, "req-d", "deny")
		synctest.Wait()

		if !returned {
			t.Error("the dropped stream still waited for the verdict")
		}
		if _, _, got := link.recorded(); !slices.Equal(got, []string{"req-d=deny"}) {
			t.Errorf("the connection was sent %v, want only the one that failed", got)
		}
	})
}

// A re-send that finds a request allowed by rule, which is forgotten before the
// re-send is bound, is still allowed; but not when the id is another's by then.
func TestResentAsItsAllowIsForgotten(t *testing.T) {
	ctx := context.Background()
	other := agentlink.PermissionRequest{RequestID: "req-f", ToolName: "Bash"}
	for name, tc := range map[string]struct {
		reused bool
		want   []string
	}{
		"forgotten":           {want: []string{"req-f=allow"}},
		"the id is another's": {reused: true},
	} {
		t.Run(name, func(t *testing.T) {
			ps, _, _ := raceServer(t, []string{"Read"})
			link := attachLink(ps, "sess-2")
			ps.markAutoDecided("req-f")
			if tc.reused && !ps.claimVerdict("req-f") {
				t.Fatal("could not claim a request nobody is answering")
			}

			// Held here, the re-send has looked and is about to be bound.
			ps.permissionRequestsMu.RLock()
			done := make(chan struct{})
			go func() {
				defer close(done)
				ps.HandleCustomNotification(ctx, "sess-2", permissionNotification("req-f", "Read"))
			}()
			for ps.permissionRequestsMu.TryRLock() {
				ps.permissionRequestsMu.RUnlock()
				runtime.Gosched()
			}
			ps.autoDecidedRequestsMu.Lock()
			delete(ps.autoDecidedRequests, "req-f")
			ps.autoDecidedRequestsMu.Unlock()
			ps.permissionRequestsMu.RUnlock()

			if tc.reused {
				for ps.askedBy("req-f") != "sess-2" || !ps.hasParams("req-f") {
					runtime.Gosched()
				}
				ps.requestParamsMu.Lock()
				ps.requestParams["req-f"] = &other
				ps.requestParamsMu.Unlock()
				ps.releaseVerdict("req-f")
			}
			<-done
			if _, _, got := link.recorded(); !slices.Equal(got, tc.want) {
				t.Errorf("the connection got %v, want %v", got, tc.want)
			}
		})
	}
}

func (ps *WorkspaceServer) hasParams(requestID string) bool {
	ps.requestParamsMu.RLock()
	defer ps.requestParamsMu.RUnlock()
	return ps.requestParams[requestID] != nil
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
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

// An agent that reconnects and asks again while its answer is still on its way
// to the old connection is not left waiting: it gets the answer that failed
// there, and one that was taken there leaves it a new request.
func TestResentWhileItsAnswerIsInFlight(t *testing.T) {
	ctx := context.Background()
	const requestID = "req-r"
	for name, tc := range map[string]struct {
		allowed []string // tools allowed by rule
		answer  string   // what the person answers, "" when the rule does
		taken   bool     // whether the old connection took the answer
		want    []string // what the new connection is sent
		cards   int
	}{
		"allowed by rule, old connection gone":     {allowed: []string{"Read"}, want: []string{"req-r=allow"}},
		"allowed by a person, old connection gone": {answer: "allow", want: []string{"req-r=allow"}, cards: 1},
		"denied by a person, old connection gone":  {answer: "deny", want: []string{"req-r=deny"}, cards: 1},
		"allowed by rule, taken by the old one":    {allowed: []string{"Read"}, taken: true, want: []string{"req-r=allow"}},
		"denied by a person, taken by the old one": {answer: "deny", taken: true, cards: 2},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ps, rec, cards := raceServer(t, tc.allowed)
				fresh := attachLink(ps, "sess-2")
				ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "sess-1"}, during: func() bool {
					go ps.HandleCustomNotification(ctx, "sess-2", permissionNotification(requestID, "Read"))
					synctest.Wait()
					return tc.taken
				}})
				ps.HandleCustomNotification(ctx, "sess-1", permissionNotification(requestID, "Read"))
				if tc.answer != "" {
					_ = ps.SendPermissionVerdict(ctx, 42, requestID, tc.answer)
				}
				time.Sleep(time.Second)
				synctest.Wait()

				if _, _, got := fresh.recorded(); !slices.Equal(got, tc.want) {
					t.Errorf("the new connection got %v, want %v", got, tc.want)
				}
				if *cards != tc.cards {
					t.Errorf("the person was asked %d times, want %d", *cards, tc.cards)
				}
				if waits := ps.askedBy(requestID); (waits != "") != (tc.want == nil) {
					t.Errorf("the request waits on %q", waits)
				}
				if n := rec.count("permission_manual_allow") + rec.count("permission_manual_deny"); tc.answer != "" && n != 1 {
					t.Errorf("one decision was counted %d times (all: %v)", n, rec.snapshot())
				}
			})
		})
	}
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

// A replay waits for the verdict under way rather than give way to it, and then
// gives the newest answer held, not the one it set out with.
func TestReplayWaitsAndGivesTheNewestAnswerHeld(t *testing.T) {
	ctx := context.Background()
	synctest.Test(t, func(t *testing.T) {
		ps, _, _ := raceServer(t, nil)
		link := attachLink(ps, "sess-1")
		ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-h", "Read"))
		if !ps.claimVerdict("req-h") {
			t.Fatal("could not claim a request nobody is answering")
		}
		go func() { _ = ps.sendVerdict(ctx, 42, "req-h", "allow", verdictReplayed, "") }()
		synctest.Wait()
		if _, _, got := link.recorded(); len(got) != 0 {
			t.Errorf("the agent got %v while another verdict was under way", got)
		}
		ps.rememberUndeliveredVerdict("req-h", "deny")
		ps.releaseVerdict("req-h")
		synctest.Wait()
		if _, _, got := link.recorded(); !slices.Equal(got, []string{"req-h=deny"}) {
			t.Errorf("the agent got %v, want the deny held since", got)
		}
	})
}

// A replay that waited while the person's answer was given has nothing left to
// give: what waits under the id by then is a new question.
func TestReplayThatWaitedGivesNoOldAnswer(t *testing.T) {
	ctx := context.Background()
	synctest.Test(t, func(t *testing.T) {
		ps, _, _ := raceServer(t, nil)
		link := attachLink(ps, "sess-1")
		ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-n", "Read"))
		if !ps.claimVerdict("req-n") {
			t.Fatal("could not claim a request nobody is answering")
		}
		go func() { _ = ps.sendVerdict(ctx, 42, "req-n", "allow", verdictReplayed, "") }()
		synctest.Wait()
		ps.cleanupRequest("req-n") // the verdict under way was taken
		ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-n", "Read"))
		ps.releaseVerdict("req-n")
		synctest.Wait()
		if _, _, got := link.recorded(); len(got) != 0 {
			t.Errorf("the new question got %v, want nobody's answer", got)
		}
		if waits := ps.askedBy("req-n"); waits != "sess-1" {
			t.Errorf("the new question waits on %q, want sess-1", waits)
		}
	})
}

// An agent that asks again on the connection that has just taken the answer is
// asked about again, and never left with nobody to answer it.
func TestRepeatedOnTheConnectionBeingAnswered(t *testing.T) {
	ctx := context.Background()
	synctest.Test(t, func(t *testing.T) {
		ps, _, cards := raceServer(t, nil)
		link := &raceLink{fakeLink: &fakeLink{id: "sess-1"}}
		first := true
		link.during = func() bool {
			if first {
				first = false
				go ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-p", "Read"))
				synctest.Wait()
			}
			return true
		}
		ps.AttachAgentLink(link)
		ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-p", "Read"))
		_ = ps.SendPermissionVerdict(ctx, 42, "req-p", "allow")
		synctest.Wait()
		if *cards != 2 || ps.askedBy("req-p") != "sess-1" {
			t.Errorf("asked %d times and it waits on %q, want a second card for sess-1", *cards, ps.askedBy("req-p"))
		}
		if err := ps.SendPermissionVerdict(ctx, 42, "req-p", "deny"); err != nil {
			t.Errorf("the second answer returned %v, want it delivered", err)
		}
	})
}

// Of two re-sends that wait for one verdict, only the last has an agent behind
// it: that one gets the answer, or the one card.
func TestResentTwiceWhileItsAnswerIsInFlight(t *testing.T) {
	ctx := context.Background()
	for name, taken := range map[string]bool{"not taken": false, "taken": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ps, _, cards := raceServer(t, nil)
				last := attachLink(ps, "sess-3")
				ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "sess-1"}, during: func() bool {
					for _, sess := range []string{"sess-2", "sess-3"} {
						go ps.HandleCustomNotification(ctx, sess, permissionNotification("req-w", "Read"))
						synctest.Wait()
					}
					return taken
				}})
				ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-w", "Read"))
				_ = ps.SendPermissionVerdict(ctx, 42, "req-w", "allow")
				synctest.Wait()

				want, wantCards, wantOwner := []string{"req-w=allow"}, 1, ""
				if taken {
					want, wantCards, wantOwner = nil, 2, "sess-3"
				}
				if _, _, got := last.recorded(); !slices.Equal(got, want) {
					t.Errorf("the last connection got %v, want %v", got, want)
				}
				if owner := ps.askedBy("req-w"); *cards != wantCards || owner != wantOwner {
					t.Errorf("asked %d times and it waits on %q, want %d and %q", *cards, owner, wantCards, wantOwner)
				}
			})
		})
	}
}

// A native request whose turn moves on while it waits puts up no card: the
// connection the turn went to asks for itself.
func TestResentByALinkWhoseTurnMovesIsNotAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ps, _, _ := raceServer(t, nil)
		asked := 0
		ps.reply = func(ctx context.Context, _, _ string, _ []entity.Attachment, _ any) (int64, error) {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			asked++
			return int64(700 + asked), nil
		}
		p := agentlink.PermissionRequest{RequestID: "req-t", ToolName: "Read", Description: "read a file", InputPreview: `{"file_path":"/tmp/x"}`}
		ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "link-1"}, during: func() bool {
			ctx, move := context.WithCancelCause(context.Background())
			go ps.HandlePermissionRequest(ctx, "link-1", p)
			synctest.Wait()
			move(agentlink.ErrTurnMoves)
			return true
		}})
		ps.HandlePermissionRequest(context.Background(), "link-1", p)
		if asked != 1 {
			t.Fatalf("asked %d times to begin with, want once", asked)
		}
		_ = ps.SendPermissionVerdict(context.Background(), 42, "req-t", "deny")
		synctest.Wait()
		if asked != 1 {
			t.Errorf("asked %d times, want no card from the link that was left", asked)
		}
	})
}

// A request whose connection drops while it waits is still asked about.
func TestResentThenDroppedIsStillAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ps, _, _ := raceServer(t, nil)
		asked := 0
		ps.reply = func(ctx context.Context, _, _ string, _ []entity.Attachment, _ any) (int64, error) {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			asked++
			return int64(700 + asked), nil
		}
		ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "sess-1"}, during: func() bool {
			ctx, drop := context.WithCancel(context.Background())
			go ps.HandleCustomNotification(ctx, "sess-2", permissionNotification("req-q", "Read"))
			synctest.Wait()
			drop()
			return true
		}})
		ctx := context.Background()
		ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-q", "Read"))
		_ = ps.SendPermissionVerdict(ctx, 42, "req-q", "deny")
		synctest.Wait()
		if asked != 2 || ps.askedBy("req-q") != "sess-2" {
			t.Errorf("asked %d times and it waits on %q, want a card for sess-2", asked, ps.askedBy("req-q"))
		}
	})
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// raceLink is a connection that runs during as a verdict reaches it, which
// is while that verdict is in flight, and then reports what during returned.
type raceLink struct {
	*fakeLink
	during func() bool
}

func (l *raceLink) DeliverVerdict(ctx context.Context, requestID, behavior string) bool {
	l.fakeLink.DeliverVerdict(ctx, requestID, behavior)
	return l.during()
}

// raceServer is an approvalServer that connections can attach to.
func raceServer(t *testing.T, autoAllowed []string) (*WorkspaceServer, *approvalTelemetry) {
	ps, rec := approvalServer(t, autoAllowed)
	ps.bus = eventbus.New()
	ps.updateMessageMetadata = func(context.Context, int64, int64, any) error { return nil }
	return ps, rec
}

// An agent that reconnects and asks again while its answer is still on its way
// to the old connection is answered on the new one, whichever way the old
// delivery ends.
func TestResentWhileItsAnswerIsInFlightIsAnswered(t *testing.T) {
	ctx := context.Background()
	const requestID = "req-r"
	for name, tc := range map[string]struct {
		allowed []string // tools allowed by rule
		answer  string   // what the person answers, "" when the rule does
		reached bool     // whether the old connection took the answer
		want    string
	}{
		"allowed by rule, old connection gone":     {allowed: []string{"Read"}, want: "allow"},
		"allowed by rule, lost on the old one":     {allowed: []string{"Read"}, reached: true, want: "allow"},
		"allowed by a person, old connection gone": {answer: "allow", want: "allow"},
		"denied by a person, old connection gone":  {answer: "deny", want: "deny"},
		"denied by a person, lost on the old one":  {answer: "deny", reached: true, want: "deny"},
	} {
		t.Run(name, func(t *testing.T) {
			ps, rec := raceServer(t, tc.allowed)
			fresh := attachLink(ps, "sess-2")
			resent := make(chan struct{})
			ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "sess-1"}, during: func() bool {
				ps.HandleCustomNotification(ctx, "sess-2", permissionNotification(requestID, "Read"))
				close(resent)
				return tc.reached
			}})

			ps.HandleCustomNotification(ctx, "sess-1", permissionNotification(requestID, "Read"))
			if tc.answer != "" {
				if err := ps.SendPermissionVerdict(ctx, 42, requestID, tc.answer); err != nil {
					t.Errorf("SendPermissionVerdict returned %v, want the answer delivered", err)
				}
			}
			<-resent
			waitUntilAnswered(t, ps, requestID)

			if _, _, got := fresh.recorded(); !slices.Equal(got, []string{requestID + "=" + tc.want}) {
				t.Errorf("the new connection got %v, want one %s", got, tc.want)
			}
			if n := rec.count("permission_auto_allow") + rec.count("permission_manual_allow") + rec.count("permission_manual_deny"); n != 1 {
				t.Errorf("one decision was counted %d times (all: %v)", n, rec.snapshot())
			}
		})
	}
}

// A push stream that opens while the answer is failing for want of one gets the
// answer: its client keeps its session id, so it never asks again.
func TestStreamOpenedWhileItsAnswerFailsIsAnswered(t *testing.T) {
	for name, tc := range map[string]struct {
		reached bool
		want    int
	}{
		"the answer missed the stream":  {reached: false, want: 2},
		"the answer was taken, is once": {reached: true, want: 1},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			ps, _ := raceServer(t, nil)
			tries := 0
			link := &raceLink{fakeLink: &fakeLink{id: "sess-1"}}
			link.during = func() bool {
				if tries++; tries > 1 {
					return true
				}
				ps.streamOpened(ctx, "sess-1")
				return tc.reached
			}
			ps.AttachAgentLink(link)
			ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-s", "Read"))

			if err := ps.SendPermissionVerdict(ctx, 42, "req-s", "deny"); err != nil {
				t.Errorf("SendPermissionVerdict returned %v, want the answer delivered", err)
			}
			if _, _, got := link.recorded(); len(got) != tc.want {
				t.Errorf("the connection was sent %v, want %d", got, tc.want)
			}
			if got := ps.askedBy("req-s"); got != "" {
				t.Errorf("the request still waits on %q", got)
			}
		})
	}
}

// What is held is what a re-send is answered with, though the verdict it
// arrived during was another: a rule never turns a person's deny into an allow.
func TestResentDuringARefusedAllowGetsTheHeldDeny(t *testing.T) {
	ctx := context.Background()
	ps, _ := raceServer(t, nil)
	fresh := attachLink(ps, "sess-2")
	ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-h", "Read"))
	if ps.SendPermissionVerdict(ctx, 42, "req-h", "deny") == nil {
		t.Fatal("a deny to a connection that is gone was reported delivered")
	}
	if !ps.claimVerdict("req-h", "allow", verdictAutomatic) {
		t.Fatal("could not claim a request nobody is answering")
	}
	ps.HandleCustomNotification(ctx, "sess-2", permissionNotification("req-h", "Read"))

	if err := ps.sendClaimedVerdict(ctx, 42, "req-h", "allow", verdictAutomatic, ""); !errors.Is(err, ErrRequestAnswered) {
		t.Errorf("sendClaimedVerdict returned %v, want the allow reported as refused", err)
	}
	if _, _, got := fresh.recorded(); !slices.Equal(got, []string{"req-h=deny"}) {
		t.Errorf("the new connection got %v, want the held deny", got)
	}
}

// A re-send can also find its held answer while an allow is about to be refused
// because of it: the re-send's own delivery is turned away, and the deny would
// then be nobody's to give.
func TestReplayTurnedAwayIsGivenByWhoeverHoldsTheClaim(t *testing.T) {
	ctx := context.Background()
	ps, _ := raceServer(t, nil)
	ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-t", "Read"))
	if ps.SendPermissionVerdict(ctx, 42, "req-t", "deny") == nil {
		t.Fatal("a deny to a connection that is gone was reported delivered")
	}
	link := attachLink(ps, "sess-1")
	if !ps.claimVerdict("req-t", "allow", verdictAutomatic) {
		t.Fatal("could not claim a request nobody is answering")
	}
	if ps.sendVerdict(ctx, 42, "req-t", "deny", verdictReplayed, "") == nil {
		t.Fatal("two verdicts for one request were delivered at a time")
	}

	if err := ps.sendClaimedVerdict(ctx, 42, "req-t", "allow", verdictAutomatic, ""); !errors.Is(err, ErrRequestAnswered) {
		t.Errorf("sendClaimedVerdict returned %v, want the allow reported as refused", err)
	}
	if _, _, got := link.recorded(); !slices.Equal(got, []string{"req-t=deny"}) {
		t.Errorf("the connection got %v, want the held deny", got)
	}
}

// An agent back on a connection that cannot be reached either gets no third
// try: its answer is held for the next one.
func TestResentToAConnectionGoneTooIsHeld(t *testing.T) {
	ctx := context.Background()
	ps, _ := raceServer(t, nil)
	gone := &raceLink{fakeLink: &fakeLink{id: "sess-2"}, during: func() bool { return false }}
	ps.AttachAgentLink(gone)
	ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "sess-1"}, during: func() bool {
		ps.HandleCustomNotification(ctx, "sess-2", permissionNotification("req-g", "Read"))
		return false
	}})
	ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-g", "Read"))

	done := make(chan error, 1)
	go func() { done <- ps.SendPermissionVerdict(ctx, 42, "req-g", "deny") }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("an answer that reached nobody was reported delivered")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the answer is tried for ever")
	}
	if _, _, got := gone.recorded(); len(got) != 1 {
		t.Errorf("the connection was tried %d times, want once", len(got))
	}
	if got := ps.undeliveredVerdicts["req-g"]; got != "deny" {
		t.Errorf("the answer held is %q, want deny", got)
	}
}

// A native agent's request taken over during the delivery is answered by the
// same try, so not by another one.
func TestNativeRequestTakenOverDuringItsAnswerIsAnsweredOnce(t *testing.T) {
	ctx := context.Background()
	const requestID = "acp1:a:s1:t1"
	ps, _ := raceServer(t, nil)
	fresh := attachLink(ps, "acp1:b")
	ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "acp1:a"}, during: func() bool {
		ps.HandleCustomNotification(ctx, "acp1:b", permissionNotification(requestID, "Read"))
		return false
	}})
	ps.HandleCustomNotification(ctx, "acp1:a", permissionNotification(requestID, "Read"))

	if err := ps.SendPermissionVerdict(ctx, 42, requestID, "allow"); err != nil {
		t.Errorf("SendPermissionVerdict returned %v, want the answer delivered", err)
	}
	if _, _, got := fresh.recorded(); !slices.Equal(got, []string{requestID + "=allow"}) {
		t.Errorf("the new connection got %v, want one allow", got)
	}
}

// A person's newer answer is the one an agent that comes back gets, not the
// older one still held.
func TestResentDuringANewerDenyGetsTheDeny(t *testing.T) {
	ctx := context.Background()
	ps, _ := raceServer(t, nil)
	ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-n", "Read"))
	if ps.SendPermissionVerdict(ctx, 42, "req-n", "allow") == nil {
		t.Fatal("an allow to a connection that is gone was reported delivered")
	}
	fresh := attachLink(ps, "sess-2")
	ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "sess-1"}, during: func() bool {
		ps.HandleCustomNotification(ctx, "sess-2", permissionNotification("req-n", "Read"))
		return true
	}})

	if err := ps.SendPermissionVerdict(ctx, 42, "req-n", "deny"); err != nil {
		t.Errorf("SendPermissionVerdict returned %v, want the deny delivered", err)
	}
	if _, _, got := fresh.recorded(); !slices.Equal(got, []string{"req-n=deny"}) {
		t.Errorf("the new connection got %v, want the newer deny", got)
	}
}

// The card is closed though the connection that brought the answer drops, and
// says which extension decided though its first try failed.
func TestAnswerGivenAgainStillClosesItsCard(t *testing.T) {
	ps, _ := raceServer(t, nil)
	var cards []map[string]any
	ps.updateMessageMetadata = func(ctx context.Context, _, _ int64, metadata any) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		cards = append(cards, metadata.(map[string]any))
		return nil
	}
	attachLink(ps, "sess-2")
	ctx, drop := context.WithCancel(context.Background())
	ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "sess-1"}, during: func() bool {
		drop()
		ps.HandleCustomNotification(context.Background(), "sess-2", permissionNotification("req-c", "Read"))
		return false
	}})
	ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-c", "Read"))

	if err := ps.SendPermissionVerdictFrom(ctx, 42, "req-c", "allow", "auto-reviewer"); err != nil {
		t.Errorf("SendPermissionVerdictFrom returned %v, want the answer delivered", err)
	}
	if len(cards) != 1 || cards[0]["status"] != "allow" || cards[0]["decidedBy"] != "auto-reviewer" {
		t.Errorf("the card was moved to %v, want one allow by auto-reviewer", cards)
	}
}

// A rule's allow that comes due while a re-send is being answered leaves it to
// that one: the agent is answered once.
func TestRuleAllowDueDuringAReplayIsAnsweredOnce(t *testing.T) {
	ctx := context.Background()
	synctest.Test(t, func(t *testing.T) {
		ps, _ := raceServer(t, []string{"Read"})
		link := &raceLink{fakeLink: &fakeLink{id: "sess-2"}, during: func() bool {
			time.Sleep(time.Second)
			return true
		}}
		ps.AttachAgentLink(link)
		ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-d", "Read"))
		ps.HandleCustomNotification(ctx, "sess-2", permissionNotification("req-d", "Read"))
		time.Sleep(time.Second)
		if _, _, got := link.recorded(); !slices.Equal(got, []string{"req-d=allow"}) {
			t.Errorf("the agent got %v, want one allow", got)
		}
	})
}

// A person who refuses while an allow is on its way is not overruled by that
// allow's next try.
func TestDenyDuringAnAllowIsWhatIsTriedNext(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		resent bool
		want   []string // what the old connection is sent, and the new one
	}{
		"the agent asked again":         {resent: true, want: []string{"req-l=allow", "req-l=deny"}},
		"the agent is where it was yet": {want: []string{"req-l=allow", "req-l=deny"}},
	} {
		t.Run(name, func(t *testing.T) {
			ps, _ := raceServer(t, nil)
			fresh := attachLink(ps, "sess-2")
			old := &raceLink{fakeLink: &fakeLink{id: "sess-1"}}
			clicked := false
			old.during = func() bool {
				if clicked {
					return true
				}
				clicked = true
				if ps.SendPermissionVerdict(ctx, 42, "req-l", "deny") == nil {
					t.Error("two verdicts for one request were delivered at a time")
				}
				if tc.resent {
					ps.HandleCustomNotification(ctx, "sess-2", permissionNotification("req-l", "Read"))
				}
				return false
			}
			ps.AttachAgentLink(old)
			ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-l", "Read"))

			if err := ps.SendPermissionVerdictFrom(ctx, 42, "req-l", "allow", "auto-reviewer"); !errors.Is(err, ErrRequestAnswered) {
				t.Errorf("SendPermissionVerdictFrom returned %v, want the allow reported as overruled", err)
			}
			_, _, got := old.recorded()
			_, _, after := fresh.recorded()
			if got = append(got, after...); !slices.Equal(got, tc.want) || tc.resent != (len(after) == 1) {
				t.Errorf("the connections got %v, the new one %v, want %v", got, after, tc.want)
			}
		})
	}
}

// The card says who decided last: the extension's name goes when a person
// overrules its answer, though that one was given already.
func TestDenyAfterAnExtensionsAllowIsThePersons(t *testing.T) {
	ctx := context.Background()
	ps, _ := raceServer(t, nil)
	card := map[string]any{}
	ps.updateMessageMetadata = func(_ context.Context, _, _ int64, metadata any) error {
		maps.Copy(card, metadata.(map[string]any)) // merged, as the repository does
		return nil
	}
	attachLink(ps, "sess-2")
	ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "sess-1"}, during: func() bool {
		ps.HandleCustomNotification(ctx, "sess-2", permissionNotification("req-x", "Read"))
		_ = ps.SendPermissionVerdict(ctx, 42, "req-x", "deny")
		return true
	}})
	ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-x", "Read"))
	_ = ps.SendPermissionVerdictFrom(ctx, 42, "req-x", "allow", "auto-reviewer")

	if card["status"] != "deny" || card["decidedBy"] != nil {
		t.Errorf("the card says %v, want a deny by the person", card)
	}
}

// The same answer given twice is one decision, and tried once.
func TestSameAnswerTwiceIsCountedOnce(t *testing.T) {
	ctx := context.Background()
	ps, rec := raceServer(t, nil)
	link := &raceLink{fakeLink: &fakeLink{id: "sess-1"}}
	link.during = func() bool {
		_ = ps.SendPermissionVerdict(ctx, 42, "req-y", "allow")
		return len(link.verdicts) > 1
	}
	ps.AttachAgentLink(link)
	ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-y", "Read"))
	_ = ps.SendPermissionVerdict(ctx, 42, "req-y", "allow")

	if n := rec.count("permission_manual_allow"); n != 1 || len(link.verdicts) != 1 {
		t.Errorf("one decision was counted %d times and tried %d times, want once", n, len(link.verdicts))
	}
}

// A person who changes their mind twice is held to the last answer, though it
// is the one they began with.
func TestLastOfThreeAnswersIsTheOneGiven(t *testing.T) {
	ctx := context.Background()
	ps, _ := raceServer(t, nil)
	link := &raceLink{fakeLink: &fakeLink{id: "sess-1"}}
	clicks := []string{"allow", "deny"}
	link.during = func() bool {
		if len(clicks) == 0 {
			return true
		}
		_ = ps.SendPermissionVerdict(ctx, 42, "req-v", clicks[0])
		clicks = clicks[1:]
		return false
	}
	ps.AttachAgentLink(link)
	ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-v", "Read"))
	_ = ps.SendPermissionVerdict(ctx, 42, "req-v", "deny")

	if _, _, got := link.recorded(); !slices.Equal(got, []string{"req-v=deny", "req-v=allow", "req-v=deny"}) {
		t.Errorf("the agent was sent %v, want the last deny to be the end of it", got)
	}
}

// A request stopped while its answer is on its way may leave its id to another
// call, which neither gets that answer nor is forgotten with it.
func TestAnswerToAStoppedRequestIsNotForTheNextCall(t *testing.T) {
	ctx := context.Background()
	for name, reached := range map[string]bool{"taken": true, "not taken": false} {
		t.Run(name, func(t *testing.T) {
			ps, _ := raceServer(t, nil)
			next := attachLink(ps, "sess-2")
			ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "sess-1"}, during: func() bool {
				ps.closeRequest(ctx, 42, "req-z")
				ps.HandleCustomNotification(ctx, "sess-2", permissionNotification("req-z", "Bash"))
				return reached
			}})
			ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-z", "Read"))
			_ = ps.SendPermissionVerdict(ctx, 42, "req-z", "allow")

			if _, _, got := next.recorded(); len(got) != 0 {
				t.Errorf("the next call got %v, want nothing", got)
			}
			if got, held := ps.askedBy("req-z"), ps.undeliveredVerdicts["req-z"]; got != "sess-2" || held != "" {
				t.Errorf("the next call waits on %q with %q held, want sess-2 and nothing", got, held)
			}
			if err := ps.SendPermissionVerdict(ctx, 42, "req-z", "deny"); err != nil {
				t.Errorf("the next call's own answer returned %v, want it delivered", err)
			}
		})
	}
}

// A deny that arrives during an allow is held when nobody can be reached, after
// one try of its own.
func TestDenyDuringAnAllowIsHeldWhenNobodyIsReached(t *testing.T) {
	ctx := context.Background()
	ps, _ := raceServer(t, nil)
	link := &raceLink{fakeLink: &fakeLink{id: "sess-1"}}
	tries := 0
	link.during = func() bool {
		if tries++; tries == 1 {
			_ = ps.SendPermissionVerdict(ctx, 42, "req-m", "deny")
		}
		return tries > 5 // far more than there should be
	}
	ps.AttachAgentLink(link)
	ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-m", "Read"))

	if ps.SendPermissionVerdict(ctx, 42, "req-m", "allow") == nil {
		t.Error("an answer that reached nobody was reported delivered")
	}
	if got := ps.undeliveredVerdicts["req-m"]; tries != 2 || got != "deny" {
		t.Errorf("after %d tries the answer held is %q, want deny after 2", tries, got)
	}
}

// An answer under way is for the call it was given for, not for another that
// comes under the same id.
func TestAnswerUnderWayIsNotForAnotherCall(t *testing.T) {
	ctx := context.Background()
	for name, reached := range map[string]bool{"taken": true, "not taken": false} {
		t.Run(name, func(t *testing.T) {
			ps, _ := raceServer(t, nil)
			other := attachLink(ps, "sess-2")
			ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "sess-1"}, during: func() bool {
				ps.HandleCustomNotification(ctx, "sess-2", permissionNotification("req-o", "Bash"))
				return reached
			}})
			ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-o", "Read"))

			if err := ps.SendPermissionVerdict(ctx, 42, "req-o", "allow"); (err == nil) != reached {
				t.Errorf("SendPermissionVerdict returned %v, want it delivered to be %v", err, reached)
			}
			if _, _, got := other.recorded(); len(got) != 0 {
				t.Errorf("another call got %v, want nothing", got)
			}
		})
	}
}

// A turn taken over just as the old connection took the answer, its card not
// closed yet, has the new one waiting on it: the answer is given there too.
func TestNativeRequestTakenOverAsItsAnswerWasTakenIsAnsweredThereToo(t *testing.T) {
	ctx := context.Background()
	const requestID = "acp1:a:s1:t1"
	ps, rec := raceServer(t, nil)
	fresh := attachLink(ps, "acp1:b")
	ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "acp1:a"}, during: func() bool {
		ps.restoreRequest("acp1:b", 42, 7, cardMetadata{RequestID: requestID, ToolName: "Read", Description: "read a file", InputPreview: `{"file_path":"/tmp/x"}`})
		return true
	}})
	ps.HandleCustomNotification(ctx, "acp1:a", permissionNotification(requestID, "Read"))

	if err := ps.SendPermissionVerdict(ctx, 42, requestID, "allow"); err != nil {
		t.Errorf("SendPermissionVerdict returned %v, want the answer delivered", err)
	}
	if _, _, got := fresh.recorded(); !slices.Equal(got, []string{requestID + "=allow"}) {
		t.Errorf("the new connection got %v, want one allow", got)
	}
	if got := ps.askedBy(requestID); got != "" {
		t.Errorf("the request still waits on %q", got)
	}
	if n := rec.count("permission_manual_allow"); n != 1 {
		t.Errorf("one decision was counted %d times", n)
	}
}

// An answer a connection took is delivered, whatever the try for the agent
// that came back meanwhile finds: the person is not told it failed.
func TestAnswerTakenOnceIsNotReportedFailed(t *testing.T) {
	for name, tc := range map[string]struct {
		closed bool   // whether the request is closed before the second try
		held   string // what is left for the next connection
	}{
		"the new connection cannot be reached": {held: "allow"},
		"the request is closed meanwhile":      {closed: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			ps, _ := raceServer(t, nil)
			ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "sess-2"}, during: func() bool { return false }})
			ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "sess-1"}, during: func() bool {
				ps.HandleCustomNotification(ctx, "sess-2", permissionNotification("req-o", "Read"))
				if tc.closed {
					ps.closeRequest(ctx, 42, "req-o")
				}
				return true
			}})
			ps.HandleCustomNotification(ctx, "sess-1", permissionNotification("req-o", "Read"))

			if err := ps.SendPermissionVerdict(ctx, 42, "req-o", "allow"); err != nil {
				t.Errorf("SendPermissionVerdict returned %v, want the delivered answer reported", err)
			}
			if got := ps.undeliveredVerdicts["req-o"]; got != tc.held {
				t.Errorf("the answer held is %q, want %q", got, tc.held)
			}
		})
	}
}

// waitUntilAnswered waits for a request to be answered and forgotten.
func waitUntilAnswered(t *testing.T, ps *WorkspaceServer, requestID string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ps.askedBy(requestID) != ""; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s still waits on %q", requestID, ps.askedBy(requestID))
		}
	}
}

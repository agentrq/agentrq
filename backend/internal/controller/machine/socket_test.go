// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	"github.com/agentrq/agentrq/daemon/wire"
)

// fakeAuth records what the socket asked it to do.
type fakeAuth struct {
	mu      sync.Mutex
	touched []touch
	// touchedHeld says of each touch whether its connection was held.
	touchedHeld []bool
	released    []release
	// releasedSince is the last release\'s.
	releasedSince time.Time
	touchErr      error
	releaseErr    error

	held                   bool
	heldErr                error
	connectErr, contestErr error
	contested              []int64
	// asked counts the questions whether a connection is held.
	asked int
}

func (a *fakeAuth) Connect(_ context.Context, _ Identity, _ string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.held, a.connectErr
}

func (a *fakeAuth) Held(context.Context, Identity) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asked++
	return a.held, a.heldErr
}

func (a *fakeAuth) Contest(_ context.Context, id int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.contested = append(a.contested, id)
	return a.contestErr
}

type touch struct {
	machineID  int64
	instanceID string
}
type release struct {
	machineID  int64
	instanceID string
}

func (a *fakeAuth) AuthenticateMachine(context.Context, string) (Identity, error) {
	return Identity{}, ErrUnknownToken
}

func (a *fakeAuth) Touch(_ context.Context, who Identity, held bool, _ time.Time, inst string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.touchErr != nil {
		return a.touchErr
	}
	a.touched = append(a.touched, touch{who.MachineID, inst})
	a.touchedHeld = append(a.touchedHeld, held)
	return nil
}

func (a *fakeAuth) Release(_ context.Context, id int64, inst string, since time.Time) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.releaseErr != nil {
		return a.releaseErr
	}
	a.released = append(a.released, release{id, inst})
	a.releasedSince = since
	return nil
}

func (a *fakeAuth) counts() (int, int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.touched), len(a.released)
}

func TestBearerToken(t *testing.T) {
	tests := []struct {
		name, header, want string
		wantErr            bool
	}{
		{"ordinary", "Bearer abc123", "abc123", false},
		{"padded", "Bearer   abc123  ", "abc123", false},
		{"no prefix", "abc123", "", true},
		{"wrong scheme", "Basic abc123", "", true},
		{"empty", "", "", true},
		{"prefix only", "Bearer ", "", true},
		// Case matters: "bearer" is not the scheme RFC 6750 defines, and
		// quietly accepting variants makes the check something nobody can
		// reason about.
		{"lowercase scheme", "bearer abc123", "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := BearerToken(tc.header)
			if (err != nil) != tc.wantErr {
				t.Fatalf("BearerToken(%q) error = %v, wantErr %v", tc.header, err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("BearerToken(%q) = %q, want %q", tc.header, got, tc.want)
			}
		})
	}
}

// Identity comes from the token, never from a header. Stating it a second time
// turns a redundancy into a detection signal.
func TestHeaderMismatchIsRefused(t *testing.T) {
	id := Identity{MachineID: 7, UserID: 42}
	decode := func(s string) int64 {
		switch s {
		case "m7":
			return 7
		case "m9":
			return 9
		case "u42":
			return 42
		case "u43":
			return 43
		}
		return 0
	}

	if err := CheckIdentityHeaders(id, "m7", "u42", decode); err != nil {
		t.Errorf("matching headers rejected: %v", err)
	}
	if err := CheckIdentityHeaders(id, "m9", "u42", decode); !errors.Is(err, ErrHeaderMismatch) {
		t.Errorf("machine mismatch error = %v, want ErrHeaderMismatch", err)
	}
	if err := CheckIdentityHeaders(id, "m7", "u43", decode); !errors.Is(err, ErrHeaderMismatch) {
		t.Errorf("user mismatch error = %v, want ErrHeaderMismatch", err)
	}
	moved := id
	moved.FormerUserID = 43
	if err := CheckIdentityHeaders(moved, "m7", "u43", decode); err != nil {
		t.Errorf("a moved machine that names the account it was in: %v", err)
	}
	if err := CheckIdentityHeaders(moved, "m9", "u43", decode); !errors.Is(err, ErrHeaderMismatch) {
		t.Errorf("a moved machine that names another machine: %v", err)
	}
}

// An older daemon that predates the headers is not an attacker, and refusing it
// would make adding a header a breaking change.
func TestAbsentHeadersAreAccepted(t *testing.T) {
	id := Identity{MachineID: 7, UserID: 42}
	decode := func(string) int64 { return 0 }
	if err := CheckIdentityHeaders(id, "", "", decode); err != nil {
		t.Errorf("a daemon sending no identity headers was refused: %v", err)
	}
}

func TestNewSessionRegistersAndRecordsTheInstance(t *testing.T) {
	r := NewRegistry("pod-a")
	auth := &fakeAuth{}
	c := &fakeConn{}

	s, err := NewSession(t.Context(), r, auth, Identity{MachineID: 7, UserID: 42}, c)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if _, err := r.Get(7); err != nil {
		t.Errorf("machine not registered: %v", err)
	}
	touched, _ := auth.counts()
	if touched != 1 || auth.touched[0].instanceID != "pod-a" {
		t.Errorf("connection not recorded against this instance: %+v", auth.touched)
	}

	if err := s.Heartbeat(t.Context()); err != nil {
		t.Fatalf("Heartbeat: %v", err)
	}
	if touched, _ := auth.counts(); touched != 2 {
		t.Errorf("heartbeat not recorded: %d touches", touched)
	}
}

// Registered but unrecorded means another instance cannot find us. Better to
// refuse the connection than serve a machine nothing can route to.
func TestNewSessionUndoesItselfIfTheInstanceCannotBeRecorded(t *testing.T) {
	r := NewRegistry("pod-a")
	auth := &fakeAuth{touchErr: errors.New("database down")}
	c := &fakeConn{}

	if _, err := NewSession(t.Context(), r, auth, Identity{MachineID: 7}, c); err == nil {
		t.Fatal("expected NewSession to fail")
	}
	if _, err := r.Get(7); !errors.Is(err, ErrNotConnected) {
		t.Error("a machine that failed to record was left in the registry")
	}
}

// The old socket is almost always a dead connection nobody has noticed.
func TestASecondConnectionClosesTheOneItDisplaces(t *testing.T) {
	r := NewRegistry("pod-a")
	auth := &fakeAuth{}
	old := &fakeConn{name: "old"}
	fresh := &fakeConn{name: "fresh"}

	if _, err := NewSession(t.Context(), r, auth, Identity{MachineID: 7}, old); err != nil {
		t.Fatal(err)
	}
	if _, err := NewSession(t.Context(), r, auth, Identity{MachineID: 7}, fresh); err != nil {
		t.Fatal(err)
	}

	if !old.isClosed() {
		t.Error("the displaced socket was left open")
	}
	if fresh.isClosed() {
		t.Error("the new socket was closed")
	}
}

func TestCloseClearsTheRegistryAndThePairing(t *testing.T) {
	r := NewRegistry("pod-a")
	auth := &fakeAuth{}
	c := &fakeConn{}

	s, err := NewSession(t.Context(), r, auth, Identity{MachineID: 7}, c)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(t.Context()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if _, err := r.Get(7); !errors.Is(err, ErrNotConnected) {
		t.Error("still registered after Close")
	}
	if !c.isClosed() {
		t.Error("the socket was not closed")
	}
	_, released := auth.counts()
	if released != 1 || auth.released[0].instanceID != "pod-a" {
		t.Errorf("pairing not cleared: %+v", auth.released)
	}
}

// Called from the reader loop ending, from a deferred cleanup, and from
// revocation — all three can happen at once.
func TestCloseIsIdempotent(t *testing.T) {
	r := NewRegistry("pod-a")
	auth := &fakeAuth{}
	s, err := NewSession(t.Context(), r, auth, Identity{MachineID: 7}, &fakeConn{})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _ = s.Close(context.Background()) }()
	}
	wg.Wait()

	if _, released := auth.counts(); released != 1 {
		t.Errorf("the pairing was cleared %d times, want once", released)
	}
}

// The guard that matters: if the daemon has already reconnected, another
// connection owns the pairing and clearing it would unroute a live machine.
func TestALateCloseDoesNotClearAReconnectedMachinesPairing(t *testing.T) {
	r := NewRegistry("pod-a")
	auth := &fakeAuth{}

	old, err := NewSession(t.Context(), r, auth, Identity{MachineID: 7}, &fakeConn{name: "old"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewSession(t.Context(), r, auth, Identity{MachineID: 7}, &fakeConn{name: "fresh"}); err != nil {
		t.Fatal(err)
	}

	// The old session finally notices it is finished and cleans up.
	if err := old.Close(t.Context()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if _, released := auth.counts(); released != 0 {
		t.Errorf("a stale session cleared the live machine's pairing: %+v", auth.released)
	}
	if _, err := r.Get(7); err != nil {
		t.Errorf("the reconnected machine was unrouted: %v", err)
	}
}

// Well under OnlineThreshold, so a machine has to miss several beats before it
// is called offline.
func TestHeartbeatIntervalLeavesRoomBeforeOffline(t *testing.T) {
	if HeartbeatInterval*2 > OnlineThreshold {
		t.Errorf("HeartbeatInterval %v is too close to OnlineThreshold %v", HeartbeatInterval, OnlineThreshold)
	}
}

// A session answers for what its own hello said, and one with no registry
// has said nothing.
func TestSessionHasCapability(t *testing.T) {
	r := NewRegistry("pod-a")
	c := &fakeConn{}
	s, err := NewSession(t.Context(), r, &fakeAuth{}, Identity{MachineID: 7, UserID: 42}, c)
	if err != nil {
		t.Fatal(err)
	}
	if s.HasCapability(wire.CapabilityProfileSessions) {
		t.Error("a daemon that has not said hello has a capability")
	}
	s.SetCapabilities([]string{wire.CapabilityProfileSessions})
	if !s.HasCapability(wire.CapabilityProfileSessions) || s.HasCapability("other") {
		t.Error("the hello's capabilities were not kept as said")
	}
	if (&Session{}).HasCapability(wire.CapabilityProfileSessions) {
		t.Error("a session with no registry has a capability")
	}
}

// A held connection is never one to send to, from the moment it is there, and
// one that takes a machine from another is recorded.
func TestAHeldConnectionIsNotSentTo(t *testing.T) {
	r := NewRegistry("pod-a")
	auth := &fakeAuth{held: true}
	id := Identity{MachineID: 7, UserID: 5}
	s, err := NewSession(t.Context(), r, auth, id, &fakeConn{})
	if err != nil || !s.Held() {
		t.Fatal(err)
	}
	if _, err := r.Get(7); !errors.Is(err, ErrNotConnected) {
		t.Errorf("sent to: %v", err)
	}
	if _, _, err := r.Holding(7, "x"); !errors.Is(err, ErrNotConnected) {
		t.Errorf("held for a launch: %v", err)
	}
	if len(auth.contested) != 0 {
		t.Errorf("contested with nobody: %v", auth.contested)
	}
	s.SetHeld(false, s.Holds())
	if _, err := r.Get(7); err != nil {
		t.Errorf("confirmed, and still not sent to: %v", err)
	}

	auth.held = false
	second, err := NewSession(t.Context(), r, auth, id, &fakeConn{})
	if err != nil || len(auth.contested) != 1 {
		t.Fatalf("%v, contested %v", err, auth.contested)
	}
	// The one it took the machine from has no say in it any more.
	s.SetHeld(true, s.Holds())
	if _, err := r.Get(7); err != nil {
		t.Errorf("held by the connection before: %v", err)
	}
	_ = second

	down := errors.New("down")
	auth.contestErr = down
	if _, err := NewSession(t.Context(), r, auth, id, &fakeConn{}); !errors.Is(err, down) {
		t.Errorf("served though unrecorded: %v", err)
	}
	auth.contestErr, auth.connectErr = nil, down
	if _, err := NewSession(t.Context(), r, auth, id, &fakeConn{}); !errors.Is(err, down) {
		t.Errorf("served though unrecorded: %v", err)
	}
}

// A client that says nothing is held from its next pong, and a question that
// cannot be answered changes nothing.
func TestAPongAsksAgainWhetherToSend(t *testing.T) {
	r, auth := NewRegistry("pod-a"), &fakeAuth{}
	s, err := NewSession(t.Context(), r, auth, Identity{MachineID: 9}, &fakeConn{})
	if err != nil {
		t.Fatal(err)
	}
	down := errors.New("down")
	for _, tc := range []struct {
		held bool
		err  error
		want bool
	}{{true, nil, true}, {false, down, true}, {false, nil, false}} {
		auth.mu.Lock()
		auth.held, auth.heldErr = tc.held, tc.err
		auth.mu.Unlock()
		if err := s.Heartbeat(t.Context()); !errors.Is(err, tc.err) {
			t.Errorf("heartbeat: %v", err)
		}
		if _, err := r.Get(9); s.Held() != tc.want || errors.Is(err, ErrNotConnected) != tc.want {
			t.Errorf("%+v: held %v, sending %v", tc, s.Held(), err)
		}
	}
}

// A stale socket ends, and its pong records no machine as there.
func TestAStaleSocketIsClosed(t *testing.T) {
	r, auth, c := NewRegistry("pod-a"), &fakeAuth{}, &fakeConn{}
	s, err := NewSession(t.Context(), r, auth, Identity{MachineID: 9}, c)
	if err != nil {
		t.Fatal(err)
	}
	auth.mu.Lock()
	auth.heldErr, auth.touched = ErrUnknownToken, nil
	auth.mu.Unlock()
	if err := s.Heartbeat(t.Context()); !errors.Is(err, ErrUnknownToken) || !s.Held() || !c.closed || len(auth.touched) != 0 {
		t.Errorf("%v, held %v, closed %v, touched %v", err, s.Held(), c.closed, auth.touched)
	}
}

// A heartbeat ends the socket of a machine that was removed or disabled, and
// leaves one whose row could not be read.
func TestOnlyARevokedMachinesHeartbeatEndsItsSocket(t *testing.T) {
	for name, tc := range map[string]struct {
		held, touch error
		closed      bool
	}{
		"disabled":              {held: ErrMachineDisabled, closed: true},
		"removed":               {held: dataerr.ErrNotFound, closed: true},
		"removed, then written": {touch: dataerr.ErrNotFound, closed: true},
		"not read":              {held: errors.New("down")},
		"not written":           {touch: errors.New("down")},
	} {
		auth, c := &fakeAuth{}, &fakeConn{}
		s, err := NewSession(t.Context(), NewRegistry("pod-a"), auth, Identity{MachineID: 9}, c)
		if err != nil {
			t.Fatal(err)
		}
		auth.mu.Lock()
		auth.heldErr, auth.touchErr = tc.held, tc.touch
		auth.mu.Unlock()
		want := tc.held
		if want == nil {
			want = tc.touch
		}
		if err := s.Heartbeat(t.Context()); !errors.Is(err, want) || c.closed != tc.closed {
			t.Errorf("%s: %v, closed %v", name, err, c.closed)
		}
	}
}

// A close releases what its own connection wrote, at the time it connected.
func TestAReleaseNamesItsOwnConnection(t *testing.T) {
	auth := &fakeAuth{}
	s, err := NewSession(t.Context(), NewRegistry("a"), auth, Identity{MachineID: 7}, &fakeConn{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	since := s.Identity.Since
	if since.IsZero() || !since.Equal(since.Truncate(time.Microsecond)) || !auth.releasedSince.Equal(since) {
		t.Errorf("connected at %v, released %v", since, auth.releasedSince)
	}
}

// What fails after the row was written takes it back, as its own connection.
func TestAFailedConnectionReleasesWhatItWrote(t *testing.T) {
	down := errors.New("down")
	for name, auth := range map[string]*fakeAuth{
		"connect": {connectErr: down},
		"contest": {contestErr: down},
		"touch":   {touchErr: down},
	} {
		reg := NewRegistry("a")
		reg.Add(7, &fakeConn{}) // so that the one failing displaces another
		if _, err := NewSession(t.Context(), reg, auth, Identity{MachineID: 7}, &fakeConn{}); !errors.Is(err, down) {
			t.Fatalf("%s: %v", name, err)
		}
		if len(auth.released) != 1 || auth.released[0] != (release{7, "a"}) || auth.releasedSince.IsZero() {
			t.Errorf("%s: released %v at %v", name, auth.released, auth.releasedSince)
		}
	}
}

// Each touch says whether its connection is held, the first one too.
func TestATouchSaysWhetherTheConnectionIsHeld(t *testing.T) {
	auth := &fakeAuth{held: true}
	s, err := NewSession(t.Context(), NewRegistry("a"), auth, Identity{MachineID: 7}, &fakeConn{})
	if err != nil {
		t.Fatal(err)
	}
	auth.held = false
	if err := s.Heartbeat(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(auth.touchedHeld, []bool{true, false}) {
		t.Errorf("touched as %v", auth.touchedHeld)
	}
}

// A displaced connection's beat writes nothing: the row is the new one's.
func TestADisplacedConnectionIsNotTouched(t *testing.T) {
	auth := &fakeAuth{}
	reg := NewRegistry("a")
	first, err := NewSession(t.Context(), reg, auth, Identity{MachineID: 7}, &fakeConn{})
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewSession(t.Context(), reg, auth, Identity{MachineID: 7}, &fakeConn{})
	if err != nil {
		t.Fatal(err)
	}
	before := len(auth.touched)
	if err := first.Heartbeat(t.Context()); !errors.Is(err, ErrNotConnected) || len(auth.touched) != before {
		t.Errorf("the displaced one: %v, touched %d times", err, len(auth.touched)-before)
	}
	if err := second.Heartbeat(t.Context()); err != nil || len(auth.touched) != before+1 {
		t.Errorf("the one in its place: %v, touched %d times", err, len(auth.touched)-before)
	}
}

type revokingAuth struct {
	fakeAuth
	registry *Registry
	t        *testing.T
}

func (a *revokingAuth) Touch(_ context.Context, id Identity, _ bool, _ time.Time, _ string) error {
	if a.registry.Count() != 1 {
		a.t.Error("registration must precede the final check")
	}
	if _, err := a.registry.Get(id.MachineID); !errors.Is(err, ErrNotConnected) {
		a.t.Error("connection was reachable before the final check")
	}
	f, _ := wire.ControlFrame(wire.Control{Op: wire.OpKillSession})
	if err := a.registry.sendEnding(id.MachineID, f); !errors.Is(err, ErrNotConnected) {
		a.t.Error("the connection could receive a stop before the final check")
	}
	return ErrMachineDisabled
}

func TestMachineRevokedDuringRegistrationIsNeverReachable(t *testing.T) {
	r := NewRegistry("one")
	auth := &revokingAuth{registry: r, t: t}
	_, err := NewSession(t.Context(), r, auth, Identity{MachineID: 7}, &fakeConn{})
	if !errors.Is(err, ErrMachineDisabled) || r.Count() != 0 || len(auth.released) != 1 {
		t.Fatalf("err %v, connections %d, releases %v", err, r.Count(), auth.released)
	}
}

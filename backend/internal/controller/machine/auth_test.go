// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"context"
	"database/sql/driver"
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// fakeStore is the slice of the repository this package uses.
type fakeStore struct {
	byHash     map[string]model.Machine
	getErr     error
	touched    []touch
	released   []release
	touchErr   error
	releaseErr error

	promoted   []int64
	promoteErr error
	// lost, when set, is run in place of a promotion, which then writes nothing.
	lost func()

	number                            int64
	numberErr, connectErr, contestErr error
	connectedFrom                     []string
	contested                         []int64
}

func (s *fakeStore) GetMachine(_ context.Context, id, _ int64) (model.Machine, error) {
	if s.getErr != nil {
		return model.Machine{}, s.getErr
	}
	for _, m := range s.byHash {
		if m.ID == id {
			return m, nil
		}
	}
	return model.Machine{}, gorm.ErrRecordNotFound
}

func (s *fakeStore) AgentTokenNumber(context.Context, int64) (int64, error) {
	return s.number, s.numberErr
}

func (s *fakeStore) RecordMachineConnection(_ context.Context, _ int64, from, _ string, _, _, _ time.Time) error {
	s.connectedFrom = append(s.connectedFrom, from)
	return s.connectErr
}

func (s *fakeStore) RecordMachineContested(_ context.Context, id int64, _ time.Time) error {
	s.contested = append(s.contested, id)
	return s.contestErr
}

func (s *fakeStore) PromoteMachineToken(_ context.Context, id int64, _, _ string) (bool, error) {
	if s.promoteErr != nil {
		return false, s.promoteErr
	}
	if s.lost != nil {
		s.lost()
		return false, nil
	}
	s.promoted = append(s.promoted, id)
	return true, nil
}

func (s *fakeStore) GetMachineByTokenHash(_ context.Context, hash string) (model.Machine, error) {
	if s.getErr != nil {
		return model.Machine{}, s.getErr
	}
	m, ok := s.byHash[hash]
	if !ok {
		return model.Machine{}, gorm.ErrRecordNotFound
	}
	return m, nil
}

func (s *fakeStore) TouchMachine(_ context.Context, id int64, _ string, _ time.Time, _ bool, _, _ time.Time, inst string) error {
	if s.touchErr != nil {
		return s.touchErr
	}
	s.touched = append(s.touched, touch{id, inst})
	return nil
}

func (s *fakeStore) ReleaseMachine(_ context.Context, id int64, inst string, _ time.Time) error {
	if s.releaseErr != nil {
		return s.releaseErr
	}
	s.released = append(s.released, release{id, inst})
	return nil
}

func storeWith(token string, m model.Machine) *fakeStore {
	m.TokenHash = HashSecret(token)
	return &fakeStore{byHash: map[string]model.Machine{m.TokenHash: m}}
}

func TestAuthenticateMachineResolvesAToken(t *testing.T) {
	st := storeWith("tok-good", model.Machine{ID: 7, UserID: 42, Enabled: true})
	a := StoreAuthenticator{Store: st}

	id, err := a.AuthenticateMachine(t.Context(), "tok-good")
	if err != nil {
		t.Fatalf("AuthenticateMachine: %v", err)
	}
	if id.MachineID != 7 || id.UserID != 42 || id.TokenHash != HashSecret("tok-good") {
		t.Errorf("identity = %+v, want machine 7 user 42", id)
	}
}

func TestAuthenticateMachineRefusesWhatItShould(t *testing.T) {
	good := storeWith("tok-good", model.Machine{ID: 7, UserID: 42, Enabled: true})

	tests := []struct {
		name  string
		store Store
		token string
		want  error
	}{
		{"no token", good, "", ErrNoToken},
		{"unknown token", good, "tok-other", ErrUnknownToken},
		// A database that is away has not said that nobody holds the token.
		{"no database", &fakeStore{getErr: driver.ErrBadConn}, "tok-good", driver.ErrBadConn},
		{"store failure", &fakeStore{getErr: errors.New("database unavailable")}, "tok-good", ErrUnknownToken},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := StoreAuthenticator{Store: tc.store}
			if _, err := a.AuthenticateMachine(t.Context(), tc.token); !errors.Is(err, tc.want) {
				t.Errorf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

// Disabled is reported separately because it is the kill switch, and whoever
// just used it is probably watching the machine disconnect.
func TestDisabledMachineIsDistinguishable(t *testing.T) {
	st := storeWith("tok-good", model.Machine{ID: 7, UserID: 42, Enabled: false})
	a := StoreAuthenticator{Store: st}

	_, err := a.AuthenticateMachine(t.Context(), "tok-good")
	if !errors.Is(err, ErrMachineDisabled) {
		t.Fatalf("error = %v, want ErrMachineDisabled", err)
	}
	// And it must not be confusable with an unknown token, which is the case
	// that deliberately says nothing.
	if errors.Is(err, ErrUnknownToken) {
		t.Error("a disabled machine is reported as an unknown token")
	}
}

// The lookup already matched on the hash; this confirms it in constant time
// rather than trusting the query alone. A stored row whose hash does not
// actually verify must not authenticate.
func TestAuthenticateMachineRechecksTheHash(t *testing.T) {
	st := &fakeStore{byHash: map[string]model.Machine{
		HashSecret("tok-good"): {ID: 7, Enabled: true, TokenHash: "not-the-right-hash"},
	}}
	a := StoreAuthenticator{Store: st}

	if _, err := a.AuthenticateMachine(t.Context(), "tok-good"); !errors.Is(err, ErrUnknownToken) {
		t.Errorf("error = %v, want ErrUnknownToken", err)
	}
}

func TestTouchAndReleasePassThroughToTheStore(t *testing.T) {
	st := storeWith("tok", model.Machine{ID: 7, Enabled: true})
	a := StoreAuthenticator{Store: st}

	if err := a.Touch(t.Context(), Identity{MachineID: 7}, false, time.Now(), "pod-a"); err != nil {
		t.Fatalf("Touch: %v", err)
	}
	if len(st.touched) != 1 || st.touched[0].instanceID != "pod-a" {
		t.Errorf("touched = %+v", st.touched)
	}

	if err := a.Release(t.Context(), 7, "pod-a", time.Now()); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if len(st.released) != 1 || st.released[0].instanceID != "pod-a" {
		t.Errorf("released = %+v", st.released)
	}

	st.touchErr = errors.New("database unavailable")
	if err := a.Touch(t.Context(), Identity{MachineID: 7}, false, time.Now(), "pod-a"); err == nil {
		t.Error("Touch swallowed a store failure")
	}
	st.releaseErr = errors.New("database unavailable")
	if err := a.Release(t.Context(), 7, "pod-a", time.Now()); err == nil {
		t.Error("Release swallowed a store failure")
	}
}

// Conformance, so the socket can be driven by the real store.
var _ Authenticator = StoreAuthenticator{}

// The token a machine was sent ends the one before it by being used.
func TestAuthenticateMachinePromotesTheTokenItWasSent(t *testing.T) {
	st := storeWith("old", model.Machine{ID: 7, UserID: 5, Enabled: true, NextTokenHash: HashSecret("new")})
	m := st.byHash[HashSecret("old")]
	st.byHash[HashSecret("new")] = m
	a := StoreAuthenticator{Store: st}

	if _, err := a.AuthenticateMachine(t.Context(), "old"); err != nil || len(st.promoted) != 0 {
		t.Errorf("the one it has: %v, promoted %v", err, st.promoted)
	}
	if id, err := a.AuthenticateMachine(t.Context(), "new"); err != nil || id.MachineID != 7 || len(st.promoted) != 1 {
		t.Errorf("the one it was sent: %+v, %v, promoted %v", id, err, st.promoted)
	}

	// Not stored, so the old one has not ended: asked again, not refused.
	st.promoteErr = errors.New("down")
	if _, err := a.AuthenticateMachine(t.Context(), "new"); err == nil || errors.Is(err, ErrUnknownToken) {
		t.Errorf("unstored: %v", err)
	}

	// A disabled machine's is left waiting.
	st.promoteErr, st.promoted = nil, nil
	m.Enabled = false
	st.byHash[HashSecret("new")] = m
	if _, err := a.AuthenticateMachine(t.Context(), "new"); !errors.Is(err, ErrMachineDisabled) || len(st.promoted) != 0 {
		t.Errorf("disabled: %v, promoted %v", err, st.promoted)
	}
}

// A connection is held when somebody left since its machine's token was made,
// and it was not let renew from where it comes.
func TestConnectHoldsAMachineSomebodyLeftSince(t *testing.T) {
	st := storeWith("tok", model.Machine{ID: 7, UserID: 5, Enabled: true, TokenNumber: 1, RenewNumber: 2, RenewFrom: "10.0.0.1"})
	a := StoreAuthenticator{Store: st}
	for _, tc := range []struct {
		number int64
		from   string
		want   bool
	}{{0, "10.0.0.2", false}, {1, "10.0.0.2", false}, {2, "10.0.0.1", false}, {2, "10.0.0.2", true}, {3, "10.0.0.1", true}} {
		st.number = tc.number
		held, err := a.Connect(t.Context(), Identity{MachineID: 7, UserID: 5, From: tc.from}, "a")
		if err != nil || held != tc.want {
			t.Errorf("number %d from %s: held %v, %v", tc.number, tc.from, held, err)
		}
	}
	if len(st.connectedFrom) != 5 || st.connectedFrom[0] != "10.0.0.2" {
		t.Errorf("recorded %v", st.connectedFrom)
	}
	if err := a.Contest(t.Context(), 7); err != nil || len(st.contested) != 1 {
		t.Errorf("contested %v, %v", st.contested, err)
	}

	// What cannot be read lets nobody in.
	down := errors.New("down")
	for _, fail := range []*error{&st.connectErr, &st.numberErr, &st.getErr} {
		*fail = down
		if _, err := a.Connect(t.Context(), Identity{MachineID: 7, UserID: 5}, "a"); !errors.Is(err, down) {
			t.Errorf("unreadable: %v", err)
		}
		*fail = nil
	}
}

// A socket whose token was renewed since, on another connection, is not the
// machine's any more.
func TestASocketWithARenewedTokenIsStale(t *testing.T) {
	st := storeWith("new", model.Machine{ID: 7, UserID: 5, Enabled: true})
	st.number = 1
	a := StoreAuthenticator{Store: st}
	for token, want := range map[string]error{"old": ErrUnknownToken, "new": nil} {
		held, err := a.Held(t.Context(), Identity{MachineID: 7, UserID: 5, TokenHash: HashSecret(token)})
		if !errors.Is(err, want) || !held {
			t.Errorf("%s: held %v, %v", token, held, err)
		}
	}
	for _, tc := range []struct {
		token, current, next string
		want                 bool
	}{{"a", "a", "", false}, {"b", "a", "b", false}, {"c", "a", "b", true}, {"", "a", "", false}} {
		if got := Stale(tc.token, tc.current, tc.next); got != tc.want {
			t.Errorf("%+v: %v", tc, got)
		}
	}
}

// A promotion that wrote nothing lets in only a token that is the current one
// by then: another connection with it got there first.
func TestAuthenticateMachineAfterAPromotionThatWroteNothing(t *testing.T) {
	row := model.Machine{ID: 7, UserID: 5, TokenHash: HashSecret("old"), NextTokenHash: HashSecret("new"), Enabled: true}
	for name, tt := range map[string]struct {
		current string
		want    error
	}{
		"promoted by another": {current: "new"},
		"no longer waiting":   {current: "old", want: ErrUnknownToken},
	} {
		st := &fakeStore{byHash: map[string]model.Machine{HashSecret("new"): row}}
		st.lost = func() {
			now := row
			now.TokenHash = HashSecret(tt.current)
			st.byHash[HashSecret("new")] = now
		}
		if _, err := (StoreAuthenticator{Store: st}).AuthenticateMachine(t.Context(), "new"); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestHeldChecksRevocationEvenBeforeTheFirstTokenChange(t *testing.T) {
	st := storeWith("tok", model.Machine{ID: 7, UserID: 5})
	a := StoreAuthenticator{Store: st}
	id := Identity{MachineID: 7, UserID: 5}
	if _, err := a.Held(t.Context(), id); !errors.Is(err, ErrMachineDisabled) {
		t.Errorf("disabled: %v", err)
	}
	delete(st.byHash, HashSecret("tok"))
	if _, err := a.Held(t.Context(), id); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("deleted: %v", err)
	}
}

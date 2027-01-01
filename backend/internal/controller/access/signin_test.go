// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package access

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

func wholeAuthn() *addon.Authn {
	return &addon.Authn{
		Routes:       func(fiber.Router) {},
		Authenticate: func(context.Context, string) (addon.Identity, error) { return addon.Identity{}, nil },
		LoginPage:    func(context.Context) addon.LoginPage { return addon.LoginPage{} },
	}
}

func newTestTokenService(t *testing.T) auth.TokenService {
	t.Helper()
	const secret = "a-test-secret-of-thirty-two-bytes"
	return auth.NewTokenService(auth.TokenConfig{APISecret: secret, MCPSecret: secret})
}

type anyUser struct{ err error }

func (u anyUser) FindUserByID(_ context.Context, id int64) (entity.User, error) {
	return entity.User{ID: id, Email: "a@example.com"}, u.err
}

// What is sent waits a moment on an add-on that hangs, and then not at all for
// a while: the emails of every account share two workers.
func TestIsKeptOut(t *testing.T) {
	var asked atomic.Int32
	answer := func(context.Context) error { return addon.ErrNotSignedIn }
	a := wholeAuthn()
	a.Authenticate = func(ctx context.Context, _ string) (addon.Identity, error) {
		asked.Add(1)
		return addon.Identity{UserID: 3}, answer(ctx)
	}
	authn := NewAuthenticator(newTestTokenService(t), a, 0)
	if none := IsKeptOut(nil, authn, anyUser{}, SendWait); !none(context.Background(), 3) || none(context.Background(), rootaccount.ID) {
		t.Error("without an add-on, only root is sent anything")
	}
	if IsKeptOut(a, authn, anyUser{err: errors.New("no database")}, SendWait)(context.Background(), 3) {
		t.Error("kept out for an account that could not be read")
	}
	out := IsKeptOut(a, authn, anyUser{}, 50*time.Millisecond)
	if !out(context.Background(), 3) {
		t.Error("not kept out")
	}
	// A quick failure is no reason to stop asking.
	answer = func(context.Context) error { return errors.New("down") }
	if out(context.Background(), 3) {
		t.Error("kept out by a failure")
	}
	answer = func(context.Context) error { return addon.ErrNotSignedIn }
	if !out(context.Background(), 3) {
		t.Error("not asked after a failure")
	}
	stuck := make(chan struct{})
	defer close(stuck)
	answer = func(context.Context) error { <-stuck; return nil }
	asked.Store(0)
	began := time.Now()
	for range 20 {
		if out(context.Background(), 3) {
			t.Error("kept out by an add-on that hangs")
		}
	}
	if took := time.Since(began); asked.Load() != 1 || took > 5*time.Second {
		t.Errorf("asked %d times, for %v", asked.Load(), took)
	}
}

// An open connection of an account that is kept out is closed; who the add-on
// lets in is told its organization.
func TestKeptOutAndNewAuthenticator(t *testing.T) {
	tokens := newTestTokenService(t)
	// Without an add-on only root's session is one.
	plain := NewAuthenticator(tokens, nil, 0)
	session, err := tokens.CreateToken("00000000003", "00000000003", "a@example.com", "A", "")
	if err != nil {
		t.Fatal(err)
	}
	if who, err := plain.Authenticate(t.Context(), session); !errors.Is(err, addon.ErrNotSignedIn) {
		t.Errorf("without an add-on, let in %+v, %v", who, err)
	}
	select {
	case <-KeptOut(plain, anyUser{})(t.Context(), 3, 3):
	default:
		t.Error("without an add-on, the connection of one who is not root stays open")
	}
	if KeptOut(plain, anyUser{err: errors.New("no database")})(t.Context(), rootaccount.ID, rootaccount.ID) != nil {
		t.Error("root's connection is watched, and closes when its account cannot be read")
	}
	var out atomic.Bool
	a := wholeAuthn()
	a.Authenticate = func(context.Context, string) (addon.Identity, error) {
		if out.Load() {
			return addon.Identity{}, addon.ErrNotSignedIn
		}
		return addon.Identity{UserID: 3, OrganizationID: 7}, nil
	}
	authn := NewAuthenticator(tokens, a, time.Millisecond)
	who, err := authn.Identify(t.Context(), auth.Identity{PersonID: "00000000003", Email: "a@example.com"})
	if err != nil || who.OrganizationID != 7 {
		t.Errorf("identified as %+v, %v", who, err)
	}
	out.Store(true)
	select {
	case <-KeptOut(authn, anyUser{})(t.Context(), 3, 3):
	case <-time.After(5 * time.Second):
		t.Error("the connection of one kept out stays open")
	}
}

// Somebody with no account of their own is refused at a door, and the account
// itself, where others may work, goes on.
func TestAnAccountWhoseHolderHasNone(t *testing.T) {
	a := wholeAuthn()
	a.Authenticate = func(context.Context, string) (addon.Identity, error) { return addon.Identity{UserID: 3}, nil }
	asked := make(chan struct{}, 100)
	a.NoAccount = &addon.NoAccount{Is: func(_ context.Context, id int64) (bool, error) { return id == 3, nil }}
	a.WorksOn = func(context.Context, int64, int64) (bool, error) { return true, nil }
	authn := NewAuthenticator(newTestTokenService(t), a, time.Millisecond)
	inner := a.Authenticate
	a.Authenticate = func(ctx context.Context, token string) (addon.Identity, error) {
		select {
		case asked <- struct{}{}:
		default:
		}
		return inner(ctx, token)
	}
	out := AccountKeptOut(authn, anyUser{})(t.Context(), 3)
	for range 5 {
		<-asked
	}
	select {
	case <-out:
		t.Error("what the account's agents show is dropped")
	default:
	}
	may := StillAdmitted(authn, anyUser{})
	for name, tc := range map[string]struct {
		person, account int64
		want            error
	}{
		"their own":     {3, 3, auth.ErrNoAccount},
		"another's":     {3, 4, nil},
		"root, its own": {rootaccount.ID, rootaccount.ID, nil},
	} {
		if err := may(t.Context(), tc.person, tc.account); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	for want, failing := range map[error]error{addon.ErrNotSignedIn: entity.ErrNotFound, auth.ErrUnavailable: errors.New("no database")} {
		if err := StillAdmitted(authn, anyUser{err: failing})(t.Context(), 3, 3); !errors.Is(err, want) {
			t.Errorf("%v: %v, want %v", failing, err, want)
		}
	}
}

// The add-on's WorksOn is asked by id, and an open connection to another
// account closes on its no.
func TestKeptOutOfAnotherAccount(t *testing.T) {
	tokens := newTestTokenService(t)
	person, account := monoflake.ID(3).String(), monoflake.ID(9).String()
	var may atomic.Bool
	may.Store(true)
	a := wholeAuthn()
	a.Authenticate = func(context.Context, string) (addon.Identity, error) { return addon.Identity{UserID: 3}, nil }
	a.WorksOn = func(_ context.Context, personID, accountID int64) (bool, error) {
		if personID != 3 || accountID != 9 {
			t.Errorf("asked about %d on %d", personID, accountID)
		}
		return may.Load(), nil
	}
	authn := NewAuthenticator(tokens, a, time.Millisecond)
	if who, err := authn.Identify(t.Context(), auth.Identity{PersonID: person, Account: account, Email: "a@example.com"}); err != nil || who.AccountID() != account {
		t.Errorf("identified as %+v, %v", who, err)
	}
	out := KeptOut(authn, anyUser{})(t.Context(), 3, 9)
	select {
	case <-out:
		t.Fatal("closed while they may")
	case <-time.After(30 * time.Millisecond):
	}
	may.Store(false)
	select {
	case <-out:
	case <-time.After(5 * time.Second):
		t.Error("still open")
	}
}

// A person who is deleted loses their open connections at once, also before the
// deletion was read; a look-up that fails takes nobody's.
func TestKeptOutOfADeletedPerson(t *testing.T) {
	a := wholeAuthn()
	a.Authenticate = func(context.Context, string) (addon.Identity, error) { return addon.Identity{UserID: 3}, nil }
	a.WorksOn = func(context.Context, int64, int64) (bool, error) { return true, nil }
	authn := NewAuthenticator(newTestTokenService(t), a, time.Millisecond)

	for _, account := range []int64{3, 9} {
		select {
		case <-KeptOut(authn, anyUser{err: entity.ErrNotFound})(t.Context(), 3, account):
		case <-time.After(5 * time.Second):
			t.Errorf("the connection of a deleted person to account %d stays open", account)
		}
		select {
		case <-KeptOut(authn, anyUser{err: errors.New("no database")})(t.Context(), 3, account):
			t.Errorf("a failed look-up closed the connection to account %d", account)
		case <-time.After(30 * time.Millisecond):
		}
	}
}

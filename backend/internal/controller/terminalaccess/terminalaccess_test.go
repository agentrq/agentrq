// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package terminalaccess

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
	mock_repository "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
)

// The authorisation boundary for the terminal socket, and the only place the
// attach learns which workspace it belongs to.
//
// That last part is why this is tested rather than left to the wiring: the
// workspace reaches telemetry through this struct and nowhere else, so
// dropping it here would leave every terminal view attributed to no workspace
// with nothing failing anywhere.
func TestLookupDescribesTheAttach(t *testing.T) {
	const userID int64 = 3
	userBase62 := monoflake.ID(userID).String()

	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockRepository(ctrl)
	repo.EXPECT().GetSession(gomock.Any(), int64(500), userID).
		Return(model.Session{ID: 500, UserID: userID, MachineID: 11, WorkspaceID: 70}, nil)
	repo.EXPECT().GetMachine(gomock.Any(), int64(11), userID).
		Return(model.Machine{ID: 11, UserID: userID, InstanceID: "pod-a"}, nil)
	repo.EXPECT().SystemGetUser(gomock.Any(), userID).
		Return(model.User{ID: userID, Name: "Ada"}, nil)

	tokens := newTestTokenService(t)
	l := Lookup{Repo: repo, Tokens: tokens, Authn: auth.NewAuthenticator(tokens)}

	r := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/x/terminal", nil)
	r.AddCookie(&http.Cookie{Name: "at", Value: newTestToken(t, tokens, userBase62)})

	at, err := l.LookupSession(r, 500)
	if err != nil {
		t.Fatal(err)
	}

	if at.MachineID != 11 || at.InstanceID != "pod-a" {
		t.Errorf("machine = %d on %q", at.MachineID, at.InstanceID)
	}
	if at.PersonID != userID || at.AccountID != userID {
		t.Errorf("ids = %d and %d, want %d", at.PersonID, at.AccountID, userID)
	}
	// The line this test exists for.
	if at.WorkspaceID != 70 {
		t.Errorf("workspaceID = %d, want 70 — a terminal view is counted against it", at.WorkspaceID)
	}
	// A display name, never the email address: presence answers "who else is
	// typing" without handing every viewer somebody's contact details.
	if at.ViewerName != "Ada" {
		t.Errorf("viewerName = %q", at.ViewerName)
	}
}

// A user with no name set is still someone, so they get a placeholder rather
// than an empty entry nobody can interpret.
func TestLookupNamesAnAnonymousViewer(t *testing.T) {
	const userID int64 = 3
	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockRepository(ctrl)
	repo.EXPECT().GetSession(gomock.Any(), int64(500), userID).
		Return(model.Session{ID: 500, UserID: userID, MachineID: 11, WorkspaceID: 70}, nil)
	repo.EXPECT().GetMachine(gomock.Any(), int64(11), userID).
		Return(model.Machine{ID: 11, UserID: userID}, nil)
	repo.EXPECT().SystemGetUser(gomock.Any(), userID).Return(model.User{}, errors.New("user not found"))

	tokens := newTestTokenService(t)
	r := httptest.NewRequest(http.MethodGet, "/x", nil)
	r.AddCookie(&http.Cookie{Name: "at", Value: newTestToken(t, tokens, monoflake.ID(userID).String())})

	l := Lookup{Repo: repo, Tokens: tokens, Authn: auth.NewAuthenticator(tokens)}
	at, err := l.LookupSession(r, 500)
	if err != nil {
		t.Fatal(err)
	}
	if at.ViewerName != "Someone" {
		t.Errorf("viewerName = %q, want the placeholder", at.ViewerName)
	}
}

// Every refusal, and all of them empty: the reason is the caller's to decide,
// not this function's to leak.
func TestLookupRefusals(t *testing.T) {
	const userID int64 = 3
	userBase62 := monoflake.ID(userID).String()

	t.Run("no cookie", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		l := Lookup{Repo: mock_repository.NewMockRepository(ctrl), Tokens: newTestTokenService(t), Authn: auth.NewAuthenticator(newTestTokenService(t))}
		if _, err := l.LookupSession(httptest.NewRequest(http.MethodGet, "/x", nil), 500); err == nil {
			t.Fatal("expected a refusal")
		}
	})

	t.Run("unreadable token", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		l := Lookup{Repo: mock_repository.NewMockRepository(ctrl), Tokens: newTestTokenService(t), Authn: auth.NewAuthenticator(newTestTokenService(t))}
		r := httptest.NewRequest(http.MethodGet, "/x", nil)
		r.AddCookie(&http.Cookie{Name: "at", Value: "not-a-token"})
		if _, err := l.LookupSession(r, 500); err == nil {
			t.Fatal("expected a refusal")
		}
	})

	// Scoped to the user by the query itself: a session belonging to somebody
	// else is not found, which is also the right thing to tell the caller.
	t.Run("somebody else's session", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockRepository(ctrl)
		repo.EXPECT().GetSession(gomock.Any(), int64(500), userID).
			Return(model.Session{}, errors.New("not found"))
		tokens := newTestTokenService(t)
		r := httptest.NewRequest(http.MethodGet, "/x", nil)
		r.AddCookie(&http.Cookie{Name: "at", Value: newTestToken(t, tokens, userBase62)})
		l := Lookup{Repo: repo, Tokens: tokens, Authn: auth.NewAuthenticator(tokens)}
		if _, err := l.LookupSession(r, 500); err == nil {
			t.Fatal("expected a refusal")
		}
	})

	t.Run("machine gone", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockRepository(ctrl)
		repo.EXPECT().GetSession(gomock.Any(), int64(500), userID).
			Return(model.Session{ID: 500, UserID: userID, MachineID: 11}, nil)
		repo.EXPECT().GetMachine(gomock.Any(), int64(11), userID).
			Return(model.Machine{}, errors.New("not found"))
		tokens := newTestTokenService(t)
		r := httptest.NewRequest(http.MethodGet, "/x", nil)
		r.AddCookie(&http.Cookie{Name: "at", Value: newTestToken(t, tokens, userBase62)})
		l := Lookup{Repo: repo, Tokens: tokens, Authn: auth.NewAuthenticator(tokens)}
		if _, err := l.LookupSession(r, 500); err == nil {
			t.Fatal("expected a refusal")
		}
	})
}

// The credential the desktop app can actually present.
//
// The cookie half of this is covered above; this is the other half, and the
// reason the endpoint has two. A terminal socket from the desktop app is a
// cross-site request from an app:// page, so the browser withholds the
// SameSite=Lax `at` cookie from it — which is why that build sat on
// "connecting" while the browser's terminal worked.
func TestLookupAcceptsATerminalTicket(t *testing.T) {
	const userID int64 = 3
	userBase62 := monoflake.ID(userID).String()

	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockRepository(ctrl)
	repo.EXPECT().GetSession(gomock.Any(), int64(500), userID).
		Return(model.Session{ID: 500, UserID: userID, MachineID: 11, WorkspaceID: 70}, nil)
	repo.EXPECT().GetMachine(gomock.Any(), int64(11), userID).
		Return(model.Machine{ID: 11, UserID: userID, InstanceID: "pod-a"}, nil)
	repo.EXPECT().SystemGetUser(gomock.Any(), userID).
		Return(model.User{ID: userID, Name: "Ada"}, nil).Times(2) // asked about, and named

	tokens := newTestTokenService(t)
	ticket, err := tokens.CreateTerminalTicket(userBase62, userBase62, "500")
	if err != nil {
		t.Fatal(err)
	}

	// No cookie at all, which is the situation being reproduced.
	r := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/x/terminal?ticket="+ticket, nil)

	at, err := Lookup{Repo: repo, Tokens: tokens, Authn: auth.NewAuthenticator(tokens)}.LookupSession(r, 500)
	if err != nil {
		t.Fatalf("a ticket-authenticated attach was refused: %v", err)
	}
	if at.PersonID != userID || at.AccountID != userID || at.WorkspaceID != 70 || at.ViewerName != "Ada" {
		t.Errorf("attach = %+v — a ticket must describe the same viewer a cookie does", at)
	}
}

// A ticket from before its person lost their own account attaches to nothing.
func TestLookupAsksAboutATicketToOnesOwnAccount(t *testing.T) {
	const userID int64 = 3
	id := monoflake.ID(userID).String()
	repo := mock_repository.NewMockRepository(gomock.NewController(t))
	repo.EXPECT().SystemGetUser(gomock.Any(), userID).Return(model.User{ID: userID}, nil)
	tokens := newTestTokenService(t)
	ticket, err := tokens.CreateTerminalTicket(id, id, "500")
	if err != nil {
		t.Fatal(err)
	}
	authn := auth.NewAddOnAuthenticator(tokens, 0, func(context.Context, string) (auth.Identity, error) {
		return auth.Identity{PersonID: id}, nil
	}, nil, func(context.Context, string) (bool, error) { return true, nil })
	r := httptest.NewRequest(http.MethodGet, "/x?ticket="+ticket, nil)
	if _, err := (Lookup{Repo: repo, Tokens: tokens, Authn: authn}).LookupSession(r, 500); !errors.Is(err, auth.ErrNoAccount) {
		t.Errorf("attached, %v", err)
	}
}

// What a ticket must not do. Each of these would be a way to watch a terminal
// the holder was never given.
func TestLookupTicketRefusals(t *testing.T) {
	const userID int64 = 3
	userBase62 := monoflake.ID(userID).String()

	// The repository is never reached in any of these: the credential is
	// refused before anything is read, so a strict mock with no expectations
	// is itself the assertion.
	newLookup := func(t *testing.T) (Lookup, auth.TokenService) {
		t.Helper()
		tokens := newTestTokenService(t)
		repo := mock_repository.NewMockRepository(gomock.NewController(t))
		return Lookup{Repo: repo, Tokens: tokens, Authn: auth.NewAuthenticator(tokens)}, tokens
	}

	t.Run("a ticket for another session", func(t *testing.T) {
		lookup, tokens := newLookup(t)
		ticket, err := tokens.CreateTerminalTicket(userBase62, userBase62, "501")
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodGet, "/x?ticket="+ticket, nil)
		if _, err := lookup.LookupSession(r, 500); err == nil {
			t.Fatal("a ticket for session 501 attached to 500")
		}
	})

	// A valid ticket that names nobody reads nothing: there is no user to
	// scope the session's lookup to.
	t.Run("a ticket with no subject", func(t *testing.T) {
		lookup, tokens := newLookup(t)
		ticket, err := tokens.CreateTerminalTicket("", "", "500")
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodGet, "/x?ticket="+ticket, nil)
		if _, err := lookup.LookupSession(r, 500); err == nil {
			t.Fatal("a ticket naming nobody attached")
		}
	})

	// The access token is what a page holds already. If it worked here, the
	// cookie's contents would become a URL parameter that opens any terminal
	// on the account.
	t.Run("an access token in the ticket parameter", func(t *testing.T) {
		lookup, tokens := newLookup(t)
		r := httptest.NewRequest(http.MethodGet, "/x?ticket="+newTestToken(t, tokens, userBase62), nil)
		if _, err := lookup.LookupSession(r, 500); err == nil {
			t.Fatal("an access token was accepted in the URL")
		}
	})

	// A present-but-unusable ticket must not fall through to the cookie. It
	// would turn every refusal above into "try the other credential", and the
	// narrow scope of a ticket would stop meaning anything.
	t.Run("a bad ticket does not fall back to a good cookie", func(t *testing.T) {
		lookup, tokens := newLookup(t)
		wrong, err := tokens.CreateTerminalTicket(userBase62, userBase62, "501")
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodGet, "/x?ticket="+wrong, nil)
		r.AddCookie(&http.Cookie{Name: "at", Value: newTestToken(t, tokens, userBase62)})
		if _, err := lookup.LookupSession(r, 500); err == nil {
			t.Fatal("a refused ticket was rescued by the cookie")
		}
	})

	t.Run("nonsense", func(t *testing.T) {
		lookup, _ := newLookup(t)
		r := httptest.NewRequest(http.MethodGet, "/x?ticket=not-a-token", nil)
		if _, err := lookup.LookupSession(r, 500); err == nil {
			t.Fatal("expected a refusal")
		}
	})
}

// A stub that records what it was asked to count.

func newTestTokenService(t *testing.T) auth.TokenService {
	t.Helper()
	return auth.NewTokenService(auth.TokenConfig{APISecret: "terminal-access-test-secret", MCPSecret: "terminal-access-test-secret"})
}

func newTestToken(t *testing.T, svc auth.TokenService, userID string) string {
	t.Helper()
	token, err := svc.CreateToken(userID, userID, userID+"@example.com", "Test User", "")
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	return token
}

// An add-on that decides is asked about the session's workspace and machine,
// and its answer is the lookup's.
func TestLookupAsksTheAddOn(t *testing.T) {
	const userID int64 = 3
	tokens := newTestTokenService(t)
	noAccount := errors.New("no such user")
	for _, refusal := range []error{nil, errors.New("no"), noAccount} {
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockRepository(ctrl)
		repo.EXPECT().GetSession(gomock.Any(), int64(500), userID).
			Return(model.Session{ID: 500, UserID: userID, MachineID: 11, WorkspaceID: 70}, nil)
		repo.EXPECT().GetMachine(gomock.Any(), int64(11), userID).Return(model.Machine{ID: 11, UserID: userID}, nil)
		// Read once, for the question and for the name shown.
		var userErr error
		if refusal == noAccount {
			userErr = noAccount
		}
		repo.EXPECT().SystemGetUser(gomock.Any(), userID).Return(model.User{Name: "Ada", Email: "ada@example.com"}, userErr)
		watched := false
		l := Lookup{Repo: repo, Tokens: tokens, Authn: auth.NewAuthenticator(tokens),
			Allowed: func(_ *http.Request, who auth.Identity, workspace, mach int64) (machine.Watch, error) {
				if who.PersonID != monoflake.ID(userID).String() || who.Email != "ada@example.com" || workspace != 70 || mach != 11 || userErr != nil {
					t.Errorf("asked about %+v %d %d", who, workspace, mach)
				}
				return func(context.Context, <-chan struct{}) <-chan struct{} { watched = true; return nil }, refusal
			}}
		r := httptest.NewRequest(http.MethodGet, "/x", nil)
		r.AddCookie(&http.Cookie{Name: "at", Value: newTestToken(t, tokens, monoflake.ID(userID).String())})

		at, err := l.LookupSession(r, 500)
		if !errors.Is(err, refusal) {
			t.Fatalf("lookup: %v, want %v", err, refusal)
		}
		if refusal == nil {
			at.Watch(r.Context(), nil)
			if !watched {
				t.Error("the attach carries no watch")
			}
		}
	}
}

// A session that is not there is asked about all the same, as id 0: an add-on
// that does not answer must not tell it from one that is.
func TestAMissingSessionIsAskedAbout(t *testing.T) {
	const userID = int64(3)
	for refusal, want := range map[error]error{
		nil:                  base.ErrNotFound,
		authz.ErrForbidden:   authz.ErrForbidden,
		authz.ErrUnavailable: authz.ErrUnavailable,
	} {
		tokens := newTestTokenService(t)
		repo := mock_repository.NewMockRepository(gomock.NewController(t))
		repo.EXPECT().GetSession(gomock.Any(), int64(500), userID).Return(model.Session{}, base.ErrNotFound)
		repo.EXPECT().SystemGetUser(gomock.Any(), userID).Return(model.User{}, nil)
		l := Lookup{Repo: repo, Tokens: tokens, Authn: auth.NewAuthenticator(tokens),
			Allowed: func(_ *http.Request, _ auth.Identity, workspace, mach int64) (machine.Watch, error) {
				if workspace != 0 || mach != 0 {
					t.Errorf("asked about %d %d", workspace, mach)
				}
				return nil, refusal
			}}
		r := httptest.NewRequest(http.MethodGet, "/x", nil)
		r.AddCookie(&http.Cookie{Name: "at", Value: newTestToken(t, tokens, monoflake.ID(userID).String())})
		if _, err := l.LookupSession(r, 500); !errors.Is(err, want) {
			t.Errorf("%v: %v, want %v", refusal, err, want)
		}
	}
}

// Nobody opens a terminal of a closed account, and nothing is read for it, by
// a ticket made while it was open either.
func TestLookupRefusesAClosedAccount(t *testing.T) {
	const personID, accountID int64 = 9, 3
	tokens := newTestTokenService(t)
	ticket, err := tokens.CreateTerminalTicket(monoflake.ID(personID).String(), monoflake.ID(accountID).String(), "500")
	if err != nil {
		t.Fatal(err)
	}
	repo := mock_repository.NewMockRepository(gomock.NewController(t))
	l := Lookup{Repo: repo, Tokens: tokens, Authn: auth.NewAuthenticator(tokens), Closed: func(id int64) bool { return id == accountID }}
	if _, err := l.LookupSession(httptest.NewRequest(http.MethodGet, "/x?ticket="+ticket, nil), 500); err == nil {
		t.Error("a closed account was let in")
	}
}

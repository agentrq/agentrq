// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
)

func newAuthenticatorTokens() TokenService {
	return NewTokenService(TokenConfig{APISecret: "api", MCPSecret: "mcp"})
}

func TestAuthenticator(t *testing.T) {
	ctx, tokens := context.Background(), newAuthenticatorTokens()
	session, _ := tokens.CreateToken("0000000000A", "0000000000A", "a@b.com", "A", "pic")
	want := Identity{PersonID: "0000000000A", Email: "a@b.com", Name: "A", Picture: "pic"}
	for name, a := range map[string]Authenticator{"own": NewAuthenticator(tokens), "nil": AuthenticatorOr(nil, tokens), "given": AuthenticatorOr(NewAuthenticator(tokens), nil)} {
		if got, err := a.Authenticate(ctx, session); err != nil || got != want {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
		refresh, _ := tokens.CreateRefreshToken("0000000000A")
		if got, err := a.Authenticate(ctx, refresh); err == nil || got != (Identity{}) {
			t.Errorf("%s: a refresh token is %+v, %v", name, got, err)
		}
	}
	if c := want.Claims(); c.Subject != want.PersonID || !HasAudience(c, ActorHumanAudience) || c.Email != want.Email || c.Name != want.Name || c.Picture != want.Picture {
		t.Errorf("claims %+v", c)
	}
}

// An add-on may refuse a session or name its organization. It never sees a
// token the server refuses, or root's, and never makes one account another.
func TestAddOnAuthenticator(t *testing.T) {
	ctx, tokens := context.Background(), newAuthenticatorTokens()
	mine, _ := tokens.CreateToken("0000000000A", "0000000000A", "a@b.com", "A", "")
	root, _ := tokens.CreateToken("0000000000B", "0000000000B", rootaccount.Email, "Root", "")
	refused := errors.New("refused")
	for name, tc := range map[string]struct {
		token  string
		answer Identity
		err    error
		asked  bool
		want   Identity
		wanted error
	}{
		"an organization": {mine, Identity{PersonID: "0000000000A", OrganizationID: 7, Email: rootaccount.Email}, nil, true, Identity{PersonID: "0000000000A", OrganizationID: 7, Email: "a@b.com", Name: "A"}, nil},
		"refused":         {mine, Identity{PersonID: "0000000000A"}, refused, true, Identity{}, refused},
		"another account": {mine, Identity{PersonID: "0000000000C"}, nil, true, Identity{}, errAnotherAccount},
		"nobody":          {mine, Identity{}, nil, true, Identity{}, errAnotherAccount},
		"root":            {root, Identity{}, refused, false, Identity{PersonID: "0000000000B", Email: rootaccount.Email, Name: "Root"}, nil},
	} {
		asked := false
		a := NewAddOnAuthenticator(tokens, 0, func(_ context.Context, token string) (Identity, error) {
			asked = token == tc.token
			return tc.answer, tc.err
		}, nil)
		if got, err := a.Authenticate(ctx, tc.token); got != tc.want || !errors.Is(err, tc.wanted) || asked != tc.asked {
			t.Errorf("%s: %+v, %v, asked %v", name, got, err, asked)
		}
	}
	a := NewAddOnAuthenticator(tokens, 0, func(context.Context, string) (Identity, error) {
		t.Error("asked about a token the server refuses")
		return Identity{PersonID: "0000000000A"}, nil
	}, nil)
	if _, err := a.Authenticate(ctx, "not.a.token"); err == nil {
		t.Error("an invalid token was let in")
	}
}

// Someone let in before is asked about by account, with a token of the
// server's own, so an expired one of theirs does not stand in the way.
func TestRecheck(t *testing.T) {
	ctx, tokens := context.Background(), newAuthenticatorTokens()
	ada := Identity{PersonID: "0000000000A", Email: "a@b.com", Name: "A", Picture: "pic"}
	if err := NewAuthenticator(tokens).Recheck(ctx, ada); err != nil {
		t.Errorf("the server's own: %v", err)
	}
	refused := errors.New("refused")
	for name, tc := range map[string]struct {
		who    Identity
		answer Identity
		err    error
		want   error
	}{
		"still in":        {ada, ada, nil, nil},
		"refused":         {ada, Identity{}, refused, refused},
		"another account": {ada, Identity{PersonID: "0000000000C"}, nil, errAnotherAccount},
		"root":            {Identity{PersonID: "0000000000B", Email: rootaccount.Email}, Identity{}, refused, nil},
	} {
		a := NewAddOnAuthenticator(tokens, 0, func(ctx context.Context, token string) (Identity, error) {
			if got, err := NewAuthenticator(tokens).Authenticate(ctx, token); err != nil || got != tc.who {
				t.Errorf("%s: asked about %+v, %v", name, got, err)
			}
			return tc.answer, tc.err
		}, nil)
		if err := a.Recheck(ctx, tc.who); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if err := NewAddOnAuthenticator(unsigned{tokens}, 0, nil, nil).Recheck(ctx, ada); err != errNotSessionToken {
		t.Errorf("a token that cannot be signed: %v", err)
	}
}

// Only addon.ErrNotSignedIn keeps a person out. Anything else, no answer in
// time too, is the add-on failing, and says so.
func TestTheAddOnFailing(t *testing.T) {
	tokens := newAuthenticatorTokens()
	mine, _ := tokens.CreateToken("0000000000A", "0000000000A", "a@b.com", "A", "")
	for name, tc := range map[string]struct {
		answer Identity
		err    error
		fails  bool
	}{
		"kept out":        {Identity{}, fmt.Errorf("left: %w", addon.ErrNotSignedIn), false},
		"down":            {Identity{}, errors.New("no database"), true},
		"another account": {Identity{PersonID: "0000000000C"}, nil, true},
	} {
		a := NewAddOnAuthenticator(tokens, 0, func(ctx context.Context, _ string) (Identity, error) {
			if by, ok := ctx.Deadline(); !ok || time.Until(by) > askWait {
				t.Errorf("%s: asked with no time limit", name)
			}
			return tc.answer, tc.err
		}, nil)
		if _, err := a.Authenticate(context.Background(), mine); err == nil || errors.Is(err, ErrUnavailable) != tc.fails || errors.Is(err, addon.ErrNotSignedIn) == tc.fails {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Fiber writes the next request over a token's memory. The add-on may keep it.
func TestTheAddOnMayKeepTheToken(t *testing.T) {
	tokens := newAuthenticatorTokens()
	mine, _ := tokens.CreateToken("0000000000A", "0000000000A", "a@b.com", "A", "")
	memory := []byte(mine)
	var kept string
	a := NewAddOnAuthenticator(tokens, 0, func(_ context.Context, token string) (Identity, error) {
		kept = token
		return Identity{PersonID: "0000000000A"}, nil
	}, nil)
	if _, err := a.Authenticate(context.Background(), unsafe.String(&memory[0], len(memory))); err != nil {
		t.Fatal(err)
	}
	copy(memory, "overwritten")
	if kept != mine {
		t.Errorf("the token kept became %q", kept)
	}
}

// An open connection is watched until it ends or its person is kept out. A
// failure to read who they are, or to answer, is asked about again.
func TestWatch(t *testing.T) {
	tokens := newAuthenticatorTokens()
	ada := Identity{PersonID: "0000000000A", Email: "a@b.com"}
	if NewAuthenticator(tokens).Watch(context.Background(), nil) != nil {
		t.Error("the server's own check watches")
	}
	answers := []error{nil, errors.New("no database"), addon.ErrNotSignedIn}
	reads, asked := 0, 0
	a := NewAddOnAuthenticator(tokens, time.Millisecond, func(context.Context, string) (Identity, error) {
		asked++
		return ada, answers[asked-1]
	}, nil)
	out := a.Watch(context.Background(), func(context.Context) (Identity, error) {
		if reads++; reads == 1 {
			return Identity{}, errors.New("no database")
		}
		return ada, nil
	})
	select {
	case <-out:
		if asked != len(answers) || reads != len(answers)+1 {
			t.Errorf("read %d times and asked %d", reads, asked)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("never told that the person is kept out")
	}

	ctx, cancel := context.WithCancel(context.Background())
	var after atomic.Int32
	out = a.Watch(ctx, func(context.Context) (Identity, error) { after.Add(1); return ada, errors.New("no database") })
	cancel()
	time.Sleep(20 * time.Millisecond)
	n := after.Load()
	time.Sleep(20 * time.Millisecond)
	select {
	case <-out:
		t.Error("the end of the connection was told as its person kept out")
	default:
	}
	if after.Load() != n {
		t.Error("still watching a connection that ended")
	}
}

// The organization a recheck answers is the selected account's, asked for only
// once the person may work there.
func TestIdentifyAnswersTheSelectedAccountsOrganization(t *testing.T) {
	const person, second = "0000000000A", "0000000000C"
	tokens := newAuthenticatorTokens()
	may, fails := true, error(nil)
	var asked []string
	a := NewAddOnAuthenticator(tokens, 0, func(_ context.Context, token string) (Identity, error) {
		claims, err := tokens.ValidateSessionToken(token)
		if err != nil {
			return Identity{}, err
		}
		asked = append(asked, claims.Account)
		if claims.Account == second {
			return Identity{PersonID: person, OrganizationID: 2, OrganizationName: "Second"}, fails
		}
		return Identity{PersonID: person, OrganizationID: 1, OrganizationName: "First"}, nil
	}, func(context.Context, string, string) (bool, error) { return may, nil })
	who := Identity{PersonID: person, Account: second, Email: "a@b.com"}

	got, err := a.Identify(t.Context(), who)
	if err != nil || got.Account != second || got.OrganizationID != 2 || got.OrganizationName != "Second" {
		t.Errorf("a second account: %+v, %v", got, err)
	}
	if got, err := a.Identify(t.Context(), Identity{PersonID: person}); err != nil || got.OrganizationID != 1 {
		t.Errorf("their own: %+v, %v", got, err)
	}

	asked = nil
	if err := a.Recheck(t.Context(), who); err != nil || !slices.Equal(asked, []string{""}) {
		t.Errorf("a recheck asked about %q, %v", asked, err)
	}

	fails = errors.New("no database")
	if _, err := a.Identify(t.Context(), who); !errors.Is(err, ErrUnavailable) {
		t.Errorf("no organization to be had: %v", err)
	}

	unsigned := NewAddOnAuthenticator(noTokensForOthers{tokens}, 0, func(context.Context, string) (Identity, error) {
		return Identity{PersonID: person}, nil
	}, func(context.Context, string, string) (bool, error) { return true, nil })
	if _, err := unsigned.Identify(t.Context(), who); !errors.Is(err, errNoToken) {
		t.Errorf("no token on the account: %v", err)
	}

	may, asked = false, nil
	if _, err := a.Identify(t.Context(), who); !errors.Is(err, ErrAccountNotAllowed) || !slices.Equal(asked, []string{""}) {
		t.Errorf("once refused: asked about %q, %v", asked, err)
	}
}

var errNoToken = errors.New("no token")

// noTokensForOthers signs no session on another account than the person's.
type noTokensForOthers struct{ TokenService }

func (n noTokensForOthers) CreateToken(personID, accountID, email, name, picture string) (string, error) {
	if accountID != personID {
		return "", errNoToken
	}
	return n.TokenService.CreateToken(personID, accountID, email, name, picture)
}

// An add-on that hangs whatever ctx says, or panics, is one that failed: the
// request goes on without it.
func TestAskAddOn(t *testing.T) {
	stuck := make(chan struct{})
	defer close(stuck)
	for name, ask := range map[string]func(context.Context) (string, error){
		"hangs":  func(context.Context) (string, error) { <-stuck; return "late", nil },
		"panics": func(context.Context) (string, error) { panic("no such member") },
	} {
		if got, err := AskAddOn(context.Background(), 20*time.Millisecond, ask); got != "" || !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	refused := errors.New("refused")
	if got, err := AskAddOn(context.Background(), time.Minute, func(context.Context) (string, error) { return "now", refused }); got != "now" || err != refused {
		t.Errorf("answers: %q, %v", got, err)
	}
}

// What an add-on answers once its ctx ends is still in time.
func TestAskAddOnTakesAnAnswerAtTheDeadline(t *testing.T) {
	for range 20 {
		got, err := AskAddOn(context.Background(), 200*time.Millisecond, func(ctx context.Context) (string, error) {
			<-ctx.Done()
			return "what there is", nil
		})
		if got != "what there is" || err != nil {
			t.Fatalf("%q, %v", got, err)
		}
	}
}

// A connection is asked about as it opens, not first after a while.
func TestWatchAsksAtOnce(t *testing.T) {
	a := NewAddOnAuthenticator(newAuthenticatorTokens(), time.Hour, func(context.Context, string) (Identity, error) {
		return Identity{}, addon.ErrNotSignedIn
	}, nil)
	select {
	case <-a.Watch(context.Background(), func(context.Context) (Identity, error) { return Identity{PersonID: "0000000000A"}, nil }):
	case <-time.After(5 * time.Second):
		t.Fatal("not asked as the connection opened")
	}
}

// A panic in a watch would end the server: no request is there to recover it.
func TestWatchSurvivesAnAddOnThatPanics(t *testing.T) {
	asked := 0
	a := NewAddOnAuthenticator(newAuthenticatorTokens(), time.Millisecond, func(context.Context, string) (Identity, error) {
		if asked++; asked == 1 {
			panic("no such member")
		}
		return Identity{}, addon.ErrNotSignedIn
	}, nil)
	select {
	case <-a.Watch(context.Background(), func(context.Context) (Identity, error) { return Identity{PersonID: "0000000000A"}, nil }):
	case <-time.After(5 * time.Second):
		t.Fatal("not asked again after a panic")
	}
}

// A panic's value may quote an address: its line keeps the token out.
func TestAnAddOnsPanicIsLoggedScrubbed(t *testing.T) {
	var log bytes.Buffer
	old := zlog.Logger
	t.Cleanup(func() { zlog.Logger = old })
	zlog.Logger = zerolog.New(&log)

	_, err := AskAddOn(context.Background(), time.Minute, func(context.Context) (Identity, error) {
		panic("asking /mcp?token=kept-out")
	})
	if !errors.Is(err, ErrUnavailable) || !strings.Contains(log.String(), `"panic":"asking /mcp?token=*"`) {
		t.Errorf("err %v, log = %s", err, log.String())
	}
}

type unsigned struct{ TokenService }

func (unsigned) CreateToken(_, _, _, _, _ string) (string, error) { return "", errNotSessionToken }

// Who a session stands for is the Authenticator's to say. A reader that asked
// ValidateSessionToken itself would let in the people an add-on keeps out.
func TestOnlyTheAuthenticatorValidatesSessions(t *testing.T) {
	backend := filepath.Join("..", "..", "..")
	own := filepath.Join(backend, "internal", "service", "auth", "authenticator.go")
	calls := 0
	err := filepath.WalkDir(backend, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "mocks" {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		files := token.NewFileSet()
		f, err := parser.ParseFile(files, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if s, ok := n.(*ast.SelectorExpr); ok && s.Sel.Name == "ValidateSessionToken" {
				if calls++; path != own {
					t.Errorf("%s reads a session itself: ask the auth.Authenticator", files.Position(s.Pos()))
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls == 0 {
		t.Error("found no caller at all: the test looks in the wrong place")
	}
}

// Without an add-on a person is who their session says.
func TestIdentifyWithoutAnAddOn(t *testing.T) {
	who := Identity{PersonID: "u", Email: "a@example.com"}
	if got, err := NewAuthenticator(nil).Identify(t.Context(), who); err != nil || got != who {
		t.Errorf("identified %+v %v", got, err)
	}
}

// With no add-on that signs people in, root's session alone is one, at every
// question: a session made before is refused like a new one.
func TestRootAuthenticator(t *testing.T) {
	tokens := newAuthenticatorTokens()
	a := NewRootAuthenticator(tokens)
	session := func(email string) string {
		t.Helper()
		token, err := tokens.CreateToken("00000000001", "00000000001", email, "N", "p")
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	root := Identity{PersonID: "00000000001", Email: rootaccount.Email, Name: "N", Picture: "p"}
	person := Identity{PersonID: "00000000003", Email: "a@example.com"}

	if who, err := a.Authenticate(t.Context(), session(rootaccount.Email)); err != nil || who != root {
		t.Errorf("root: %+v, %v", who, err)
	}
	if who, err := a.Authenticate(t.Context(), session("a@example.com")); !errors.Is(err, addon.ErrNotSignedIn) || who != (Identity{}) {
		t.Errorf("a person: %+v, %v", who, err)
	}
	if _, err := a.Authenticate(t.Context(), "not a token"); err == nil {
		t.Error("let in no session")
	}
	if err := a.Recheck(t.Context(), root); err != nil {
		t.Errorf("root, asked again: %v", err)
	}
	if err := a.Recheck(t.Context(), person); !errors.Is(err, addon.ErrNotSignedIn) {
		t.Errorf("a person, asked again: %v", err)
	}
	if who, err := a.Identify(t.Context(), person); !errors.Is(err, addon.ErrNotSignedIn) || who != (Identity{}) {
		t.Errorf("a person, identified: %+v, %v", who, err)
	}

	watched := func(who Identity, err error) bool {
		select {
		case <-a.Watch(t.Context(), func(context.Context) (Identity, error) { return who, err }):
			return true
		default:
			return false
		}
	}
	if watched(root, nil) {
		t.Error("root's connection is closed")
	}
	if !watched(person, nil) {
		t.Error("a person's connection stays open")
	}
	if !watched(root, errors.New("unread")) {
		t.Error("a connection of nobody known stays open")
	}
}

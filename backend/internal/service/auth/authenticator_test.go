// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

func newAuthenticatorTokens() TokenService {
	return NewTokenService(TokenConfig{APISecret: "api", MCPSecret: "mcp"})
}

func TestAuthenticator(t *testing.T) {
	ctx, tokens := context.Background(), newAuthenticatorTokens()
	session, _ := tokens.CreateToken("0000000000A", "a@b.com", "A", "pic")
	want := Identity{UserID: "0000000000A", Email: "a@b.com", Name: "A", Picture: "pic"}
	for name, a := range map[string]Authenticator{"own": NewAuthenticator(tokens), "nil": AuthenticatorOr(nil, tokens), "given": AuthenticatorOr(NewAuthenticator(tokens), nil)} {
		if got, err := a.Authenticate(ctx, session); err != nil || got != want {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
		refresh, _ := tokens.CreateRefreshToken("0000000000A")
		if got, err := a.Authenticate(ctx, refresh); err == nil || got != (Identity{}) {
			t.Errorf("%s: a refresh token is %+v, %v", name, got, err)
		}
	}
	if c := want.Claims(); c.Subject != want.UserID || !HasAudience(c, ActorHumanAudience) || c.Email != want.Email || c.Name != want.Name || c.Picture != want.Picture {
		t.Errorf("claims %+v", c)
	}
}

// An add-on may refuse a session or name its organization. It never sees a
// token the server refuses, or root's, and never makes one account another.
func TestAddOnAuthenticator(t *testing.T) {
	ctx, tokens := context.Background(), newAuthenticatorTokens()
	mine, _ := tokens.CreateToken("0000000000A", "a@b.com", "A", "")
	root, _ := tokens.CreateToken("0000000000B", RootEmail, "Root", "")
	refused := errors.New("refused")
	for name, tc := range map[string]struct {
		token  string
		answer Identity
		err    error
		asked  bool
		want   Identity
		wanted error
	}{
		"an organization": {mine, Identity{UserID: "0000000000A", OrganizationID: 7, Name: "New"}, nil, true, Identity{UserID: "0000000000A", OrganizationID: 7, Name: "New"}, nil},
		"refused":         {mine, Identity{UserID: "0000000000A"}, refused, true, Identity{}, refused},
		"another account": {mine, Identity{UserID: "0000000000C"}, nil, true, Identity{}, errAnotherAccount},
		"nobody":          {mine, Identity{}, nil, true, Identity{}, errAnotherAccount},
		"root":            {root, Identity{}, refused, false, Identity{UserID: "0000000000B", Email: RootEmail, Name: "Root"}, nil},
	} {
		asked := false
		a := NewAddOnAuthenticator(tokens, func(_ context.Context, token string) (Identity, error) {
			asked = token == tc.token
			return tc.answer, tc.err
		})
		if got, err := a.Authenticate(ctx, tc.token); got != tc.want || !errors.Is(err, tc.wanted) || asked != tc.asked {
			t.Errorf("%s: %+v, %v, asked %v", name, got, err, asked)
		}
	}
	a := NewAddOnAuthenticator(tokens, func(context.Context, string) (Identity, error) {
		t.Error("asked about a token the server refuses")
		return Identity{UserID: "0000000000A"}, nil
	})
	if _, err := a.Authenticate(ctx, "not.a.token"); err == nil {
		t.Error("an invalid token was let in")
	}
}

// Someone let in before is asked about by account, with a token of the
// server's own, so an expired one of theirs does not stand in the way.
func TestRecheck(t *testing.T) {
	ctx, tokens := context.Background(), newAuthenticatorTokens()
	ada := Identity{UserID: "0000000000A", Email: "a@b.com", Name: "A", Picture: "pic"}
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
		"another account": {ada, Identity{UserID: "0000000000C"}, nil, errAnotherAccount},
		"root":            {Identity{UserID: "0000000000B", Email: RootEmail}, Identity{}, refused, nil},
	} {
		a := NewAddOnAuthenticator(tokens, func(ctx context.Context, token string) (Identity, error) {
			if got, err := NewAuthenticator(tokens).Authenticate(ctx, token); err != nil || got != tc.who {
				t.Errorf("%s: asked about %+v, %v", name, got, err)
			}
			return tc.answer, tc.err
		})
		if err := a.Recheck(ctx, tc.who); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if err := NewAddOnAuthenticator(unsigned{tokens}, nil).Recheck(ctx, ada); err != errNotSessionToken {
		t.Errorf("a token that cannot be signed: %v", err)
	}
}

type unsigned struct{ TokenService }

func (unsigned) CreateToken(_, _, _, _ string) (string, error) { return "", errNotSessionToken }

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

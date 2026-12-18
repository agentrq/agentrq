// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package license

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	jwtv5 "github.com/golang-jwt/jwt/v5"
)

var now = time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)

// testKey makes Verify trust a key of the test's own, and returns its
// private half.
func testKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	old := verifyKey
	verifyKey = pub
	t.Cleanup(func() { verifyKey = old })
	return priv
}

type grant struct {
	typ, server   string
	users, agents int
	expires       time.Time
	notBefore     time.Time
}

func sign(t *testing.T, priv ed25519.PrivateKey, g grant) string {
	t.Helper()
	var c claims
	c.License.Type, c.License.ServerName, c.License.AddOns = g.typ, g.server, []string{"webhook"}
	c.License.MaxUsers, c.License.MaxRunningAgentsPerUser = g.users, g.agents
	c.Subject, c.IssuedAt = "Acme", jwtv5.NewNumericDate(now.AddDate(0, 0, -1))
	if !g.expires.IsZero() {
		c.ExpiresAt = jwtv5.NewNumericDate(g.expires)
	}
	if !g.notBefore.IsZero() {
		c.NotBefore = jwtv5.NewNumericDate(g.notBefore)
	}
	s, err := jwtv5.NewWithClaims(jwtv5.SigningMethodEdDSA, c).SignedString(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestEmbeddedKeyParses(t *testing.T) {
	if len(mustPublicKey(publicKey)) != ed25519.PublicKeySize {
		t.Fatal("the embedded public key is not an Ed25519 key")
	}
	if _, err := Verify("x.y.z", now); err == nil {
		t.Fatal("a malformed key verified")
	}
}

func TestMustPublicKeyPanicsOnGarbage(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("no panic")
		}
	}()
	mustPublicKey("-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----")
}

func TestVerify(t *testing.T) {
	priv := testKey(t)
	k, err := Verify(" "+sign(t, priv, grant{typ: "commercial", server: "a.example", users: 5, agents: 2, expires: now.AddDate(1, 0, 0)})+"\n", now)
	if err != nil {
		t.Fatal(err)
	}
	if k.Type != "commercial" || k.ServerName != "a.example" || k.Subject != "Acme" || k.AddOns[0] != "webhook" ||
		k.Limits != (Limits{MaxUsers: 5, MaxRunningAgentsPerUser: 2}) || !k.ExpiresAt.Equal(now.AddDate(1, 0, 0)) {
		t.Fatalf("read %+v", k)
	}
	if k, err := Verify(sign(t, priv, grant{typ: "commercial"}), now); err != nil || !k.ExpiresAt.IsZero() {
		t.Fatalf("a key that never ends: %+v %v", k, err)
	}

	k, err = Verify(sign(t, priv, grant{typ: "commercial", users: 3, expires: now.Add(-time.Hour)}), now)
	if !errors.Is(err, ErrNotCurrent) || k == nil || k.Limits.MaxUsers != 3 {
		t.Fatalf("an ended key: %+v %v", k, err)
	}
	if _, err := Verify("", now); !errors.Is(err, ErrNoKey) {
		t.Fatalf("no key: %v", err)
	}
	if _, err := Verify(sign(t, priv, grant{users: -1}), now); err == nil {
		t.Fatal("a negative limit verified")
	}
	other := sign(t, priv, grant{typ: "commercial"})
	testKey(t)
	if _, err := Verify(other, now); err == nil || !strings.Contains(err.Error(), "not genuine") {
		t.Fatalf("a key signed by another: %v", err)
	}
	hs, _ := jwtv5.NewWithClaims(jwtv5.SigningMethodHS256, jwtv5.MapClaims{}).SignedString([]byte("secret"))
	if _, err := Verify(hs, now); err == nil {
		t.Fatal("an HS256 key verified")
	}
}

func TestCheck(t *testing.T) {
	priv := testKey(t)
	commercial := sign(t, priv, grant{typ: "commercial", expires: time.Now().Add(-time.Hour)})
	for _, c := range []Config{{}, {Edition: AGPL}, {Edition: AGPL, Key: "anything"}, {Edition: Commercial, Key: commercial},
		{Edition: NonCommercial, Key: sign(t, priv, grant{typ: "polyform-noncommercial"})}} {
		if err := Check(c); err != nil {
			t.Errorf("%+v: %v", c.Edition, err)
		}
	}
	for c, want := range map[Config]string{
		{Edition: "gpl"}:                          `"gpl" is not`,
		{Edition: Commercial}:                     "no license key",
		{Edition: Commercial, Key: "x"}:           "not genuine",
		{Edition: NonCommercial, Key: commercial}: `for the "commercial" edition`,
	} {
		if err := Check(c); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v, want %q", c.Edition, err, want)
		}
	}
}

func TestEditionLicensed(t *testing.T) {
	for e, want := range map[Edition]bool{Unset: false, AGPL: false, NonCommercial: true, Commercial: true} {
		if e.Licensed() != want {
			t.Errorf("%q", e)
		}
	}
}

func TestServiceState(t *testing.T) {
	priv := testKey(t)
	ctx := context.Background()
	clock := now
	valid := sign(t, priv, grant{typ: "commercial", server: "App.Example", users: 4, agents: 1, expires: now.Add(time.Hour)})
	s := New(Config{}, Names("https://app.example:8443/x"), func() time.Time { return clock })

	if st := s.State(ctx); st.Status != StatusUnset || s.Limits(ctx) != (Limits{}) {
		t.Fatalf("unset: %+v", st)
	}
	s.Set(ctx, Config{Edition: AGPL, Key: " k "})
	if st := s.State(ctx); st.Status != StatusNotNeeded || s.Key(ctx) != "k" {
		t.Fatalf("agpl: %+v", st)
	}
	s.Set(ctx, Config{Edition: Commercial})
	if st := s.State(ctx); st.Status != StatusNoKey || !strings.Contains(st.Reason, "needs a license key") {
		t.Fatalf("no key: %+v", st)
	}
	s.Set(ctx, Config{Edition: Commercial, Key: "x"})
	if st := s.State(ctx); st.Status != StatusInvalid {
		t.Fatalf("garbage: %+v", st)
	}
	s.Set(ctx, Config{Edition: NonCommercial, Key: valid})
	if st := s.State(ctx); st.Status != StatusInvalid || !strings.Contains(st.Reason, "edition") {
		t.Fatalf("other edition: %+v", st)
	}
	s.Set(ctx, Config{Edition: Commercial, Key: sign(t, priv, grant{typ: "commercial", server: "b.example"})})
	if st := s.State(ctx); st.Status != StatusOtherServer || s.Limits(ctx) != (Limits{}) {
		t.Fatalf("other server: %+v", st)
	}
	s.Set(ctx, Config{Edition: Commercial, Key: valid})
	if st := s.State(ctx); st.Status != StatusOK || st.Key == nil || s.Limits(ctx) != (Limits{MaxUsers: 4, MaxRunningAgentsPerUser: 1}) {
		t.Fatalf("ok: %+v", st)
	}
	clock = now.Add(2 * time.Hour)
	if st := s.State(ctx); st.Status != StatusExpired || !strings.Contains(st.Reason, "2026-12-13") || st.Key == nil {
		t.Fatalf("expired: %+v", st)
	}
}

func TestNewDefaultsAndHost(t *testing.T) {
	if New(Config{}, nil, nil).(*service).now == nil {
		t.Fatal("no clock")
	}
	if hostOf("://bad") != "" || hostOf("https://h.example/p") != "h.example" {
		t.Fatal("hostOf")
	}
}

func TestNames(t *testing.T) {
	for _, tt := range []struct {
		origin string
		also   []string
		want   []string
	}{
		{"", nil, nil},
		{"://bad", []string{""}, nil},
		{"https://App.Example:8443/x", nil, []string{"app.example"}},
		{"https://us.app.example.com", []string{"US.mcp.Example.com:443", "example.com", "us.app.example.com", "Example.com"}, []string{"us.app.example.com", "us.mcp.example.com", "example.com"}},
		{"http://[::1]:3000", []string{"[::1]:3000"}, []string{"::1"}},
	} {
		if got := Names(tt.origin, tt.also...); !slices.Equal(got, tt.want) {
			t.Errorf("Names(%q, %q) = %q, want %q", tt.origin, tt.also, got, tt.want)
		}
	}
}

// A key naming any of the server's names, in any case, holds; one naming none
// of them, or none at all, does not, and the refusal names the first.
func TestAKeyNamesOneOfNames(t *testing.T) {
	priv := testKey(t)
	clock := func() time.Time { return now }
	names := Names("https://app.example.com", "example.com")
	for named, want := range map[string]Status{
		"app.example.com": StatusOK,
		"EXAMPLE.com":     StatusOK,
		"example.com:443": StatusOtherServer,
		"other.example":   StatusOtherServer,
	} {
		c := Config{Edition: Commercial, Key: sign(t, priv, grant{typ: "commercial", server: named})}
		st := New(c, names, clock).State(context.Background())
		if st.Status != want {
			t.Errorf("a key for %s: %s, want %s", named, st.Status, want)
		}
		if want == StatusOtherServer && !strings.Contains(st.Reason, `this server is "app.example.com"`) {
			t.Errorf("a key for %s: %s", named, st.Reason)
		}
	}
	if got := New(Config{}, names, nil).Names(context.Background()); !slices.Equal(got, names) {
		t.Errorf("Names = %q, want %q", got, names)
	}
	c := Config{Edition: Commercial, Key: sign(t, priv, grant{typ: "commercial", server: "a.example"})}
	if st := New(c, nil, clock).State(context.Background()); st.Status != StatusOtherServer || !strings.HasSuffix(st.Reason, `this server is ""`) {
		t.Errorf("no names: %+v", st)
	}
}

func TestLimitsOf(t *testing.T) {
	ctx := context.Background()
	if LimitsOf(ctx, nil) != (Limits{}) {
		t.Fatal("no license has limits")
	}
	priv := testKey(t)
	s := New(Config{Edition: Commercial, Key: sign(t, priv, grant{typ: "commercial", server: "a.example", users: 3})}, Names("https://a.example"), func() time.Time { return now })
	if LimitsOf(ctx, s).MaxUsers != 3 {
		t.Fatal("the key's limits")
	}
}

// In a region one key, naming the domain, covers every region's server.
func TestAKeyMayNameTheDomain(t *testing.T) {
	priv := testKey(t)
	for named, want := range map[string]Status{
		"example.com":        StatusOK,
		"us.app.example.com": StatusOK,
		"eu.app.example.com": StatusOtherServer,
	} {
		c := Config{Edition: Commercial, Key: sign(t, priv, grant{typ: "commercial", server: named})}
		clock := func() time.Time { return now }
		if st := New(c, Names("https://us.app.example.com", "example.com"), clock).State(context.Background()); st.Status != want {
			t.Errorf("a key for %s: %s, want %s", named, st.Status, want)
		}
		if st := New(c, Names("https://us.app.example.com"), clock).State(context.Background()); (st.Status == StatusOK) != (named == "us.app.example.com") {
			t.Errorf("a key for %s with no other name: %s", named, st.Status)
		}
	}
}

func TestServiceLocks(t *testing.T) {
	priv := testKey(t)
	ctx := context.Background()
	clock := now.Add(2 * time.Hour)
	s := New(Config{Edition: Commercial, Key: sign(t, priv, grant{typ: "commercial", server: "a.example", users: 4, expires: now.Add(time.Hour)})},
		Names("https://a.example"), func() time.Time { return clock })

	st := s.State(ctx)
	if st.Status != StatusExpired || st.Locked || !st.GraceEnds.Equal(now.Add(time.Hour+Grace)) || s.Limits(ctx).MaxUsers != 4 {
		t.Fatalf("in its grace: %+v, limits %+v", st, s.Limits(ctx))
	}
	clock = st.GraceEnds
	if st := s.State(ctx); !st.Locked || s.Limits(ctx) != (Limits{}) {
		t.Fatalf("past its grace: %+v", st)
	}

	for name, c := range map[string]Config{
		"no key":         {Edition: Commercial},
		"not genuine":    {Edition: NonCommercial, Key: "x"},
		"another server": {Edition: Commercial, Key: sign(t, priv, grant{typ: "commercial", server: "b.example"})},
		"not valid yet":  {Edition: Commercial, Key: sign(t, priv, grant{typ: "commercial", server: "a.example", notBefore: clock.Add(time.Hour)})},
		// With an end, it still has not begun: no grace counts from that end.
		"not valid yet, with an end": {Edition: Commercial, Key: sign(t, priv, grant{typ: "commercial", server: "a.example",
			notBefore: clock.Add(time.Hour), expires: clock.Add(48 * time.Hour)})},
		// An ended key gets its grace only if it held for this server.
		"ended, another server":  {Edition: Commercial, Key: sign(t, priv, grant{typ: "commercial", server: "b.example", expires: clock.Add(-time.Hour)})},
		"ended, another edition": {Edition: NonCommercial, Key: sign(t, priv, grant{typ: "commercial", server: "a.example", expires: clock.Add(-time.Hour)})},
	} {
		s.Set(ctx, c)
		if st := s.State(ctx); !st.Locked || !st.GraceEnds.IsZero() {
			t.Errorf("%s: %+v", name, st)
		}
	}
	for _, c := range []Config{{}, {Edition: AGPL}, {Edition: Commercial, Key: sign(t, priv, grant{typ: "commercial", server: "a.example"})}} {
		s.Set(ctx, c)
		if st := s.State(ctx); st.Locked {
			t.Errorf("%q locked: %+v", c.Edition, st)
		}
	}
}

// A QA build says so at every start: it takes keys anyone can sign.
func TestNewWarnsOnAQABuild(t *testing.T) {
	real := qaBuild
	t.Cleanup(func() { qaBuild = real })
	qaBuild = true
	if New(Config{}, nil, nil) == nil {
		t.Fatal("no service")
	}
}

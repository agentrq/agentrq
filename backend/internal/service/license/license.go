// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package license is the edition the server runs under, which its admin
// chooses, and the key a licensed edition needs: a JWT Contextual, Inc. signs
// with Ed25519, the same key agentrq-pro's add-ons verify. A key names the
// server's host and may limit the accounts and the agents each runs.
package license

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	jwtv5 "github.com/golang-jwt/jwt/v5"
	zlog "github.com/rs/zerolog/log"
)

const (
	errNegativeLimit err = "the license key has a negative limit"
)

// Edition is what the server runs under.
type Edition string

const (
	// Unset is a server whose admin has not chosen yet; it runs as AGPLv3.
	Unset Edition = ""
	// AGPL is the GNU AGPLv3: no key, no limits.
	AGPL Edition = "agplv3"
	// NonCommercial is the PolyForm Noncommercial License 1.0.0, with a key.
	NonCommercial Edition = "polyform-noncommercial"
	// Commercial is a commercial license, with a key.
	Commercial Edition = "commercial"
)

// Licensed is an edition that needs a key.
func (e Edition) Licensed() bool { return e == NonCommercial || e == Commercial }

// Status is how the key stands, for the admin.
type Status string

const (
	StatusOK          Status = "ok"
	StatusUnset       Status = "unset"
	StatusNotNeeded   Status = "notNeeded"
	StatusNoKey       Status = "missing"
	StatusInvalid     Status = "invalid"
	StatusExpired     Status = "expired"
	StatusOtherServer Status = "otherServer"
)

type (
	// Config is the license block.
	Config struct {
		Edition Edition `yaml:"edition"`
		Key     string  `yaml:"key"`
	}

	// Limits are a key's; 0 is no limit.
	Limits struct {
		MaxUsers                int
		MaxRunningAgentsPerUser int
	}

	// Key is what a genuine key grants.
	Key struct {
		Type       string
		ServerName string
		AddOns     []string
		Subject    string
		Limits     Limits
		// ExpiresAt is when it ends; zero is never.
		ExpiresAt time.Time
	}

	// State is the edition, and how its key stands now.
	State struct {
		Edition Edition
		Status  Status
		// Key is the key's grant, when it is genuine, even if not current.
		Key *Key
		// Reason says why the status is not ok, for the admin.
		Reason string
		// Locked is a licensed edition whose key does not hold: everything
		// but the admin pages is refused. An expired key locks only once
		// GraceEnds has passed; until then the server warns.
		Locked    bool
		GraceEnds time.Time
	}

	claims struct {
		License struct {
			Type                    string   `json:"type"`
			ServerName              string   `json:"serverName"`
			AddOns                  []string `json:"addons"`
			MaxUsers                int      `json:"maxUsers,omitempty"`
			MaxRunningAgentsPerUser int      `json:"maxRunningAgentsPerUser,omitempty"`
		} `json:"license"`
		jwtv5.RegisteredClaims
	}
)

const (
	// ErrNoKey is a licensed edition without a key.
	ErrNoKey err = "no license key"
	// ErrNotCurrent is a genuine key that has ended, or not begun.
	ErrNotCurrent err = "the license key is not current"
)

// publicKey verifies license keys; its private key never leaves Contextual,
// Inc. It is agentrq-pro's, so one key serves the server and its add-ons.
const publicKey = `-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEA3nRoXeRq1SyPoKMKAyCv28CNkN6kp802wXncZMCM1mw=
-----END PUBLIC KEY-----`

// verifyKey is the key Verify checks against; tests use their own.
var verifyKey = mustPublicKey(publicKey)

func mustPublicKey(s string) ed25519.PublicKey {
	block, _ := pem.Decode([]byte(s))
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		panic(err)
	}
	return pub.(ed25519.PublicKey)
}

// Verify reads a key at now: signed by Contextual, Inc. with EdDSA alone. A
// genuine key that is not current is returned too, with ErrNotCurrent.
func Verify(token string, now time.Time) (*Key, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, ErrNoKey
	}
	var c claims
	_, err := jwtv5.ParseWithClaims(token, &c, func(*jwtv5.Token) (any, error) { return verifyKey, nil },
		jwtv5.WithValidMethods([]string{jwtv5.SigningMethodEdDSA.Alg()}),
		jwtv5.WithTimeFunc(func() time.Time { return now }))
	// The signature is checked before the times are: a key that is only
	// not current is genuine, and its claims are read.
	current := !errors.Is(err, jwtv5.ErrTokenExpired) && !errors.Is(err, jwtv5.ErrTokenNotValidYet)
	if err != nil && current {
		return nil, fmt.Errorf("the license key is not genuine: %w", err)
	}
	if c.License.MaxUsers < 0 || c.License.MaxRunningAgentsPerUser < 0 {
		return nil, errNegativeLimit
	}
	k := &Key{
		Type: c.License.Type, ServerName: c.License.ServerName, AddOns: c.License.AddOns, Subject: c.Subject,
		Limits: Limits{MaxUsers: c.License.MaxUsers, MaxRunningAgentsPerUser: c.License.MaxRunningAgentsPerUser},
	}
	if c.ExpiresAt != nil {
		k.ExpiresAt = c.ExpiresAt.Time
	}
	if !current {
		return k, ErrNotCurrent
	}
	return k, nil
}

// Check refuses a block an admin may not save: an edition that is not one,
// or a licensed edition whose key is missing, not genuine or of another
// edition. A key that has merely ended passes: the check runs at every start
// too, and must not stop the server.
func Check(c Config) error {
	switch c.Edition {
	case Unset, AGPL:
		return nil
	case NonCommercial, Commercial:
	default:
		return fmt.Errorf("license.edition: %q is not %s, %s or %s", c.Edition, AGPL, NonCommercial, Commercial)
	}
	k, err := Verify(c.Key, time.Now())
	if err != nil && !errors.Is(err, ErrNotCurrent) {
		return fmt.Errorf("license.key: %w", err)
	}
	if k.Type != string(c.Edition) {
		return fmt.Errorf("license.key: the key is for the %q edition, not %q", k.Type, c.Edition)
	}
	return nil
}

// Grace is how long a server runs on after its key expires, warning, before
// it locks. A key that is missing, not genuine or for another server has no
// date to count from, and locks at once.
const Grace = 7 * 24 * time.Hour

// Limiter is the part of Service a gate reads; nil allows anything.
type Limiter interface {
	Limits(ctx context.Context) Limits
}

// LimitsOf is l's limits, or none when l is nil.
func LimitsOf(ctx context.Context, l Limiter) Limits {
	if l == nil {
		return Limits{}
	}
	return l.Limits(ctx)
}

// Service is the server's license, which an admin's save changes at once.
type Service interface {
	// State is the edition and its key, at now.
	State(ctx context.Context) State
	// Limits are the limits in force: a current key's, or an expired one's
	// in its grace, for a licensed edition; none otherwise.
	Limits(ctx context.Context) Limits
	// Key is the key as the admin saved it, for the add-ons whose own is
	// empty.
	Key(ctx context.Context) string
	// Set replaces the block, after an admin saved it.
	Set(ctx context.Context, c Config)
	// Names are the names a key's serverName must equal one of, as Names
	// made them: those the add-ons check their keys against too.
	Names(ctx context.Context) []string
}

type service struct {
	cfg atomic.Pointer[Config]
	// names are the names a key may give this server, as Names makes them.
	names []string
	now   func() time.Time
}

// Names are the names a key's serverName must equal one of, for the server
// at origin, the web app's URL, that a key may also name by also: the domain,
// so one key covers the proxy and every region. Each is lowercase, with no
// port, and there once; origin's host is first. The server checks its key
// against them, and gives them to add-ons to check theirs, so that both
// accept the same keys.
func Names(origin string, also ...string) []string {
	var names []string
	for _, name := range append([]string{hostOf(origin)}, also...) {
		if host, _, err := net.SplitHostPort(name); err == nil {
			name = host
		}
		if name = strings.ToLower(name); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// New is the license of the server whose key may give one of names, as
// Names makes them.
func New(c Config, names []string, now func() time.Time) Service {
	if now == nil {
		now = time.Now
	}
	if qaBuild {
		zlog.Warn().Msg("[license] a QA build (-tags agentrq_qa): license keys are verified with the published QA key, so anyone can sign one. Never run it for real use")
	}
	// Once, at start: the key this build verifies license keys with. A
	// cracked build verifies with another, which this line shows.
	zlog.Info().Str("public_key", base64.StdEncoding.EncodeToString(verifyKey)).Msg("[license] license keys are verified with this public key")
	s := &service{names: names, now: now}
	s.cfg.Store(&c)
	return s
}

// qaBuild is a server built with -tags agentrq_qa (qakey.go).
var qaBuild = false

func (s *service) Set(_ context.Context, c Config) { s.cfg.Store(&c) }

func (s *service) Key(context.Context) string { return strings.TrimSpace(s.cfg.Load().Key) }

func (s *service) Names(context.Context) []string { return slices.Clone(s.names) }

func (s *service) State(context.Context) State {
	now := s.now()
	st := s.status(now)
	switch st.Status {
	case StatusOK, StatusUnset, StatusNotNeeded:
	case StatusExpired:
		st.GraceEnds = st.Key.ExpiresAt.Add(Grace)
		st.Locked = !now.Before(st.GraceEnds)
	default:
		st.Locked = true
	}
	return st
}

// status is how the edition and its key stand at now.
func (s *service) status(now time.Time) State {
	c := s.cfg.Load()
	st := State{Edition: c.Edition}
	switch {
	case c.Edition == Unset:
		st.Status = StatusUnset
		return st
	case !c.Edition.Licensed():
		st.Status = StatusNotNeeded
		return st
	}
	k, err := Verify(c.Key, now)
	switch {
	case errors.Is(err, ErrNoKey):
		st.Status, st.Reason = StatusNoKey, "the "+string(c.Edition)+" edition needs a license key"
		return st
	case err != nil && !errors.Is(err, ErrNotCurrent):
		st.Status, st.Reason = StatusInvalid, err.Error()
		return st
	}
	// Edition and server first, for a key that has ended too: only a key
	// that held for this server gets an expired key's grace.
	st.Key = k
	switch {
	case k.Type != string(c.Edition):
		st.Status, st.Reason = StatusInvalid, fmt.Sprintf("the license key is for the %q edition, not %q", k.Type, c.Edition)
	case !slices.Contains(s.names, strings.ToLower(k.ServerName)):
		st.Status, st.Reason = StatusOtherServer, fmt.Sprintf("the license key is for %q, and this server is %q", k.ServerName, s.server())
	case err == nil:
		st.Status = StatusOK
	case k.ExpiresAt.IsZero() || now.Before(k.ExpiresAt):
		// Not current, and not ended: not begun yet, so no grace either.
		st.Status, st.Reason = StatusInvalid, "the license key is not valid yet"
	default:
		st.Status, st.Reason = StatusExpired, "the license key expired on "+k.ExpiresAt.UTC().Format(time.DateOnly)
	}
	return st
}

// Limits are a current key's, and an expired one's through its grace; a
// locked server refuses more than they would.
func (s *service) Limits(ctx context.Context) Limits {
	if st := s.State(ctx); st.Status == StatusOK || (st.Status == StatusExpired && !st.Locked) {
		return st.Key.Limits
	}
	return Limits{}
}

// server is the name the server goes by, its web app's host: the first of
// its names.
func (s *service) server() string {
	if len(s.names) == 0 {
		return ""
	}
	return s.names[0]
}

// hostOf is the host of origin, which a key names.
func hostOf(origin string) string {
	u, err := url.Parse(origin)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

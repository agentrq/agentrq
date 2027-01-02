// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package clusterauth signs and verifies the internal calls between agentrq
// instances and the cluster proxy, protocols v1 and v2, which sign alike.
// testdata/hmac_vectors.json and hmac_vectors_v2.json pin the signature, so a
// change here is a protocol change.
package clusterauth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The headers every internal call carries.
const (
	HeaderProtocol  = "X-AgentRQ-Cluster-Protocol"
	HeaderFrom      = "X-AgentRQ-From-Instance"
	HeaderAccount   = "X-AgentRQ-Account"
	HeaderTime      = "X-AgentRQ-Cluster-Time"
	HeaderSignature = "X-AgentRQ-Cluster-Signature"
)

// The headers of an agentrqd connect that comes through the cluster proxy. They
// are not signed: only what a trusted proxy's address sent is believed.
const (
	// HeaderFollowsMoves is "1" from a proxy that takes a connect answered
	// 421 to the account HeaderMovedTo names, in decimal.
	HeaderFollowsMoves = "X-AgentRQ-Cluster-Follows-Moves"
	HeaderMovedTo      = "X-AgentRQ-Cluster-Moved-To"
)

const (
	// Protocol is the version this instance signs its calls with.
	Protocol = "1"
	// ProtocolV2 is also accepted. It changes how a public request's account
	// is read, never a call's headers, signature or endpoints. The signature
	// does not cover the version, so nothing may trust a call more, or handle
	// it differently, for the version it names.
	ProtocolV2 = "2"
	// MaxSkew is how far a call's time may be from now, either way.
	MaxSkew = 60 * time.Second
	// MinSecretBytes is the shortest secret that signs or verifies.
	MinSecretBytes = 32
	// ErrorProtocolUnsupported is the error a call in another protocol gets.
	ErrorProtocolUnsupported = "cluster_protocol_unsupported"

	canonicalPrefix = "agentrq-cluster-v1"
	signaturePrefix = "v1="
)

// Reason says why a call was refused, for the refusal metric. Only
// ReasonProtocol is ever told to the caller.
type Reason string

const (
	// ReasonProtocol: the protocol header is absent or names a version
	// other than 1 and 2.
	ReasonProtocol Reason = "protocol"
	// ReasonMissing: a required header is absent.
	ReasonMissing Reason = "missing"
	// ReasonTime: the time is not unix seconds.
	ReasonTime Reason = "time"
	// ReasonSkew: the time is more than MaxSkew from now.
	ReasonSkew Reason = "skew"
	// ReasonSignature: no secret makes the signature.
	ReasonSignature Reason = "signature"
)

// Refusal is a call that did not verify: Status is 400 for ReasonProtocol
// and 401 for every other reason.
type Refusal struct {
	Status int
	Reason Reason
}

func (r *Refusal) Error() string {
	return fmt.Sprintf("cluster call refused (%d): %s", r.Status, r.Reason)
}

// Message is what a signature covers.
type Message struct {
	Method string
	// Target is the path, plus "?" and the raw query if there is one,
	// exactly as sent.
	Target string
	// Time is unix seconds, as written in HeaderTime.
	Time    string
	Account string
	From    string
	Body    []byte
}

// Canonical is the string a signature is the HMAC of: the prefix, method,
// target, time, account, from-instance and the body's SHA-256, joined by LF,
// with no trailing LF.
func Canonical(m Message) string {
	sum := sha256.Sum256(m.Body)
	return strings.Join([]string{
		canonicalPrefix, m.Method, m.Target, m.Time, m.Account, m.From, hex.EncodeToString(sum[:]),
	}, "\n")
}

// signature is the HMAC-SHA256 of canonical under secret, in lowercase hex.
func signature(secret, canonical string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(canonical))
	return hex.EncodeToString(mac.Sum(nil))
}

// Service signs this instance's calls and verifies the calls it receives.
type Service interface {
	// Sign returns the headers of a call from this instance. account is
	// empty on a call about no one account.
	Sign(ctx context.Context, method, target, account string, body []byte) http.Header
	// Verify checks a call's headers against its method, target and body;
	// a refusal is a *Refusal.
	Verify(ctx context.Context, method, target string, header http.Header, body []byte) error
}

// Params sets up a Service.
type Params struct {
	// Secret signs and verifies; Previous, if set, also verifies, so a
	// secret can be rotated without refusing calls signed with the old one.
	Secret   string
	Previous string
	// From names the caller in HeaderFrom: AGENTRQ_INSTANCE_ID.
	From string
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

type service struct {
	secret, previous, from string
	now                    func() time.Time
}

// New returns the Service of p.
func New(p Params) Service {
	now := p.Now
	if now == nil {
		now = time.Now
	}
	return &service{secret: p.Secret, previous: p.Previous, from: p.From, now: now}
}

func (s *service) Sign(_ context.Context, method, target, account string, body []byte) http.Header {
	ts := strconv.FormatInt(s.now().Unix(), 10)
	canonical := Canonical(Message{Method: method, Target: target, Time: ts, Account: account, From: s.from, Body: body})
	h := http.Header{}
	h.Set(HeaderProtocol, Protocol)
	h.Set(HeaderFrom, s.from)
	if account != "" {
		h.Set(HeaderAccount, account)
	}
	h.Set(HeaderTime, ts)
	h.Set(HeaderSignature, signaturePrefix+signature(s.secret, canonical))
	return h
}

func (s *service) Verify(_ context.Context, method, target string, header http.Header, body []byte) error {
	// No protocol header is a protocol this side does not know.
	if p := header.Get(HeaderProtocol); p != Protocol && p != ProtocolV2 {
		return &Refusal{Status: http.StatusBadRequest, Reason: ReasonProtocol}
	}
	from, ts, sig := header.Get(HeaderFrom), header.Get(HeaderTime), header.Get(HeaderSignature)
	if from == "" || ts == "" || sig == "" {
		return &Refusal{Status: http.StatusUnauthorized, Reason: ReasonMissing}
	}
	sent, ok := unixSeconds(ts)
	if !ok {
		return &Refusal{Status: http.StatusUnauthorized, Reason: ReasonTime}
	}
	if skew := s.now().Unix() - sent; skew > int64(MaxSkew/time.Second) || skew < -int64(MaxSkew/time.Second) {
		return &Refusal{Status: http.StatusUnauthorized, Reason: ReasonSkew}
	}
	canonical := Canonical(Message{Method: method, Target: target, Time: ts, Account: header.Get(HeaderAccount), From: from, Body: body})
	given := []byte(sig)
	// Both secrets are always tried, so the time taken does not tell which
	// one matched.
	// A secret too short to be one never verifies, however it got here.
	current := len(s.secret) >= MinSecretBytes && hmac.Equal(given, []byte(signaturePrefix+signature(s.secret, canonical)))
	previous := len(s.previous) >= MinSecretBytes && hmac.Equal(given, []byte(signaturePrefix+signature(s.previous, canonical)))
	if !current && !previous {
		return &Refusal{Status: http.StatusUnauthorized, Reason: ReasonSignature}
	}
	return nil
}

// unixSeconds reads a time written as decimal digits only: no sign, no
// spaces, at most 18 digits so it cannot overflow.
func unixSeconds(s string) (int64, bool) {
	if len(s) > 18 {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, _ := strconv.ParseInt(s, 10, 64)
	return n, true
}

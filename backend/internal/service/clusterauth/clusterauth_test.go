// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusterauth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

type vectorFile struct {
	Protocol       string   `json:"protocol"`
	MaxSkewSeconds int      `json:"maxSkewSeconds"`
	MinSecretBytes int      `json:"minSecretBytes"`
	Vectors        []vector `json:"vectors"`
}

type vector struct {
	Name     string `json:"name"`
	Now      int64  `json:"now"`
	Verifier struct {
		Secret   string `json:"secret"`
		Previous string `json:"previous"`
	} `json:"verifier"`
	Signed struct {
		Secret     string `json:"secret"`
		Method     string `json:"method"`
		Target     string `json:"target"`
		Time       string `json:"time"`
		Account    string `json:"account"`
		From       string `json:"from"`
		Body       string `json:"body"`
		BodySHA256 string `json:"bodySha256"`
		Canonical  string `json:"canonical"`
		Signature  string `json:"signature"`
	} `json:"signed"`
	Request struct {
		Method  string            `json:"method"`
		Target  string            `json:"target"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body"`
	} `json:"request"`
	Expect struct {
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	} `json:"expect"`
	Reason string `json:"reason"`
}

// The vector file of each protocol accepted.
var vectorFiles = map[string]string{
	Protocol:   "testdata/hmac_vectors.json",
	ProtocolV2: "testdata/hmac_vectors_v2.json",
}

func loadVectors(t *testing.T, file string) vectorFile {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var f vectorFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// The constants the file states are the ones this package runs with.
func TestTheVectorFilesStateThisPackagesConstants(t *testing.T) {
	for protocol, file := range vectorFiles {
		f := loadVectors(t, file)
		if f.Protocol != protocol || time.Duration(f.MaxSkewSeconds)*time.Second != MaxSkew || f.MinSecretBytes != MinSecretBytes {
			t.Errorf("%s says protocol %q, skew %ds, secret %d bytes", file, f.Protocol, f.MaxSkewSeconds, f.MinSecretBytes)
		}
		if len(f.Vectors) < 20 {
			t.Errorf("%s: only %d vectors", file, len(f.Vectors))
		}
	}
}

func TestEveryVector(t *testing.T) {
	for protocol, file := range vectorFiles {
		t.Run("v"+protocol, func(t *testing.T) { runVectors(t, protocol, loadVectors(t, file).Vectors) })
	}
}

func runVectors(t *testing.T, protocol string, vectors []vector) {
	ctx := context.Background()
	for _, v := range vectors {
		t.Run(v.Name, func(t *testing.T) {
			if protocol == Protocol && v.Name == "unknown_protocol" {
				t.Skip("the frozen v1 file's unknown protocol is 2, known now; the v2 file's is 3")
			}
			now := func() time.Time { return time.Unix(v.Now, 0) }
			s := v.Signed
			// The signing side: the canonical string, the body hash and
			// the signature are what the file says.
			sum := sha256.Sum256([]byte(s.Body))
			if got := hex.EncodeToString(sum[:]); got != s.BodySHA256 {
				t.Errorf("body hash %s, file says %s", got, s.BodySHA256)
			}
			canonical := Canonical(Message{Method: s.Method, Target: s.Target, Time: s.Time, Account: s.Account, From: s.From, Body: []byte(s.Body)})
			if canonical != s.Canonical {
				t.Errorf("canonical\n%q\nfile says\n%q", canonical, s.Canonical)
			}
			if got := signaturePrefix + signature(s.Secret, canonical); got != s.Signature {
				t.Errorf("signature %s, file says %s", got, s.Signature)
			}
			// Where the signer's clock is the vector's, Sign makes exactly
			// the headers it signed with.
			if s.Time == strconv.FormatInt(v.Now, 10) {
				h := New(Params{Secret: s.Secret, From: s.From, Now: now}).Sign(ctx, s.Method, s.Target, s.Account, []byte(s.Body))
				if h.Get(HeaderSignature) != s.Signature || h.Get(HeaderTime) != s.Time || h.Get(HeaderFrom) != s.From ||
					h.Get(HeaderAccount) != s.Account || h.Get(HeaderProtocol) != Protocol {
					t.Errorf("Sign made %v", h)
				}
				if has := len(h.Values(HeaderAccount)) > 0; has != (s.Account != "") {
					t.Errorf("account header present %v for account %q", has, s.Account)
				}
			}

			// The verifying side.
			header := http.Header{}
			for k, val := range v.Request.Headers {
				header.Set(k, val)
			}
			verifier := New(Params{Secret: v.Verifier.Secret, Previous: v.Verifier.Previous, From: "agentrq-test", Now: now})
			err := verifier.Verify(ctx, v.Request.Method, v.Request.Target, header, []byte(v.Request.Body))
			if v.Expect.Status == http.StatusOK {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			var r *Refusal
			if !errors.As(err, &r) {
				t.Fatalf("err = %v, want a refusal", err)
			}
			if r.Status != v.Expect.Status || string(r.Reason) != v.Reason {
				t.Errorf("refused %d %s, want %d %s", r.Status, r.Reason, v.Expect.Status, v.Reason)
			}
			wantBody := "null"
			if r.Status == http.StatusBadRequest {
				wantBody = `{"error":"` + ErrorProtocolUnsupported + `"}`
			}
			if got := mustCompact(t, string(v.Expect.Body)); got != mustCompact(t, wantBody) {
				t.Errorf("file's body %s, want %s", got, wantBody)
			}
		})
	}
}

func mustCompact(t *testing.T, s string) string {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func TestRefusalNamesItsReason(t *testing.T) {
	err := &Refusal{Status: http.StatusUnauthorized, Reason: ReasonSkew}
	if err.Error() != "cluster call refused (401): skew" {
		t.Errorf("Error() = %q", err.Error())
	}
}

func TestTheDefaultClockIsNow(t *testing.T) {
	s := New(Params{Secret: "0123456789abcdef0123456789abcdef", From: "agentrq-0"})
	h := s.Sign(context.Background(), http.MethodGet, "/internal/v1/ping", "", nil)
	if err := s.Verify(context.Background(), http.MethodGet, "/internal/v1/ping", h, nil); err != nil {
		t.Fatalf("own call refused: %v", err)
	}
	ts, _ := strconv.ParseInt(h.Get(HeaderTime), 10, 64)
	if d := time.Since(time.Unix(ts, 0)); d < -time.Second || d > 2*time.Second {
		t.Errorf("signed at %d, %s from now", ts, d)
	}
}

func TestUnixSecondsRefusesWhatCouldOverflow(t *testing.T) {
	if _, ok := unixSeconds("1234567890123456789"); ok {
		t.Error("19 digits read")
	}
	if n, ok := unixSeconds("123456789012345678"); !ok || n != 123456789012345678 {
		t.Errorf("18 digits = %d, %v", n, ok)
	}
	if _, ok := unixSeconds("12 3"); ok {
		t.Error("a space read")
	}
}

// A short secret never verifies, not even a signature made with it: only
// checkCluster stands between a config and New.
func TestAShortSecretNeverVerifies(t *testing.T) {
	now := func() time.Time { return time.Unix(1765720000, 0) }
	for _, p := range []Params{{Secret: ""}, {Secret: "short"}, {Secret: strings.Repeat("s", MinSecretBytes-1)}, {Secret: strings.Repeat("c", MinSecretBytes), Previous: "short"}} {
		short := p.Secret
		if p.Previous != "" {
			short = p.Previous
		}
		h := New(Params{Secret: short, From: "proxy:rp-0", Now: now}).Sign(context.Background(), "GET", "/internal/v1/ping", "", nil)
		p.Now = now
		err := New(p).Verify(context.Background(), "GET", "/internal/v1/ping", h, nil)
		var refusal *Refusal
		if !errors.As(err, &refusal) || refusal.Reason != ReasonSignature {
			t.Errorf("secret %q previous %q: err = %v", p.Secret, p.Previous, err)
		}
	}
}

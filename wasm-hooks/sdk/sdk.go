// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

// Package sdk is the AgentRQ hook contract (ABI v1) for hooks written in Go
// and built with GOOS=wasip1 GOARCH=wasm. A hook is a command: run with
// "manifest" it prints its manifest; run with "handle" it reads a request on
// stdin and prints its answer. Main does both; a hook supplies the manifest
// and a function from a request to its answer.
package sdk

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

// ABIVersion is the contract version this package speaks.
const ABIVersion = 1

// Manifest is what a hook says about itself.
type Manifest struct {
	ABIVersion  int    `json:"abiVersion"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
	// Icon is an optional image the UI shows beside the hook: a base64 data:
	// URI of an SVG or PNG, at most 16 KiB. Make it with SVGIcon or PNGIcon.
	Icon   string  `json:"icon,omitempty"`
	Inputs []Input `json:"inputs"`
	Events []Event `json:"events"`
}

// SVGIcon is an SVG image as a Manifest.Icon, such as one embedded with
// //go:embed icon.svg.
func SVGIcon(svg string) string {
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg))
}

// PNGIcon is a PNG image as a Manifest.Icon.
func PNGIcon(png []byte) string {
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
}

// Input is a value each registration of the hook provides. A hook must
// declare at least one required secret input, and check it.
// Placeholder is an example value the registration form shows in the empty
// field, such as "main, release/*" for a list of branches.
// FromProvider marks a secret the provider issues, such as a Sentry
// integration's client secret, so the form asks for it instead of offering
// to generate one.
type Input struct {
	Name         string `json:"name"`
	Label        string `json:"label,omitempty"`
	Placeholder  string `json:"placeholder,omitempty"`
	Type         string `json:"type"`
	Items        string `json:"items,omitempty"`
	Secret       bool   `json:"secret,omitempty"`
	FromProvider bool   `json:"fromProvider,omitempty"`
	Required     bool   `json:"required,omitempty"`
}

// Event is one kind of event the hook writes.
type Event struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// Request is the request the outside service sent. Header names are
// lowercase.
type Request struct {
	Method  string              `json:"method"`
	Path    string              `json:"path"`
	Query   map[string][]string `json:"query"`
	Headers map[string][]string `json:"headers"`
	Body    []byte              `json:"body"`
}

// Header is the first value of the header, or "".
func (r Request) Header(name string) string {
	if v := r.Headers[strings.ToLower(name)]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// In is one request with the registration's input values.
type In struct {
	RegistrationID string                     `json:"registrationId"`
	Request        Request                    `json:"request"`
	Inputs         map[string]json.RawMessage `json:"inputs"`
	Now            time.Time                  `json:"now"`
}

// String is a string input's value, or "".
func (in In) String(name string) string {
	var s string
	_ = json.Unmarshal(in.Inputs[name], &s)
	return s
}

// Strings is an array input's values.
func (in In) Strings(name string) []string {
	var s []string
	_ = json.Unmarshal(in.Inputs[name], &s)
	return s
}

// FAQ is a question an agent may have about an event, answered up front.
type FAQ struct {
	Q string `json:"q"`
	A string `json:"a"`
}

// Out is one event the hook writes. Payload is a string, used as is, or any
// value, sent as JSON. Subject is an optional one-line name for the event,
// such as "Jira issue ABC-1234", which a trigger's task title can use; make
// it with the Subject function, since the server refuses one over
// MaxSubjectLength characters or on more than one line.
type Out struct {
	Name     string `json:"name"`
	DedupKey string `json:"dedupKey,omitempty"`
	Subject  string `json:"subject,omitempty"`
	Payload  any    `json:"payload,omitempty"`
	FAQ      []FAQ  `json:"faq,omitempty"`
}

// MaxSubjectLength is the longest Out.Subject the server accepts, in
// characters.
const MaxSubjectLength = 76

// Subject is s as an Out.Subject: its runs of whitespace, line breaks
// included, made single spaces, and cut to MaxSubjectLength characters,
// ending in "…" when it was cut.
func Subject(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= MaxSubjectLength {
		return s
	}
	return string([]rune(s)[:MaxSubjectLength-1]) + "…"
}

// MaxDedupKeyLength is the longest Out.DedupKey the server accepts, in bytes.
const MaxDedupKeyLength = 255

// DedupKey is an Out.DedupKey made of parts, joined by ":", or "" when a part
// is empty, so the caller can fall back to another. One over
// MaxDedupKeyLength bytes is its SHA-256 instead.
//
// Make it from the signed body when the provider signs one: a key from a
// header the signature does not cover lets whoever holds the hook's URL and
// one signed body send it again under a new key. Pick parts that a
// provider's retry repeats and a new occurrence changes, such as an id and
// the time it was updated.
func DedupKey(parts ...string) string {
	for _, p := range parts {
		if p == "" {
			return ""
		}
	}
	key := strings.Join(parts, ":")
	if len(key) > MaxDedupKeyLength {
		sum := sha256.Sum256([]byte(key))
		return "sha256:" + hex.EncodeToString(sum[:])
	}
	return key
}

// Result is the hook's answer.
type Result struct {
	Accept bool   `json:"accept"`
	Reason string `json:"reason,omitempty"`
	Events []Out  `json:"events,omitempty"`
}

// Accept answers that the request is genuine, with the events it stands
// for; none is fine when it is of no interest.
func Accept(events ...Out) Result { return Result{Accept: true, Events: events} }

// Reject answers that the request failed validation.
func Reject(reason string) Result { return Result{Reason: reason} }

// Main runs the hook as the server calls it, and exits.
func Main(m Manifest, handle func(In) Result) {
	os.Exit(run(os.Args, os.Stdin, os.Stdout, m, handle))
}

func run(args []string, stdin io.Reader, stdout io.Writer, m Manifest, handle func(In) Result) int {
	command := ""
	if len(args) > 1 {
		command = args[1]
	}
	var out any
	switch command {
	case "manifest":
		m.ABIVersion = ABIVersion
		out = m
	case "handle":
		var in In
		if err := json.NewDecoder(stdin).Decode(&in); err != nil {
			fmt.Fprintln(os.Stderr, "hook: input:", err)
			return 1
		}
		out = handle(in)
	default:
		fmt.Fprintf(os.Stderr, "hook: unknown command %q; want manifest or handle\n", command)
		return 2
	}
	if err := json.NewEncoder(stdout).Encode(out); err != nil {
		fmt.Fprintln(os.Stderr, "hook: output:", err)
		return 1
	}
	return 0
}

// ValidHMACSHA256 reports whether signature is the hex HMAC-SHA256 of body
// under secret, comparing in constant time. An empty secret never matches.
func ValidHMACSHA256(secret string, body []byte, signature string) bool {
	if secret == "" {
		return false
	}
	got, err := hex.DecodeString(signature)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), got)
}

// Equal compares two secrets in constant time. An empty one never matches.
func Equal(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

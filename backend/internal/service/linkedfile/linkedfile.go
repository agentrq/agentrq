// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package linkedfile downloads files by links an uploaded file holds, which
// anybody may have written: only from the hosts an admin names.
//
// A link is a key to its file, so no error here has one in it.
package linkedfile

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/egress"
)

const (
	// MaxLinkBytes is the longest link followed; a signed one has some 1,500.
	MaxLinkBytes = 4096
	// timeout is what one request may take, its body included.
	timeout = 2 * time.Minute
)

// Reason is why a file is not had, as a code.
type Reason string

const (
	// BadLink is no https link, or one with a port or a sign-in in it.
	BadLink Reason = "bad_link"
	// HostNotAllowed is a link to a host that is not one of Hosts.
	HostNotAllowed Reason = "host_not_allowed"
	// RedirectedAway is a redirect to such a host, or a second one.
	RedirectedAway Reason = "redirected_away"
	NotFound       Reason = "not_found"
	Refused        Reason = "refused"
	TooLarge       Reason = "too_large"
	Unreachable    Reason = "unreachable"
	// BadAnswer is any other answer of the host than the file.
	BadAnswer Reason = "bad_answer"
	// Failed is a fault of this server.
	Failed Reason = "failed"
)

// Error is why a file is not had.
type Error struct {
	Reason Reason
	// Final is whether asking again is no use.
	Final bool
	// NoAnswer is whether the host said nothing at all, as it will of its
	// other files.
	NoAnswer bool
	cause    error
}

func (e *Error) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("a linked file: %s: %v", e.Reason, e.cause)
	}
	return "a linked file: " + string(e.Reason)
}

func (e *Error) Unwrap() error { return e.cause }

func final(r Reason) *Error { return &Error{Reason: r, Final: true} }

// Hosts are the names of the hosts files may be had from, in lower case.
type Hosts []string

// hostName is a host's full name: no address, port, scheme or wildcard.
var hostName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$`)

type err string

func (e err) Error() string { return string(e) }

// ErrHost is a setting that names something other than a host.
const ErrHost err = "is not a host's full name, such as files.example.com"

// ParseHosts reads names separated by commas.
func ParseHosts(s string) (Hosts, error) {
	var out Hosts
	for name := range strings.SplitSeq(s, ",") {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" || slices.Contains(out, name) {
			continue
		}
		if len(name) > 253 || !hostName.MatchString(name) {
			return nil, fmt.Errorf("%q %w", name, ErrHost)
		}
		out = append(out, name)
	}
	return out, nil
}

// Host is the name of the host link is at, "" when it is no link to follow.
func Host(link string) string {
	if u, _ := parse(nil, link); u != nil {
		if host := strings.ToLower(u.Host); hostName.MatchString(host) {
			return host
		}
	}
	return ""
}

// parse is link, seen from the address from when that is not nil.
func parse(from *url.URL, link string) (*url.URL, *Error) {
	if len(link) > MaxLinkBytes {
		return nil, final(BadLink)
	}
	u, err := url.Parse(link)
	if err == nil && from != nil {
		u = from.ResolveReference(u)
	}
	// A port would let the file reach another service of an allowed host.
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.Port() != "" && u.Port() != "443" {
		return nil, final(BadLink)
	}
	u.Host = strings.TrimSuffix(u.Host, ":443")
	return u, nil
}

// address is where u is asked for: its host is the one written in h, never
// copied from u.
func (h Hosts) address(u *url.URL) (string, bool) {
	i := slices.Index(h, strings.ToLower(u.Host))
	if i < 0 {
		return "", false
	}
	to := "https://" + h[i] + "/" + strings.TrimLeft(u.EscapedPath(), "/")
	if u.RawQuery != "" {
		to += "?" + u.RawQuery
	}
	return to, true
}

// Client downloads files.
type Client struct{ http *http.Client }

// New returns a client that reaches public addresses only, checked as each
// connection is made, and that keeps no cookie.
func New() *Client { return NewWith(egress.GuardedClient(timeout, false)) }

// NewWith is New with a client of the caller's, for its tests: it must follow
// no redirect.
func NewWith(c *http.Client) *Client { return &Client{http: c} }

// Get downloads the file at link, of most bytes or less, from one of hosts. It
// follows one redirect, to one of hosts too. Its error is an *Error, or ctx's.
func (c *Client) Get(ctx context.Context, hosts Hosts, link string, most int64) ([]byte, error) {
	u, bad := parse(nil, link)
	if bad != nil {
		return nil, bad
	}
	to, ok := hosts.address(u)
	if !ok {
		return nil, final(HostNotAllowed)
	}
	data, next, err := c.ask(ctx, to, most)
	if err != nil || next == "" {
		return data, err
	}
	if u, bad = parse(u, next); bad != nil {
		return nil, final(RedirectedAway)
	}
	if to, ok = hosts.address(u); !ok {
		return nil, final(RedirectedAway)
	}
	data, next, err = c.ask(ctx, to, most)
	if err == nil && next != "" {
		return nil, final(RedirectedAway)
	}
	return data, err
}

// ask answers what is at address, or where it redirects to.
func (c *Client) ask(ctx context.Context, address string, most int64) (data []byte, next string, err error) {
	// Of ours it has nothing: no cookie, token or referrer.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, "", final(BadLink)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		err := failed(ctx, Unreachable, err)
		var down *Error
		if errors.As(err, &down) {
			down.NoAnswer = true
		}
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	switch code := resp.StatusCode; code {
	case http.StatusOK:
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		if next = resp.Header.Get("Location"); next == "" {
			return nil, "", final(BadAnswer)
		}
		return nil, next, nil
	case http.StatusNotFound, http.StatusGone:
		return nil, "", final(NotFound)
	case http.StatusUnauthorized, http.StatusForbidden:
		// A bucket says this of a missing file too, and for a moment while its
		// own keys change.
		return nil, "", &Error{Reason: Refused}
	default:
		return nil, "", &Error{Reason: BadAnswer, cause: fmt.Errorf("status %d", code)}
	}
	if resp.ContentLength > most {
		return nil, "", final(TooLarge)
	}
	// Whatever it said of its size.
	data, err = io.ReadAll(io.LimitReader(resp.Body, most+1))
	switch {
	case err != nil:
		return nil, "", failed(ctx, Unreachable, err)
	case int64(len(data)) > most:
		return nil, "", final(TooLarge)
	}
	return data, "", nil
}

// failed is err without the link net/http puts in it, or ctx's own.
func failed(ctx context.Context, r Reason, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var at *url.Error
	if errors.As(err, &at) {
		err = at.Err
	}
	return &Error{Reason: r, cause: err}
}

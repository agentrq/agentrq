// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package clusterclient makes this instance's signed calls to agentrq-rp's
// POST /internal/v1/route, which hands each one to the instance that owns
// the account.
package clusterclient

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
)

const (
	// RoutePath is the proxy's endpoint every call goes to.
	RoutePath = "/internal/v1/route"
	// PathParam names, in RoutePath's query, the path to call at the owner.
	PathParam = "path"
	// DefaultTimeout bounds one call, answer included, unless Params says
	// otherwise or the caller's context ends first.
	DefaultTimeout = 10 * time.Second
	// MaxResponseBytes is the most of an answer read: the backend's body
	// limit.
	MaxResponseBytes = 4 << 20
)

// The results a call is counted under.
const (
	ResultOK        = "ok"        // a 2xx answer
	ResultRefused   = "refused"   // any other answer
	ResultTransport = "transport" // no answer: dial, timeout, a cut connection
)

// ErrNoAccount is a call that names no account: the proxy routes by it.
var ErrNoAccount = errors.New("clusterclient: a routed call needs an account")

// StatusError is an answer outside 2xx. The Response is returned beside it.
type StatusError struct{ Status int }

func (e *StatusError) Error() string {
	return fmt.Sprintf("clusterclient: the proxy answered %d", e.Status)
}

// Request is one call to make at the account's owner.
type Request struct {
	// Account is the account's int64 id in decimal.
	Account string
	// Path is the internal path to call there, such as /internal/v1/deliver.
	Path string
	Body []byte
}

// Response is the owner's answer, as the proxy passed it on.
type Response struct {
	Status int
	Body   []byte
}

// Service routes calls through the proxy.
type Service interface {
	Route(ctx context.Context, req Request) (*Response, error)
}

// Params sets up a Service.
type Params struct {
	// ProxyURL is the proxy's internal base URL, such as http://rp:9091.
	ProxyURL string
	Auth     clusterauth.Service
	// Timeout bounds one call; zero is DefaultTimeout.
	Timeout time.Duration
	// Observe, if set, is told of every call: its result and how long it took.
	Observe func(result string, took time.Duration)
	// Transport, if set, replaces the default one, for tests.
	Transport http.RoundTripper
}

type service struct {
	base    string
	auth    clusterauth.Service
	client  *http.Client
	observe func(string, time.Duration)
}

// New returns the Service of p.
func New(p Params) Service {
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	transport := p.Transport
	if transport == nil {
		transport = newTransport()
	}
	observe := p.Observe
	if observe == nil {
		observe = func(string, time.Duration) {}
	}
	return &service{
		base:    strings.TrimSuffix(p.ProxyURL, "/"),
		auth:    p.Auth,
		client:  &http.Client{Timeout: timeout, Transport: transport, CheckRedirect: noRedirects},
		observe: observe,
	}
}

// newTransport is a private network's transport: never the outbound proxy
// HTTPS_PROXY names, which would carry an internal call out of the network.
func newTransport() *http.Transport {
	return &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   64,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: DefaultTimeout,
	}
}

// noRedirects hands a redirect back as the answer: following one would send
// a signed internal call to wherever the Location points.
func noRedirects(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

func (s *service) Route(ctx context.Context, req Request) (*Response, error) {
	if req.Account == "" {
		return nil, ErrNoAccount
	}
	target := RoutePath + "?" + PathParam + "=" + url.QueryEscape(req.Path)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+target, bytes.NewReader(req.Body))
	if err != nil {
		return nil, fmt.Errorf("clusterclient: %w", err)
	}
	httpReq.Header = s.auth.Sign(ctx, http.MethodPost, target, req.Account, req.Body)
	httpReq.Header.Set("Content-Type", "application/json")

	start := time.Now()
	res, err := s.client.Do(httpReq)
	if err != nil {
		s.observe(ResultTransport, time.Since(start))
		return nil, fmt.Errorf("clusterclient: %w", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, MaxResponseBytes))
	if err != nil {
		s.observe(ResultTransport, time.Since(start))
		return nil, fmt.Errorf("clusterclient: read the answer: %w", err)
	}
	out := &Response{Status: res.StatusCode, Body: body}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		s.observe(ResultRefused, time.Since(start))
		return out, &StatusError{Status: res.StatusCode}
	}
	s.observe(ResultOK, time.Since(start))
	return out, nil
}

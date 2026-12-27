// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package avatar

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	imagesvc "github.com/agentrq/agentrq/backend/internal/service/image"
)

// internalPictures serves a picture on this machine, at its address and by a
// name that resolves to it, and counts what reaches it.
func internalPictures(t *testing.T) (byAddress, byName string, hits *atomic.Int32) {
	t.Helper()
	hits = new(atomic.Int32)
	body := picture(t, 32, 32)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return srv.URL + "/a.png", "https://localhost:" + port + "/a.png", hits
}

// answers answers for the hosts it names, and passes any other address on.
type answers struct {
	hosts map[string]func(*http.Request) (*http.Response, error)
	next  http.RoundTripper
}

func (a answers) RoundTrip(r *http.Request) (*http.Response, error) {
	if answer, ok := a.hosts[r.URL.Host]; ok {
		return answer(r)
	}
	return a.next.RoundTrip(r)
}

// withProvider is a service with the client New gives it, but hosts answered
// by the test.
func withProvider(t *testing.T, hosts map[string]func(*http.Request) (*http.Response, error)) Service {
	t.Helper()
	store, _ := newLocal(t)
	svc := New(Params{Storage: store, Image: imagesvc.New()}).(*service)
	client := *svc.client
	next := client.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	client.Transport = answers{hosts: hosts, next: next}
	svc.client = &client
	return svc
}

func redirectTo(to string) func(*http.Request) (*http.Response, error) {
	return func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {to}}, Body: http.NoBody, Request: r}, nil
	}
}

func answered(body io.Reader) func(*http.Request) (*http.Response, error) {
	return func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(body), Request: r}, nil
	}
}

const theirs = "https://pictures.example.com/a.png"

func TestNoPictureComesFromAnInternalAddress(t *testing.T) {
	byAddress, byName, hits := internalPictures(t)
	for name, src := range map[string]string{
		"an internal address":          byAddress,
		"a name for one":               byName,
		"a redirect to one":            theirs,
		"a redirect to a name for one": "https://named.example.com/a.png",
	} {
		t.Run(name, func(t *testing.T) {
			svc := withProvider(t, map[string]func(*http.Request) (*http.Response, error){
				"pictures.example.com": redirectTo(byAddress),
				"named.example.com":    redirectTo(byName),
			})
			link, err := svc.Mirror(context.Background(), userID, src, "")
			if err == nil || !strings.Contains(err.Error(), "resolves to") || link != "" {
				t.Errorf("link %q, err = %v", link, err)
			}
		})
	}
	if hits.Load() != 0 {
		t.Errorf("%d requests reached the server's own machine", hits.Load())
	}
}

func TestAPicturesRedirectsStayOnHTTPS(t *testing.T) {
	body := picture(t, 64, 64)
	ok := func(r *http.Request) (*http.Response, error) { return answered(bytes.NewReader(body))(r) }
	svc := withProvider(t, map[string]func(*http.Request) (*http.Response, error){
		"pictures.example.com": redirectTo("https://cdn.example.com/b.png"),
		"cdn.example.com":      ok,
	})
	if link, err := svc.Mirror(context.Background(), userID, theirs, ""); err != nil || link == "" {
		t.Errorf("an https redirect: %q, %v", link, err)
	}
	for name, tc := range map[string]struct {
		to   string
		want err
	}{
		"plain http": {"http://cdn.example.com/b.png", ErrRedirectNotHTTPS},
		"a loop":     {theirs, ErrTooManyRedirects},
	} {
		svc := withProvider(t, map[string]func(*http.Request) (*http.Response, error){
			"pictures.example.com": redirectTo(tc.to),
			"cdn.example.com":      ok,
		})
		link, failed := svc.Mirror(context.Background(), userID, theirs, "")
		if !errors.Is(failed, tc.want) || !strings.Contains(failed.Error(), tc.want.Error()) || link != "" {
			t.Errorf("%s: %q, %v", name, link, failed)
		}
	}
}

type endless struct{}

func (endless) Read(p []byte) (int, error) { return len(p), nil }

func TestAnEndlessOrSlowPictureIsGivenUp(t *testing.T) {
	defer func(was time.Duration) { fetchTimeout = was }(fetchTimeout)
	svc := withProvider(t, map[string]func(*http.Request) (*http.Response, error){"pictures.example.com": answered(endless{})})
	if _, err := svc.Mirror(context.Background(), userID, theirs, ""); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("endless: %v", err)
	}
	fetchTimeout = 100 * time.Millisecond
	svc = withProvider(t, map[string]func(*http.Request) (*http.Response, error){
		"pictures.example.com": func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		},
	})
	start := time.Now()
	if _, err := svc.Mirror(context.Background(), userID, theirs, ""); err == nil || time.Since(start) > 3*time.Second {
		t.Errorf("slow: %v after %v", err, time.Since(start))
	}
}

type redirecting string

func (to redirecting) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {string(to)}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
}

// A refused fetch is logged without the link, which may be a signed one.
func TestARefusedLinkIsNotInTheError(t *testing.T) {
	s := New(Params{HTTPClient: &http.Client{Transport: redirecting("http://pictures.example.com/a?sig=SENTINEL")}})
	_, err := s.Mirror(context.Background(), 1, "https://pictures.example.com/me?sig=FIRST", "")
	if !errors.Is(err, ErrRedirectNotHTTPS) || strings.Contains(err.Error(), "SENTINEL") || strings.Contains(err.Error(), "FIRST") {
		t.Errorf("the error is %v", err)
	}
}

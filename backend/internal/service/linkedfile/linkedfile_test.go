// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package linkedfile

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

const (
	filesHost  = "files.example.com"
	bucketHost = "bucket.example.net"
)

// serve answers every host with h, and returns a client of it and the
// requests it had.
func serve(t *testing.T, h http.HandlerFunc) (*Client, *[]*http.Request) {
	t.Helper()
	var had []*http.Request
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		had = append(had, r)
		h(w, r)
	}))
	t.Cleanup(s.Close)
	return NewWith(&http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // the test's own server
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, s.Listener.Addr().String())
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}), &had
}

func TestParseHosts(t *testing.T) {
	got, err := ParseHosts(" Files.Example.com, ,bucket.example.net,files.example.com")
	if err != nil || !slices.Equal(got, Hosts{filesHost, bucketHost}) {
		t.Errorf("hosts %q, %v", got, err)
	}
	if got, err := ParseHosts(""); err != nil || len(got) != 0 {
		t.Errorf("none is %q, %v", got, err)
	}
	for _, bad := range []string{"localhost", "*.example.com", "https://files.example.com", "files.example.com:8443", "10.0.0.1", "[::1]", "files.example.com/x", "a..example.com", strings.Repeat("a.", 130) + "com"} {
		if got, err := ParseHosts(bad); !errors.Is(err, ErrHost) {
			t.Errorf("%q is read as %q, %v", bad, got, err)
		}
	}
}

func TestHost(t *testing.T) {
	for link, want := range map[string]string{
		"https://Files.example.com/a?b=c":   filesHost,
		"https://files.example.com:443/a":   filesHost,
		"https://10.0.0.5/a":                "",
		"http://files.example.com/a":        "",
		"https://files.example.com:8443/a":  "",
		"https://me:pw@files.example.com/a": "",
		"/storage/a":                        "",
		"https:///a":                        "",
		"https://%zz":                       "",
		"":                                  "",
		"https://x.example/" + strings.Repeat("a", 1<<12): "",
	} {
		if got := Host(link); got != want {
			t.Errorf("the host of %.60q is %q, want %q", link, got, want)
		}
	}
}

func TestGet(t *testing.T) {
	const most = 5
	redirect := func(to string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Host == filesHost && r.URL.Path == "/a" {
				w.Header().Set("Location", to)
				w.WriteHeader(http.StatusFound)
				return
			}
			_, _ = w.Write([]byte("hello"))
		}
	}
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
	}
	for name, c := range map[string]struct {
		link   string
		h      http.HandlerFunc
		reason Reason
		final  bool
		asked  int
	}{
		"a file":                         {h: func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("hello")) }, asked: 1},
		"one redirect":                   {h: redirect("https://bucket.example.net/b?sig=1"), asked: 2},
		"one on the same host":           {h: redirect("/b"), asked: 2},
		"a redirect to another host":     {h: redirect("https://evil.example/b"), reason: RedirectedAway, final: true, asked: 1},
		"a redirect to plain http":       {h: redirect("http://bucket.example.net/b"), reason: RedirectedAway, final: true, asked: 1},
		"a redirect to another port":     {h: redirect("https://bucket.example.net:8443/b"), reason: RedirectedAway, final: true, asked: 1},
		"two redirects":                  {h: redirect("/a"), reason: RedirectedAway, final: true, asked: 2},
		"a redirect to nowhere":          {h: status(http.StatusFound), reason: BadAnswer, final: true, asked: 1},
		"a host not allowed":             {link: "https://evil.example/a", reason: HostNotAllowed, final: true},
		"a subdomain of an allowed host": {link: "https://a.files.example.com/a", reason: HostNotAllowed, final: true},
		"no link":                        {link: "file:///etc/passwd", reason: BadLink, final: true},
		"gone":                           {h: status(http.StatusGone), reason: NotFound, final: true, asked: 1},
		"forbidden":                      {h: status(http.StatusForbidden), reason: Refused, asked: 1},
		"a server that fails":            {h: status(http.StatusBadGateway), reason: BadAnswer, asked: 1},
		"one that says it is too large": {h: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "6")
			_, _ = w.Write([]byte("hello!"))
		}, reason: TooLarge, final: true, asked: 1},
		"one that does not say": {h: func(w http.ResponseWriter, _ *http.Request) {
			for range 6 {
				_, _ = w.Write([]byte("a"))
				w.(http.Flusher).Flush()
			}
		}, reason: TooLarge, final: true, asked: 1},
		"one that breaks off": {h: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "5")
			_, _ = w.Write([]byte("he"))
		}, reason: Unreachable, asked: 1},
	} {
		t.Run(name, func(t *testing.T) {
			client, had := serve(t, c.h)
			link := c.link
			if link == "" {
				link = "https://files.example.com/a?key=secret"
			}
			data, err := client.Get(context.Background(), Hosts{filesHost, bucketHost}, link, most)
			if len(*had) != c.asked {
				t.Errorf("%d requests, want %d", len(*had), c.asked)
			}
			for _, r := range *had {
				for _, h := range []string{"Cookie", "Authorization", "Referer"} {
					if r.Header.Get(h) != "" {
						t.Errorf("sent %s", h)
					}
				}
			}
			if c.reason == "" {
				if err != nil || string(data) != "hello" {
					t.Errorf("had %q, %v", data, err)
				}
				return
			}
			var why *Error
			if !errors.As(err, &why) || why.Reason != c.reason || why.Final != c.final || why.NoAnswer || data != nil {
				t.Errorf("had %q, %v; want %s, final %v", data, err, c.reason, c.final)
			}
			if err != nil && (strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "://")) {
				t.Errorf("the error has the link: %v", err)
			}
		})
	}
}

// The connection is refused, not the name: an allowed name may point inside.
func TestGet_AnAllowedNameThatPointsInside(t *testing.T) {
	_, err := New().Get(context.Background(), Hosts{"localhost.localdomain"}, "https://localhost.localdomain/a?key=secret", 5)
	var why *Error
	if !errors.As(err, &why) || why.Reason != Unreachable || !why.NoAnswer || errors.Unwrap(err) == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("reached it: %v", err)
	}
}

func TestGet_Stopped(t *testing.T) {
	client, _ := serve(t, nil)
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if _, err := client.Get(ctx, Hosts{filesHost}, "https://files.example.com/a", 5); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped with %v", err)
	}
}

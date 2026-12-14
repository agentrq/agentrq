// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusterclient

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
)

const testSecret = "clusterclient-test-secret-0123456789"

type observed struct {
	mu      sync.Mutex
	results []string
}

func (o *observed) observe(result string, took time.Duration) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if took < 0 {
		panic("negative duration")
	}
	o.results = append(o.results, result)
}

func (o *observed) all() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return strings.Join(o.results, ",")
}

func signer() clusterauth.Service {
	return clusterauth.New(clusterauth.Params{Secret: testSecret, From: "agentrq-0"})
}

// The proxy sees a call it can verify, to its route endpoint, naming the
// owner's path and the account, with the body unchanged.
func TestRouteSendsASignedCall(t *testing.T) {
	verifier := clusterauth.New(clusterauth.Params{Secret: testSecret, From: "proxy:rp-0"})
	var got struct {
		path, account, body string
		err                 error
	}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got.path = r.URL.Query().Get(PathParam)
		got.account = r.Header.Get(clusterauth.HeaderAccount)
		got.body = string(body)
		got.err = verifier.Verify(r.Context(), r.Method, r.RequestURI, r.Header, body)
		if r.URL.Path != RoutePath || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer proxy.Close()

	var o observed
	c := New(Params{ProxyURL: proxy.URL + "/", Auth: signer(), Observe: o.observe})
	res, err := c.Route(context.Background(), Request{Account: "42", Path: "/internal/v1/deliver?x=1", Body: []byte(`{"a":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != http.StatusOK || string(res.Body) != `{"ok":true}` {
		t.Errorf("response = %d %s", res.Status, res.Body)
	}
	if got.err != nil {
		t.Errorf("the proxy could not verify the call: %v", got.err)
	}
	if got.path != "/internal/v1/deliver?x=1" || got.account != "42" || got.body != `{"a":1}` {
		t.Errorf("the proxy got %+v", got)
	}
	if o.all() != ResultOK {
		t.Errorf("observed %q", o.all())
	}
}

func TestRouteNeedsAnAccount(t *testing.T) {
	c := New(Params{ProxyURL: "http://127.0.0.1:1", Auth: signer()})
	if _, err := c.Route(context.Background(), Request{Path: "/internal/v1/deliver"}); !errors.Is(err, ErrNoAccount) {
		t.Errorf("err = %v", err)
	}
}

func TestANon2xxAnswerIsAStatusError(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("held too long"))
	}))
	defer proxy.Close()
	var o observed
	res, err := New(Params{ProxyURL: proxy.URL, Auth: signer(), Observe: o.observe}).
		Route(context.Background(), Request{Account: "1", Path: "/internal/v1/deliver"})
	var se *StatusError
	if !errors.As(err, &se) || se.Status != http.StatusServiceUnavailable || err.Error() != "clusterclient: the proxy answered 503" {
		t.Fatalf("err = %v", err)
	}
	if res == nil || res.Status != http.StatusServiceUnavailable || string(res.Body) != "held too long" {
		t.Errorf("response = %+v", res)
	}
	if o.all() != ResultRefused {
		t.Errorf("observed %q", o.all())
	}
}

func TestACallThatTakesTooLongTimesOut(t *testing.T) {
	release := make(chan struct{})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer proxy.Close()
	defer close(release)
	var o observed
	start := time.Now()
	_, err := New(Params{ProxyURL: proxy.URL, Auth: signer(), Timeout: 50 * time.Millisecond, Observe: o.observe}).
		Route(context.Background(), Request{Account: "1", Path: "/internal/v1/deliver"})
	if err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("err = %v after %s", err, time.Since(start))
	}
	if o.all() != ResultTransport {
		t.Errorf("observed %q", o.all())
	}
}

func TestACutAnswerIsATransportError(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("short"))
	}))
	defer proxy.Close()
	var o observed
	_, err := New(Params{ProxyURL: proxy.URL, Auth: signer(), Observe: o.observe}).
		Route(context.Background(), Request{Account: "1", Path: "/internal/v1/deliver"})
	if err == nil || !strings.Contains(err.Error(), "read the answer") {
		t.Fatalf("err = %v", err)
	}
	if o.all() != ResultTransport {
		t.Errorf("observed %q", o.all())
	}
}

func TestABadProxyURLFailsBeforeSending(t *testing.T) {
	_, err := New(Params{ProxyURL: "http://bad\x7fhost", Auth: signer()}).
		Route(context.Background(), Request{Account: "1", Path: "/internal/v1/deliver"})
	if err == nil || !strings.HasPrefix(err.Error(), "clusterclient: ") {
		t.Errorf("err = %v", err)
	}
}

// The defaults: no observer needed, the default timeout, and a transport that
// never goes through the outbound proxy.
func TestTheDefaults(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer proxy.Close()
	s := New(Params{ProxyURL: proxy.URL, Auth: signer()}).(*service)
	if s.client.Timeout != DefaultTimeout {
		t.Errorf("timeout = %s", s.client.Timeout)
	}
	if tr, ok := s.client.Transport.(*http.Transport); !ok || tr.Proxy != nil {
		t.Errorf("transport = %#v", s.client.Transport)
	}
	if _, err := s.Route(context.Background(), Request{Account: "1", Path: "/internal/v1/deliver"}); err != nil {
		t.Errorf("err = %v", err)
	}
}

// A redirect is the answer, a refused one: the signed call never goes on to
// the Location.
func TestARedirectIsNotFollowed(t *testing.T) {
	followed := false
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed = true }))
	defer elsewhere.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	defer proxy.Close()
	var o observed
	res, err := New(Params{ProxyURL: proxy.URL, Auth: signer(), Observe: o.observe}).
		Route(context.Background(), Request{Account: "1", Path: "/internal/v1/deliver", Body: []byte(`{}`)})
	var status *StatusError
	if !errors.As(err, &status) || status.Status != http.StatusTemporaryRedirect || res == nil || res.Status != http.StatusTemporaryRedirect {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if followed {
		t.Error("the redirect was followed")
	}
	if o.all() != ResultRefused {
		t.Errorf("observed %q", o.all())
	}
}

// Get calls the proxy's own route, signed for no account, and is not counted
// under Observe; a refusal is a StatusError, as Route's.
func TestGetCallsTheProxysOwnRoute(t *testing.T) {
	verifier := clusterauth.New(clusterauth.Params{Secret: testSecret, From: "proxy:0"})
	var verr error
	var account, contentType string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		verr = verifier.Verify(r.Context(), r.Method, r.RequestURI, r.Header, nil)
		account, contentType = r.Header.Get(clusterauth.HeaderAccount), r.Header.Get("Content-Type")
		if r.Method != http.MethodGet || r.URL.Path != "/internal/v1/fanout/connections" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"byAccount":{}}`))
	}))
	defer proxy.Close()

	var o observed
	c := New(Params{ProxyURL: proxy.URL, Auth: signer(), Observe: o.observe})
	res, err := c.Get(context.Background(), "/internal/v1/fanout/connections")
	if err != nil || res.Status != http.StatusOK || string(res.Body) != `{"byAccount":{}}` {
		t.Fatalf("Get = %+v, %v", res, err)
	}
	if verr != nil || account != "" || contentType != "" {
		t.Errorf("the proxy got verify %v, account %q, content type %q", verr, account, contentType)
	}
	var status *StatusError
	if _, err := c.Get(context.Background(), "/internal/v1/other"); !errors.As(err, &status) || status.Status != http.StatusNotFound {
		t.Errorf("a refused Get = %v", err)
	}
	if o.all() != "" {
		t.Errorf("Get was observed: %q", o.all())
	}
}

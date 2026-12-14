// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package internalapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/gofiber/fiber/v3"
)

type hmacVectors struct {
	Vectors []struct {
		Name     string `json:"name"`
		Now      int64  `json:"now"`
		Verifier struct {
			Secret   string `json:"secret"`
			Previous string `json:"previous"`
		} `json:"verifier"`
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
	} `json:"vectors"`
}

func newInternalApp(auth clusterauth.Service, onRefuse func(clusterauth.Reason)) *fiber.App {
	app := fiber.New()
	New(Params{Router: app, Auth: auth, InstanceID: "agentrq-0", OnRefuse: onRefuse, Connections: func() map[string]int { return nil }})
	return app
}

// Every HMAC vector, sent through the listener's own Fiber app: the target
// it verifies is the raw one as sent, the body the raw bytes, and each
// refusal answers exactly as the protocol says.
func TestEveryVectorThroughTheListener(t *testing.T) {
	raw, err := os.ReadFile("../../service/clusterauth/testdata/hmac_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var f hmacVectors
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	for _, v := range f.Vectors {
		t.Run(v.Name, func(t *testing.T) {
			auth := clusterauth.New(clusterauth.Params{
				Secret: v.Verifier.Secret, Previous: v.Verifier.Previous, From: "agentrq-0",
				Now: func() time.Time { return time.Unix(v.Now, 0) },
			})
			var refused []clusterauth.Reason
			app := newInternalApp(auth, func(r clusterauth.Reason) { refused = append(refused, r) })
			req := httptest.NewRequest(v.Request.Method, v.Request.Target, strings.NewReader(v.Request.Body))
			for k, val := range v.Request.Headers {
				req.Header.Set(k, val)
			}
			res, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(res.Body)
			if v.Expect.Status == http.StatusOK {
				// Accepted: the route answers, or is not there yet.
				if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusBadRequest || len(refused) != 0 {
					t.Fatalf("refused: %d %s %v", res.StatusCode, body, refused)
				}
				if strings.HasSuffix(v.Request.Target, "/ping") && string(body) != `{"instanceId":"agentrq-0","protocol":"1"}` {
					t.Errorf("ping = %d %s", res.StatusCode, body)
				}
				return
			}
			if res.StatusCode != v.Expect.Status {
				t.Errorf("status %d, want %d", res.StatusCode, v.Expect.Status)
			}
			if len(refused) != 1 || string(refused[0]) != v.Reason {
				t.Errorf("counted %v, want %s", refused, v.Reason)
			}
			if string(v.Expect.Body) == "null" {
				if len(body) != 0 {
					t.Errorf("401 says %q", body)
				}
				return
			}
			if string(body) != `{"error":"cluster_protocol_unsupported"}` || res.Header.Get("Content-Type") != "application/json" {
				t.Errorf("400 = %s (%s)", body, res.Header.Get("Content-Type"))
			}
		})
	}
}

// Every path on the listener is behind the check, those with no route too.
func TestNoPathIsReachedUnsigned(t *testing.T) {
	app := newInternalApp(clusterauth.New(clusterauth.Params{Secret: "internalapi-test-secret-0123456789ab"}), nil)
	for _, path := range []string{"/internal/v1/ping", "/internal/v1/connections", "/internal/v1/accounts/1/release", "/", "/metrics"} {
		// No protocol header at all is a protocol this side does not know.
		res, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil))
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s with no headers = %d", path, res.StatusCode)
		}
		// Protocol 1 and nothing else is unsigned.
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set(clusterauth.HeaderProtocol, clusterauth.Protocol)
		if res, err = app.Test(req); err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s unsigned = %d", path, res.StatusCode)
		}
	}
}

type failingAuth struct{ clusterauth.Service }

func (failingAuth) Verify(context.Context, string, string, http.Header, []byte) error {
	return errors.New("not a refusal")
}

// An error that is not a refusal is still a 401, counted as a bad signature.
func TestAnyOtherErrorIsA401(t *testing.T) {
	var refused []clusterauth.Reason
	app := newInternalApp(failingAuth{}, func(r clusterauth.Reason) { refused = append(refused, r) })
	res, err := app.Test(httptest.NewRequest(http.MethodGet, "/internal/v1/ping", nil))
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusUnauthorized || len(refused) != 1 || refused[0] != clusterauth.ReasonSignature {
		t.Errorf("%d, counted %v", res.StatusCode, refused)
	}
}

// A signed call from the instance's own signer reaches its routes, and the
// group New returns is where later routes go.
func TestASignedCallReachesALaterRoute(t *testing.T) {
	auth := clusterauth.New(clusterauth.Params{Secret: "internalapi-test-secret-0123456789ab", From: "proxy:rp-0"})
	app := fiber.New()
	_, group := New(Params{Router: app, Auth: auth, InstanceID: "agentrq-0"})
	group.Post("/deliver", func(c fiber.Ctx) error { return c.Send(c.Body()) })
	body := `{"x":1}`
	req := httptest.NewRequest(http.MethodPost, "/internal/v1/deliver?a=1", strings.NewReader(body))
	for k, v := range auth.Sign(context.Background(), http.MethodPost, "/internal/v1/deliver?a=1", "42", []byte(body)) {
		req.Header[k] = v
	}
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK || string(got) != body {
		t.Errorf("%d %s", res.StatusCode, got)
	}
}

// A signed GET /internal/v1/connections answers exactly protocol 1's JSON:
// this instance, and its streams by decimal account key.
func TestConnectionsAnswersThePinnedJSON(t *testing.T) {
	auth := clusterauth.New(clusterauth.Params{Secret: "internalapi-test-secret-0123456789ab", From: "proxy:0"})
	app := fiber.New()
	New(Params{Router: app, Auth: auth, InstanceID: "agentrq-0", Connections: func() map[string]int {
		// 482467435371298817 and 7, as the MCP manager keys them.
		return map[string]int{"0Zdhll2UkRl": 3, "00000000007": 1}
	}})
	get := func(signed bool) (int, string, string) {
		req := httptest.NewRequest(http.MethodGet, "/internal/v1/connections", nil)
		if signed {
			for k, v := range auth.Sign(context.Background(), http.MethodGet, "/internal/v1/connections", "", nil) {
				req.Header[k] = v
			}
		}
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body), res.Header.Get("Content-Type")
	}
	if code, body, ct := get(true); code != http.StatusOK || ct != "application/json" ||
		body != `{"instance":"agentrq-0","byAccount":{"482467435371298817":3,"7":1}}` {
		t.Errorf("signed = %d %s (%s)", code, body, ct)
	}
	if code, body, _ := get(false); code != http.StatusBadRequest || body != `{"error":"cluster_protocol_unsupported"}` {
		t.Errorf("unsigned = %d %s", code, body)
	}
}

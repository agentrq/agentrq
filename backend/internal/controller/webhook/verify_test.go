// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// endpoint answers a check as answer says, with the challenge it was sent.
type endpoint func(challenge string) (int, string)

func (e endpoint) RoundTrip(req *http.Request) (*http.Response, error) {
	var body struct {
		Data map[string]string `json:"data"`
	}
	b, _ := io.ReadAll(req.Body)
	_ = json.Unmarshal(b, &body)
	status, text := e(body.Data["challenge"])
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(text)), Header: http.Header{}, Request: req}, nil
}

func (f fixture) answer(e endpoint) { f.c.client = &http.Client{Transport: e} }

type limiter struct{ allow bool }

func (l limiter) AllowWebhookVerification(int64) bool { return l.allow }

func TestAnEndpointMustEchoTheChallenge(t *testing.T) {
	req := entity.WebhookRequest{URL: ptr("https://x.io"), Events: ptr([]string{"*"})}
	for name, tc := range map[string]struct {
		e    endpoint
		want string
	}{
		"plain echo":   {func(c string) (int, string) { return 200, " " + c + "\n" }, ""},
		"JSON echo":    {func(c string) (int, string) { return 201, `{"challenge":"` + c + `"}` }, ""},
		"no echo":      {func(string) (int, string) { return 200, "ok" }, "answered 200 without the challenge"},
		"wrong echo":   {func(string) (int, string) { return 204, `{"challenge":"nope"}` }, "answered 204 without the challenge"},
		"server error": {func(string) (int, string) { return 500, "boom" }, "did not verify: the endpoint answered 500"},
	} {
		f := setup(t)
		f.answer(tc.e)
		_, err := f.c.Create(context.Background(), owner, wsID, req)
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		wantWebhookError(t, err, tc.want)
		if n, _ := f.repo.CountWebhooks(context.Background(), wsID); n != 0 {
			t.Errorf("%s: a webhook was saved", name)
		}
	}
}

func TestTurningOnOrMovingAWebhookChecksItsEndpoint(t *testing.T) {
	f, ctx := setup(t), context.Background()
	w := f.create(t, "https://x.io", "*")
	if _, err := f.c.Update(ctx, owner, wsID, w.ID, entity.WebhookRequest{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	f.answer(func(string) (int, string) { return 404, "" })
	_, err := f.c.Update(ctx, owner, wsID, w.ID, entity.WebhookRequest{Enabled: ptr(true)})
	wantWebhookError(t, err, "did not verify")
	if row := f.webhook(t, w.ID); row.Enabled {
		t.Error("turned on without a check")
	}
	// Off, it may be moved unchecked; on, it may change all but its URL.
	if _, err := f.c.Update(ctx, owner, wsID, w.ID, entity.WebhookRequest{URL: ptr("https://y.io")}); err != nil {
		t.Errorf("moved while off: %v", err)
	}
	f.answer(func(c string) (int, string) { return 200, c })
	if _, err := f.c.Update(ctx, owner, wsID, w.ID, entity.WebhookRequest{Enabled: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	f.answer(func(string) (int, string) { return 200, "" })
	if _, err := f.c.Update(ctx, owner, wsID, w.ID, entity.WebhookRequest{Description: ptr("d"), URL: ptr("https://y.io")}); err != nil {
		t.Errorf("unchanged URL: %v", err)
	}
	_, err = f.c.Update(ctx, owner, wsID, w.ID, entity.WebhookRequest{URL: ptr("https://z.io")})
	wantWebhookError(t, err, "without the challenge")
}

func TestChecksAreRateLimited(t *testing.T) {
	f, ctx := setup(t), context.Background()
	req := entity.WebhookRequest{URL: ptr("https://x.io"), Events: ptr([]string{"*"})}
	f.c.limiter = limiter{allow: false}
	_, err := f.c.Create(ctx, owner, wsID, req)
	var we *entity.WebhookError
	if !errors.As(err, &we) || !we.Throttled {
		t.Fatalf("account limit: err = %v", err)
	}
	f.c.limiter = limiter{allow: true}
	f.answer(func(string) (int, string) { return 500, "" })
	for range maxChecksPerHour {
		_, err := f.c.Create(ctx, owner, wsID, req)
		wantWebhookError(t, err, "did not verify")
	}
	_, err = f.c.Create(ctx, owner, wsID, req)
	if !errors.As(err, &we) || !we.Throttled {
		t.Fatalf("workspace limit: err = %v", err)
	}
	// A fork counts against its parent; an hour on, there is a new budget.
	if _, err := f.c.Create(ctx, owner, forkID, req); !errors.As(err, &we) || !we.Throttled {
		t.Errorf("a fork's check: err = %v", err)
	}
	f.clock.add(time.Hour)
	f.c.checks.sweep(f.clock.now())
	if len(f.c.checks.m) != 0 {
		t.Errorf("sweep left %d", len(f.c.checks.m))
	}
	_, err = f.c.Create(ctx, owner, wsID, req)
	wantWebhookError(t, err, "did not verify")
	f.c.checks.sweep(f.clock.now())
	if len(f.c.checks.m) != 1 {
		t.Errorf("sweep dropped a live window")
	}
}

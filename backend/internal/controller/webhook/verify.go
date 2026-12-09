// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package webhook

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

const (
	// VerificationEventType is the event that checks an endpoint before a
	// webhook is turned on: it must echo the event's challenge.
	VerificationEventType = "webhook.verification"
	// verifyTimeout is how long a check waits for the endpoint: a person
	// waits on it.
	verifyTimeout = 10 * time.Second
	// maxChecksPerHour is how many endpoint checks a workspace may make in
	// an hour, on top of its account's per-minute limit.
	maxChecksPerHour = 20
)

// Limiter caps an account's endpoint checks; ratelimit.Limiter is one.
type Limiter interface {
	AllowWebhookVerification(userID int64) bool
}

// hourly counts each workspace's checks in fixed hour windows. An entry
// lives an hour; the hourly sweep drops the spent ones.
type hourly struct {
	mu sync.Mutex
	m  map[int64]window
}

type window struct {
	start time.Time
	n     int
}

func (h *hourly) allow(key int64, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	w := h.m[key]
	if now.Sub(w.start) >= time.Hour {
		w = window{start: now}
	}
	if w.n >= maxChecksPerHour {
		return false
	}
	w.n++
	h.m[key] = w
	return true
}

func (h *hourly) sweep(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for k, w := range h.m {
		if now.Sub(w.start) >= time.Hour {
			delete(h.m, k)
		}
	}
}

// verify checks that a webhook's endpoint is its owner's before it is
// turned on: sent a signed webhook.verification event, it must answer 2xx
// with the event's challenge, as the body or as {"challenge": "..."}. An
// endpoint that answers 2xx to anything cannot, so a webhook cannot be
// pointed at someone else's.
func (c *controller) verify(ctx context.Context, userID int64, w model.Webhook) error {
	if (c.limiter != nil && !c.limiter.AllowWebhookVerification(userID)) || !c.checks.allow(w.WorkspaceID, c.now()) {
		return &entity.WebhookError{Message: "too many endpoint checks; try again in a minute", Throttled: true}
	}
	b := make([]byte, 24)
	_, _ = rand.Read(b) // never fails
	challenge := base64.RawURLEncoding.EncodeToString(b)
	now := c.now()
	payload, _ := envelope(VerificationEventType, now, map[string]any{ // strings only: it cannot fail
		"workspaceId": idString(w.WorkspaceID), "webhookId": idString(w.ID), "challenge": challenge,
	})
	d := model.WebhookDelivery{MessageID: "msg_" + idString(c.ids.NextID()), Payload: payload}
	r := c.send(ctx, w, d, now, verifyTimeout)
	if !r.ok {
		return &entity.WebhookError{Message: "the endpoint did not verify: " + r.err}
	}
	if !echoes(r.body, challenge) {
		return &entity.WebhookError{Message: fmt.Sprintf(
			`the endpoint answered %d without the challenge: answer data.challenge, as the body or as {"challenge": "..."}`, r.status)}
	}
	return nil
}

// echoes reports whether an answer carries the challenge.
func echoes(body, challenge string) bool {
	if strings.TrimSpace(body) == challenge {
		return true
	}
	var v struct {
		Challenge string `json:"challenge"`
	}
	return json.Unmarshal([]byte(body), &v) == nil && v.Challenge == challenge
}

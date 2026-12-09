// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package webhook

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// The Standard Webhooks spec's own example, which every receiver library
// verifies.
func TestSignatureMatchesTheStandardWebhooksExample(t *testing.T) {
	got, err := signature("whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", "msg_p5jXN8AQM9LWM0D4loKWxJek", 1614265330, []byte(`{"test": 2432232314}`))
	if err != nil || got != "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE=" {
		t.Fatalf("signature = %q, %v", got, err)
	}
}

func TestSignaturesSignWithEverySecret(t *testing.T) {
	a, b := newSecret(), newSecret()
	got, err := signatures([]string{a, b}, "msg_1", 1, []byte("{}"))
	sa, _ := signature(a, "msg_1", 1, []byte("{}"))
	sb, _ := signature(b, "msg_1", 1, []byte("{}"))
	if err != nil || got != sa+" "+sb {
		t.Fatalf("signatures = %q, %v", got, err)
	}
	if _, err := signatures([]string{a, "whsec_!!"}, "msg_1", 1, nil); err != errBadSecret {
		t.Errorf("a malformed secret: err = %v", err)
	}
	if _, err := signature("whsec_", "m", 1, nil); err != errBadSecret {
		t.Errorf("an empty key: err = %v", err)
	}
}

func TestNewSecretIsAPrefixedKey(t *testing.T) {
	s := newSecret()
	if !strings.HasPrefix(s, secretPrefix) {
		t.Fatalf("secret = %q", s)
	}
	k, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, secretPrefix))
	if err != nil || len(k) != secretBytes {
		t.Fatalf("key = %d bytes, %v", len(k), err)
	}
	if newSecret() == s {
		t.Error("two secrets are the same")
	}
}

func TestEventTypeNamesEachActionItSends(t *testing.T) {
	for _, tc := range []struct {
		ev   entity.CRUDEvent
		want string
	}{
		{entity.CRUDEvent{Action: entity.ActionTaskCreate}, "task.created"},
		{entity.CRUDEvent{Action: entity.ActionTaskUpdate}, "task.updated"},
		{entity.CRUDEvent{Action: entity.ActionWorkspaceForkMerge}, "workspace.merged"},
		{entity.CRUDEvent{Action: entity.ActionSessionAsking}, "session.inputRequested"},
		{entity.CRUDEvent{Action: entity.ActionGitSyncPush, SubAction: entity.GitSyncPushSuccess}, "workspace.gitSyncPushed"},
		{entity.CRUDEvent{Action: entity.ActionGitSyncPush, SubAction: entity.GitSyncPushFailed}, ""},
		{entity.CRUDEvent{Action: entity.ActionUISearch}, ""},
		{entity.CRUDEvent{Action: entity.ActionWebhookCreate}, ""},
	} {
		if got := eventOf(tc.ev); got.typ != tc.want || (tc.want == "") != (got.code == 0) {
			t.Errorf("eventOf(%s) = %+v, want %q", tc.ev.Action, got, tc.want)
		}
	}
}

// A delivery stores its event's code, so a code names one event, for good.
func TestEachEventHasACodeOfItsOwn(t *testing.T) {
	if len(eventNames) != len(events)+3 {
		t.Fatalf("%d codes for %d events", len(eventNames), len(events)+3)
	}
	for code, typ := range eventNames {
		if code <= 0 || typ == "" {
			t.Errorf("code %d names %q", code, typ)
		}
	}
	for code, typ := range map[int16]string{1: "task.created", 18: "workspace.deleted", 39: "session.ended", 40: "workspace.gitSyncPushed", 41: TestEventType, 42: VerificationEventType} {
		if eventNames[code] != typ {
			t.Errorf("code %d names %q, not %q: a stored delivery would change its event", code, eventNames[code], typ)
		}
	}
}

func TestTheCatalogListsEveryEventOnceInItsNamingScheme(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range catalog {
		ns, name, ok := strings.Cut(e.Type, ".")
		if !ok || ns == "" || name == "" || strings.ToLower(name[:1]) != name[:1] || strings.ContainsAny(name, "_-.") {
			t.Errorf("%q is not namespace.camelCasePastTense", e.Type)
		}
		if seen[e.Type] {
			t.Errorf("%q is listed twice", e.Type)
		}
		if e.Description == "" {
			t.Errorf("%q has no description", e.Type)
		}
		seen[e.Type] = true
	}
	for a, d := range events {
		if !seen[d.typ] {
			t.Errorf("%s's event %q is not in the catalog", a, d.typ)
		}
	}
	if len(catalog) != len(events)+3 || !seen[gitSyncPushed.typ] || !seen[TestEventType] || !seen[VerificationEventType] {
		t.Errorf("catalog has %d events, want the %d actions' and three more", len(catalog), len(events))
	}
	if !knownEvents["task.*"] || !knownEvents["*"] || !knownEvents["task.created"] || knownEvents["task.nope"] {
		t.Error("knownEvents misses a namespace, the wildcard or an event")
	}
}

func TestSubscriptionWants(t *testing.T) {
	all := newSubscription([]string{"*"})
	ns := newSubscription([]string{"task.*", "pano.created"})
	for _, tc := range []struct {
		s    subscription
		typ  string
		want bool
	}{
		{all, "session.ended", true},
		{ns, "task.completed", true},
		{ns, "pano.created", true},
		{ns, "pano.updated", false},
		{ns, "workspace.updated", false},
	} {
		if got := tc.s.wants(tc.typ); got != tc.want {
			t.Errorf("wants(%q) = %v", tc.typ, got)
		}
	}
}

func TestConfigSettings(t *testing.T) {
	if s := (Config{}).Settings(); s.AllowPrivateNetworks {
		t.Fatalf("defaults = %+v", s)
	}
	if s := (Config{AllowPrivateNetworks: true}).Settings(); !s.AllowPrivateNetworks {
		t.Fatalf("set = %+v", s)
	}
}

func TestJobsRoundTrip(t *testing.T) {
	j := job{message: message{id: 42, webhookID: 7, event: 41, payload: []byte(`{"a":1}`)}, attempts: 3, due: time.Unix(0, 1_700_000_000_123)}
	got, ok := decodeJob(j.encode())
	if !ok || got.id != 42 || got.webhookID != 7 || got.event != 41 || string(got.payload) != `{"a":1}` ||
		got.attempts != 3 || !got.due.Equal(j.due) {
		t.Fatalf("decode = %+v, %v", got, ok)
	}
	if _, ok := decodeJob(make([]byte, jobHeader-1)); ok {
		t.Error("a short job decoded")
	}
	if got, ok := decodeJob(job{message: message{id: 1}}.encode()); !ok || len(got.payload) != 0 {
		t.Errorf("an empty payload = %+v, %v", got, ok)
	}
}

func TestTruncateCutsAtARune(t *testing.T) {
	if got := truncate("héllo", 2); got != "h" {
		t.Errorf("truncate = %q", got)
	}
	if got := truncate("abc", 5); got != "abc" {
		t.Errorf("truncate = %q", got)
	}
}

func TestActorNames(t *testing.T) {
	for a, want := range map[entity.Actor]string{
		entity.ActorHuman: "human", entity.ActorAgent: "agent", entity.ActorExtension: "extension",
		entity.ActorHook: "hook", 0: "system",
	} {
		if got := actorName(a); got != want {
			t.Errorf("actorName(%d) = %q", a, got)
		}
	}
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func wantWebhookError(t *testing.T, err error, text string) {
	t.Helper()
	var we *entity.WebhookError
	if !errors.As(err, &we) || !strings.Contains(we.Message, text) {
		t.Fatalf("err = %v, want a webhook error naming %q", err, text)
	}
}

func TestCreateReturnsTheSecretOnceAndKeepsItSealed(t *testing.T) {
	f, ctx := setup(t), context.Background()
	w, err := f.c.Create(ctx, owner, wsID, entity.WebhookRequest{
		URL: ptr(" https://example.com/hook "), Description: ptr(" CI "), Events: ptr([]string{"task.*", "task.created", "pano.created"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if w.URL != "https://example.com/hook" || w.Description != "CI" || !slices.Equal(w.Events, []string{"task.*", "task.created", "pano.created"}) ||
		!w.Enabled || w.WorkspaceID != wsID || !strings.HasPrefix(w.Secret, secretPrefix) || w.CreatedAt.IsZero() {
		t.Fatalf("webhook = %+v", w)
	}
	row := f.webhook(t, w.ID)
	if strings.Contains(row.Secret, strings.TrimPrefix(w.Secret, secretPrefix)) || row.UserID != owner {
		t.Errorf("stored row = %+v", row)
	}
	got, err := f.c.Get(ctx, owner, wsID, w.ID)
	if err != nil || got.Secret != "" || got.URL != w.URL {
		t.Errorf("Get = %+v, %v", got, err)
	}
	shown, err := f.c.RevealSecret(ctx, owner, wsID, w.ID)
	if err != nil || shown.Secret != w.Secret {
		t.Errorf("RevealSecret = %q, %v", shown.Secret, err)
	}
	if !f.bus.has(entity.ActionWebhookCreate) {
		t.Errorf("published %v", f.bus.actions())
	}
	if f.c.EventTypes()[0].Type != "task.created" {
		t.Errorf("EventTypes = %v", f.c.EventTypes()[:1])
	}
}

func TestCreateRefusesWhatCannotBeSent(t *testing.T) {
	f, ctx := setup(t), context.Background()
	f.c.settings.AllowPrivateNetworks = false
	events := []string{"task.created"}
	for _, tc := range []struct {
		req  entity.WebhookRequest
		text string
	}{
		{entity.WebhookRequest{Events: &events}, "required"},
		{entity.WebhookRequest{URL: ptr("https://x.io")}, "required"},
		{entity.WebhookRequest{URL: ptr(""), Events: &events}, "1 to"},
		{entity.WebhookRequest{URL: ptr("https://x.io/" + strings.Repeat("a", maxURLLength)), Events: &events}, "1 to"},
		{entity.WebhookRequest{URL: ptr("://nope"), Events: &events}, "not a valid URL"},
		{entity.WebhookRequest{URL: ptr("https:///path"), Events: &events}, "not a valid URL"},
		{entity.WebhookRequest{URL: ptr("https://u:p@x.io"), Events: &events}, "user name"},
		{entity.WebhookRequest{URL: ptr("https://x.io/#frag"), Events: &events}, "fragment"},
		{entity.WebhookRequest{URL: ptr("http://x.io"), Events: &events}, "https://"},
		{entity.WebhookRequest{URL: ptr("ftp://x.io"), Events: &events}, "https://"},
		{entity.WebhookRequest{URL: ptr("https://x.io"), Description: ptr(strings.Repeat("é", maxDescription+1)), Events: &events}, "description"},
		{entity.WebhookRequest{URL: ptr("https://x.io"), Events: &[]string{}}, "at least one"},
		{entity.WebhookRequest{URL: ptr("https://x.io"), Events: &[]string{"task.nope"}}, `"task.nope"`},
		{entity.WebhookRequest{URL: ptr("https://x.io"), Events: &[]string{TestEventType}}, TestEventType},
	} {
		_, err := f.c.Create(ctx, owner, wsID, tc.req)
		wantWebhookError(t, err, tc.text)
	}
	f.c.settings.AllowPrivateNetworks = true
	if _, err := f.c.Create(ctx, owner, wsID, entity.WebhookRequest{URL: ptr("http://10.0.0.2/in"), Events: &events}); err != nil {
		t.Errorf("http on a private network: %v", err)
	}
	// The server's own machine, private networks allowed or not.
	for _, allowPrivate := range []bool{true, false} {
		f.c.settings.AllowPrivateNetworks = allowPrivate
		for _, u := range []string{"http://localhost:8080/in", "https://LOCALHOST./in", "https://app.localhost/in", "https://127.0.0.1/in", "https://[::1]:3000/in", "https://0.0.0.0/in"} {
			_, err := f.c.Create(ctx, owner, wsID, entity.WebhookRequest{URL: ptr(u), Events: &events})
			wantWebhookError(t, err, "localhost or a loopback address")
		}
	}
}

func TestCreateKeepsAWorkspaceToItsLimit(t *testing.T) {
	f, ctx := setup(t), context.Background()
	for range MaxPerWorkspace {
		f.create(t, "https://x.io", "*")
	}
	_, err := f.c.Create(ctx, owner, wsID, entity.WebhookRequest{URL: ptr("https://x.io"), Events: ptr([]string{"*"})})
	wantWebhookError(t, err, "up to 10")
}

func TestAWorkspaceThatIsNotTheCallersIsNotFound(t *testing.T) {
	f, ctx := setup(t), context.Background()
	w := f.create(t, "https://x.io", "*")
	req := entity.WebhookRequest{URL: ptr("https://x.io"), Events: ptr([]string{"*"})}
	for name, err := range map[string]error{
		"list another's":   func() error { _, err := f.c.List(ctx, owner, otherWS); return err }(),
		"create in none":   func() error { _, err := f.c.Create(ctx, owner, 4242, req); return err }(),
		"a stranger's get": func() error { _, err := f.c.Get(ctx, stranger, wsID, w.ID); return err }(),
		"no user":          func() error { _, err := f.c.List(ctx, 0, wsID); return err }(),
		"another webhook":  func() error { _, err := f.c.Get(ctx, owner, wsID, 999); return err }(),
	} {
		if !errors.Is(err, entity.ErrNotFound) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestAForkSharesItsParentsWebhooks(t *testing.T) {
	f, ctx := setup(t), context.Background()
	w := f.create(t, "https://x.io", "*")
	list, err := f.c.List(ctx, owner, forkID)
	if err != nil || len(list) != 1 || list[0].ID != w.ID {
		t.Fatalf("fork's list = %+v, %v", list, err)
	}
	made, err := f.c.Create(ctx, owner, forkID, entity.WebhookRequest{URL: ptr("https://y.io"), Events: ptr([]string{"*"})})
	if err != nil || made.WorkspaceID != wsID {
		t.Fatalf("created from a fork = %+v, %v", made, err)
	}
}

func TestUpdateChangesWhatItSets(t *testing.T) {
	f, ctx := setup(t), context.Background()
	w := f.create(t, "https://x.io", "*")
	got, err := f.c.Update(ctx, owner, wsID, w.ID, entity.WebhookRequest{Description: ptr("new")})
	if err != nil || got.Description != "new" || got.URL != "https://x.io" || !got.Enabled {
		t.Fatalf("Update = %+v, %v", got, err)
	}
	// Turned off by the server for failing, then on again by hand: afresh.
	since := f.clock.now()
	f.repo.db.Model(&model.Webhook{}).Where("id = ?", w.ID).
		Updates(map[string]any{"enabled": false, "disabled_reason": DisabledFailing, "failing_since": since})
	got, err = f.c.Update(ctx, owner, wsID, w.ID, entity.WebhookRequest{Enabled: ptr(true), Events: ptr([]string{"task.created"})})
	if err != nil || !got.Enabled || got.DisabledReason != "" || got.FailingSince != nil || !slices.Equal(got.Events, []string{"task.created"}) {
		t.Fatalf("re-enabled = %+v, %v", got, err)
	}
	if row := f.webhook(t, w.ID); row.FailingSince != nil || row.DisabledReason != "" {
		t.Errorf("row = %+v", row)
	}
	_, err = f.c.Update(ctx, owner, wsID, w.ID, entity.WebhookRequest{URL: ptr("nope")})
	wantWebhookError(t, err, "valid URL")
	if _, err := f.c.Update(ctx, owner, wsID, 999, entity.WebhookRequest{}); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("unknown: err = %v", err)
	}
	f.repo.failOn("UpdateWebhook", errDown)
	if _, err := f.c.Update(ctx, owner, wsID, w.ID, entity.WebhookRequest{}); !errors.Is(err, errDown) {
		t.Errorf("down: err = %v", err)
	}
	if !f.bus.has(entity.ActionWebhookUpdate) {
		t.Errorf("published %v", f.bus.actions())
	}
}

func TestDeleteRemovesTheWebhookAndItsLog(t *testing.T) {
	f, ctx := setup(t), context.Background()
	w := f.create(t, "https://x.io", "*")
	if _, err := f.c.Test(ctx, owner, wsID, w.ID); err != nil {
		t.Fatal(err)
	}
	f.repo.failOn("DeleteWebhook", errDown)
	if err := f.c.Delete(ctx, owner, wsID, w.ID); !errors.Is(err, errDown) {
		t.Fatalf("down: err = %v", err)
	}
	f.repo.failOn("DeleteWebhook", nil)
	if err := f.c.Delete(ctx, owner, wsID, w.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.c.Delete(ctx, owner, wsID, w.ID); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("twice: err = %v", err)
	}
	var n int64
	f.repo.db.Model(&model.WebhookDelivery{}).Count(&n)
	if n != 0 || !f.bus.has(entity.ActionWebhookDelete) {
		t.Errorf("deliveries left %d, published %v", n, f.bus.actions())
	}
}

func TestRotateSecretKeepsTheOldOneSigningForADay(t *testing.T) {
	f, ctx := setup(t), context.Background()
	w := f.create(t, "https://x.io", "*")
	rot, err := f.c.RotateSecret(ctx, owner, wsID, w.ID)
	if err != nil || rot.Secret == w.Secret || !strings.HasPrefix(rot.Secret, secretPrefix) ||
		rot.PrevSecretUntil == nil || !rot.PrevSecretUntil.Equal(f.clock.now().Add(rotationOverlap)) {
		t.Fatalf("rotated = %+v, %v", rot, err)
	}
	row := f.webhook(t, w.ID)
	got, err := f.c.secrets(row)
	if err != nil || !slices.Equal(got, []string{rot.Secret, w.Secret}) {
		t.Fatalf("secrets = %v, %v", got, err)
	}
	f.clock.add(rotationOverlap)
	if got, _ := f.c.secrets(row); !slices.Equal(got, []string{rot.Secret}) {
		t.Errorf("after a day: secrets = %v", got)
	}
	row.PrevSecretUntil = ptr(f.clock.now().Add(time.Hour))
	row.PrevSecret = "bad:seal"
	if _, err := f.c.secrets(row); err == nil {
		t.Error("an unreadable previous secret was read")
	}
	f.repo.failOn("UpdateWebhook", errDown)
	if _, err := f.c.RotateSecret(ctx, owner, wsID, w.ID); !errors.Is(err, errDown) {
		t.Errorf("down: err = %v", err)
	}
	if _, err := f.c.RotateSecret(ctx, owner, wsID, 999); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("unknown: err = %v", err)
	}
}

func TestAnUnreadableSecretIsAnError(t *testing.T) {
	f, ctx := setup(t), context.Background()
	w := f.create(t, "https://x.io", "*")
	f.repo.db.Model(&model.Webhook{}).Where("id = ?", w.ID).Update("secret", "zz:zz")
	if _, err := f.c.RevealSecret(ctx, owner, wsID, w.ID); err == nil {
		t.Error("revealed an unreadable secret")
	}
	if _, err := f.c.RevealSecret(ctx, owner, wsID, 999); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("unknown: err = %v", err)
	}
	f.c.tokenKey = "short"
	if _, err := f.c.seal("x"); err == nil {
		t.Error("sealed with a bad key")
	}
	_, err := f.c.Create(ctx, owner, wsID, entity.WebhookRequest{URL: ptr("https://x.io"), Events: ptr([]string{"*"})})
	if err == nil {
		t.Error("created with a bad key")
	}
	if _, err := f.c.RotateSecret(ctx, owner, wsID, w.ID); err == nil {
		t.Error("rotated with a bad key")
	}
}

func TestCreateAndListPassOnRepositoryErrors(t *testing.T) {
	req := entity.WebhookRequest{URL: ptr("https://x.io"), Events: ptr([]string{"*"})}
	for _, name := range []string{"SystemGetWorkspace", "CountWebhooks", "CreateWebhook"} {
		f := setup(t)
		f.repo.failOn(name, errDown)
		if _, err := f.c.Create(context.Background(), owner, wsID, req); !errors.Is(err, errDown) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	f := setup(t)
	f.repo.failOn("ListWebhooks", errDown)
	if _, err := f.c.List(context.Background(), owner, wsID); !errors.Is(err, errDown) {
		t.Errorf("list: err = %v", err)
	}
	f.repo.failOn("SystemGetWorkspace", errDown)
	if _, err := f.c.List(context.Background(), owner, wsID); !errors.Is(err, errDown) {
		t.Errorf("list, workspace: err = %v", err)
	}
}

func TestTestQueuesASignedTestEvent(t *testing.T) {
	f, ctx := setup(t), context.Background()
	w := f.create(t, "https://x.io", "task.created")
	d, err := f.c.Test(ctx, owner, wsID, w.ID)
	if err != nil || d.EventType != TestEventType || d.Status != "pending" || !strings.HasPrefix(d.MessageID, "msg_") || d.NextAttemptAt == nil {
		t.Fatalf("Test = %+v, %v", d, err)
	}
	var body struct {
		Type string         `json:"type"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(d.Payload), &body); err != nil || body.Type != TestEventType || body.Data["webhookId"] != idString(w.ID) {
		t.Fatalf("payload = %s, %v", d.Payload, err)
	}
	if j, ok := f.pop(t, 0); !ok || j.id != d.ID || j.attempts != 0 {
		t.Errorf("queued %+v, %v", j, ok)
	}
	if _, err := f.c.Update(ctx, owner, wsID, w.ID, entity.WebhookRequest{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	_, err = f.c.Test(ctx, owner, wsID, w.ID)
	wantWebhookError(t, err, "turn the webhook on")
	if _, err := f.c.Test(ctx, owner, wsID, 999); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("unknown: err = %v", err)
	}
	if _, err := f.c.Update(ctx, owner, wsID, w.ID, entity.WebhookRequest{Enabled: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	f.repo.failOn("CreateWebhookDeliveries", errDown)
	if _, err := f.c.Test(ctx, owner, wsID, w.ID); !errors.Is(err, errDown) {
		t.Errorf("down: err = %v", err)
	}
}

func TestRedeliverSendsTheSameMessageAgain(t *testing.T) {
	f, ctx := setup(t), context.Background()
	w := f.create(t, "https://x.io", "*")
	d, _ := f.c.Test(ctx, owner, wsID, w.ID)
	_, err := f.c.Redeliver(ctx, owner, wsID, w.ID, d.ID)
	wantWebhookError(t, err, "still being tried")
	f.repo.db.Model(&model.WebhookDelivery{}).Where("id = ?", d.ID).Update("status", model.WebhookDeliveryFailed)
	again, err := f.c.Redeliver(ctx, owner, wsID, w.ID, d.ID)
	if err != nil || again.ID == d.ID || again.MessageID != d.MessageID || again.Payload != d.Payload || again.Status != "pending" {
		t.Fatalf("Redeliver = %+v, %v", again, err)
	}
	list, err := f.c.ListDeliveries(ctx, owner, wsID, w.ID, 0, 10)
	if err != nil || len(list) != 2 || list[0].ID != again.ID || list[1].Status != "failed" {
		t.Fatalf("ListDeliveries = %+v, %v", list, err)
	}
	if page, _ := f.c.ListDeliveries(ctx, owner, wsID, w.ID, again.ID, 10); len(page) != 1 || page[0].ID != d.ID {
		t.Errorf("before: %+v", page)
	}
	other := f.create(t, "https://y.io", "*")
	if _, err := f.c.Redeliver(ctx, owner, wsID, other.ID, d.ID); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("another webhook's delivery: err = %v", err)
	}
	if _, err := f.c.Redeliver(ctx, owner, wsID, w.ID, 999); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("unknown delivery: err = %v", err)
	}
	if _, err := f.c.Redeliver(ctx, owner, wsID, 999, d.ID); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("unknown webhook: err = %v", err)
	}
	f.repo.failOn("CreateWebhookDeliveries", errDown)
	if _, err := f.c.Redeliver(ctx, owner, wsID, w.ID, d.ID); !errors.Is(err, errDown) {
		t.Errorf("down: err = %v", err)
	}
	f.repo.failOn("CreateWebhookDeliveries", nil)
	if _, err := f.c.Update(ctx, owner, wsID, w.ID, entity.WebhookRequest{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	_, err = f.c.Redeliver(ctx, owner, wsID, w.ID, d.ID)
	wantWebhookError(t, err, "turn the webhook on")
	f.repo.failOn("ListWebhookDeliveries", errDown)
	if _, err := f.c.ListDeliveries(ctx, owner, wsID, w.ID, 0, 10); !errors.Is(err, errDown) {
		t.Errorf("list down: err = %v", err)
	}
	if _, err := f.c.ListDeliveries(ctx, owner, wsID, 999, 0, 10); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("list unknown: err = %v", err)
	}
}

func TestToEntityReportsTheLastOutcome(t *testing.T) {
	until := time.Now()
	w := toEntity(model.Webhook{Events: `["*"]`, LastStatus: model.WebhookDeliverySucceeded, PrevSecret: "x", PrevSecretUntil: &until})
	if w.LastStatus != "succeeded" || w.PrevSecretUntil != &until {
		t.Errorf("entity = %+v", w)
	}
	if w := toEntity(model.Webhook{Events: `[]`, PrevSecretUntil: &until}); w.PrevSecretUntil != nil || w.LastStatus != "" {
		t.Errorf("no previous secret: %+v", w)
	}
	if statusName(9) != "" {
		t.Error("an unknown status has a name")
	}
}

func TestToDeliveryEntityCarriesItsHistory(t *testing.T) {
	at := time.Unix(100, 0)
	d := toDeliveryEntity(model.WebhookDelivery{Status: model.WebhookDeliveryFailed, History: `[{"at":"1970-01-01T00:01:40Z","status":500,"durationMs":3,"error":"x"}]`})
	if len(d.History) != 1 || !d.History[0].At.Equal(at) || d.History[0].Status != 500 || d.History[0].DurationMs != 3 || d.History[0].Error != "x" || d.NextAttemptAt != nil {
		t.Errorf("delivery = %+v", d)
	}
}

func TestNewUsesTheRealClockByDefault(t *testing.T) {
	c := New(Params{}).(*controller)
	if c.now().IsZero() || c.client == nil {
		t.Error("no clock or client")
	}
}

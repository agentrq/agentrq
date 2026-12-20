// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hook

import (
	"context"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/hookrunner"
)

// An account's own hook is audited by id and digest, never by what its
// manifest says; a module refused is not audited as added.
func TestAudit_OwnHooks(t *testing.T) {
	owner := monoflake.ID(user).String()
	ctx := auditCtx(audit.ActorUser, audit.RequestSourceAPI, owner)
	by := func(more map[string]any) map[string]any {
		more["name"], more["description"] = nil, nil
		return auditBy(audit.ActorUser, audit.RequestSourceAPI, owner, more)
	}
	f := regSetup(t, true)
	l := auditCapture(t)

	if _, err := f.c.CreateOwn(ctx, user, []byte("invalid")); err == nil {
		t.Fatal("an invalid module was added")
	}
	l.none(t)
	h, err := f.c.CreateOwn(ctx, user, []byte("github-1"))
	if err != nil {
		t.Fatal(err)
	}
	hookID := monoflake.ID(h.ID).String()
	l.only(t, audit.HookCreate, by(map[string]any{"hook_id": hookID, "sha256": digest("github-1")}))
	if _, err := f.c.UpgradeOwn(ctx, user, h.ID, []byte("github-2")); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.HookUpgrade, by(map[string]any{"hook_id": hookID, "sha256": digest("github-2")}))
	if err := f.c.DeleteOwn(ctx, user, h.ID); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.HookDelete, by(map[string]any{"hook_id": hookID, "sha256": nil}))
}

// A registration's change is audited on both of UpdateRegistration's paths;
// with no client on ctx, the account is named from the call.
func TestAudit_RegistrationUpdateAndReplay(t *testing.T) {
	owner := monoflake.ID(user).String()
	ctx := auditCtx(audit.ActorUser, audit.RequestSourceAPI, owner)
	f := qSetup(t)
	f.run.err = &hookrunner.OutputError{}
	id := f.receive(t)
	f.ctl().drain(context.Background())
	l := auditCapture(t)
	reg := map[string]any{"hook_id": monoflake.ID(f.github).String(), "registration_id": monoflake.ID(f.reg.ID).String(), "webhookSecret": nil, "name": nil}

	if _, err := f.c.UpdateRegistration(context.Background(), user, f.reg.ID, entity.HookRegistrationRequest{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	reg["enabled"], reg["user_id"], reg["actor"] = false, owner, audit.ActorSystem
	l.only(t, audit.HookRegistrationUpdate, reg)

	if _, err := f.c.UpdateRegistration(ctx, user, f.reg.ID, entity.HookRegistrationRequest{Enabled: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	reg["enabled"], reg["actor"], reg["request_source"] = true, audit.ActorUser, audit.RequestSourceAPI
	l.only(t, audit.HookRegistrationUpdate, reg)

	if err := f.c.ReplayDelivery(ctx, user, f.reg.ID, id); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.HookDeliveryReplay, auditBy(audit.ActorUser, audit.RequestSourceAPI, owner, map[string]any{
		"hook_id": reg["hook_id"], "registration_id": reg["registration_id"], "delivery_id": monoflake.ID(id).String(),
	}))
}

// An accepted request is the provider's, on no session: audited as the
// service's, from its address, for the registration's owner, by ids; its body
// and token never.
func TestAudit_AcceptedHookRequest(t *testing.T) {
	f := qSetup(t)
	l := auditCapture(t)
	id := f.receive(t)
	l.only(t, audit.HookRequest, map[string]any{
		"actor": audit.ActorService, "request_source": audit.RequestSourceWebhook, "ip": "203.0.113.9",
		"user_id": monoflake.ID(user).String(), "registration_id": monoflake.ID(f.reg.ID).String(), "delivery_id": monoflake.ID(id).String(),
		"token": nil, "body": nil,
	})
}

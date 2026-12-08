// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hook

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/hookrunner"
)

// accountSecrets is the account's secrets, by name.
type accountSecrets struct {
	values               map[string]string
	existsErr, valuesErr error
	asked                []string
}

func (s *accountSecrets) Exists(_ context.Context, userID int64, name string) (bool, error) {
	_, ok := s.values[name]
	return ok && userID == user, s.existsErr
}

func (s *accountSecrets) Values(_ context.Context, userID int64, names []string) (map[string]string, error) {
	s.asked = append(s.asked, names...)
	out := map[string]string{}
	for _, n := range names {
		if v, ok := s.values[n]; ok && userID == user {
			out[n] = v
		}
	}
	return out, s.valuesErr
}

func withSecrets(c Controller, s Secrets) *accountSecrets {
	c.(*controller).secrets = s
	as, _ := s.(*accountSecrets)
	return as
}

func ref(name string) map[string]any { return map[string]any{"secret": name} }

func stored(t *testing.T, f regFixture, id int64) (model.HookRegistration, map[string]any) {
	t.Helper()
	var m model.HookRegistration
	if err := f.repo.db.First(&m, id).Error; err != nil {
		t.Fatal(err)
	}
	inputs, err := f.c.(*controller).inputsOf(m)
	if err != nil {
		t.Fatal(err)
	}
	return m, inputs
}

func TestASecretInputNamesOneOfTheAccountsSecrets(t *testing.T) {
	ctx := context.Background()
	f := regSetup(t, false)
	withSecrets(f.c, &accountSecrets{values: map[string]string{"GH_SECRET": "v1", "OTHER": "v2"}})

	reg, err := f.c.CreateRegistration(ctx, user, entity.HookRegistrationRequest{HookID: f.github, Name: ptr("CI"),
		Inputs: map[string]any{"webhookSecret": ref("GH_SECRET"), "branches": []any{"main"}}})
	if err != nil {
		t.Fatalf("CreateRegistration = %v", err)
	}
	if !slices.Equal(reg.SecretsSet, []string{"webhookSecret"}) || !maps.Equal(reg.SecretRefs, map[string]string{"webhookSecret": "GH_SECRET"}) {
		t.Fatalf("registration = %+v", reg)
	}
	m, inputs := stored(t, f, reg.ID)
	if m.SecretRefs != `{"webhookSecret":"GH_SECRET"}` || inputs["webhookSecret"] != nil {
		t.Fatalf("stored refs %q, inputs %v: want the name, and no value", m.SecretRefs, inputs)
	}

	// Saved without the secret: the name is kept.
	reg, err = f.c.UpdateRegistration(ctx, user, reg.ID, entity.HookRegistrationRequest{Inputs: map[string]any{"branches": []any{"dev"}}})
	if err != nil || reg.SecretRefs["webhookSecret"] != "GH_SECRET" {
		t.Fatalf("an update leaving the secret out = %+v, %v", reg, err)
	}
	// Given a value: the name is dropped, the value kept.
	reg, err = f.c.UpdateRegistration(ctx, user, reg.ID, entity.HookRegistrationRequest{Inputs: map[string]any{"webhookSecret": "pasted"}})
	if err != nil || len(reg.SecretRefs) != 0 || !slices.Equal(reg.SecretsSet, []string{"webhookSecret"}) {
		t.Fatalf("a pasted value = %+v, %v", reg, err)
	}
	if _, inputs := stored(t, f, reg.ID); inputs["webhookSecret"] != "pasted" {
		t.Fatalf("inputs = %v", inputs)
	}
	// Named again: the pasted value is not kept beside the name.
	reg, err = f.c.UpdateRegistration(ctx, user, reg.ID, entity.HookRegistrationRequest{Inputs: map[string]any{"webhookSecret": ref("OTHER")}})
	if err != nil || reg.SecretRefs["webhookSecret"] != "OTHER" {
		t.Fatalf("named again = %+v, %v", reg, err)
	}
	if _, inputs := stored(t, f, reg.ID); inputs["webhookSecret"] != nil {
		t.Fatalf("a pasted value outlived its name: %v", inputs)
	}
	// Listed, with the name.
	regs, err := f.c.ListRegistrations(ctx, user)
	if err != nil || len(regs) != 1 || regs[0].SecretRefs["webhookSecret"] != "OTHER" {
		t.Fatalf("ListRegistrations = %+v, %v", regs, err)
	}
}

func TestASecretReferenceIsRefused(t *testing.T) {
	ctx := context.Background()
	f := regSetup(t, false)
	create := func(inputs map[string]any) error {
		_, err := f.c.CreateRegistration(ctx, user, entity.HookRegistrationRequest{HookID: f.github, Name: ptr("CI"), Inputs: inputs})
		return err
	}
	if err := create(map[string]any{"webhookSecret": ref("GH_SECRET")}); err == nil || !strings.Contains(err.Error(), "keeps no secrets") {
		t.Fatalf("without a secrets store = %v", err)
	}
	s := withSecrets(f.c, &accountSecrets{values: map[string]string{"GH_SECRET": "v"}})
	for text, inputs := range map[string]map[string]any{
		`is not a secret, so it cannot name one`: {"webhookSecret": "x", "branches": ref("GH_SECRET")},
		`{"secret": "NAME"}`:                     {"webhookSecret": ref("lower")},
		`takes its value`:                        {"webhookSecret": map[string]any{"secret": "GH_SECRET", "x": 1}},
		"you have no secret MISSING":             {"webhookSecret": ref("MISSING")},
	} {
		err := create(inputs)
		wantHookError(t, err, entity.HookInvalid, text)
	}
	s.existsErr = errBoom
	if err := create(map[string]any{"webhookSecret": ref("GH_SECRET")}); err != errBoom {
		t.Fatalf("a failed check = %v", err)
	}
}

func TestARegistrationShowsOnlyTheNamesItsHookStillDeclares(t *testing.T) {
	ctx := context.Background()
	f := regSetup(t, false)
	reg := f.create(t)
	if err := f.repo.db.Model(&model.HookRegistration{}).Where("id = ?", reg.ID).
		Update("secret_refs", `{"webhookSecret":"A","dropped":"B"}`).Error; err != nil {
		t.Fatal(err)
	}
	got, err := f.c.GetRegistration(ctx, user, reg.ID)
	if err != nil || !maps.Equal(got.SecretRefs, map[string]string{"webhookSecret": "A"}) || !slices.Equal(got.SecretsSet, []string{"webhookSecret"}) {
		t.Fatalf("GetRegistration = %+v, %v", got, err)
	}
}

func TestADeliveryGetsTheNamedSecretsValue(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	s := withSecrets(f.c, &accountSecrets{values: map[string]string{"GH_SECRET": "from-profile"}})
	if _, err := f.c.UpdateRegistration(ctx, user, f.reg.ID, entity.HookRegistrationRequest{Inputs: map[string]any{"webhookSecret": ref("GH_SECRET")}}); err != nil {
		t.Fatal(err)
	}
	f.receive(t)
	f.ctl().drain(ctx)
	if f.run.calls != 1 || f.run.got.Inputs["webhookSecret"] != "from-profile" || !slices.Equal(s.asked, []string{"GH_SECRET"}) {
		t.Fatalf("hook inputs = %v, asked %v", f.run.got.Inputs, s.asked)
	}
}

func TestADeliveryWhoseSecretIsGone(t *testing.T) {
	ctx := context.Background()
	for name, gone := range map[string]func(qFixture){
		"deleted":         func(f qFixture) { delete(f.c.(*controller).secrets.(*accountSecrets).values, "GH_SECRET") },
		"no secrets kept": func(f qFixture) { f.c.(*controller).secrets = nil },
	} {
		t.Run(name, func(t *testing.T) {
			f := qSetup(t)
			withSecrets(f.c, &accountSecrets{values: map[string]string{"GH_SECRET": "v"}})
			if _, err := f.c.UpdateRegistration(ctx, user, f.reg.ID, entity.HookRegistrationRequest{Inputs: map[string]any{"webhookSecret": ref("GH_SECRET")}}); err != nil {
				t.Fatal(err)
			}
			id := f.receive(t)
			gone(f)
			f.ctl().drain(ctx)
			if d := f.delivery(t, id); d.Status != model.HookDeliveryFailed || !strings.Contains(d.Error, "the secret GH_SECRET no longer exists") {
				t.Fatalf("delivery = %+v", d)
			}
			if f.run.calls != 0 {
				t.Fatal("the hook ran without its secret")
			}
		})
	}
}

func TestADeliveryWhoseSecretsCannotBeReadIsRetried(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	s := withSecrets(f.c, &accountSecrets{values: map[string]string{"GH_SECRET": "v"}})
	if _, err := f.c.UpdateRegistration(ctx, user, f.reg.ID, entity.HookRegistrationRequest{Inputs: map[string]any{"webhookSecret": ref("GH_SECRET")}}); err != nil {
		t.Fatal(err)
	}
	id := f.receive(t)
	s.valuesErr = errBoom
	f.ctl().drain(ctx)
	if d := f.delivery(t, id); d.Status != model.HookDeliveryQueued || d.Error != "boom" {
		t.Fatalf("delivery = %+v", d)
	}
}

func TestRefsOfAnOldRow(t *testing.T) {
	if got := refsOf(model.HookRegistration{}); len(got) != 0 {
		t.Fatalf("refsOf an empty column = %v", got)
	}
	b, _ := json.Marshal(map[string]string{"a": "B"})
	if got := refsOf(model.HookRegistration{SecretRefs: string(b)}); got["a"] != "B" {
		t.Fatalf("refsOf = %v", got)
	}
}

// A reference left by an input the hook no longer declares is not resolved:
// its secret, deleted since, does not fail the delivery.
func TestADeliveryIgnoresTheReferenceOfADroppedInput(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	s := withSecrets(f.c, &accountSecrets{values: map[string]string{"GH_SECRET": "v"}})
	if _, err := f.c.UpdateRegistration(ctx, user, f.reg.ID, entity.HookRegistrationRequest{Inputs: map[string]any{"webhookSecret": ref("GH_SECRET")}}); err != nil {
		t.Fatal(err)
	}
	if err := f.repo.db.Model(&model.HookRegistration{}).Where("id = ?", f.reg.ID).
		Update("secret_refs", `{"webhookSecret":"GH_SECRET","dropped":"GONE"}`).Error; err != nil {
		t.Fatal(err)
	}
	f.receive(t)
	f.ctl().drain(ctx)
	if f.run.calls != 1 || f.run.got.Inputs["webhookSecret"] != "v" || !slices.Equal(s.asked, []string{"GH_SECRET"}) {
		t.Fatalf("hook inputs = %v, asked %v", f.run.got.Inputs, s.asked)
	}
}

// A secret is text: a secret input of another type cannot name one, or the
// hook would get a string where its manifest promised a number or a list.
func TestASecretReferenceNeedsATextInput(t *testing.T) {
	f := regSetup(t, false)
	withSecrets(f.c, &accountSecrets{values: map[string]string{"PORT": "8080"}})
	for _, typ := range []string{hookrunner.InputNumber, hookrunner.InputBoolean, hookrunner.InputArray} {
		m := hookrunner.Manifest{Inputs: []hookrunner.Input{{Name: "port", Type: typ, Items: hookrunner.InputString, Secret: true}}}
		_, _, err := f.c.(*controller).secretRefs(context.Background(), &model.HookRegistration{UserID: user}, m, map[string]any{"port": ref("PORT")})
		wantHookError(t, err, entity.HookInvalid, "a secret is text")
	}
}

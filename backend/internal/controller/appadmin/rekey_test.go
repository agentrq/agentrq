// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appadmin

import (
	"context"
	"testing"

	repo "github.com/agentrq/agentrq/backend/internal/repository/appadmins"
	"github.com/agentrq/agentrq/backend/internal/service/image"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

const movedKey = "a-key-the-server-is-moving-to-ab"

// A save that keeps the client secret, on a server whose key is changing,
// writes it under the new key, and ends no session for it.
func TestASavedSecretIsKeptUnderTheCurrentKey(t *testing.T) {
	p := newProvider(t)
	before, db := newController(t)
	ctx := context.Background()
	if _, err := before.UpdateOIDC(ctx, p.config()); err != nil {
		t.Fatal(err)
	}
	r := repo.New(gormConn{db})
	old, err := r.OIDC(ctx)
	if err != nil {
		t.Fatal(err)
	}

	c := New(Params{Repository: r, IDs: &counter{n: 2000}, Image: image.New(), Key: movedKey, OtherKey: testKey, CallbackURL: "https://app.example/auth/admin/oidc/callback"})
	rq := p.config()
	rq.ClientSecret = "" // as the page sends one it keeps
	if _, err := c.UpdateOIDC(ctx, rq); err != nil {
		t.Fatal(err)
	}
	saved, err := r.OIDC(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := security.Decrypt(saved.ClientSecret, movedKey, saved.Nonce); err != nil || got != "s3cret-value" {
		t.Errorf("the secret under the new key: %v", err)
	}
	if saved.SignInID != old.SignInID {
		t.Error("sessions ended for a secret that did not change")
	}
	// The provider signs in with it, under either key.
	if _, err := c.SignInURL(ctx, "state", ""); err != nil {
		t.Errorf("sign in: %v", err)
	}
}

// What neither key opens is written back as it was, and no secret stays none.
func TestResealed(t *testing.T) {
	c := New(Params{Key: movedKey}).(*controller)
	if secret, nonce := c.resealed("", ""); secret != "" || nonce != "" {
		t.Errorf("no secret = %q, %q", secret, nonce)
	}
	if secret, nonce := c.resealed("lost", "nonce"); secret != "lost" || nonce != "nonce" {
		t.Errorf("unreadable = %q, %q", secret, nonce)
	}
	// A key that reads with the other one and cannot write.
	val, nonce, err := security.Encrypt("s", testKey)
	if err != nil {
		t.Fatal(err)
	}
	c.key, c.otherKey = "short", testKey
	if got, _ := c.resealed(val, nonce); got != val {
		t.Errorf("unsealable = %q", got)
	}
}

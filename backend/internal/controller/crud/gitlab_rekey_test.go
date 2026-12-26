// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"errors"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/gitlabapp"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

const newTokenKey = "a-key-the-server-is-moving-to-ab"

// rekeyGitLab encrypts the stored connection again with the new key, as the
// rekey command does.
func (e *skillEnv) rekeyGitLab(t *testing.T) {
	t.Helper()
	row := e.gitlabRow(t)
	keys := security.Keys{Current: newTokenKey, Other: testTokenKey}
	for _, v := range []struct{ val, nonce *string }{{&row.AccessToken, &row.AccessNonce}, {&row.RefreshToken, &row.RefreshNonce}} {
		plain, err := keys.Decrypt(*v.val, *v.nonce)
		if err != nil {
			t.Fatal(err)
		}
		if *v.val, *v.nonce, err = keys.Encrypt(plain); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.db.Save(&row).Error; err != nil {
		t.Fatal(err)
	}
}

// refreshOf is what the stored refresh token reads as with the new key alone.
func (e *skillEnv) refreshOf(t *testing.T) string {
	t.Helper()
	row := e.gitlabRow(t)
	plain, err := security.Decrypt(row.RefreshToken, newTokenKey, row.RefreshNonce)
	if err != nil {
		t.Fatalf("the stored token does not open with the new key: %v", err)
	}
	return plain
}

// A change of key while GitLab answers a renewal must not lose the renewed
// token: GitLab spends a refresh token once.
func TestGitLabToken_RenewedWhileTheKeyChanges(t *testing.T) {
	e, app := gitlabEnv(t)
	e.connectGitLab(t)
	// The server has both keys, the connection is still under the old one.
	e.c.tokenKey, e.c.otherKey = newTokenKey, testTokenKey

	e.expireGitLab(t)
	app.onRefresh = func() {
		app.onRefresh = nil
		e.rekeyGitLab(t)
	}
	if tok := e.c.gitlabToken(e.ctx, skUser); tok != "a2" {
		t.Fatalf("renewal = %q", tok)
	}
	if got := e.refreshOf(t); got != "r2" {
		t.Errorf("stored refresh token = %q, want the renewed one", got)
	}

	// GitLab refuses the token, and only the key changed meanwhile: it is
	// the same connection, and is forgotten.
	e.expireGitLab(t)
	app.refreshErr = gitlabapp.ErrRevoked
	app.onRefresh = func() {
		app.onRefresh = nil
		e.rekeyGitLab(t)
	}
	if tok := e.c.gitlabToken(e.ctx, skUser); tok != "" {
		t.Fatalf("revoked = %q", tok)
	}
	if _, err := e.c.repository.GetGitLabConnection(e.ctx, skUser); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("a revoked connection is kept: %v", err)
	}
}

// A renewal stored over a connection that changed meanwhile.
func TestGitLabToken_StoringARenewal(t *testing.T) {
	e, _ := gitlabEnv(t)
	e.connectGitLab(t)
	first := e.gitlabRow(t)
	renewed := first
	if err := e.c.sealGitLabToken(&renewed, gitlabapp.Token{Access: "mine", Refresh: "r-mine", Expiry: time.Now().Add(time.Hour)}, time.Now()); err != nil {
		t.Fatal(err)
	}
	stored := func() model.GitLabConnection { return e.gitlabRow(t) }

	// Another renewal replaced the token: it is left.
	other := first
	if err := e.c.sealGitLabToken(&other, gitlabapp.Token{Access: "theirs", Refresh: "r-theirs", Expiry: time.Now().Add(time.Hour)}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := e.db.Save(&other).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.c.storeRenewedGitLab(e.ctx, renewed, first.RefreshToken, "r1"); err != nil || stored().RefreshToken != other.RefreshToken {
		t.Errorf("over another renewal: %v", err)
	}

	// Disconnected meanwhile: nothing comes back.
	if err := e.db.Where("user_id = ?", skUser).Delete(&model.GitLabConnection{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.c.storeRenewedGitLab(e.ctx, renewed, first.RefreshToken, "r1"); err != nil {
		t.Errorf("after a disconnect: %v", err)
	}
	if _, err := e.c.repository.GetGitLabConnection(e.ctx, skUser); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("the connection came back: %v", err)
	}
}

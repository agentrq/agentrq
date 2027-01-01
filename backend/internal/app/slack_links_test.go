// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// revokedAtSlack answers Slack's API here, and gives the tokens it was asked
// to end.
func revokedAtSlack(t *testing.T) func() []string {
	t.Helper()
	var mu sync.Mutex
	var ended []string
	was := http.DefaultTransport
	http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "slack.com" {
			return was.RoundTrip(r)
		}
		if err := r.ParseForm(); err != nil {
			return nil, err
		}
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/api/auth.revoke" {
			ended = append(ended, r.PostForm.Get("token"))
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = was })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(ended)
	}
}

func slackLink(t *testing.T, db *gorm.DB, workspaceID int64, token, team string) {
	t.Helper()
	enc, nonce, err := security.Encrypt(token, testTokenKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.SlackWorkspaceLink{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.SlackWorkspaceLink{WorkspaceID: workspaceID, AccessToken: enc, TokenNonce: nonce, TeamID: team}).Error; err != nil {
		t.Fatal(err)
	}
}

// The running server ends a Slack link's token and removes the link: at its
// start for a workspace already gone, and when a workspace is deleted.
func TestTheServerEndsTheSlackTokensOfGoneWorkspaces(t *testing.T) {
	ended := revokedAtSlack(t)
	var db *gorm.DB
	a := newTestApp(t, keepingAccounts(t), signingIn(t), func(cfg *Config) {
		cfg.Slack.Enabled, cfg.Slack.ClientID, cfg.Slack.ClientSecret, cfg.Slack.SigningSecret = true, "id", "secret", "signing"
		var err error
		if db, err = gorm.Open(sqlite.Open(os.Getenv("AGENTRQ_SQLITE_DSN")+"?_pragma=busy_timeout(5000)"), &gorm.Config{}); err != nil {
			t.Fatal(err)
		}
		slackLink(t, db, 7, "xoxb-left-behind", "T1")
	})
	links := func() (n int64) {
		if err := db.Model(&model.SlackWorkspaceLink{}).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	for deadline := time.Now().Add(20 * time.Second); links() != 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the link of a gone workspace stayed")
		}
	}

	const user = int64(482467435371298900)
	if err := testAccounts().Create(db, addon.Account{ID: user, Email: "pins@example.com", Name: "Pins"}); err != nil {
		t.Fatal(err)
	}
	code, body := signedIn(t, a, user, http.MethodPost, "/api/v1/workspaces", map[string]any{"workspace": map[string]any{"name": "linked"}})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	id := field(t, []byte(body), "workspace.id")
	slackLink(t, db, monoflake.IDFromBase62(id).Int64(), "xoxb-deleted-now", "T2")

	if code, body := signedIn(t, a, user, http.MethodDelete, "/api/v1/workspaces/"+id, nil); code >= 300 {
		t.Fatalf("delete: %d %s", code, body)
	}
	if got := ended(); !slices.Equal(got, []string{"xoxb-left-behind", "xoxb-deleted-now"}) || links() != 0 {
		t.Errorf("ended %v, %d links left", got, links())
	}
}

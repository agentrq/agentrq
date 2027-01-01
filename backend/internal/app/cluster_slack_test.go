// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/handler/internalapi"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
)

const (
	testSlackSecret          = "slack-signing-secret"
	testSlackWorkspace int64 = 482467435371298900
	testSlackChannel         = "C1"
)

// slackOn turns Slack on, signed with testSlackSecret.
func slackOn(cfg *Config) {
	cfg.Slack = slacksvc.Config{Enabled: true, SigningSecret: testSlackSecret}
}

// seedSlack links testSlackChannel to a workspace of testClusterAccount.
func seedSlack(t *testing.T, db dbconn.DBConn) {
	t.Helper()
	account, _ := strconv.ParseInt(testClusterAccount, 10, 64)
	conn := db.Conn(context.Background())
	// Before the add-on makes its table, on a server that is not built yet.
	if err := (addontest.Accounts{}).Migrate(conn); err != nil {
		t.Fatal(err)
	}
	if err := testAccounts().Create(conn, addon.Account{ID: account, Email: "slack@example.com", Name: "Slack"}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.Workspace{ID: testSlackWorkspace, UserID: account, Name: "slack"},
		&model.SlackWorkspaceLink{WorkspaceID: testSlackWorkspace, SlackChannelID: testSlackChannel, TeamID: "T1"},
	} {
		if err := conn.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// signSlack signs body as Slack does, now.
func signSlack(body string) (string, string) {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(testSlackSecret))
	mac.Write([]byte("v0:" + ts + ":" + body))
	return ts, "v0=" + hex.EncodeToString(mac.Sum(nil))
}

// slackCommand sends /t text from testSlackChannel, as Slack does, through
// a peer at remote: stamped with account unless it is empty.
func slackCommand(t *testing.T, a *App, remote, account, text string) (int, string) {
	t.Helper()
	body := "command=%2Ft&team_id=T1&channel_id=" + testSlackChannel + "&text=" + text
	ts, sig := signSlack(body)
	req := httptest.NewRequest(http.MethodPost, "http://localhost/slack/commands", strings.NewReader(body))
	req.RemoteAddr = remote
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Slack-Request-Timestamp", ts)
	req.Header.Set("X-Slack-Signature", sig)
	if account != "" {
		req.Header.Set(clusterauth.HeaderAccount, account)
	}
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

// slackMention sends text as a mention in a thread of testSlackChannel, as
// Slack does.
func slackMention(a *App, thread, text string) int {
	body := `{"type":"event_callback","event_id":"Ev1","team_id":"T1","event":{"type":"app_mention","user":"U1","user_team":"T1","text":"` + text +
		`","channel":"` + testSlackChannel + `","thread_ts":"` + thread + `"}}`
	ts, sig := signSlack(body)
	req := httptest.NewRequest(http.MethodPost, "http://localhost/slack/events", strings.NewReader(body))
	req.Header.Set("X-Slack-Request-Timestamp", ts)
	req.Header.Set("X-Slack-Signature", sig)
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, req)
	return rec.Code
}

// tasksIn counts the tasks of testSlackWorkspace.
func tasksIn(t *testing.T, db dbconn.DBConn) int64 {
	t.Helper()
	var n int64
	if err := db.Conn(context.Background()).Model(&model.Task{}).Where("workspace_id = ?", testSlackWorkspace).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// internalPost sends a call the cluster proxy signed to the internal
// listener at addr, for account unless it is empty.
func internalPost(t *testing.T, addr, path, account string, body []byte) (int, string) {
	t.Helper()
	signer := clusterauth.New(clusterauth.Params{Secret: testClusterSecret, From: "proxy:0"})
	req, _ := http.NewRequest(http.MethodPost, "http://"+addr+path, strings.NewReader(string(body)))
	req.Header = signer.Sign(context.Background(), http.MethodPost, path, account, body)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	answer, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(answer)
}

func newSlackClusterApp(t *testing.T) (*App, dbconn.DBConn, string) {
	t.Helper()
	addr := freeAddr(t)
	var db dbconn.DBConn
	on := clusterOn(t, addr)
	a := newTestApp(t, func(cfg *Config) {
		on(cfg)
		slackOn(cfg)
		db = cfg.DB
	}, keepingAccounts(t))
	seedSlack(t, db)
	return a, db, addr
}

// The cluster proxy asks which account a Slack request acts for, signed,
// with Slack's own request in the body: the account its channel's workspace
// belongs to, none for an unknown channel or Slack's url_verification, a
// bare 401 for a request Slack did not sign, and 400 for a body it cannot
// read. Each is counted.
func TestTheClusterProxyAsksASlackRequestsAccount(t *testing.T) {
	a, _, addr := newSlackClusterApp(t)
	ask := func(path, contentType, body string, forged bool) (int, string) {
		ts, sig := signSlack(body)
		if forged {
			sig = "v0=00"
		}
		rq, _ := json.Marshal(map[string]string{"path": path, "contentType": contentType, "timestamp": ts, "signature": sig, "body": base64.StdEncoding.EncodeToString([]byte(body))})
		return internalPost(t, addr, internalapi.SlackAccountPath, "", rq)
	}
	for _, tc := range []struct {
		name, path, contentType, body string
		forged                        bool
		status                        int
		want                          string
	}{
		{"/t in a linked channel", "/slack/commands", "application/x-www-form-urlencoded", "command=%2Ft&team_id=T1&channel_id=C1&text=ship", false, 200, `{"account":"` + testClusterAccount + `"}`},
		{"/t in an unknown channel", "/slack/commands", "application/x-www-form-urlencoded", "command=%2Ft&team_id=T1&channel_id=C9&text=ship", false, 200, `{"account":""}`},
		{"url_verification", "/slack/events", "application/json", `{"type":"url_verification","challenge":"c"}`, false, 200, `{"account":""}`},
		{"a request Slack did not sign", "/slack/commands", "application/x-www-form-urlencoded", "command=%2Ft&team_id=T1&channel_id=C1", true, 401, ``},
		{"an event that is not JSON", "/slack/events", "application/json", `{`, false, 400, `{"error":"cluster_slack_invalid"}`},
	} {
		if code, body := ask(tc.path, tc.contentType, tc.body, tc.forged); code != tc.status || body != tc.want {
			t.Errorf("%s: %d %s, want %d %s", tc.name, code, body, tc.status, tc.want)
		}
	}
	if code, _ := internalPost(t, addr, internalapi.SlackAccountPath, "", []byte(`{"body":"%%"}`)); code != 400 {
		t.Errorf("a body that is not base64: %d", code)
	}
	metrics := scrapeMetrics(a)
	for _, want := range []string{
		`path="/slack/commands",result="account"`,
		`path="/slack/commands",result="none"`,
		`path="/slack/events",result="none"`,
		`path="/slack/commands",result="unsigned"`,
		`path="/slack/events",result="invalid"`,
		`path="other",result="invalid"`,
	} {
		if !slackCounted(metrics, want, "lookup", 1) {
			t.Errorf("metrics lack %s", want)
		}
	}
	// No instance re-sends Slack's calls any more.
	for _, path := range []string{"/internal/v1/slack/events", "/internal/v1/slack/commands", "/internal/v1/slack/approvals", "/internal/v1/slack/permissions"} {
		if code, _ := internalPost(t, addr, path, testClusterAccount, []byte(`{}`)); code != http.StatusNotFound {
			t.Errorf("%s answered %d, want 404", path, code)
		}
	}
}

// On the owner, a Slack request runs only when the cluster proxy stamped it
// with the account it acts for: with no stamp, another account's, or a
// stamp from anyone but the trusted proxy, it is refused with 503 and
// nothing runs, no task and no workspace server. Stamped with its own
// account, it runs once.
func TestASlackRequestRunsOnlyOnItsStampedOwner(t *testing.T) {
	a, db, addr := newSlackClusterApp(t)
	for _, tc := range []struct{ name, remote, account string }{
		{"no stamp", "127.0.0.1:40000", ""},
		{"another account's stamp", "127.0.0.1:40000", "7"},
		{"a stamp from an untrusted peer", "203.0.113.9:40000", testClusterAccount},
	} {
		if code, body := slackCommand(t, a, tc.remote, tc.account, "ship"); code != http.StatusServiceUnavailable || body != "" {
			t.Errorf("%s: answered %d %q, want a bare 503", tc.name, code, body)
		}
	}
	if n := tasksIn(t, db); n != 0 {
		t.Fatalf("a refused request made %d tasks", n)
	}
	// Releasing the account ends what it holds here: nothing.
	if code, body := internalPost(t, addr, "/internal/v1/accounts/"+testClusterAccount+"/release", testClusterAccount, nil); code != 200 || body != `{"account":"`+testClusterAccount+`","acpLinks":0,"mcpServers":0}` {
		t.Errorf("release = %d %s, want no workspace server", code, body)
	}

	code, body := slackCommand(t, a, "127.0.0.1:40000", testClusterAccount, "ship")
	var answer map[string]string
	_ = json.Unmarshal([]byte(body), &answer)
	if code != http.StatusOK || !strings.Contains(answer["text"], "ship") {
		t.Errorf("the owner answered %d %s", code, body)
	}
	if n := tasksIn(t, db); n != 1 {
		t.Errorf("the owner made %d tasks, want 1", n)
	}

	metrics := scrapeMetrics(a)
	for want, n := range map[string]int{
		`path="/slack/commands",result="unstamped"`: 2,
		`path="/slack/commands",result="mismatch"`:  1,
		`path="/slack/commands",result="handled"`:   1,
	} {
		if !slackCounted(metrics, want, "owner", n) {
			t.Errorf("metrics lack %s %d", want, n)
		}
	}
	if strings.Contains(metrics, "agentrq_cluster_slack_calls_total") {
		t.Error("the re-send's metric is still exported")
	}
}

// With cluster mode off, a Slack request runs where it arrives, stamped or
// not, as it always has, and no Slack metric is exported.
func TestSlackWithClusterModeOff(t *testing.T) {
	var db dbconn.DBConn
	a := newTestApp(t, func(cfg *Config) {
		var err error
		if db, err = openMigratedDatabase(cfg.ConfigSvc); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close(context.Background()) })
		cfg.DB = db
		slackOn(cfg)
		cfg.Prometheus = PrometheusConfig{Enabled: true, Token: testMetricsToken}
	}, keepingAccounts(t))
	seedSlack(t, db)
	if code, body := slackCommand(t, a, "203.0.113.9:40000", "", "ship"); code != http.StatusOK || !strings.Contains(body, "ship") {
		t.Errorf("an unstamped request answered %d %s", code, body)
	}
	// Empty, so the controller answers it without a second task, which the
	// per-account rate would refuse.
	if code, body := slackCommand(t, a, "127.0.0.1:40000", "7", ""); code != http.StatusOK || !strings.Contains(body, "cannot be empty") {
		t.Errorf("a stamped request answered %d %s", code, body)
	}
	if n := tasksIn(t, db); n != 1 {
		t.Errorf("made %d tasks, want 1", n)
	}
	if metrics := scrapeMetrics(a); strings.Contains(metrics, "agentrq_cluster_slack") {
		t.Error("cluster mode off exported a Slack cluster metric")
	}
}

// slackCounted says whether metrics count labels at step n times.
func slackCounted(metrics, labels, step string, n int) bool {
	line := `(?m)^agentrq_cluster_slack_requests_total\{[^}]*` + regexp.QuoteMeta(labels+`,step="`+step+`"`) + `\} ` + strconv.Itoa(n) + `$`
	return regexp.MustCompile(line).MatchString(metrics)
}

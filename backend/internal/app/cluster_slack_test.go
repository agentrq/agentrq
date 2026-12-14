// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	slackctrl "github.com/agentrq/agentrq/backend/internal/controller/slack"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	handlerslack "github.com/agentrq/agentrq/backend/internal/handler/slack"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/agentrq/agentrq/backend/internal/service/clusterclient"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

const (
	testSlackSecret          = "slack-signing-secret"
	testSlackAccount   int64 = 482467435371298817
	testSlackWorkspace int64 = 482467435371298900
)

// slackCalls is a Slack controller that records the calls reaching it.
type slackCalls struct {
	slackctrl.Controller
	mu    sync.Mutex
	calls []string
	seen  chan struct{}
}

func newSlackCalls() *slackCalls { return &slackCalls{seen: make(chan struct{}, 16)} }

func (s *slackCalls) record(call string) {
	s.mu.Lock()
	s.calls = append(s.calls, call)
	s.mu.Unlock()
	s.seen <- struct{}{}
}

func (s *slackCalls) all() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.calls...)
}

func (s *slackCalls) HandleSlackEvent(_ context.Context, p slackctrl.SlackEventPayload) error {
	s.record("event:" + p.Event.Text)
	return nil
}

func (s *slackCalls) HandleSlashCommand(_ context.Context, channelID, text string) (string, bool, error) {
	s.record("command:" + text)
	return "made " + text, false, nil
}

func (s *slackCalls) HandleTaskApproval(_ context.Context, a slackctrl.SlackBlockAction) error {
	s.record("approval:" + a.ActionID + ":" + a.UserID)
	return nil
}

func (s *slackCalls) HandleMCPPermission(_ context.Context, a slackctrl.SlackBlockAction) error {
	s.record("permission:" + a.ActionID + ":" + a.UserID)
	return nil
}

// slackCluster is two instances behind a stand-in for the cluster proxy: Slack's
// requests reach "other", while the proxy routes the account to "owner".
type slackCluster struct {
	owner, other   *clusterNode
	ownerCalls     *slackCalls
	otherCalls     *slackCalls
	public         http.Handler // other's Slack routes
	ownerPublic    http.Handler // owner's Slack routes
	routed         atomic.Int32
	otherMetrics   *prometheus.Registry
	ownerMetrics   *prometheus.Registry
	routedAccounts []string
}

func newSlackCluster(t *testing.T) *slackCluster {
	t.Helper()
	sc := &slackCluster{ownerCalls: newSlackCalls(), otherCalls: newSlackCalls(), otherMetrics: prometheus.NewRegistry(), ownerMetrics: prometheus.NewRegistry()}
	clients, err := clientip.New("127.0.0.1", "")
	if err != nil {
		t.Fatal(err)
	}

	ownerBlock := clusterBlock("127.0.0.1:0")
	ownerBlock.InstanceID = "agentrq-owner"
	if sc.owner, err = newClusterNode(ownerBlock, clients, clusterHeld{}, newClusterMetrics(sc.ownerMetrics), nil, eventbus.New(), unreachableStore); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sc.owner.shutdown(context.Background()) })

	// The proxy: it verifies the instance's call, then re-signs it to the
	// owner's internal listener and passes the answer back.
	verifier := clusterauth.New(clusterauth.Params{Secret: testClusterSecret, From: "proxy:rp-0"})
	signer := clusterauth.New(clusterauth.Params{Secret: testClusterSecret, From: "proxy:rp-0"})
	var mu sync.Mutex
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if err := verifier.Verify(r.Context(), r.Method, r.RequestURI, r.Header, body); err != nil || r.URL.Path != clusterclient.RoutePath {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		sc.routed.Add(1)
		account := r.Header.Get(clusterauth.HeaderAccount)
		mu.Lock()
		sc.routedAccounts = append(sc.routedAccounts, account)
		mu.Unlock()
		path := r.URL.Query().Get(clusterclient.PathParam)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		req.Header = signer.Sign(context.Background(), http.MethodPost, path, account, body)
		res, err := sc.owner.internal.Test(req)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		answer, _ := io.ReadAll(res.Body)
		w.WriteHeader(res.StatusCode)
		_, _ = w.Write(answer)
	}))
	t.Cleanup(proxy.Close)

	otherBlock := clusterBlock("127.0.0.1:0")
	otherBlock.InstanceID = "agentrq-other"
	otherBlock.ProxyURL = proxy.URL
	if sc.other, err = newClusterNode(otherBlock, clients, clusterHeld{}, newClusterMetrics(sc.otherMetrics), nil, eventbus.New(), unreachableStore); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sc.other.shutdown(context.Background()) })

	repo := mock_repo.NewMockRepository(gomock.NewController(t))
	repo.EXPECT().GetSlackTaskThreadByChannel(gomock.Any(), "C1", "1.2").Return(model.SlackTaskThread{WorkspaceID: testSlackWorkspace, TaskID: 5}, nil).AnyTimes()
	repo.EXPECT().GetSlackWorkspaceLinkByChannel(gomock.Any(), "C1").Return(model.SlackWorkspaceLink{WorkspaceID: testSlackWorkspace}, nil).AnyTimes()
	repo.EXPECT().SystemGetWorkspace(gomock.Any(), testSlackWorkspace).Return(model.Workspace{UserID: testSlackAccount}, nil).AnyTimes()

	slack := slacksvc.New(slacksvc.Config{Enabled: true, SigningSecret: testSlackSecret})
	serve := func(ctrl slackctrl.Controller) http.Handler {
		mux := http.NewServeMux()
		handlerslack.New(handlerslack.Params{SlackCtrl: ctrl, SlackSvc: slack, Mux: mux})
		return mux
	}
	sc.public = serve(sc.other.homeSlack(sc.otherCalls, repo))
	sc.ownerPublic = serve(sc.owner.homeSlack(sc.ownerCalls, repo))
	return sc
}

// slackRequest is a request as Slack sends it, signed with secret.
func slackRequest(path, contentType, body, secret string) *http.Request {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v0:" + ts + ":" + body))
	req := httptest.NewRequest(http.MethodPost, "http://localhost"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-Slack-Request-Timestamp", ts)
	req.Header.Set("X-Slack-Signature", "v0="+hex.EncodeToString(mac.Sum(nil)))
	return req
}

const testSlackMention = `{"type":"event_callback","event":{"type":"app_mention","text":"<@B1> hi","channel":"C1","thread_ts":"1.2"}}`

func send(t *testing.T, h http.Handler, req *http.Request) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func waitFor(t *testing.T, s *slackCalls, n int) []string {
	t.Helper()
	for i := 0; i < n; i++ {
		select {
		case <-s.seen:
		case <-time.After(5 * time.Second):
			t.Fatalf("%d of %d calls arrived: %v", i, n, s.all())
		}
	}
	return s.all()
}

// A signed Slack reply on an instance that does not own the account is
// re-sent once, through the proxy, and handled by the owner; nothing of it
// runs where it arrived, and the owner, though its own set does not name the
// account yet, never re-sends it again.
func TestASlackEventOnANonOwnerRunsOnTheOwner(t *testing.T) {
	sc := newSlackCluster(t)
	if code, _ := send(t, sc.public, slackRequest("/slack/events", "application/json", testSlackMention, testSlackSecret)); code != http.StatusOK {
		t.Fatalf("Slack was answered %d", code)
	}
	if got := waitFor(t, sc.ownerCalls, 1); got[0] != "event:<@B1> hi" {
		t.Errorf("the owner ran %v", got)
	}
	if got := sc.otherCalls.all(); len(got) != 0 {
		t.Errorf("the non-owner ran %v", got)
	}
	if n := sc.routed.Load(); n != 1 {
		t.Errorf("routed %d times, want once", n)
	}
	if sc.routedAccounts[0] != strconv.FormatInt(testSlackAccount, 10) {
		t.Errorf("routed for account %s", sc.routedAccounts[0])
	}
	if sc.owner.owned.Owns(testSlackAccount) {
		t.Error("the owner was told it owns the account")
	}
	if v := testutil.ToFloat64(sc.other.metrics.slackCalls.WithLabelValues(slackctrl.HomeEvents, slackctrl.HomeForwarded)); v != 1 {
		t.Errorf("forwarded counted %v", v)
	}
	if v := testutil.ToFloat64(sc.owner.metrics.slackCalls.WithLabelValues(slackctrl.HomeEvents, slackctrl.HomeReceived)); v != 1 {
		t.Errorf("received counted %v", v)
	}
}

// Allow and Approve pressed on a non-owner reach the owner, which holds the
// pending request.
func TestSlackButtonsOnANonOwnerRunOnTheOwner(t *testing.T) {
	sc := newSlackCluster(t)
	ws := monoflake.ID(testSlackWorkspace).String()
	for _, actionID := range []string{"task_permission:" + ws + ":t:req1:allow", "task_respond:" + ws + ":t:allow"} {
		payload := `{"type":"block_actions","user":{"id":"U1","username":"ann"},"channel":{"id":"C1"},"message":{"ts":"3.4"},"actions":[{"action_id":"` + actionID + `"}]}`
		body := "payload=" + url.QueryEscape(payload)
		if code, _ := send(t, sc.public, slackRequest("/slack/interactions", "application/x-www-form-urlencoded", body, testSlackSecret)); code != http.StatusOK {
			t.Fatalf("Slack was answered %d", code)
		}
	}
	got := strings.Join(waitFor(t, sc.ownerCalls, 2), ",")
	for _, want := range []string{"permission:task_permission:" + ws + ":t:req1:allow:U1", "approval:task_respond:" + ws + ":t:allow:U1"} {
		if !strings.Contains(got, want) {
			t.Errorf("the owner ran %s, want %s", got, want)
		}
	}
	if len(sc.otherCalls.all()) != 0 || sc.routed.Load() != 2 {
		t.Errorf("the non-owner ran %v; routed %d", sc.otherCalls.all(), sc.routed.Load())
	}
}

// A slash command on a non-owner answers Slack with the owner's reply.
func TestASlashCommandOnANonOwnerAnswersWithTheOwnersReply(t *testing.T) {
	sc := newSlackCluster(t)
	code, body := send(t, sc.public, slackRequest("/slack/commands", "application/x-www-form-urlencoded", "command=%2Ft&text=ship&channel_id=C1", testSlackSecret))
	var answer map[string]string
	_ = json.Unmarshal([]byte(body), &answer)
	if code != http.StatusOK || answer["text"] != "made ship" || answer["response_type"] != "in_channel" {
		t.Errorf("Slack was answered %d %s", code, body)
	}
	if got := sc.ownerCalls.all(); len(got) != 1 || len(sc.otherCalls.all()) != 0 {
		t.Errorf("the owner ran %v, the non-owner %v", got, sc.otherCalls.all())
	}
}

// On the owner, Slack's request runs where it arrived and is not routed.
func TestASlackEventOnTheOwnerRunsThere(t *testing.T) {
	sc := newSlackCluster(t)
	sc.owner.owned.Record(testSlackAccount)
	if code, _ := send(t, sc.ownerPublic, slackRequest("/slack/events", "application/json", testSlackMention, testSlackSecret)); code != http.StatusOK {
		t.Fatalf("Slack was answered %d", code)
	}
	waitFor(t, sc.ownerCalls, 1)
	if n := sc.routed.Load(); n != 0 {
		t.Errorf("routed %d times", n)
	}
	if v := testutil.ToFloat64(sc.owner.metrics.slackCalls.WithLabelValues(slackctrl.HomeEvents, slackctrl.HomeLocal)); v != 1 {
		t.Errorf("local counted %v", v)
	}
}

// A request Slack did not sign is refused where it arrives, and never
// reaches the proxy or the owner.
func TestAForgedSlackRequestIsNeverRouted(t *testing.T) {
	sc := newSlackCluster(t)
	for _, path := range []string{"/slack/events", "/slack/interactions", "/slack/commands"} {
		if code, _ := send(t, sc.public, slackRequest(path, "application/json", testSlackMention, "not-slacks-secret")); code != http.StatusUnauthorized {
			t.Errorf("%s answered %d", path, code)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if sc.routed.Load() != 0 || len(sc.ownerCalls.all()) != 0 || len(sc.otherCalls.all()) != 0 {
		t.Errorf("a forged request went through: routed %d", sc.routed.Load())
	}
}

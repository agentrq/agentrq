// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	slackctrl "github.com/agentrq/agentrq/backend/internal/controller/slack"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

const baseURL = "https://app.agentrq.com"

// stubSlackService answers VerifyRequest with verifyErr; the handler calls
// nothing else on it.
type stubSlackService struct {
	slacksvc.Service
	verifyErr error
	verified  []string
}

func (s *stubSlackService) VerifyRequest(r *http.Request, body []byte) error {
	s.verified = append(s.verified, string(body))
	return s.verifyErr
}

// stubController records what the handler hands to the controller. The
// background calls report on channels so a test can wait for them.
type stubController struct {
	slackctrl.Controller

	events   chan slackctrl.SlackEventPayload
	eventErr error

	approvals   chan slackctrl.SlackBlockAction
	approvalErr error

	permissions   chan slackctrl.SlackBlockAction
	permissionErr error

	slashMsg       string
	slashEphemeral bool
	slashErr       error
	slashArgs      []string
	slashTeams     []string
}

func newStubController() *stubController {
	return &stubController{
		events:      make(chan slackctrl.SlackEventPayload, 4),
		approvals:   make(chan slackctrl.SlackBlockAction, 4),
		permissions: make(chan slackctrl.SlackBlockAction, 4),
	}
}

func (c *stubController) HandleSlackEvent(ctx context.Context, payload slackctrl.SlackEventPayload) error {
	c.events <- payload
	return c.eventErr
}

func (c *stubController) HandleTaskApproval(ctx context.Context, action slackctrl.SlackBlockAction) error {
	c.approvals <- action
	return c.approvalErr
}

func (c *stubController) HandleMCPPermission(ctx context.Context, action slackctrl.SlackBlockAction) error {
	c.permissions <- action
	return c.permissionErr
}

func (c *stubController) HandleSlashCommand(ctx context.Context, cmd slackctrl.SlackCommand) (string, bool, error) {
	c.slashArgs = []string{cmd.ChannelID, cmd.Text}
	c.slashTeams = []string{cmd.TeamID, cmd.EnterpriseID}
	return c.slashMsg, c.slashEphemeral, c.slashErr
}

type stubTokenService struct {
	auth.TokenService
	workspaceID62 string
	err           error
}

func (s *stubTokenService) ValidateConnectStateToken(tokenStr, provider string) (auth.ConnectState, error) {
	if provider != "slack" {
		return auth.ConnectState{}, errors.New("wrong provider " + provider)
	}
	if s.err != nil && !errors.Is(s.err, auth.ErrConnectStateExpired) {
		return auth.ConnectState{}, s.err
	}
	return auth.ConnectState{WorkspaceID: s.workspaceID62}, s.err
}

type fixture struct {
	mux   *http.ServeMux
	svc   *stubSlackService
	ctrl  *stubController
	token *stubTokenService
}

func newFixture() *fixture {
	f := &fixture{
		mux:   http.NewServeMux(),
		svc:   &stubSlackService{},
		ctrl:  newStubController(),
		token: &stubTokenService{workspaceID62: "W62"},
	}
	New(Params{SlackCtrl: f.ctrl, SlackSvc: f.svc, TokenSvc: f.token, BaseURL: baseURL, Mux: f.mux})
	return f
}

func (f *fixture) serve(r *http.Request) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	f.mux.ServeHTTP(rr, r)
	return rr
}

// failingBody is a request body that cannot be read.
type failingBody struct{}

func (failingBody) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

// logLines collects zerolog output so a test can wait for what a
// background goroutine logs.
type logLines chan string

func (l logLines) Write(p []byte) (int, error) {
	select {
	case l <- string(p):
	default:
	}
	return len(p), nil
}

func captureLogs(t *testing.T) logLines {
	t.Helper()
	lines := make(logLines, 64)
	old := zlog.Logger
	zlog.Logger = zerolog.New(lines)
	t.Cleanup(func() { zlog.Logger = old })
	return lines
}

func (l logLines) waitFor(t *testing.T, substr string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case line := <-l:
			if strings.Contains(line, substr) {
				return
			}
		case <-deadline:
			t.Fatalf("no log line containing %q", substr)
		}
	}
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		var zero T
		t.Fatal("the controller was not called")
		return zero
	}
}

func formRequest(path string, form url.Values) *http.Request {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

// ─── shared request checks ─────────────────────────────────────────────────────

func TestSignedEndpointsRejectBadRequestsBeforeTheController(t *testing.T) {
	for _, path := range []string{"/slack/events", "/slack/interactions", "/slack/commands"} {
		t.Run(path, func(t *testing.T) {
			f := newFixture()
			if rr := f.serve(httptest.NewRequest(http.MethodGet, path, nil)); rr.Code != http.StatusMethodNotAllowed {
				t.Errorf("GET = %d, want 405", rr.Code)
			}
			if rr := f.serve(httptest.NewRequest(http.MethodPost, path, failingBody{})); rr.Code != http.StatusBadRequest {
				t.Errorf("unreadable body = %d, want 400", rr.Code)
			}

			f.svc.verifyErr = errors.New("slack: invalid signature")
			rr := f.serve(httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"type":"event_callback"}`)))
			if rr.Code != http.StatusUnauthorized {
				t.Errorf("unsigned = %d, want 401", rr.Code)
			}
			if len(f.svc.verified) != 1 || f.svc.verified[0] != `{"type":"event_callback"}` {
				t.Errorf("verified bodies = %q, want the raw request body", f.svc.verified)
			}
		})
	}
}

// ─── /slack/events ─────────────────────────────────────────────────────────────

func TestEventsRejectsAPayloadThatIsNotJSON(t *testing.T) {
	f := newFixture()
	rr := f.serve(httptest.NewRequest(http.MethodPost, "/slack/events", strings.NewReader("not json")))
	if rr.Code != http.StatusBadRequest {
		t.Errorf("code = %d, want 400", rr.Code)
	}
}

func TestEventsAnswersTheURLVerificationChallenge(t *testing.T) {
	f := newFixture()
	rr := f.serve(httptest.NewRequest(http.MethodPost, "/slack/events",
		strings.NewReader(`{"type":"url_verification","challenge":"c-123"}`)))
	if rr.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200", rr.Code)
	}
	if ct := rr.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var got map[string]string
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil || got["challenge"] != "c-123" {
		t.Errorf("body = %q, want the challenge echoed", rr.Body.String())
	}
	select {
	case <-f.ctrl.events:
		t.Error("a verification challenge reached the controller")
	default:
	}
}

func TestEventsAcknowledgesAndHandsTheEventToTheController(t *testing.T) {
	f := newFixture()
	rr := f.serve(httptest.NewRequest(http.MethodPost, "/slack/events", strings.NewReader(
		`{"type":"event_callback","event":{"type":"app_mention","user":"U1","text":"hi","channel":"C1","thread_ts":"1.1"}}`)))
	if rr.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200", rr.Code)
	}

	got := receive(t, f.ctrl.events)
	if got.Event.Type != "app_mention" || got.Event.Channel != "C1" || got.Event.ThreadTS != "1.1" || got.Event.Text != "hi" {
		t.Errorf("event = %+v", got.Event)
	}
}

func TestEventsLogsAControllerFailure(t *testing.T) {
	logs := captureLogs(t)
	f := newFixture()
	f.ctrl.eventErr = errors.New("database unavailable")

	rr := f.serve(httptest.NewRequest(http.MethodPost, "/slack/events", strings.NewReader(`{"type":"event_callback"}`)))
	if rr.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200 even when handling fails later", rr.Code)
	}
	receive(t, f.ctrl.events)
	logs.waitFor(t, "HandleSlackEvent error")
}

// ─── /slack/interactions ───────────────────────────────────────────────────────

func TestInteractionsRejectsAFormItCannotParse(t *testing.T) {
	f := newFixture()
	r := httptest.NewRequest(http.MethodPost, "/slack/interactions", strings.NewReader("payload=%zz"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if rr := f.serve(r); rr.Code != http.StatusBadRequest {
		t.Errorf("code = %d, want 400", rr.Code)
	}
}

func TestInteractionsRejectsAPayloadThatIsNotJSON(t *testing.T) {
	f := newFixture()
	rr := f.serve(formRequest("/slack/interactions", url.Values{"payload": {"{not json"}}))
	if rr.Code != http.StatusBadRequest {
		t.Errorf("code = %d, want 400", rr.Code)
	}
}

func TestInteractionsIgnoresAnythingButBlockActions(t *testing.T) {
	f := newFixture()
	rr := f.serve(formRequest("/slack/interactions", url.Values{"payload": {
		`{"type":"view_submission","actions":[{"action_id":"task_respond:W:T:allow"}]}`,
	}}))
	if rr.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200", rr.Code)
	}
	// Dispatch happens before the handler returns, so nothing can arrive later.
	select {
	case <-f.ctrl.approvals:
		t.Error("a view_submission was dispatched as an approval")
	default:
	}
}

// The Slack teams a signed request names go with it: the team, and its
// organisation, which alone names an organisation-wide install.
func TestRequestsCarryTheirSlackTeams(t *testing.T) {
	f := newFixture()
	f.serve(formRequest("/slack/commands", url.Values{"command": {"/t"}, "text": {"x"}, "channel_id": {"C1"}, "team_id": {"T1"}, "enterprise_id": {"E1"}}))
	if want := []string{"T1", "E1"}; !reflect.DeepEqual(f.ctrl.slashTeams, want) {
		t.Errorf("a command's teams = %v, want %v", f.ctrl.slashTeams, want)
	}
	for payload, want := range map[string][]string{
		`{"type":"block_actions","team":{"id":"T1"},"enterprise":{"id":"E1"},"actions":[{"action_id":"task_respond:W:T:allow"}]}`:                            {"T1", "E1"},
		`{"type":"block_actions","team":null,"enterprise":{"id":"E1"},"user":{"id":"U1","team_id":"T1"},"actions":[{"action_id":"task_respond:W:T:allow"}]}`: {"T1", "E1"},
		`{"type":"block_actions","team":{"id":"T1"},"user":{"id":"U1","team_id":"T9"},"actions":[{"action_id":"task_respond:W:T:allow"}]}`:                   {"T1", ""},
	} {
		f.serve(formRequest("/slack/interactions", url.Values{"payload": {payload}}))
		if got := receive(t, f.ctrl.approvals).Teams; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: teams %v, want %v", payload, got, want)
		}
	}
}

func TestInteractionsDispatchesEachButtonByItsPrefix(t *testing.T) {
	logs := captureLogs(t)
	f := newFixture()
	payload := `{
		"type":"block_actions",
		"user":{"id":"U1","username":"ada","team_id":"T9"},
		"channel":{"id":"C1"},
		"response_url":"https://hooks.slack.com/actions/x",
		"message":{"ts":"111.222","thread_ts":"100.000"},
		"actions":[
			{"action_id":"task_respond:W:T:allow"},
			{"action_id":"task_permission:W:T:R:deny","value":"card","block_id":"input_shown"},
			{"action_id":"something_else"}
		]}`
	rr := f.serve(formRequest("/slack/interactions", url.Values{"payload": {payload}}))
	if rr.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200", rr.Code)
	}

	approval := receive(t, f.ctrl.approvals)
	want := slackctrl.SlackBlockAction{ActionID: "task_respond:W:T:allow", ChannelID: "C1", MessageTS: "111.222", ThreadTS: "100.000", UserID: "U1", UserName: "ada", UserTeam: "T9", Teams: []string{"T9", ""}, ResponseURL: "https://hooks.slack.com/actions/x"}
	if !reflect.DeepEqual(approval, want) {
		t.Errorf("approval = %+v, want %+v", approval, want)
	}
	permission := receive(t, f.ctrl.permissions)
	want.ActionID, want.Value, want.BlockID = "task_permission:W:T:R:deny", "card", "input_shown"
	if !reflect.DeepEqual(permission, want) {
		t.Errorf("permission = %+v, want %+v", permission, want)
	}
	logs.waitFor(t, "unknown action_id prefix")
}

// A request is answered before it is handled, and counted until it is.
func TestHandlingCountsARequestUntilItIsHandled(t *testing.T) {
	for name, send := range map[string]func(*fixture) (*http.Request, func()){
		"an event": func(f *fixture) (*http.Request, func()) {
			f.ctrl.events = make(chan slackctrl.SlackEventPayload)
			return httptest.NewRequest(http.MethodPost, PathEvents, strings.NewReader(`{"type":"event_callback"}`)), func() { receive(t, f.ctrl.events) }
		},
		"a button": func(f *fixture) (*http.Request, func()) {
			f.ctrl.approvals = make(chan slackctrl.SlackBlockAction)
			return formRequest(PathInteractions, url.Values{"payload": {`{"type":"block_actions","actions":[{"action_id":"` + approvalPrefix + `x"}]}`}}),
				func() { receive(t, f.ctrl.approvals) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture()
			f.mux = http.NewServeMux()
			var handling sync.WaitGroup
			New(Params{SlackCtrl: f.ctrl, SlackSvc: f.svc, TokenSvc: f.token, Mux: f.mux, Handling: &handling})
			req, finish := send(f)
			if rr := f.serve(req); rr.Code != http.StatusOK {
				t.Fatalf("status = %d", rr.Code)
			}
			handled := make(chan struct{})
			go func() {
				defer close(handled)
				handling.Wait()
			}()
			select {
			case <-handled:
				t.Error("nothing is counted while the request is handled")
			case <-time.After(50 * time.Millisecond):
			}
			finish()
			receive(t, handled)
		})
	}
}

func TestInteractionsIgnoresACardsLinkToTheTask(t *testing.T) {
	logs := captureLogs(t)
	f := newFixture()
	payload := `{"type":"block_actions","actions":[{"action_id":"open_in_agentrq"}]}`
	rr := f.serve(formRequest("/slack/interactions", url.Values{"payload": {payload}}))
	if rr.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200", rr.Code)
	}
	// Skipped before any dispatch, so nothing can arrive later.
	select {
	case line := <-logs:
		t.Errorf("logged %q for a link", line)
	case <-f.ctrl.approvals:
		t.Error("a link was dispatched as an approval")
	case <-f.ctrl.permissions:
		t.Error("a link was dispatched as a permission")
	default:
	}
}

func TestInteractionsAcceptsARawJSONBody(t *testing.T) {
	f := newFixture()
	rr := f.serve(httptest.NewRequest(http.MethodPost, "/slack/interactions", strings.NewReader(
		`{"type":"block_actions","actions":[{"action_id":"task_respond:W:T:reject"}]}`)))
	if rr.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200", rr.Code)
	}
	if got := receive(t, f.ctrl.approvals); got.ActionID != "task_respond:W:T:reject" {
		t.Errorf("approval = %+v", got)
	}
}

func TestInteractionsLogsAControllerFailure(t *testing.T) {
	logs := captureLogs(t)
	f := newFixture()
	f.ctrl.permissionErr = errors.New("verdict refused")

	rr := f.serve(formRequest("/slack/interactions", url.Values{"payload": {
		`{"type":"block_actions","actions":[{"action_id":"task_permission:W:T:R:allow"}]}`,
	}}))
	if rr.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200", rr.Code)
	}
	receive(t, f.ctrl.permissions)
	logs.waitFor(t, "[slack/interactions] handler error")
}

// ─── /slack/oauth/callback ─────────────────────────────────────────────────────

func TestOAuthCallbackAcceptsOnlyAGet(t *testing.T) {
	if rr := newFixture().serve(httptest.NewRequest(http.MethodPost, "/slack/oauth/callback?code=c&state=s", nil)); rr.Code != http.StatusMethodNotAllowed {
		t.Errorf("code = %d, want 405", rr.Code)
	}
}

// Slack's return goes on to the web app, with what finishes the connect or a
// code for why nothing does, and never Slack's own words.
func TestOAuthCallbackGoesOnToTheWebApp(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		stateErr    error
		want        url.Values
	}{
		{"a code", "?code=a%26b&state=s", nil, url.Values{"workspace": {"W62"}, "code": {"a&b"}, "state": {"s"}}},
		{"cancelled", "?error=access_denied&state=s", nil, url.Values{"workspace": {"W62"}, "error": {"cancelled"}}},
		{"refused by Slack", "?error=invalid_scope&state=s", nil, url.Values{"workspace": {"W62"}, "error": {"failed"}}},
		{"no code", "?state=s", nil, url.Values{"workspace": {"W62"}, "error": {"failed"}}},
		{"too late", "?code=c&state=s", auth.ErrConnectStateExpired, url.Values{"workspace": {"W62"}, "error": {"expired"}}},
		{"no state of ours", "?code=c", errors.New("invalid"), url.Values{"error": {"expired"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.token.err = tc.stateErr
			rr := f.serve(httptest.NewRequest(http.MethodGet, "/slack/oauth/callback"+tc.query, nil))
			if rr.Code != http.StatusTemporaryRedirect {
				t.Fatalf("code = %d, want 307", rr.Code)
			}
			if want := baseURL + "/slack/callback?" + tc.want.Encode(); rr.Header().Get("Location") != want {
				t.Errorf("Location = %q, want %q", rr.Header().Get("Location"), want)
			}
		})
	}
}

// ─── /slack/commands ───────────────────────────────────────────────────────────

func decodeCommandResponse(t *testing.T, rr *httptest.ResponseRecorder) map[string]string {
	t.Helper()
	if ct := rr.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var got map[string]string
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("body %q: %v", rr.Body.String(), err)
	}
	return got
}

func TestCommandsRejectsAFormItCannotParse(t *testing.T) {
	f := newFixture()
	r := httptest.NewRequest(http.MethodPost, "/slack/commands", strings.NewReader("command=%zz"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if rr := f.serve(r); rr.Code != http.StatusBadRequest {
		t.Errorf("code = %d, want 400", rr.Code)
	}
}

func TestCommandsAnswersAnUnknownCommandPrivately(t *testing.T) {
	f := newFixture()
	rr := f.serve(formRequest("/slack/commands", url.Values{"command": {"/other"}, "text": {"x"}, "channel_id": {"C1"}}))
	if rr.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200", rr.Code)
	}
	got := decodeCommandResponse(t, rr)
	if got["response_type"] != "ephemeral" || !strings.Contains(got["text"], "Unknown command") {
		t.Errorf("response = %v", got)
	}
	if f.ctrl.slashArgs != nil {
		t.Errorf("controller was called with %v", f.ctrl.slashArgs)
	}
}

func TestCommandsRelaysTheControllerAnswer(t *testing.T) {
	tests := []struct {
		name      string
		msg       string
		ephemeral bool
		err       error
		wantType  string
	}{
		{"shown to the channel", "🚀 *Task created successfully:* x", false, nil, "in_channel"},
		{"shown only to the caller", "⚠️ Task description cannot be empty.", true, nil, "ephemeral"},
		{"a failure is still answered", "⚠️ Failed to create task: boom", true, errors.New("boom"), "ephemeral"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureLogs(t)
			f := newFixture()
			f.ctrl.slashMsg, f.ctrl.slashEphemeral, f.ctrl.slashErr = tt.msg, tt.ephemeral, tt.err

			rr := f.serve(formRequest("/slack/commands", url.Values{"command": {"/t"}, "text": {"write tests"}, "channel_id": {"C1"}}))
			if rr.Code != http.StatusOK {
				t.Fatalf("code = %d, want 200", rr.Code)
			}
			got := decodeCommandResponse(t, rr)
			if got["response_type"] != tt.wantType || got["text"] != tt.msg {
				t.Errorf("response = %v, want %s %q", got, tt.wantType, tt.msg)
			}
			if strings.Join(f.ctrl.slashArgs, "|") != "C1|write tests" {
				t.Errorf("controller args = %v", f.ctrl.slashArgs)
			}
			if tt.err != nil {
				logs.waitFor(t, "HandleSlashCommand error")
			}
		})
	}
}

func TestNewRegistersEverySlackRoute(t *testing.T) {
	f := newFixture()
	var paths []string
	for _, p := range []string{"/slack/events", "/slack/interactions", "/slack/oauth/callback", "/slack/commands"} {
		if _, pattern := f.mux.Handler(httptest.NewRequest(http.MethodGet, p, nil)); pattern == p {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	if len(paths) != 4 {
		t.Errorf("registered = %v, want all four Slack routes", paths)
	}
}

// The button press as Slack documents it: the presser's workspace is
// user.team_id, and it names no enterprise of theirs.
// https://docs.slack.dev/reference/interaction-payloads/block_actions-payload/
func TestADocumentedPressNamesThePressersWorkspace(t *testing.T) {
	f := newFixture()
	payload := `{"type":"block_actions","team":{"id":"T9TK3CUKW","domain":"example"},
		"user":{"id":"UA8RXUSPL","username":"jtorrance","team_id":"T9TK3CUKW"},"api_app_id":"AABA1ABCD",
		"container":{"type":"message_attachment","message_ts":"1548261231.000200","channel_id":"CBR2V3XEX"},
		"channel":{"id":"CBR2V3XEX","name":"review-updates"},
		"message":{"bot_id":"BAH5CA16Z","type":"message","user":"UAJ2RU415","ts":"1548261231.000200"},
		"response_url":"https://hooks.slack.com/actions/AABA1ABCD/1232321423432/D09sSasdasdAS9091209",
		"actions":[{"action_id":"task_respond:W:T:allow","block_id":"=qXel","value":"click_me_123","type":"button","action_ts":"1548426417.840180"}]}`
	f.serve(formRequest("/slack/interactions", url.Values{"payload": {payload}}))
	if got := receive(t, f.ctrl.approvals); got.UserTeam != "T9TK3CUKW" || got.UserID != "UA8RXUSPL" || got.ChannelID != "CBR2V3XEX" {
		t.Errorf("press = %+v", got)
	}
}

func TestOversizedWebhookStopsBeforeVerification(t *testing.T) {
	for _, cluster := range []bool{false, true} {
		svc := &stubSlackService{verifyErr: errors.New("unsigned")}
		p := Params{Mux: http.NewServeMux(), SlackSvc: svc}
		if cluster {
			p.Wrap = Owner(OwnerParams{SlackSvc: svc})
		}
		New(p)
		for _, path := range []string{PathEvents, PathCommands, PathInteractions} {
			r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(strings.Repeat("x", (4<<20)+1)))
			r.ContentLength = -1
			r.TransferEncoding = []string{"chunked"}
			w := httptest.NewRecorder()
			p.Mux.ServeHTTP(w, r)
			if w.Code != http.StatusRequestEntityTooLarge || len(svc.verified) != 0 {
				t.Errorf("%s cluster=%t: got %d and %d signature checks, want 413 and none", path, cluster, w.Code, len(svc.verified))
			}
		}
	}
}

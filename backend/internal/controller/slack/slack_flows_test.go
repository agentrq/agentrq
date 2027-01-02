// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/agentrq/agentrq/backend/addon"
	crudctrl "github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/repository/noticerepo"
	mock_idgen "github.com/agentrq/agentrq/backend/internal/service/mocks/idgen"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/security"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/agentrq/agentrq/backend/internal/service/taskinstruction"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	slackapi "github.com/slack-go/slack"
	"gorm.io/datatypes"
)

const tokenKey32 = "0123456789abcdef0123456789abcdef"

var errChannelNotFound = errors.New("slack: post message to C1: channel_not_found")

// fakeSlack is a slacksvc.Service whose answers each test sets, and which
// records what it was asked to do.
type fakeSlack struct {
	mu       sync.Mutex
	disabled bool

	postTS  string
	postErr error

	// replyTS and replyErr answer PostThreadReply call by call; past their
	// end the reply succeeds with an empty ts.
	replyTS  []string
	replyErr []error

	updateErr error

	createID  string
	createErr error
	inviteErr error

	exchangeErr error

	team    string // of any token
	teamErr error
	ended   []string // the tokens asked to be ended

	// What tells a person's side: whether a channel is shared with another
	// organisation, and the organisation's workspaces.
	orgTeams     []string
	orgTeamsErr  error
	sideAsked    []string
	checked      []string // the channels a new token was checked against
	checkErr     error
	ephemerals   []string
	ephemeralErr error

	posts   []string
	replies []string
	updates []string
	creates []string
	invites []string

	responds   []string
	respondErr error

	downloads []string
	// files and fileErrs answer DownloadFile by address.
	files    map[string]string
	fileErrs map[string]error
	// stuck are the addresses whose download lasts until its time runs out.
	stuck map[string]bool
	// onInfo runs as FileInfo is asked.
	onInfo func()

	// infos answers FileInfo by id; an id not there is infoErr's, or unknown.
	infos     map[string]slacksvc.File
	infoErr   error
	infoAsked []string
}

func (f *fakeSlack) FileInfo(_ context.Context, token, fileID string) (slacksvc.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.infoAsked = append(f.infoAsked, token+" "+fileID)
	if f.onInfo != nil {
		f.onInfo()
	}
	if info, ok := f.infos[fileID]; ok {
		return info, nil
	}
	return slacksvc.File{}, cmp.Or(f.infoErr, errors.New("file_not_found"))
}

func (f *fakeSlack) DownloadFile(ctx context.Context, token, fileURL string, budget *slacksvc.FileBudget) ([]byte, error) {
	if f.stuck[fileURL] {
		<-ctx.Done()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.downloads = append(f.downloads, fmt.Sprintf("%s %s %d", token, fileURL, budget.Remaining))
	budget.Remaining -= int64(len(f.files[fileURL]))
	return []byte(f.files[fileURL]), f.fileErrs[fileURL]
}

func (f *fakeSlack) Respond(_ context.Context, responseURL, threadTS, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.responds = append(f.responds, responseURL+" "+threadTS+" "+text)
	return f.respondErr
}

func (f *fakeSlack) IsEnabled() bool  { return !f.disabled }
func (f *fakeSlack) ClientID() string { return "client-id" }

func (f *fakeSlack) CreatePrivateChannel(ctx context.Context, token, name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creates = append(f.creates, token+" "+name)
	return f.createID, f.createErr
}

func (f *fakeSlack) InviteUsersToChannel(ctx context.Context, token, channelID string, userIDs []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.invites = append(f.invites, channelID+" "+strings.Join(userIDs, ","))
	return f.inviteErr
}

func (f *fakeSlack) PostMessage(ctx context.Context, token, channelID string, blocks []slackapi.Block) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.posts = append(f.posts, channelID+" "+blocksText(blocks))
	return f.postTS, f.postErr
}

func (f *fakeSlack) PostThreadReply(ctx context.Context, token, channelID, threadTS string, blocks []slackapi.Block) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := len(f.replies)
	f.replies = append(f.replies, channelID+"/"+threadTS+" "+blocksText(blocks))
	var ts string
	var err error
	if i < len(f.replyTS) {
		ts = f.replyTS[i]
	}
	if i < len(f.replyErr) {
		err = f.replyErr[i]
	}
	return ts, err
}

func (f *fakeSlack) UpdateMessage(ctx context.Context, token, channelID, ts string, blocks []slackapi.Block) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, channelID+"/"+ts+" "+blocksText(blocks))
	return f.updateErr
}

func (f *fakeSlack) ExchangeCode(ctx context.Context, code, redirectURI string) (slacksvc.Installation, error) {
	return slacksvc.Installation{Token: "xoxb-installed", TeamID: "T1", EnterpriseID: "E1", BotUserID: "B1", InstallerID: "U_INSTALLER"}, f.exchangeErr
}

func (f *fakeSlack) RevokeToken(_ context.Context, token string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ended = append(f.ended, token)
	return nil
}

func (f *fakeSlack) CheckChannel(ctx context.Context, _, channelID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("a call to Slack with no deadline")
	}
	f.checked = append(f.checked, channelID)
	return f.checkErr
}

func (f *fakeSlack) OrganisationTeams(context.Context, string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sideAsked = append(f.sideAsked, "teams")
	return f.orgTeams, f.orgTeamsErr
}

func (f *fakeSlack) PostEphemeral(_ context.Context, _, channelID, userID, threadTS, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ephemerals = append(f.ephemerals, strings.Join([]string{channelID, userID, threadTS, text}, " "))
	return f.ephemeralErr
}

func (f *fakeSlack) TeamOf(ctx context.Context, token string) (string, string, error) {
	return f.team, f.team, f.teamErr
}

func (f *fakeSlack) VerifyRequest(r *http.Request, body []byte) error { return nil }

// blocksText flattens blocks to their text and action ids, for assertions.
func blocksText(blocks []slackapi.Block) string {
	var parts []string
	for _, b := range blocks {
		switch v := b.(type) {
		case *slackapi.SectionBlock:
			parts = append(parts, v.Text.Text)
		case *slackapi.RichTextBlock:
			for _, el := range v.Elements {
				for _, x := range el.(*slackapi.RichTextPreformatted).Elements {
					parts = append(parts, x.(*slackapi.RichTextSectionTextElement).Text)
				}
			}
		case *slackapi.ActionBlock:
			for _, el := range v.Elements.ElementSet {
				if btn, ok := el.(*slackapi.ButtonBlockElement); ok {
					parts = append(parts, btn.ActionID)
				}
			}
		}
	}
	return strings.Join(parts, " | ")
}

// accessCRUD answers CheckWorkspaceAccess as told.
type accessCRUD struct {
	mockCRUD
	ok  bool
	err error
}

func (a *accessCRUD) CheckWorkspaceAccess(ctx context.Context, id int64, userID string) (bool, error) {
	return a.ok, a.err
}

// verdictMCP is an MCPManager whose verdicts fail with verdictErr.
type verdictMCP struct {
	mockMCP
	verdictErr  error
	verdictFunc func() // told of each verdict
	notified    []entity.Attachment
}

func (m *verdictMCP) SendPermissionVerdict(ctx context.Context, workspaceID int64, userID string, v entity.PermissionVerdict) error {
	if m.verdictFunc != nil {
		m.verdictFunc()
	}
	return m.verdictErr
}

func (m *verdictMCP) SendChannelNotification(ctx context.Context, workspaceID int64, userID string, taskID int64, content string, attachments ...entity.Attachment) {
	m.pushed = content
	m.notified = attachments
}

type failingStateTokenSvc struct{ mockTokenSvc }

func (*failingStateTokenSvc) CreateConnectStateToken(userID, workspaceID, provider string) (string, error) {
	return "", errors.New("signing key unavailable")
}

type flowFixture struct {
	repo   *mock_repo.MockRepository
	pubsub *mock_pubsub.MockService
	slack  *fakeSlack
	crud   *mockCRUD
	mcp    *verdictMCP
	params Params
}

func newFlowFixture(t *testing.T) *flowFixture {
	t.Helper()
	ctrl := gomock.NewController(t)
	f := &flowFixture{
		repo:   mock_repo.NewMockRepository(ctrl),
		pubsub: mock_pubsub.NewMockService(ctrl),
		slack:  &fakeSlack{},
		crud:   &mockCRUD{},
		mcp:    &verdictMCP{},
	}
	f.params = Params{
		Repository: f.repo,
		SlackSvc:   f.slack,
		Crud:       f.crud,
		MCPManager: f.mcp,
		PubSub:     f.pubsub,
		TokenSvc:   &mockTokenSvc{},
		TokenKey:   tokenKey32,
		BaseURL:    "https://app.agentrq.com",
	}
	return f
}

// connect42 is u7 back from Slack, connecting workspace 42.
var connect42 = entity.ConnectSlackRequest{WorkspaceID: 42, UserID: "u7", Code: "code", State: "slack.u7." + monoflake.ID(42).String()}

// spends expects connect42's state to be spent, for the first time.
func (f *flowFixture) spends() {
	f.repo.EXPECT().RedeemOAuthCode(gomock.Any(), gomock.Any(), gomock.Any()).Return(true, nil)
}

func (f *flowFixture) controller() *controller { return New(f.params).(*controller) }

// authorizedLink is a workspace link whose bot token decrypts with tokenKey32.
func authorizedLink(t *testing.T, workspaceID int64) model.SlackWorkspaceLink {
	t.Helper()
	enc, nonce, err := security.Encrypt("xoxb-bot", tokenKey32)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	return model.SlackWorkspaceLink{
		WorkspaceID:      workspaceID,
		AccessToken:      enc,
		TokenNonce:       nonce,
		SlackChannelID:   "C1",
		SlackChannelName: "agentrq-demo",
		TeamID:           "T1",
	}
}

// undecryptableLink has a token that cannot be decrypted.
func undecryptableLink(workspaceID int64) model.SlackWorkspaceLink {
	return model.SlackWorkspaceLink{WorkspaceID: workspaceID, AccessToken: "not-hex", TokenNonce: "nope", SlackChannelID: "C1"}
}

var errNotFound = base.ErrNotFound

// ─── OnWorkspaceCreated / OnTaskCreated ────────────────────────────────────────

func TestOnWorkspaceCreatedDoesNothing(t *testing.T) {
	f := newFlowFixture(t)
	if err := f.controller().OnWorkspaceCreated(context.Background(), entity.Workspace{ID: 1}); err != nil {
		t.Fatalf("OnWorkspaceCreated: %v", err)
	}
}

func TestOnTaskCreatedSkipsWithoutAnAuthorizedLink(t *testing.T) {
	task := entity.Task{ID: 1, WorkspaceID: 42}

	t.Run("slack disabled", func(t *testing.T) {
		f := newFlowFixture(t)
		f.slack.disabled = true
		if err := f.controller().OnTaskCreated(context.Background(), task); err != nil {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("no link", func(t *testing.T) {
		f := newFlowFixture(t)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, errNotFound)
		if err := f.controller().OnTaskCreated(context.Background(), task); err != nil {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("link without a token", func(t *testing.T) {
		f := newFlowFixture(t)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{SlackChannelID: "C1"}, nil)
		if err := f.controller().OnTaskCreated(context.Background(), task); err != nil {
			t.Fatalf("err = %v", err)
		}
		if len(f.slack.posts) != 0 {
			t.Errorf("posted %v", f.slack.posts)
		}
	})
}

func TestOnTaskCreatedFailsOnAnUndecryptableToken(t *testing.T) {
	f := newFlowFixture(t)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(undecryptableLink(42), nil)
	if err := f.controller().OnTaskCreated(context.Background(), entity.Task{ID: 1, WorkspaceID: 42}); err == nil {
		t.Fatal("expected a decryption error")
	}
	if len(f.slack.posts) != 0 {
		t.Errorf("posted %v", f.slack.posts)
	}
}

func TestOnTaskCreatedOffersApprovalForAnAgentsOwnTask(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.postTS = "100.1"
	link := authorizedLink(t, 42)
	link.BotUserID = "B_BOT"
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(link, nil)
	f.repo.EXPECT().UpsertSlackTaskThread(gomock.Any(), model.SlackTaskThread{TaskID: 7, WorkspaceID: 42, SlackChannelID: "C1", ThreadTS: "100.1"}).Return(nil)

	task := entity.Task{ID: 7, WorkspaceID: 42, Title: "Deploy", Body: "now", Assignee: "agent", Status: "notstarted", CreatedBy: "agent"}
	if err := f.controller().OnTaskCreated(context.Background(), task); err != nil {
		t.Fatalf("OnTaskCreated: %v", err)
	}

	approve := "task_respond:" + monoflake.ID(42).String() + ":" + monoflake.ID(7).String() + ":allow"
	if len(f.slack.posts) != 1 || !strings.Contains(f.slack.posts[0], approve) {
		t.Errorf("posts = %v, want the task with approval buttons", f.slack.posts)
	}
	if len(f.slack.replies) != 1 || !strings.Contains(f.slack.replies[0], "<@B_BOT> <message>") || !strings.HasPrefix(f.slack.replies[0], "C1/100.1 ") {
		t.Errorf("replies = %v, want the instruction naming the bot in the thread", f.slack.replies)
	}
}

func TestOnTaskCreatedStillSucceedsWhenTheThreadIsNotSaved(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.postTS = "100.1"
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)
	f.repo.EXPECT().UpsertSlackTaskThread(gomock.Any(), gomock.Any()).Return(errors.New("database unavailable"))

	if err := f.controller().OnTaskCreated(context.Background(), entity.Task{ID: 7, WorkspaceID: 42}); err != nil {
		t.Fatalf("OnTaskCreated: %v", err)
	}
	if len(f.slack.replies) != 0 {
		t.Errorf("replies = %v, want no instruction for an unsaved thread", f.slack.replies)
	}
}

func TestOnTaskCreatedUnlinksAWorkspaceWhoseChannelIsGone(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.postTS = "100.1"
	f.slack.replyErr = []error{errChannelNotFound}
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)
	f.repo.EXPECT().UpsertSlackTaskThread(gomock.Any(), gomock.Any()).Return(nil)
	// The unlink failing too is only logged.
	f.repo.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(nil, nil)
	f.repo.EXPECT().DeleteSlackWorkspaceLinkTo(gomock.Any(), int64(42), "C1").Return(errors.New("database unavailable"))

	if err := f.controller().OnTaskCreated(context.Background(), entity.Task{ID: 7, WorkspaceID: 42}); err != nil {
		t.Fatalf("OnTaskCreated: %v", err)
	}
	if len(f.slack.replies) != 1 || !strings.Contains(f.slack.replies[0], "`@agentrq <message>`") {
		t.Errorf("replies = %v, want the generic instruction", f.slack.replies)
	}
}

// ─── OnMessageCreated ──────────────────────────────────────────────────────────

func TestOnMessageCreatedSkipsWithoutAThreadOrToken(t *testing.T) {
	msg := entity.Message{ID: 1, Sender: "agent", Text: "hi"}
	task := entity.Task{ID: 9, WorkspaceID: 42}

	t.Run("slack disabled", func(t *testing.T) {
		f := newFlowFixture(t)
		f.slack.disabled = true
		if err := f.controller().OnMessageCreated(context.Background(), msg, task); err != nil {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("no thread", func(t *testing.T) {
		f := newFlowFixture(t)
		f.repo.EXPECT().GetSlackTaskThreadByTask(gomock.Any(), int64(9)).Return(model.SlackTaskThread{}, errNotFound)
		if err := f.controller().OnMessageCreated(context.Background(), msg, task); err != nil {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("no link", func(t *testing.T) {
		f := newFlowFixture(t)
		f.repo.EXPECT().GetSlackTaskThreadByTask(gomock.Any(), int64(9)).Return(model.SlackTaskThread{SlackChannelID: "C1", ThreadTS: "1.1"}, nil)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, errNotFound)
		if err := f.controller().OnMessageCreated(context.Background(), msg, task); err != nil {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("undecryptable token", func(t *testing.T) {
		f := newFlowFixture(t)
		f.repo.EXPECT().GetSlackTaskThreadByTask(gomock.Any(), int64(9)).Return(model.SlackTaskThread{SlackChannelID: "C1", ThreadTS: "1.1"}, nil)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(undecryptableLink(42), nil)
		if err := f.controller().OnMessageCreated(context.Background(), msg, task); err == nil {
			t.Fatal("expected a decryption error")
		}
	})
}

// The native ACP engine ends a turn with an empty usage footer when the agent
// reports no usage (#1347, #1350); the thread gets nothing for it. A filled
// footer is a message like any other, and still goes.
func TestOnMessageCreatedSkipsAnEmptyTurnEnd(t *testing.T) {
	f := newFlowFixture(t) // no thread lookup expected: nothing is posted
	for _, md := range []any{map[string]any{"type": "agent_usage", "text": ""}, struct {
		Type string `json:"type"`
	}{"agent_usage"}} {
		msg := entity.Message{ID: 1, Sender: "agent", Metadata: md}
		if err := f.controller().OnMessageCreated(context.Background(), msg, entity.Task{ID: 9, WorkspaceID: 42}); err != nil {
			t.Fatalf("OnMessageCreated: %v", err)
		}
	}
	if len(f.slack.replies) != 0 {
		t.Fatalf("posted %q, want nothing", f.slack.replies)
	}
	for _, msg := range []entity.Message{
		{Sender: "agent", Text: "Context 1 / 2 tokens", Metadata: map[string]any{"type": "agent_usage"}},
		{Sender: "agent", Metadata: map[string]any{"type": "permission_request"}},
		{Sender: "human", Attachments: []entity.Attachment{{}}},
		{Sender: "agent"},
		{Sender: "agent", Metadata: make(chan int)}, // not JSON: not a footer
	} {
		if isEmptyTurnEnd(msg) {
			t.Errorf("isEmptyTurnEnd(%+v) = true, want it mirrored", msg)
		}
	}
}

func (f *flowFixture) expectThreadAndLink(t *testing.T) {
	t.Helper()
	f.repo.EXPECT().GetSlackTaskThreadByTask(gomock.Any(), int64(9)).
		Return(model.SlackTaskThread{TaskID: 9, WorkspaceID: 42, SlackChannelID: "C1", ThreadTS: "1.1"}, nil)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)
}

func TestOnMessageCreatedUnlinksWhenTheReplyFindsNoChannel(t *testing.T) {
	f := newFlowFixture(t)
	f.expectThreadAndLink(t)
	f.slack.replyErr = []error{errChannelNotFound}
	f.repo.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(nil, nil)
	f.repo.EXPECT().DeleteSlackWorkspaceLinkTo(gomock.Any(), int64(42), "C1").Return(nil)

	msg := entity.Message{ID: 1, Sender: "human", UserID: 5, Text: "hi"}
	f.repo.EXPECT().SystemGetUser(gomock.Any(), int64(5)).Return(model.User{}, errNotFound)
	if err := f.controller().OnMessageCreated(context.Background(), msg, entity.Task{ID: 9, WorkspaceID: 42}); err != nil {
		t.Fatalf("OnMessageCreated: %v", err)
	}
	if len(f.slack.replies) != 1 || !strings.Contains(f.slack.replies[0], "*Human:* hi") {
		t.Errorf("replies = %v, want the plain human label when the user is unknown", f.slack.replies)
	}
}

func TestOnMessageCreatedPostsButtonsForAPendingPermissionRequest(t *testing.T) {
	f := newFlowFixture(t)
	f.expectThreadAndLink(t)
	f.slack.replyTS = []string{"2.2"}

	// Answered since the event was read: only the coordinates are added.
	var saved map[string]any
	f.repo.EXPECT().MergeMessageMetadata(gomock.Any(), int64(9), int64(1), gomock.Any()).
		DoAndReturn(mergesCard(map[string]any{"requestId": "R1", "status": "allow"}, &saved, nil))

	msg := entity.Message{ID: 1, Sender: "agent", Text: "may I?", Metadata: map[string]any{
		"type": "permission_request", "status": "pending", "requestId": "R1", "toolName": "Bash", "description": "may I?", "inputPreview": `{"command":"ls -la"}`,
	}}
	if err := f.controller().OnMessageCreated(context.Background(), msg, entity.Task{ID: 9, WorkspaceID: 42}); err != nil {
		t.Fatalf("OnMessageCreated: %v", err)
	}

	// One message: the agent's description never stands alone, as if it were what will run.
	if len(f.slack.replies) != 1 {
		t.Fatalf("replies = %v, want the request alone", f.slack.replies)
	}
	allow := "task_permission:" + monoflake.ID(42).String() + ":" + monoflake.ID(9).String() + ":" + monoflake.ID(1).String() + ":allow"
	if want := "C1/1.1 🔧 Tool call request: Bash | ls -la | " + allow + " | "; !strings.HasPrefix(f.slack.replies[0], want) {
		t.Errorf("posted %q, want %q", f.slack.replies[0], want)
	}
	if saved["slack_channel_id"] != "C1" || saved["slack_message_ts"] != "2.2" || saved["requestId"] != "R1" || saved["status"] != "allow" {
		t.Errorf("saved metadata = %v, want the buttons' coordinates added", saved)
	}
}

// A request answered on the web before the buttons' coordinates were saved
// had no buttons to replace then, so they are replaced now.
func TestOnMessageCreatedReplacesButtonsAnsweredMeanwhile(t *testing.T) {
	f := newFlowFixture(t)
	f.expectThreadAndLink(t)
	f.slack.replyTS = []string{"2.2"}
	f.repo.EXPECT().MergeMessageMetadata(gomock.Any(), int64(9), int64(1), gomock.Any()).Return(model.Message{Metadata: metaJSON(map[string]any{
		"type": "permission_request", "status": "deny", "slack_channel_id": "C1", "slack_message_ts": "2.2", "toolName": "Bash", "inputPreview": `{"command":"ls"}`,
	})}, nil)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)

	msg := entity.Message{ID: 1, Sender: "agent", Text: "may I?", Metadata: map[string]any{
		"type": "permission_request", "status": "pending", "requestId": "R1",
	}}
	if err := f.controller().OnMessageCreated(context.Background(), msg, entity.Task{ID: 9, WorkspaceID: 42}); err != nil {
		t.Fatalf("OnMessageCreated: %v", err)
	}
	if len(f.slack.updates) != 1 || !strings.HasPrefix(f.slack.updates[0], "C1/2.2 "+askedLs+"❌ Denied") {
		t.Errorf("updates = %v", f.slack.updates)
	}
}

// structMetadata is permission-request metadata that is not a map, as a
// caller holding a typed value would pass it.
type structMetadata struct {
	Type      string `json:"type"`
	Status    string `json:"status"`
	RequestID string `json:"request_id"`
	ToolName  string `json:"tool_name"`
	Desc      string `json:"description"`
}

func TestOnMessageCreatedSavesCoordinatesForNonMapMetadata(t *testing.T) {
	f := newFlowFixture(t)
	f.expectThreadAndLink(t)
	f.slack.replyTS = []string{"2.2"}

	var saved map[string]any
	f.repo.EXPECT().MergeMessageMetadata(gomock.Any(), int64(9), int64(1), gomock.Any()).
		DoAndReturn(mergesCard(nil, &saved, errors.New("database unavailable"))) // only logged

	msg := entity.Message{ID: 1, Sender: "agent", Metadata: structMetadata{
		Type: "permission_request", Status: "pending", RequestID: "R2", ToolName: "edit", Desc: "main.go",
	}}
	if err := f.controller().OnMessageCreated(context.Background(), msg, entity.Task{ID: 9, WorkspaceID: 42}); err != nil {
		t.Fatalf("OnMessageCreated: %v", err)
	}
	if got := f.slack.replies[0]; !strings.Contains(got, "Tool call request: edit") || strings.Contains(got, ":allow") {
		t.Errorf("posted %q, want the tool, and no Allow for an input it was not sent", got)
	}
	if len(saved) != 2 || saved["slack_message_ts"] != "2.2" {
		t.Errorf("saved metadata = %v, want only the coordinates", saved)
	}
}

func TestOnMessageCreatedPermissionRequestEdgeCases(t *testing.T) {
	pending := func(extra map[string]any) map[string]any {
		m := map[string]any{"type": "permission_request", "status": "pending"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}

	t.Run("no request id posts no buttons", func(t *testing.T) {
		f := newFlowFixture(t)
		f.expectThreadAndLink(t)
		msg := entity.Message{ID: 1, Sender: "agent", Metadata: pending(nil)}
		if err := f.controller().OnMessageCreated(context.Background(), msg, entity.Task{ID: 9, WorkspaceID: 42}); err != nil {
			t.Fatalf("err = %v", err)
		}
		if len(f.slack.replies) != 1 {
			t.Errorf("replies = %v, want the text only", f.slack.replies)
		}
	})
	t.Run("buttons not posted", func(t *testing.T) {
		f := newFlowFixture(t)
		f.expectThreadAndLink(t)
		f.slack.replyErr = []error{errChannelNotFound}
		f.repo.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(nil, nil)
		f.repo.EXPECT().DeleteSlackWorkspaceLinkTo(gomock.Any(), int64(42), "C1").Return(nil)
		msg := entity.Message{ID: 1, Sender: "agent", Metadata: pending(map[string]any{"requestId": "R1"})}
		if err := f.controller().OnMessageCreated(context.Background(), msg, entity.Task{ID: 9, WorkspaceID: 42}); err != nil {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("buttons refused leave a way to the task", func(t *testing.T) {
		for _, second := range []error{nil, errors.New("slack: timeout")} {
			f := newFlowFixture(t)
			f.expectThreadAndLink(t)
			f.slack.replyErr = []error{errors.New("slack: invalid_blocks"), second}
			msg := entity.Message{ID: 1, Sender: "agent", Metadata: pending(map[string]any{"requestId": "R1"})}
			if err := f.controller().OnMessageCreated(context.Background(), msg, entity.Task{ID: 9, WorkspaceID: 42}); err != nil {
				t.Fatalf("err = %v", err)
			}
			if len(f.slack.replies) != 2 || !strings.Contains(f.slack.replies[1], "/tasks/"+monoflake.ID(9).String()) {
				t.Errorf("replies = %v, want a link to the task last", f.slack.replies)
			}
		}
	})
	t.Run("buttons posted without a timestamp save nothing", func(t *testing.T) {
		f := newFlowFixture(t)
		f.expectThreadAndLink(t)
		msg := entity.Message{ID: 1, Sender: "agent", Metadata: pending(map[string]any{"requestId": "R1"})}
		if err := f.controller().OnMessageCreated(context.Background(), msg, entity.Task{ID: 9, WorkspaceID: 42}); err != nil {
			t.Fatalf("err = %v", err)
		}
		if len(f.slack.replies) != 1 {
			t.Errorf("replies = %v, want the request", f.slack.replies)
		}
	})
}

// ─── OnMessageUpdated ──────────────────────────────────────────────────────────

func TestOnMessageUpdatedIgnoresMessagesItHasNothingToDoFor(t *testing.T) {
	coords := map[string]any{"slack_channel_id": "C1", "slack_message_ts": "2.2"}
	with := func(m map[string]any) map[string]any {
		for k, v := range coords {
			m[k] = v
		}
		return m
	}
	tests := []struct {
		name     string
		metadata any
	}{
		{"no metadata", nil},
		{"metadata is not a map", "permission_request"},
		{"not a permission request", with(map[string]any{"type": "chat", "status": "allow"})},
		{"still pending", with(map[string]any{"type": "permission_request", "status": "pending"})},
		{"no slack coordinates", map[string]any{"type": "permission_request", "status": "deny"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFlowFixture(t) // no repository call is expected
			msg := entity.Message{ID: 1, Metadata: tt.metadata}
			if err := f.controller().OnMessageUpdated(context.Background(), msg, entity.Task{ID: 9, WorkspaceID: 42}); err != nil {
				t.Fatalf("err = %v", err)
			}
			if len(f.slack.updates) != 0 {
				t.Errorf("updates = %v", f.slack.updates)
			}
		})
	}

	t.Run("slack disabled", func(t *testing.T) {
		f := newFlowFixture(t)
		f.slack.disabled = true
		msg := entity.Message{ID: 1, Metadata: with(map[string]any{"type": "permission_request", "status": "deny"})}
		if err := f.controller().OnMessageUpdated(context.Background(), msg, entity.Task{ID: 9, WorkspaceID: 42}); err != nil {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestOnMessageUpdatedNeedsAUsableLink(t *testing.T) {
	msg := entity.Message{ID: 1, Metadata: map[string]any{
		"type": "permission_request", "status": "deny", "slack_channel_id": "C1", "slack_message_ts": "2.2",
	}}

	t.Run("no link", func(t *testing.T) {
		f := newFlowFixture(t)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, errNotFound)
		f.repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C1").Return(nil, nil)
		if err := f.controller().OnMessageUpdated(context.Background(), msg, entity.Task{ID: 9, WorkspaceID: 42}); err != nil {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("undecryptable token", func(t *testing.T) {
		f := newFlowFixture(t)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(undecryptableLink(42), nil)
		if err := f.controller().OnMessageUpdated(context.Background(), msg, entity.Task{ID: 9, WorkspaceID: 42}); err == nil {
			t.Fatal("expected a decryption error")
		}
	})
	t.Run("denied, and the update fails", func(t *testing.T) {
		f := newFlowFixture(t)
		f.slack.updateErr = errors.New("message_not_found")
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)
		if err := f.controller().OnMessageUpdated(context.Background(), msg, entity.Task{ID: 9, WorkspaceID: 42}); err == nil {
			t.Fatal("expected the update error")
		}
		if len(f.slack.updates) != 1 || !strings.Contains(f.slack.updates[0], "Denied by operator") {
			t.Errorf("updates = %v", f.slack.updates)
		}
	})
}

// A moved task leaves its Slack messages behind: the account's link on their
// channel changes them.
func TestOnMessageUpdatedOfAMovedTask(t *testing.T) {
	msg := entity.Message{ID: 1, Metadata: map[string]any{
		"type": "permission_request", "status": "cancelled", "slack_channel_id": "C-OLD", "slack_message_ts": "2.2",
	}}
	on := func(ws, user int64) model.SlackChannelLink {
		l := authorizedLink(t, ws)
		l.SlackChannelID = "C-OLD"
		return model.SlackChannelLink{SlackWorkspaceLink: l, UserID: user}
	}
	for name, tt := range map[string]struct {
		own     model.SlackWorkspaceLink
		ownErr  error
		links   []model.SlackChannelLink
		listErr error
		dropped int64 // the workspace whose link goes as Slack has no such channel
		updates int
	}{
		"to a workspace with no channel":      {ownErr: base.ErrNotFound, links: []model.SlackChannelLink{on(7, 8), on(41, 100)}, dropped: 41, updates: 1},
		"to a workspace with another channel": {own: authorizedLink(t, 42), links: []model.SlackChannelLink{on(41, 100)}, dropped: 41, updates: 1},
		"and the old channel is disconnected": {own: authorizedLink(t, 42), dropped: 42, updates: 1},
		"and only another account has a link": {ownErr: base.ErrNotFound, links: []model.SlackChannelLink{on(7, 8)}},
		"and the links cannot be read":        {ownErr: base.ErrNotFound, listErr: errors.New("no database")},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFlowFixture(t)
			f.slack.updateErr = errors.New("channel_not_found")
			f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(tt.own, tt.ownErr)
			f.repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C-OLD").Return(tt.links, tt.listErr)
			if tt.dropped != 0 {
				f.repo.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(nil, nil) // for the token to end
				f.repo.EXPECT().DeleteSlackWorkspaceLinkTo(gomock.Any(), tt.dropped, "C-OLD").Return(nil)
			}
			_ = f.controller().OnMessageUpdated(context.Background(), msg, entity.Task{ID: 9, WorkspaceID: 42, UserID: 100})
			if len(f.slack.updates) != tt.updates {
				t.Errorf("updates = %v", f.slack.updates)
			}
		})
	}
}

// ─── channel assignment ────────────────────────────────────────────────────────

func TestSetWorkspaceChannel(t *testing.T) {
	req := entity.SetWorkspaceSlackChannelRequest{WorkspaceID: 42, ChannelID: "C9", ChannelName: "ops", AutoCreated: false, UserID: "u"}

	t.Run("access check fails", func(t *testing.T) {
		f := newFlowFixture(t)
		down := errors.New("database unavailable")
		f.params.Crud = &accessCRUD{err: down}
		if err := f.controller().SetWorkspaceChannel(context.Background(), req); !errors.Is(err, down) {
			t.Fatalf("err = %v, want the failure as it came", err)
		}
	})
	t.Run("no access", func(t *testing.T) {
		f := newFlowFixture(t)
		f.params.Crud = &accessCRUD{ok: false}
		if err := f.controller().SetWorkspaceChannel(context.Background(), req); !errors.Is(err, entity.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})
	t.Run("not authorized yet", func(t *testing.T) {
		f := newFlowFixture(t)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, errNotFound)
		if err := f.controller().SetWorkspaceChannel(context.Background(), req); err == nil || !strings.Contains(err.Error(), "authorized first") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("assigned", func(t *testing.T) {
		f := newFlowFixture(t)
		link := authorizedLink(t, 42)
		link.AutoCreated = true
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(link, nil)
		// The channel alone: the token read is not written back.
		f.repo.EXPECT().ClaimSlackWorkspaceChannel(gomock.Any(), int64(42), "C9", "ops", false).Return(true, nil)
		if err := f.controller().SetWorkspaceChannel(context.Background(), req); err != nil {
			t.Fatalf("SetWorkspaceChannel: %v", err)
		}
	})
	t.Run("disconnected meanwhile", func(t *testing.T) {
		f := newFlowFixture(t)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)
		f.repo.EXPECT().ClaimSlackWorkspaceChannel(gomock.Any(), int64(42), "C9", "ops", false).Return(false, base.ErrNotFound)
		if err := f.controller().SetWorkspaceChannel(context.Background(), req); !errors.Is(err, entity.ErrSlackNotAuthorized) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestRemoveWorkspaceChannel(t *testing.T) {
	req := entity.RemoveWorkspaceSlackChannelRequest{WorkspaceID: 42, UserID: "u"}

	t.Run("no access", func(t *testing.T) {
		f := newFlowFixture(t)
		f.params.Crud = &accessCRUD{ok: false}
		if err := f.controller().RemoveWorkspaceChannel(context.Background(), req); !errors.Is(err, entity.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})
	t.Run("says goodbye in the channel, then unlinks", func(t *testing.T) {
		f := newFlowFixture(t)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)
		f.repo.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(nil, nil)
		f.repo.EXPECT().DeleteSlackWorkspaceLink(gomock.Any(), int64(42)).Return(nil)
		if err := f.controller().RemoveWorkspaceChannel(context.Background(), req); err != nil {
			t.Fatalf("RemoveWorkspaceChannel: %v", err)
		}
		if len(f.slack.posts) != 1 || !strings.Contains(f.slack.posts[0], "unlinked from this channel") {
			t.Errorf("posts = %v", f.slack.posts)
		}
	})
	t.Run("unlinks even when the goodbye fails", func(t *testing.T) {
		f := newFlowFixture(t)
		f.slack.postErr = errChannelNotFound
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)
		f.repo.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(nil, nil)
		f.repo.EXPECT().DeleteSlackWorkspaceLink(gomock.Any(), int64(42)).Return(nil)
		if err := f.controller().RemoveWorkspaceChannel(context.Background(), req); err != nil {
			t.Fatalf("RemoveWorkspaceChannel: %v", err)
		}
	})
	t.Run("unlinks without a goodbye when the token is unreadable", func(t *testing.T) {
		f := newFlowFixture(t)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(undecryptableLink(42), nil)
		f.repo.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(nil, nil)
		f.repo.EXPECT().DeleteSlackWorkspaceLink(gomock.Any(), int64(42)).Return(errors.New("database unavailable"))
		if err := f.controller().RemoveWorkspaceChannel(context.Background(), req); err == nil {
			t.Fatal("expected the delete error")
		}
		if len(f.slack.posts) != 0 {
			t.Errorf("posts = %v", f.slack.posts)
		}
	})
}

func TestGetWorkspaceSlackConfig(t *testing.T) {
	t.Run("slack disabled", func(t *testing.T) {
		f := newFlowFixture(t)
		f.slack.disabled = true
		cfg, err := f.controller().GetWorkspaceSlackConfig(context.Background(), 42, "u7")
		if err != nil || cfg.Enabled {
			t.Fatalf("cfg = %+v, err = %v; want disabled", cfg, err)
		}
	})
	t.Run("installed", func(t *testing.T) {
		f := newFlowFixture(t)
		link := authorizedLink(t, 42)
		link.AutoCreated = true
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(link, nil)
		cfg, err := f.controller().GetWorkspaceSlackConfig(context.Background(), 42, "u7")
		if err != nil {
			t.Fatalf("GetWorkspaceSlackConfig: %v", err)
		}
		if !cfg.Enabled || !cfg.Installed || cfg.ChannelID != "C1" || cfg.ChannelName != "agentrq-demo" || !cfg.AutoCreated || cfg.ClientID != "client-id" {
			t.Errorf("cfg = %+v", cfg)
		}
		// The state names who asked and the workspace.
		wantState := "state=slack.u7." + monoflake.ID(42).String()
		if !strings.HasPrefix(cfg.AuthURL, "https://slack.com/oauth/v2/authorize?client_id=client-id&") ||
			!strings.Contains(cfg.AuthURL, "redirect_uri=https%3A%2F%2Fapp.agentrq.com%2Fslack%2Foauth%2Fcallback") ||
			!strings.HasSuffix(cfg.AuthURL, wantState+"&team=T1") {
			t.Errorf("AuthURL = %q", cfg.AuthURL)
		}
	})
	t.Run("not installed", func(t *testing.T) {
		f := newFlowFixture(t)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{SlackChannelID: "C1"}, nil)
		cfg, err := f.controller().GetWorkspaceSlackConfig(context.Background(), 42, "u7")
		if err != nil {
			t.Fatalf("GetWorkspaceSlackConfig: %v", err)
		}
		if cfg.Installed || cfg.ChannelID != "" || cfg.AuthURL == "" {
			t.Errorf("cfg = %+v, want an install link and no channel", cfg)
		}
	})
	t.Run("state cannot be signed", func(t *testing.T) {
		f := newFlowFixture(t)
		f.params.TokenSvc = &failingStateTokenSvc{}
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, errNotFound)
		if _, err := f.controller().GetWorkspaceSlackConfig(context.Background(), 42, "u7"); err == nil {
			t.Fatal("expected an error")
		}
	})
}

// ─── ConnectWorkspace ──────────────────────────────────────────────────────────

func TestConnectWorkspaceFailures(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(f *flowFixture)
		wantErr string
	}{
		{"workspace gone", func(f *flowFixture) {
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{}, errNotFound)
		}, "workspace not found"},
		{"code refused", func(f *flowFixture) {
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: "Demo"}, nil)
			f.slack.exchangeErr = errors.New("invalid_code")
		}, "oauth exchange failed"},
		{"token cannot be encrypted", func(f *flowFixture) {
			f.params.TokenKey = "short"
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: "Demo"}, nil)
		}, "failed to encrypt token"},
		{"channel cannot be created", func(f *flowFixture) {
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: "Demo"}, nil)
			f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, errNotFound)
			f.slack.createErr = errors.New("restricted_action")
		}, "failed to auto-provision channel"},
		{"link cannot be saved", func(f *flowFixture) {
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: "Demo"}, nil)
			f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(teamLink(t, 42, "T1"), nil)
			f.repo.EXPECT().ReplaceSlackWorkspaceLink(gomock.Any(), gomock.Any(), gomock.Any()).Return(false, errors.New("database unavailable"))
		}, "failed to save workspace link"},
		{"the new channel cannot be claimed", func(f *flowFixture) {
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: "Demo"}, nil)
			f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, errNotFound)
			f.repo.EXPECT().ClaimSlackWorkspaceLink(gomock.Any(), gomock.Any()).Return(false, errors.New("database unavailable"))
		}, "failed to save workspace link: database unavailable"},
		{"both new channels are another account's", func(f *flowFixture) {
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: "Demo"}, nil)
			f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, errNotFound)
			f.repo.EXPECT().ClaimSlackWorkspaceLink(gomock.Any(), gomock.Any()).Return(false, nil).Times(2)
		}, entity.ErrSlackChannelTaken.Error()},
		{"the moved link's channel cannot be claimed", func(f *flowFixture) {
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: "Demo"}, nil)
			f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(teamLink(t, 42, "T0"), nil)
			f.repo.EXPECT().ReplaceSlackWorkspaceLink(gomock.Any(), gomock.Any(), gomock.Any()).Return(false, errors.New("database unavailable"))
		}, "failed to save workspace link: database unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFlowFixture(t)
			f.repo.EXPECT().RedeemOAuthCode(gomock.Any(), gomock.Any(), gomock.Any()).Return(true, nil).AnyTimes()
			tt.setup(f)
			err := f.controller().ConnectWorkspace(context.Background(), connect42)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestConnectWorkspaceProvisionsAChannelAndInvitesTheInstaller(t *testing.T) {
	for _, inviteErr := range []error{nil, errors.New("user_not_found")} {
		t.Run(fmt.Sprintf("invite error %v", inviteErr), func(t *testing.T) {
			f := newFlowFixture(t)
			f.spends()
			f.slack.createID = "C_NEW"
			f.slack.inviteErr = inviteErr
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: "Demo Space"}, nil)
			f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, errNotFound)

			var saved model.SlackWorkspaceLink
			f.repo.EXPECT().ClaimSlackWorkspaceLink(gomock.Any(), gomock.Any()).
				DoAndReturn(func(_ context.Context, l model.SlackWorkspaceLink) (bool, error) { saved = l; return true, nil })

			if err := f.controller().ConnectWorkspace(context.Background(), connect42); err != nil {
				t.Fatalf("ConnectWorkspace: %v", err)
			}

			channel := slacksvc.BuildChannelNameFromWorkspace("Demo Space", 42)
			if len(f.slack.creates) != 1 || f.slack.creates[0] != "xoxb-installed "+channel {
				t.Errorf("creates = %v, want %q with the plain installed token", f.slack.creates, channel)
			}
			if len(f.slack.invites) != 1 || f.slack.invites[0] != "C_NEW U_INSTALLER" {
				t.Errorf("invites = %v", f.slack.invites)
			}
			if saved.WorkspaceID != 42 || saved.SlackChannelID != "C_NEW" || saved.SlackChannelName != channel ||
				!saved.AutoCreated || saved.TeamID != "T1" || saved.EnterpriseID == nil || *saved.EnterpriseID != "E1" || saved.BotUserID != "B1" {
				t.Errorf("saved = %+v", saved)
			}
			token, err := security.Decrypt(saved.AccessToken, tokenKey32, saved.TokenNonce)
			if err != nil || token != "xoxb-installed" {
				t.Errorf("saved token decrypts to %q, %v", token, err)
			}
		})
	}
}

type noInstallerSlack struct{ *fakeSlack }

func (s noInstallerSlack) ExchangeCode(ctx context.Context, code, redirectURI string) (slacksvc.Installation, error) {
	return slacksvc.Installation{Token: "xoxb-installed", TeamID: "T1", BotUserID: "B1"}, nil
}

func TestConnectWorkspaceInvitesNobodyWithoutAnInstaller(t *testing.T) {
	f := newFlowFixture(t)
	f.spends()
	f.slack.createID = "C_NEW"
	f.params.SlackSvc = noInstallerSlack{f.slack}
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: "Demo"}, nil)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, errNotFound)
	f.repo.EXPECT().ClaimSlackWorkspaceLink(gomock.Any(), gomock.Any()).Return(true, nil)

	if err := f.controller().ConnectWorkspace(context.Background(), connect42); err != nil {
		t.Fatalf("ConnectWorkspace: %v", err)
	}
	if len(f.slack.invites) != 0 {
		t.Errorf("invites = %v", f.slack.invites)
	}
}

func TestConnectWorkspaceKeepsAnAssignedChannel(t *testing.T) {
	f := newFlowFixture(t)
	f.spends()
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: "Demo"}, nil)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(teamLink(t, 42, "T1"), nil)
	var saved model.SlackWorkspaceLink
	f.repo.EXPECT().ReplaceSlackWorkspaceLink(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, l, _ model.SlackWorkspaceLink) (bool, error) { saved = l; return true, nil })

	if err := f.controller().ConnectWorkspace(context.Background(), connect42); err != nil {
		t.Fatalf("ConnectWorkspace: %v", err)
	}
	if len(f.slack.creates) != 0 || saved.SlackChannelID != "C1" || saved.BotUserID != "B1" {
		t.Errorf("creates = %v, saved = %+v; want the existing channel kept", f.slack.creates, saved)
	}
}

// ─── HandleSlackEvent ──────────────────────────────────────────────────────────

func mention(text, threadTS string, files ...SlackFile) SlackEventPayload {
	var p SlackEventPayload
	p.IsExtSharedChannel = new(false) // an ordinary channel, which Slack says of every event
	p.TeamID = "T1"
	p.Event.Type = "app_mention"
	p.Event.Channel = "C1"
	p.Event.ThreadTS = threadTS
	p.Event.User = "U_USER"
	p.Event.Text = text
	p.Event.Files = files
	return p
}

func TestHandleSlackEventIgnoresWhatIsNotAThreadMention(t *testing.T) {
	f := newFlowFixture(t)
	var other SlackEventPayload
	other.Event.Type = "message"
	if err := f.controller().HandleSlackEvent(context.Background(), other); err != nil {
		t.Fatalf("err = %v", err)
	}
	if err := f.controller().HandleSlackEvent(context.Background(), mention("hi", "")); err != nil {
		t.Fatalf("err = %v", err)
	}

	f.repo.EXPECT().GetSlackTaskThreadByChannel(gomock.Any(), "C1", "1.1").Return(model.SlackTaskThread{}, errNotFound)
	if err := f.controller().HandleSlackEvent(context.Background(), mention("hi", "1.1")); err != nil {
		t.Fatalf("err = %v", err)
	}
}

func (f *flowFixture) expectMentionThread(link model.SlackWorkspaceLink, linkErr error) {
	f.repo.EXPECT().GetSlackTaskThreadByChannel(gomock.Any(), "C1", "1.1").Return(model.SlackTaskThread{TaskID: 9, WorkspaceID: 42, SlackChannelID: "C1"}, nil)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(link, linkErr)
}

func TestHandleSlackEventIgnoresAnEmptyMention(t *testing.T) {
	f := newFlowFixture(t)
	link := authorizedLink(t, 42)
	link.BotUserID = "B_BOT"
	f.expectMentionThread(link, nil)
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
	if err := f.controller().HandleSlackEvent(context.Background(), mention("  <@B_BOT>  ", "1.1")); err != nil {
		t.Fatalf("err = %v", err)
	}
}

func TestHandleSlackEventRepliesWithoutAttachmentsItCannotFetch(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.fileErrs = map[string]error{"https://files.slack.com/gone": errors.New("status 404")}
	var got entity.ReplyToTaskRequest
	f.crud.replyToTaskFunc = func(ctx context.Context, req entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
		got = req
		expectSlackClient(t, ctx, 100)
		return &entity.ReplyToTaskResponse{}, nil
	}
	f.expectMentionThread(authorizedLink(t, 42), nil)
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)

	err := f.controller().HandleSlackEvent(context.Background(), mention("see files", "1.1",
		SlackFile{ID: "F0", Name: "inline.txt"}, // no download URL
		SlackFile{ID: "F1", Name: "gone.txt", URLPrivateDownload: "https://files.slack.com/gone"},
	))
	if err != nil {
		t.Fatalf("HandleSlackEvent: %v", err)
	}
	const said = "see files\n[File not downloaded: \"inline.txt\" could not be downloaded]" +
		"\n[File not downloaded: \"gone.txt\" could not be downloaded]"
	if got.Text != said || len(got.Attachments) != 0 || got.SlackUser != "U_USER" || got.UserID != monoflake.ID(100).String() {
		t.Errorf("reply = %+v", got)
	}
	want := "[Reply to task " + monoflake.ID(9).String() + "] " + said
	if f.mcp.pushed != want {
		t.Errorf("pushed %q, want %q", f.mcp.pushed, want)
	}
}

// A thread reply that reopened a completed task tells the agent so, last.
func TestHandleSlackEventTellsTheAgentItReopenedTheTask(t *testing.T) {
	f := newFlowFixture(t)
	f.crud.replyToTaskFunc = func(ctx context.Context, req entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
		return &entity.ReplyToTaskResponse{Reopened: true}, nil
	}
	f.expectMentionThread(authorizedLink(t, 42), nil)
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)

	if err := f.controller().HandleSlackEvent(context.Background(), mention("merge on green ci", "1.1")); err != nil {
		t.Fatalf("HandleSlackEvent: %v", err)
	}
	want := "[Reply to task " + monoflake.ID(9).String() + "] merge on green ci\nThis reply reopened the task (now ongoing); mark it completed again when done."
	if f.mcp.pushed != want {
		t.Errorf("pushed %q, want %q", f.mcp.pushed, want)
	}
}

// A reply whose task moves as it comes in is posted where the task went, and
// one whose task is gone is tried no further.
func TestHandleSlackEventFollowsATaskThatMoves(t *testing.T) {
	down := errors.New("down")
	for name, tc := range map[string]struct {
		threads []model.SlackTaskThread // as read again
		readErr error
		want    error
	}{
		"written a moment later": {threads: []model.SlackTaskThread{{TaskID: 9, WorkspaceID: 42}, {TaskID: 9, WorkspaceID: 43, SlackChannelID: "C1"}}},
		"gone":                   {threads: slices.Repeat([]model.SlackTaskThread{{TaskID: 9, WorkspaceID: 42}}, movedLooks), want: base.ErrNotFound},
		"not read":               {threads: make([]model.SlackTaskThread, 1), readErr: down, want: base.ErrNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFlowFixture(t)
			f.crud.replyToTaskFunc = func(_ context.Context, req entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
				if req.WorkspaceID == 42 {
					return nil, base.ErrNotFound
				}
				return &entity.ReplyToTaskResponse{Task: entity.Task{ID: 9, WorkspaceID: req.WorkspaceID}}, nil
			}
			f.expectMentionThread(authorizedLink(t, 42), nil)
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
			for _, th := range tc.threads {
				f.repo.EXPECT().GetSlackTaskThreadByChannel(gomock.Any(), "C1", "1.1").Return(th, tc.readErr)
			}
			if err := f.controller().HandleSlackEvent(context.Background(), mention("go on", "1.1")); !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
			if pushed := f.mcp.pushed != ""; pushed != (tc.want == nil) {
				t.Errorf("pushed %q", f.mcp.pushed)
			}
		})
	}
}

// takesTasks is a fork for every task, or for none.
type takesTasks bool

func (takesTasks) Arriving(int64) func() { return func() {} }

func (f takesTasks) Take(_ context.Context, _ string, t entity.Task, _ bool) (entity.Task, bool) {
	return t, bool(f)
}

// A reply that goes with its task to a fork is not pushed to the busy agent,
// whether it resumed the task or came right after the one that did.
func TestHandleSlackEventLeavesAForkedTaskToItsFork(t *testing.T) {
	for i, taken := range []bool{true, false, true, false} {
		f := newFlowFixture(t)
		f.crud.replyToTaskFunc = func(context.Context, entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
			return &entity.ReplyToTaskResponse{Resumed: i < 2}, nil
		}
		f.expectMentionThread(authorizedLink(t, 42), nil)
		f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
		c := f.controller()
		c.taskForks = takesTasks(taken)
		if err := c.HandleSlackEvent(context.Background(), mention("go on", "1.1")); err != nil {
			t.Fatal(err)
		}
		if pushed := f.mcp.pushed != ""; pushed == taken {
			t.Errorf("taken %v, pushed %q", taken, f.mcp.pushed)
		}
	}
}

func TestHandleSlackEventTellsTheAgentAboutTheFilesItSaved(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.files = map[string]string{"https://files.slack.com/shot": "png"}
	ids := mock_idgen.NewMockService(gomock.NewController(t))
	ids.EXPECT().NextID().Return(int64(62))
	store, err := storage.NewNestedPublic(t.TempDir(), "https://agentrq.example/storage/artifacts")
	if err != nil {
		t.Fatal(err)
	}
	// Saves the files as the real ReplyToTask does.
	f.crud.replyToTaskFunc = func(ctx context.Context, req entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
		return &entity.ReplyToTaskResponse{}, crudctrl.SaveAttachments(store, ids, req.WorkspaceID, req.TaskID, req.Attachments)
	}
	f.expectMentionThread(authorizedLink(t, 42), nil)
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)

	err = f.controller().HandleSlackEvent(context.Background(), mention("see the shot", "1.1",
		SlackFile{ID: "F1", Name: "shot.png", MimeType: "image/png", URLPrivateDownload: "https://files.slack.com/shot"}))
	if err != nil {
		t.Fatalf("HandleSlackEvent: %v", err)
	}
	id := monoflake.ID(62).String()
	want := "[Reply to task " + monoflake.ID(9).String() + "] see the shot\nAttachments:\n  - id=" + id + " name=shot.png type=image/png"
	if f.mcp.pushed != want {
		t.Errorf("pushed %q, want %q", f.mcp.pushed, want)
	}
	if len(f.mcp.notified) != 1 || f.mcp.notified[0].ID != id {
		t.Errorf("attachments handed over = %+v", f.mcp.notified)
	}
}

// The words of a message arrive when its files cannot be stored, and say so.
func TestHandleSlackEventKeepsTheWordsOfFilesNotStored(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.files = map[string]string{"https://files.slack.com/shot": "png"}
	var got []entity.ReplyToTaskRequest
	f.crud.replyToTaskFunc = func(ctx context.Context, req entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
		if got = append(got, req); len(req.Attachments) > 0 {
			return nil, entity.ErrAttachmentNotStored
		}
		return &entity.ReplyToTaskResponse{}, nil
	}
	f.expectMentionThread(authorizedLink(t, 42), nil)
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)

	err := f.controller().HandleSlackEvent(context.Background(), mention("see the shot", "1.1",
		SlackFile{ID: "F1", Name: "shot.png", MimeType: "image/png", URLPrivateDownload: "https://files.slack.com/shot"}))
	if err != nil {
		t.Fatalf("HandleSlackEvent: %v", err)
	}
	want := "see the shot\n[The files of this message could not be stored]"
	if len(got) != 2 || got[1].Text != want || !strings.HasSuffix(f.mcp.pushed, want) || len(f.mcp.notified) != 0 {
		t.Errorf("sent %+v, pushed %q with %v", got, f.mcp.pushed, f.mcp.notified)
	}
}

func TestHandleSlackEventSkipsDownloadsWithAnUndecryptableToken(t *testing.T) {
	f := newFlowFixture(t)
	f.params.MCPManager = nil
	var got entity.ReplyToTaskRequest
	f.crud.replyToTaskFunc = func(ctx context.Context, req entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
		got = req
		return &entity.ReplyToTaskResponse{}, nil
	}
	link := undecryptableLink(42)
	link.BotUserID = "B_BOT"
	f.expectMentionThread(link, nil)
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)

	err := f.controller().HandleSlackEvent(context.Background(), mention("<@B_BOT> hello", "1.1",
		SlackFile{ID: "F1", Name: "a.txt", URLPrivateDownload: "http://127.0.0.1:1/never"}))
	if err != nil {
		t.Fatalf("HandleSlackEvent: %v", err)
	}
	if got.Text != "hello\n[File not downloaded: \"a.txt\" could not be downloaded]" || len(got.Attachments) != 0 {
		t.Errorf("reply = %+v", got)
	}
}

func TestHandleSlackEventFailures(t *testing.T) {
	t.Run("workspace gone", func(t *testing.T) {
		f := newFlowFixture(t)
		f.repo.EXPECT().GetSlackTaskThreadByChannel(gomock.Any(), "C1", "1.1").Return(model.SlackTaskThread{TaskID: 9, WorkspaceID: 42, SlackChannelID: "C1"}, nil)
		f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{}, errNotFound)
		if err := f.controller().HandleSlackEvent(context.Background(), mention("hi", "1.1")); err == nil {
			t.Fatal("expected an error")
		}
	})
	t.Run("reply refused", func(t *testing.T) {
		f := newFlowFixture(t)
		f.crud.replyToTaskFunc = func(ctx context.Context, req entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
			return nil, errors.New("task is completed")
		}
		f.expectMentionThread(model.SlackWorkspaceLink{}, nil)
		f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
		if err := f.controller().HandleSlackEvent(context.Background(), mention("hi", "1.1")); err == nil || !strings.Contains(err.Error(), "task is completed") {
			t.Fatalf("err = %v", err)
		}
		if f.mcp.pushed != "" {
			t.Errorf("the agent was notified of a refused reply: %q", f.mcp.pushed)
		}
	})
}

// ─── HandleSlashCommand ────────────────────────────────────────────────────────

func (f *flowFixture) expectSlashWorkspace() {
	f.repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C1").Return([]model.SlackChannelLink{{SlackWorkspaceLink: model.SlackWorkspaceLink{WorkspaceID: 42, TeamID: "T1"}}}, nil)
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
}

func TestHandleSlashCommandRefusesAnEmptyDescription(t *testing.T) {
	f := newFlowFixture(t)
	f.repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C1").Return([]model.SlackChannelLink{{SlackWorkspaceLink: model.SlackWorkspaceLink{WorkspaceID: 42, TeamID: "T1"}}}, nil)
	msg, ephemeral, err := f.controller().HandleSlashCommand(context.Background(), SlackCommand{ChannelID: "C1", TeamID: "T1", Text: "   "})
	if err != nil || !ephemeral || !strings.Contains(msg, "cannot be empty") {
		t.Fatalf("got (%q, %v, %v)", msg, ephemeral, err)
	}
}

func TestHandleSlashCommandReportsACreateFailure(t *testing.T) {
	for name, tt := range map[string]struct {
		err  error
		want string
	}{
		"the server's own": {errDatabase, taskNotCreated},
		"a refusal":        {entity.ErrRateLimited, "⚠️ Failed to create task: rate limit exceeded"},
		"an add-on's": {&addon.Refusal{Status: http.StatusForbidden, Message: "Ask an owner."},
			"⚠️ Failed to create task: Ask an owner."},
	} {
		t.Run(name, func(t *testing.T) { testCreateFailure(t, tt.err, tt.want) })
	}
}

// errDatabase is an error of the server's own, which no channel may show.
var errDatabase = errors.New("could not read a verdict's task: SQL logic error: no such table: tasks")

func testCreateFailure(t *testing.T, createErr error, want string) {
	f := newFlowFixture(t)
	f.expectSlashWorkspace()
	f.crud.createTaskFunc = func(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
		return nil, createErr
	}
	msg, ephemeral, err := f.controller().HandleSlashCommand(context.Background(), SlackCommand{ChannelID: "C1", TeamID: "T1", Text: "do it"})
	if !errors.Is(err, createErr) || !ephemeral || msg != want {
		t.Fatalf("got (%q, %v, %v), want %q", msg, ephemeral, err, want)
	}
}

func TestHandleSlashCommandKeepsAnUnclosedQuoteAsText(t *testing.T) {
	f := newFlowFixture(t)
	var got entity.CreateTaskRequest
	f.crud.createTaskFunc = func(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
		got = req
		return &entity.CreateTaskResponse{}, nil
	}
	for _, text := range []string{`"no closing quote`, `"only a title"`} {
		f.expectSlashWorkspace()
		f.repo.EXPECT().ListTasks(gomock.Any(), gomock.Any(), int64(100)).Return(nil, nil).Times(2)
		if _, _, err := f.controller().HandleSlashCommand(context.Background(), SlackCommand{ChannelID: "C1", TeamID: "T1", Text: text}); err != nil {
			t.Fatalf("HandleSlashCommand: %v", err)
		}
		if got.Task.Title != text || got.Task.Body != text {
			t.Errorf("%s: title %q body %q, want the text as both", text, got.Task.Title, got.Task.Body)
		}
	}
}

func TestHandleSlashCommandCutsALongTitleByCharacters(t *testing.T) {
	ascii := strings.Repeat("a", 59)
	tests := map[string]string{
		ascii + "é":   ascii + "é",
		ascii + "é🙂x": ascii + "é...",
		ascii + "🙂🙂":  ascii + "🙂...",
	}
	for text, want := range tests {
		t.Run(text[59:], func(t *testing.T) {
			f := newFlowFixture(t)
			f.expectSlashWorkspace()
			f.repo.EXPECT().ListTasks(gomock.Any(), gomock.Any(), int64(100)).Return(nil, nil).Times(2)
			var got entity.CreateTaskRequest
			f.crud.createTaskFunc = func(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
				got = req
				return &entity.CreateTaskResponse{}, nil
			}
			if _, _, err := f.controller().HandleSlashCommand(context.Background(), SlackCommand{ChannelID: "C1", TeamID: "T1", Text: text}); err != nil {
				t.Fatalf("HandleSlashCommand: %v", err)
			}
			if got.Task.Title != want || !utf8.ValidString(got.Task.Title) {
				t.Errorf("title %q, want %q", got.Task.Title, want)
			}
			if got.Task.Body != text {
				t.Errorf("body %q, want the whole text", got.Task.Body)
			}
		})
	}
}

func TestHandleSlashCommandHoldsTheAgentWhileItIsBusy(t *testing.T) {
	// The new task is 7; a listed task 7 is the new one itself.
	const newID = int64(7)
	// Each is asked for by its status: a list of every task holds only the
	// newest 100.
	ongoingFilter := base.TaskFilter{WorkspaceID: 42, Status: []string{"ongoing"}, Limit: 2}
	waitingFilter := base.TaskFilter{WorkspaceID: 42, Status: []string{"notstarted"}, Assignee: "agent", Limit: 2}
	tests := []struct {
		name             string
		ongoing, waiting []model.Task
		listErr          error
		wantNotify       bool
	}{
		{"another task is ongoing", []model.Task{{ID: 8, Status: "ongoing"}}, nil, nil, false},
		{"another agent task is waiting", nil, []model.Task{{ID: newID}, {ID: 8}}, nil, false},
		{"only the new task", nil, []model.Task{{ID: newID}}, nil, true},
		{"tasks cannot be listed", nil, nil, errors.New("database unavailable"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFlowFixture(t)
			f.expectSlashWorkspace()
			f.repo.EXPECT().ListTasks(gomock.Any(), ongoingFilter, int64(100)).Return(tt.ongoing, tt.listErr)
			f.repo.EXPECT().ListTasks(gomock.Any(), waitingFilter, int64(100)).Return(tt.waiting, tt.listErr).MaxTimes(1)
			f.crud.createTaskFunc = func(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
				if entity.GetOrigin(ctx) != entity.OriginSlack {
					t.Errorf("origin = %v, want slack", entity.GetOrigin(ctx))
				}
				expectSlackClient(t, ctx, 100)
				return &entity.CreateTaskResponse{Task: entity.Task{ID: newID, Body: req.Task.Body, Attachments: []entity.Attachment{
					{ID: "A1", Filename: "spec.md", MimeType: "text/markdown"},
					{Filename: "unsaved.txt"},
				}}}, nil
			}

			msg, ephemeral, err := f.controller().HandleSlashCommand(context.Background(), SlackCommand{ChannelID: "C1", TeamID: "T1", Text: "ship it"})
			if err != nil || ephemeral || !strings.Contains(msg, "ship it") {
				t.Fatalf("got (%q, %v, %v)", msg, ephemeral, err)
			}
			if !tt.wantNotify {
				if f.mcp.pushed != "" {
					t.Errorf("pushed %q while the agent is busy", f.mcp.pushed)
				}
				return
			}
			want := "[Task " + monoflake.ID(newID).String() + "]" + taskinstruction.Start(monoflake.ID(newID).String()) + "\nship it\nAttachments:\n  - id=A1 name=spec.md type=text/markdown"
			if f.mcp.pushed != want {
				t.Errorf("pushed %q, want %q", f.mcp.pushed, want)
			}
			if len(f.mcp.notified) != 2 {
				t.Errorf("attachments handed over = %d, want 2", len(f.mcp.notified))
			}
		})
	}
}

// ─── HandleTaskApproval ────────────────────────────────────────────────────────

func approvalAction(ws, task int64, verb string) SlackBlockAction {
	return SlackBlockAction{
		ActionID:  "task_respond:" + monoflake.ID(ws).String() + ":" + monoflake.ID(task).String() + ":" + verb,
		ChannelID: "C1",
		MessageTS: "5.5",
		UserID:    "U_REVIEWER",
		UserTeam:  "T1",
		Teams:     []string{"T1"},
	}
}

func TestHandleTaskApprovalRejectsAnActionWithoutIDs(t *testing.T) {
	f := newFlowFixture(t)
	err := f.controller().HandleTaskApproval(context.Background(), SlackBlockAction{ActionID: "task_respond:::allow"})
	if err == nil || !strings.Contains(err.Error(), "invalid IDs") {
		t.Fatalf("err = %v", err)
	}
}

func TestHandleTaskApprovalNeedsUsableCredentials(t *testing.T) {
	tests := []struct {
		name    string
		link    model.SlackWorkspaceLink
		linkErr error
		wantErr string
	}{
		{"no link", model.SlackWorkspaceLink{}, errNotFound, "slack workspace credentials not found: not found"},
		{"link without a token", model.SlackWorkspaceLink{WorkspaceID: 42, SlackChannelID: "C1"}, nil, "slack workspace credentials not found: the link has no bot token"},
		{"undecryptable token", undecryptableLink(42), nil, "slack decryption failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFlowFixture(t)
			f.crud.respondToTaskFunc = func(ctx context.Context, req entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error) {
				t.Error("the approval was applied without usable credentials")
				return nil, nil
			}
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{UserID: 100}, nil)
			f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(tt.link, tt.linkErr)
			action := approvalAction(42, 9, "allow")
			action.ResponseURL = "https://hooks.slack.com/actions/x"
			err := f.controller().HandleTaskApproval(context.Background(), action)
			if err == nil || !strings.HasPrefix(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
			// The presser is told, as the message cannot be changed.
			want := []string{action.ResponseURL + "  " + answerNotSaved}
			if !slices.Equal(f.slack.responds, want) {
				t.Errorf("responds = %q, want %q", f.slack.responds, want)
			}
		})
	}
}

// A refusal that may pass keeps the buttons, for the next press.
func TestHandleTaskApprovalKeepsTheButtonsOfATemporaryRefusal(t *testing.T) {
	for _, refusal := range []error{entity.ErrAnotherTaskOngoing, entity.ErrRateLimited, entity.ErrWorkspaceArchived, &addon.Refusal{Status: 403, Message: "not for you"}} {
		t.Run(refusal.Error(), func(t *testing.T) {
			f := newFlowFixture(t)
			f.crud.respondToTaskFunc = func(context.Context, entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error) {
				return nil, fmt.Errorf("task 9: %w", refusal)
			}
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{UserID: 100}, nil)
			f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)

			err := f.controller().HandleTaskApproval(context.Background(), approvalAction(42, 9, "allow"))
			if !errors.Is(err, refusal) {
				t.Fatalf("err = %v, want the respond error", err)
			}
			if want := []string{"C1/5.5 ⚠️ Action failed: " + refusal.Error()}; !slices.Equal(f.slack.replies, want) || len(f.slack.updates) != 0 {
				t.Errorf("replies = %q, updates = %q; want %q under the buttons", f.slack.replies, f.slack.updates, want)
			}
		})
	}
}

// A task that is closed or gone takes no press: the buttons go, and the message
// says why.
func TestHandleTaskApprovalRemovesTheButtonsOfATaskThatIsClosedOrGone(t *testing.T) {
	for want, refusal := range map[string]error{
		"⚠️ This task is already rejected, so nothing was changed. To work on it again, reopen it in AgentRQ.":  &entity.TaskClosedError{Status: "rejected"},
		"⚠️ This task is already completed, so nothing was changed. To work on it again, reopen it in AgentRQ.": &entity.TaskClosedError{Status: "completed"},
		taskGone: entity.ErrNotFound,
	} {
		t.Run(want, func(t *testing.T) {
			f := newFlowFixture(t)
			f.crud.respondToTaskFunc = func(context.Context, entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error) {
				return nil, refusal
			}
			f.slack.updateErr = errChannelNotFound
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{UserID: 100}, nil)
			f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)
			f.repo.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(nil, nil)
			f.repo.EXPECT().DeleteSlackWorkspaceLinkTo(gomock.Any(), int64(42), "C1").Return(nil)

			err := f.controller().HandleTaskApproval(context.Background(), approvalAction(42, 9, "allow"))
			if !errors.Is(err, refusal) {
				t.Fatalf("err = %v, want the respond error", err)
			}
			if !slices.Equal(f.slack.updates, []string{"C1/5.5 " + want}) || len(f.slack.replies) != 0 {
				t.Errorf("updates = %q, replies = %q; want %q in place of the buttons", f.slack.updates, f.slack.replies, want)
			}
		})
	}
}

// A press whose workspace cannot be read is answered through its own URL; one
// that fails is only logged.
func TestAPressNothingCanBeReadForIsAnswered(t *testing.T) {
	ws, task := monoflake.ID(42).String(), monoflake.ID(9).String()
	for name, press := range map[string]func(*controller, SlackBlockAction) error{
		"task_respond:" + ws + ":" + task + ":allow": func(c *controller, a SlackBlockAction) error {
			return c.HandleTaskApproval(context.Background(), a)
		},
		"task_permission:" + ws + ":" + task + ":R1:allow": func(c *controller, a SlackBlockAction) error {
			return c.HandleMCPPermission(context.Background(), a)
		},
	} {
		for _, failed := range []error{nil, errDatabase} {
			f := newFlowFixture(t)
			f.slack.respondErr = failed
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{}, errDatabase)
			err := press(f.controller(), SlackBlockAction{ActionID: name, ChannelID: "C1", ThreadTS: "1.1", ResponseURL: "https://hooks.slack.com/actions/x"})
			if !errors.Is(err, errDatabase) {
				t.Fatalf("%s: err = %v", name, err)
			}
			if want := []string{"https://hooks.slack.com/actions/x 1.1 " + answerNotSaved}; !slices.Equal(f.slack.responds, want) {
				t.Errorf("%s: responds = %q, want %q", name, f.slack.responds, want)
			}
		}
	}
}

// The server's own error stays off the channel, and the card keeps its buttons.
func TestHandleTaskApprovalHidesTheServersOwnError(t *testing.T) {
	f := newFlowFixture(t)
	f.crud.respondToTaskFunc = func(ctx context.Context, req entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error) {
		return nil, errDatabase
	}
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{UserID: 100}, nil)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)

	err := f.controller().HandleTaskApproval(context.Background(), approvalAction(42, 9, "allow"))
	if !errors.Is(err, errDatabase) {
		t.Fatalf("err = %v, want the respond error, for the log", err)
	}
	if len(f.slack.updates) != 0 {
		t.Errorf("updates = %q, want the buttons left", f.slack.updates)
	}
	if len(f.slack.replies) != 1 || !strings.HasSuffix(f.slack.replies[0], answerNotSaved) || strings.Contains(f.slack.replies[0], "SQL") {
		t.Errorf("replies = %q, want %q", f.slack.replies, answerNotSaved)
	}
}

func TestHandleTaskApprovalLabelsTheOutcome(t *testing.T) {
	tests := map[string]string{
		"allow_all": "🚀 Approved (Allow All Commands) by <@U_REVIEWER>",
		"reject":    "❌ Rejected by <@U_REVIEWER>",
		"snooze":    "✅ Done by <@U_REVIEWER>",
	}
	for verb, want := range tests {
		t.Run(verb, func(t *testing.T) {
			f := newFlowFixture(t)
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{UserID: 100}, nil)
			f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)
			if err := f.controller().HandleTaskApproval(context.Background(), approvalAction(42, 9, verb)); err != nil {
				t.Fatalf("HandleTaskApproval: %v", err)
			}
			if len(f.slack.updates) != 1 || f.slack.updates[0] != "C1/5.5 "+want {
				t.Errorf("updates = %v, want %q", f.slack.updates, want)
			}
		})
	}
}

// ─── HandleMCPPermission ───────────────────────────────────────────────────────

func permissionAction(ws int64, behavior string) SlackBlockAction {
	return SlackBlockAction{
		ActionID:  "task_permission:" + monoflake.ID(ws).String() + ":" + monoflake.ID(9).String() + ":R1:" + behavior,
		ChannelID: "C1",
		MessageTS: "5.5",
		UserID:    "U_REVIEWER",
		UserName:  "ada",
		UserTeam:  "T1",
		Teams:     []string{"T1"},
		BlockID:   slacksvc.InputShown,
	}
}

// A message of before v0.33 showed the agent's words alone. Its Allow is not
// taken: what will run is shown first. Its Deny is.
func TestAnAllowIsTakenOnlyFromAMessageThatShowedTheInput(t *testing.T) {
	button := "task_permission:" + monoflake.ID(42).String() + ":" + monoflake.ID(9).String() + ":" + monoflake.ID(5).String()
	card := func(more map[string]any) *map[string]any {
		m := map[string]any{"type": "permission_request", "status": "pending", "toolName": "Bash", "inputPreview": `{"command":"ls"}`, "slack_message_ts": "5.5"}
		maps.Copy(m, more)
		return &m
	}
	for name, tt := range map[string]struct {
		card    *map[string]any
		want    []string // of the message, in order
		without string
	}{
		"short":             {card(nil), []string{"| ls |", button + ":allow", button + ":deny", askAgain}, "open_in"},
		"too long":          {card(map[string]any{"inputPreview": `{"command":"` + strings.Repeat("x", 3000) + `"}`}), []string{"more characters", button + ":deny", "open_in", askAgain}, ":allow"},
		"nothing sent":      {card(map[string]any{"inputPreview": "{}"}), []string{"did not send", button + ":deny", "open_in", askAgain}, ":allow"},
		"answered meantime": {card(map[string]any{"status": "deny"}), []string{"| ls |", "❌ Denied by operator"}, "task_permission"},
		"not found":         {nil, nil, ""},
	} {
		for _, value := range []string{slacksvc.PermissionButtonOfCard, "allow"} { // of v0.32, and of before
			t.Run(name+" "+value, func(t *testing.T) {
				f := newFlowFixture(t)
				f.expectPermissionLookups(t)
				var thread []model.Message
				if tt.card != nil {
					thread = []model.Message{{ID: 5, Metadata: metaJSON(*tt.card)}}
				}
				f.repo.EXPECT().ListMessages(gomock.Any(), int64(9)).Return(thread, nil)
				c, sent := f.controller(), &mockMCP{}
				c.mcp = sent
				action := permissionAction(42, "allow")
				action.Value, action.BlockID = value, "x1Y"
				if err := c.HandleMCPPermission(context.Background(), action); err != nil {
					t.Fatal(err)
				}
				if sent.capturedVerdict != nil {
					t.Fatalf("sent %+v", sent.capturedVerdict)
				}
				if tt.card == nil {
					if len(f.slack.updates) != 0 || len(f.slack.replies) != 1 || !strings.Contains(f.slack.replies[0], "/tasks/"+monoflake.ID(9).String()) {
						t.Errorf("updates = %q, replies = %q, want a link to the task under the message", f.slack.updates, f.slack.replies)
					}
					return
				}
				if len(f.slack.updates) != 1 || strings.Contains(f.slack.updates[0], tt.without) {
					t.Fatalf("updates = %q, want one without %q", f.slack.updates, tt.without)
				}
				rest := f.slack.updates[0]
				for _, part := range tt.want {
					_, after, found := strings.Cut(rest, part)
					if !found {
						t.Fatalf("%q is not there, or not in its place: %q", part, f.slack.updates[0])
					}
					rest = after
				}
			})
		}
	}
	t.Run("deny", func(t *testing.T) {
		f := newFlowFixture(t)
		f.expectPermissionLookups(t)
		f.repo.EXPECT().ListMessages(gomock.Any(), int64(9)).Return(nil, nil)
		c, sent := f.controller(), &mockMCP{}
		c.mcp = sent
		action := permissionAction(42, "deny")
		action.BlockID = ""
		if err := c.HandleMCPPermission(context.Background(), action); err != nil || sent.capturedVerdict == nil {
			t.Fatalf("err = %v, sent %v", err, sent.capturedVerdict)
		}
	})
}

func TestHandleMCPPermissionEarlyFailures(t *testing.T) {
	tests := []struct {
		name    string
		action  SlackBlockAction
		setup   func(f *flowFixture)
		wantErr string
	}{
		{"no workspace", SlackBlockAction{ActionID: "task_permission::T:R1:allow"}, nil, "invalid workspaceID"},
		{"workspace gone", permissionAction(42, "allow"), func(f *flowFixture) {
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{}, errNotFound)
		}, "workspace not found"},
		{"no link", permissionAction(42, "allow"), func(f *flowFixture) {
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{UserID: 100}, nil)
			f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, errNotFound)
		}, "credentials not found"},
		{"link without a token", permissionAction(42, "allow"), func(f *flowFixture) {
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{UserID: 100}, nil)
			f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{WorkspaceID: 42}, nil)
		}, "slack workspace credentials not found: the link has no bot token"},
		{"undecryptable token", permissionAction(42, "allow"), func(f *flowFixture) {
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{UserID: 100}, nil)
			f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(undecryptableLink(42), nil)
		}, "decryption failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFlowFixture(t)
			if tt.setup != nil {
				tt.setup(f)
			}
			err := f.controller().HandleMCPPermission(context.Background(), tt.action)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func (f *flowFixture) expectPermissionLookups(t *testing.T) {
	t.Helper()
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{UserID: 100}, nil)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)
}

// mergesCard is MergeMessageMetadata over the stored card, keeping what would
// be written and answering err.
func mergesCard(stored map[string]any, saved *map[string]any, err error) func(context.Context, int64, int64, func(map[string]any) error) (model.Message, error) {
	return func(_ context.Context, _, _ int64, change func(map[string]any) error) (model.Message, error) {
		card := maps.Clone(stored)
		if card == nil {
			card = map[string]any{}
		}
		if cerr := change(card); cerr != nil {
			return model.Message{}, cerr
		}
		*saved = card
		return model.Message{}, err
	}
}

func metaJSON(m map[string]any) datatypes.JSON {
	b, _ := json.Marshal(m)
	return datatypes.JSON(b)
}

func TestHandleMCPPermissionFailedVerdicts(t *testing.T) {
	tests := []struct {
		name       string
		verdictErr error
		wantText   string
	}{
		{"expired", errors.New("unknown request ID (expired): R1"), "⚠️ This permission request has expired (agent was restarted)."},
		{"written for the person", entity.AnswerRefusal("Open the task."), "⚠️ Failed: Open the task."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFlowFixture(t)
			f.mcp.verdictErr = tt.verdictErr
			f.expectPermissionLookups(t)
			f.repo.EXPECT().ListMessages(gomock.Any(), int64(9)).Return(nil, nil)
			if tt.name == "expired" {
				f.repo.EXPECT().SystemGetTask(gomock.Any(), int64(9)).Return(model.Task{ID: 9}, nil)
			}

			err := f.controller().HandleMCPPermission(context.Background(), permissionAction(42, "allow"))
			if !errors.Is(err, tt.verdictErr) {
				t.Fatalf("err = %v, want %v", err, tt.verdictErr)
			}
			if len(f.slack.updates) != 1 || f.slack.updates[0] != "C1/5.5 "+tt.wantText {
				t.Errorf("updates = %v, want %q", f.slack.updates, tt.wantText)
			}
		})
	}
}

// A card that cannot be read may still wait, so its buttons are left, and the
// failure is told under them. No error's text is posted, whatever it says.
func TestHandleMCPPermissionKeepsTheButtonsOfAnUnreadCard(t *testing.T) {
	for name, tt := range map[string]struct {
		err    error
		thread string
	}{
		"in its thread":    {errDatabase, "1.1"},
		"not in a thread":  {errDatabase, ""},
		"a word of expiry": {errors.New("x509: certificate has expired"), "1.1"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFlowFixture(t)
			f.mcp.verdictErr = tt.err
			f.expectPermissionLookups(t)
			f.repo.EXPECT().ListMessages(gomock.Any(), int64(9)).Return(nil, errDatabase)
			action := permissionAction(42, "allow")
			action.ThreadTS = tt.thread
			if err := f.controller().HandleMCPPermission(context.Background(), action); !errors.Is(err, tt.err) {
				t.Fatalf("err = %v, want %v, for the log", err, tt.err)
			}
			want := "C1/" + cmp.Or(tt.thread, "5.5") + " " + answerNotSaved
			if len(f.slack.updates) != 0 || len(f.slack.replies) != 1 || f.slack.replies[0] != want {
				t.Errorf("updates = %q, replies = %q, want the reply %q", f.slack.updates, f.slack.replies, want)
			}
		})
	}
}

// A click that comes too late leaves the message saying what became of the
// request, whoever clicked: the buttons' own message names the card.
// Closing its task refuses a request in words of its own.
func TestALatePressKeepsWhatWasAsked(t *testing.T) {
	f := newFlowFixture(t)
	f.mcp.verdictErr = entity.AnswerRefusal("The task was completed.")
	f.expectPermissionLookups(t)
	f.repo.EXPECT().ListMessages(gomock.Any(), int64(9)).Return([]model.Message{{ID: 5, Metadata: metaJSON(map[string]any{
		"type": "permission_request", "status": "deny", "taskClosed": "completed", "toolName": "Bash", "inputPreview": `{"command":"ls"}`, "slack_message_ts": "5.5"})}}, nil)
	_ = f.controller().HandleMCPPermission(context.Background(), permissionAction(42, "allow"))
	if want := "C1/5.5 " + askedLs + "⚠️ Failed: The task was completed."; len(f.slack.updates) != 1 || f.slack.updates[0] != want {
		t.Errorf("updates = %q, want %q", f.slack.updates, want)
	}
}

const askedLs = "🔧 Tool call request: Bash | ls | "

func TestHandleMCPPermissionTooLate(t *testing.T) {
	expired := "⚠️ This permission request has expired (agent was restarted)."
	card := func(id int64, more map[string]any) model.Message {
		m := map[string]any{"type": "permission_request", "requestId": "R1", "toolName": "Bash", "inputPreview": `{"command":"ls"}`}
		maps.Copy(m, more)
		return model.Message{ID: id, Metadata: metaJSON(m)}
	}
	other := card(4, map[string]any{"status": "deny", "slack_message_ts": "4.4"}) // of the same request id
	for name, tt := range map[string]struct {
		card map[string]any
		err  error
		want string
	}{
		"allowed in Slack":   {map[string]any{"status": "allow", "decided_in_slack": true, "slack_user_id": "U1", "slack_message_ts": "5.5"}, nil, "✅ Allowed by <@U1>"},
		"allowed on the web": {map[string]any{"status": "allow_always", "slack_message_ts": "5.5"}, nil, "✅ Allowed by operator (via Web UI)"},
		"denied on the web":  {map[string]any{"status": "deny", "slack_message_ts": "5.5"}, nil, "❌ Denied by operator (via Web UI)"},
		"its task rejected":  {map[string]any{"status": "deny", "taskClosed": "rejected", "slack_message_ts": "5.5"}, nil, "❌ Denied: the task was rejected."},
		"its task completed": {map[string]any{"status": "deny", "taskClosed": "completed", "slack_message_ts": "5.5"}, nil, "❌ Denied: the task was completed."},
		// Allowed as the task closed: the command ran, so it says so.
		"allowed first":        {map[string]any{"status": "allow", "taskClosed": "rejected", "slack_message_ts": "5.5"}, nil, "✅ Allowed by operator (via Web UI)"},
		"closed":               {map[string]any{"status": "cancelled", "slack_message_ts": "5.5"}, nil, "🚫 Closed: the agent no longer waits for an answer."},
		"its task moved":       {map[string]any{"status": "cancelled", "taskClosed": "moved", "slack_message_ts": "5.5"}, nil, "🚫 Stopped: the task was moved."},
		"card without buttons": {map[string]any{"status": "deny"}, nil, expired},
		"unreadable":           {nil, errors.New("database unavailable"), expired},
		"its task deleted":     {nil, nil, taskGone},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFlowFixture(t)
			f.mcp.verdictErr = errors.New("unknown request ID (expired): R1")
			f.expectPermissionLookups(t)
			thread := []model.Message{{ID: 3}, other, card(5, tt.card)}
			switch tt.want {
			case expired: // no card for the button: is the task still there?
				f.repo.EXPECT().SystemGetTask(gomock.Any(), int64(9)).Return(model.Task{ID: 9}, nil)
			case taskGone:
				thread = nil
				f.repo.EXPECT().SystemGetTask(gomock.Any(), int64(9)).Return(model.Task{}, base.ErrNotFound)
			}
			f.repo.EXPECT().ListMessages(gomock.Any(), int64(9)).Return(thread, tt.err)
			if err := f.controller().HandleMCPPermission(context.Background(), permissionAction(42, "deny")); !errors.Is(err, f.mcp.verdictErr) {
				t.Fatalf("err = %v", err)
			}
			if tt.want != expired && tt.want != taskGone {
				tt.want = askedLs + tt.want // what was asked stays
			}
			if len(f.slack.updates) != 1 || f.slack.updates[0] != "C1/5.5 "+tt.want {
				t.Errorf("updates = %v, want %q", f.slack.updates, tt.want)
			}
		})
	}
}

// A request that still waits keeps its buttons: its agent may ask again, after a
// restart or on another server, and no new ones are posted for that. They name
// its card from then on, so a button of before cards were named works where its
// request id no longer does.
func TestHandleMCPPermissionRefusedKeepsTheButtonsOfAWaitingCard(t *testing.T) {
	notConnected := "⚠️ Your answer was not used: the agent is not connected right now. Try again once it is back."
	for name, tt := range map[string]struct {
		err  error
		want string
	}{
		"nobody waits here": {errors.New("unknown request ID (expired): R1"), notConnected},
		"answer held":       {entity.AnswerRefusal("The agent is not reachable."), "⚠️ Failed: The agent is not reachable."},
		"database failed":   {errDatabase, answerNotSaved},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFlowFixture(t)
			f.mcp.verdictErr = tt.err
			f.expectPermissionLookups(t)
			f.repo.EXPECT().ListMessages(gomock.Any(), int64(9)).Return([]model.Message{{ID: 5, Metadata: metaJSON(map[string]any{
				"type": "permission_request", "status": "pending", "requestId": "R1", "toolName": "Bash", "inputPreview": `{"command":"ls"}`, "slack_message_ts": "5.5"})}}, nil)
			if err := f.controller().HandleMCPPermission(context.Background(), permissionAction(42, "allow")); !errors.Is(err, tt.err) {
				t.Fatalf("err = %v", err)
			}
			button := "task_permission:" + monoflake.ID(42).String() + ":" + monoflake.ID(9).String() + ":" + monoflake.ID(5).String()
			want := "C1/5.5 🔧 Tool call request: Bash | ls | " + button + ":allow | " + button + ":deny | " + tt.want
			if len(f.slack.updates) != 1 || f.slack.updates[0] != want {
				t.Errorf("updates = %q, want %q", f.slack.updates, want)
			}
		})
	}
}

// A button of before cards were named, whose coordinates were never saved, has
// only its request id; a button of now has the card.
func TestHandleMCPPermissionTooLateFindsItsCardByID(t *testing.T) {
	f := newFlowFixture(t)
	f.mcp.verdictErr = errors.New("unknown request ID (expired): ")
	f.expectPermissionLookups(t)
	f.repo.EXPECT().ListMessages(gomock.Any(), int64(9)).Return([]model.Message{
		{ID: 5, Metadata: metaJSON(map[string]any{"type": "permission_request", "status": "deny", "toolName": "Bash", "inputPreview": `{"command":"ls"}`})}}, nil)
	action := permissionAction(42, "allow")
	action.ActionID, action.Value = postedButton(t, 5, "allow")
	_ = f.controller().HandleMCPPermission(context.Background(), action)
	if len(f.slack.updates) != 1 || f.slack.updates[0] != "C1/5.5 "+askedLs+"❌ Denied by operator (via Web UI)" {
		t.Errorf("updates = %v", f.slack.updates)
	}
}

// A request that is closed unanswered loses its buttons.
func TestOnMessageUpdatedClosesTheButtons(t *testing.T) {
	f := newFlowFixture(t)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)
	msg := entity.Message{ID: 1, Metadata: map[string]any{"type": "permission_request", "status": "cancelled", "slack_channel_id": "C1", "slack_message_ts": "5.5", "toolName": "Bash", "inputPreview": `{"command":"ls"}`}}
	if err := f.controller().OnMessageUpdated(context.Background(), msg, entity.Task{ID: 9, WorkspaceID: 42}); err != nil {
		t.Fatal(err)
	}
	if len(f.slack.updates) != 1 || f.slack.updates[0] != "C1/5.5 "+askedLs+"🚫 Closed: the agent no longer waits for an answer." {
		t.Errorf("updates = %v", f.slack.updates)
	}
}

// ─── helpers ───────────────────────────────────────────────────────────────────

func TestPermissionMetadataThatCannotBeRead(t *testing.T) {
	for name, meta := range map[string]any{
		"not marshalable": make(chan int),
		"not an object":   "permission_request",
		"absent":          nil,
	} {
		t.Run(name, func(t *testing.T) {
			msg := entity.Message{Metadata: meta}
			if isPermissionRequest(msg) {
				t.Error("isPermissionRequest = true")
			}
			if meta == nil {
				return
			}
			if id := permissionRequestID(msg); id != "" {
				t.Errorf("permissionRequestID = %q, want none", id)
			}
		})
	}
}

func TestFormatSlackAttachmentsListsOnlySavedOnes(t *testing.T) {
	if got := formatSlackAttachments(nil); got != "" {
		t.Errorf("nil = %q", got)
	}
	if got := formatSlackAttachments([]entity.Attachment{{Filename: "x"}}); got != "" {
		t.Errorf("unsaved only = %q", got)
	}
	got := formatSlackAttachments([]entity.Attachment{{ID: "A1", Filename: "a.png", MimeType: "image/png"}, {Filename: "x"}})
	if got != "Attachments:\n  - id=A1 name=a.png type=image/png" {
		t.Errorf("got %q", got)
	}
}

func TestModelConversions(t *testing.T) {
	c := newFlowFixture(t).controller()
	now := time.Now()

	ws := c.fromModelWorkspaceToEntity(model.Workspace{ID: 1, UserID: 2, Name: "n", Description: "d", Icon: "i", CreatedAt: now})
	if ws.ID != 1 || ws.UserID != 2 || ws.Name != "n" || ws.Description != "d" || ws.Icon != "i" || !ws.CreatedAt.Equal(now) {
		t.Errorf("workspace = %+v", ws)
	}

	task := c.fromModelTaskToEntity(model.Task{ID: 3, WorkspaceID: 1, UserID: 2, CreatedBy: "human", Assignee: "agent", Status: "ongoing", Title: "t", Body: "b", CronSchedule: "* * * * *", AllowAllCommands: true})
	if task.ID != 3 || task.WorkspaceID != 1 || task.Assignee != "agent" || task.Status != "ongoing" || task.Title != "t" || !task.AllowAllCommands || task.CronSchedule != "* * * * *" {
		t.Errorf("task = %+v", task)
	}

	msg := c.fromModelMessageToEntity(model.Message{ID: 4, TaskID: 3, UserID: 2, Sender: "agent", Text: "x", Metadata: metaJSON(map[string]any{"type": "permission_request"})})
	if meta, _ := msg.Metadata.(map[string]any); msg.ID != 4 || msg.Text != "x" || meta["type"] != "permission_request" {
		t.Errorf("message = %+v", msg)
	}
	for name, raw := range map[string]datatypes.JSON{"none": nil, "broken": datatypes.JSON("{")} {
		m := c.fromModelMessageToEntity(model.Message{Metadata: raw})
		if meta, ok := m.Metadata.(map[string]any); !ok || len(meta) != 0 {
			t.Errorf("%s metadata = %#v, want an empty map", name, m.Metadata)
		}
	}
}

// ─── Start / processEvent ──────────────────────────────────────────────────────

func TestStartDoesNothingWhenSlackIsDisabled(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.disabled = true
	if err := f.controller().Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
}

func TestStartFailsWhenItCannotSubscribe(t *testing.T) {
	f := newFlowFixture(t)
	f.pubsub.EXPECT().Subscribe(gomock.Any(), pubsub.SubscribeRequest{PubSubID: entity.PubSubTopicCRUD, Tells: 1, Buffer: noticerepo.Buffer}).Return(nil, errors.New("closed"))
	if err := f.controller().Start(context.Background()); err == nil {
		t.Fatal("expected an error")
	}
}

func TestStartProcessesEventsUntilTheChannelCloses(t *testing.T) {
	f := newFlowFixture(t)
	events := make(chan any)
	f.pubsub.EXPECT().Subscribe(gomock.Any(), gomock.Any()).Return(&pubsub.SubscribeResponse{Events: events}, nil)

	looked := make(chan struct{})
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).DoAndReturn(func(context.Context, int64) (model.Workspace, error) {
		close(looked)
		return model.Workspace{ID: 42}, nil
	})

	if err := f.controller().Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	events <- "not an event" // skipped
	events <- entity.CRUDEvent{Action: entity.ActionWorkspaceCreate, ResourceType: entity.ResourceWorkspace, ResourceID: 42}
	select {
	case <-looked:
	case <-time.After(5 * time.Second):
		t.Fatal("the workspace event was not processed")
	}
	close(events)
}

func TestStartStopsWithItsContext(t *testing.T) {
	f := newFlowFixture(t)
	events := make(chan any)
	f.pubsub.EXPECT().Subscribe(gomock.Any(), gomock.Any()).Return(&pubsub.SubscribeResponse{Events: events}, nil)

	ctx, cancel := context.WithCancel(context.Background())
	if err := f.controller().Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	cancel()
	time.Sleep(50 * time.Millisecond)
	// Once stopped, nothing reads the channel.
	select {
	case events <- "late":
		t.Error("the loop still reads events after its context ended")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestProcessEventLoadsWhatEachHookNeeds(t *testing.T) {
	// Slack disabled: each hook the event starts returns at once, so only
	// the lookups processEvent itself makes are expected.
	msgModel := model.Message{ID: 5, TaskID: 9}
	tests := []struct {
		name  string
		event entity.CRUDEvent
		setup func(f *flowFixture)
	}{
		{"task created", entity.CRUDEvent{Action: entity.ActionTaskCreate, ResourceType: entity.ResourceTask, ResourceID: 9}, func(f *flowFixture) {
			f.repo.EXPECT().SystemGetTask(gomock.Any(), int64(9)).Return(model.Task{ID: 9}, nil)
		}},
		{"scheduled task created", entity.CRUDEvent{Action: entity.ActionTaskFromScheduled, ResourceType: entity.ResourceTask, ResourceID: 9}, func(f *flowFixture) {
			f.repo.EXPECT().SystemGetTask(gomock.Any(), int64(9)).Return(model.Task{}, errNotFound)
		}},
		{"task updated", entity.CRUDEvent{Action: entity.ActionMessageUpdate, ResourceType: entity.ResourceTask, ResourceID: 9}, nil},
		{"workspace created", entity.CRUDEvent{Action: entity.ActionWorkspaceCreate, ResourceType: entity.ResourceWorkspace, ResourceID: 42}, func(f *flowFixture) {
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{}, errNotFound)
		}},
		{"workspace other", entity.CRUDEvent{Action: entity.ActionTaskCreate, ResourceType: entity.ResourceWorkspace, ResourceID: 42}, nil},
		{"message created", entity.CRUDEvent{Action: entity.ActionMessageCreate, ResourceType: entity.ResourceMessage, ResourceID: 5}, func(f *flowFixture) {
			f.repo.EXPECT().SystemGetMessage(gomock.Any(), int64(5)).Return(msgModel, nil)
			f.repo.EXPECT().SystemGetTask(gomock.Any(), int64(9)).Return(model.Task{ID: 9}, nil)
		}},
		{"message created, task gone", entity.CRUDEvent{Action: entity.ActionMessageCreate, ResourceType: entity.ResourceMessage, ResourceID: 5}, func(f *flowFixture) {
			f.repo.EXPECT().SystemGetMessage(gomock.Any(), int64(5)).Return(msgModel, nil)
			f.repo.EXPECT().SystemGetTask(gomock.Any(), int64(9)).Return(model.Task{}, errNotFound)
		}},
		{"message created, message gone", entity.CRUDEvent{Action: entity.ActionMessageCreate, ResourceType: entity.ResourceMessage, ResourceID: 5}, func(f *flowFixture) {
			f.repo.EXPECT().SystemGetMessage(gomock.Any(), int64(5)).Return(model.Message{}, errNotFound)
		}},
		{"message updated", entity.CRUDEvent{Action: entity.ActionMessageUpdate, ResourceType: entity.ResourceMessage, ResourceID: 5}, func(f *flowFixture) {
			f.repo.EXPECT().SystemGetMessage(gomock.Any(), int64(5)).Return(msgModel, nil)
			f.repo.EXPECT().SystemGetTask(gomock.Any(), int64(9)).Return(model.Task{ID: 9}, nil)
		}},
		{"message updated, task gone", entity.CRUDEvent{Action: entity.ActionMessageUpdate, ResourceType: entity.ResourceMessage, ResourceID: 5}, func(f *flowFixture) {
			f.repo.EXPECT().SystemGetMessage(gomock.Any(), int64(5)).Return(msgModel, nil)
			f.repo.EXPECT().SystemGetTask(gomock.Any(), int64(9)).Return(model.Task{}, errNotFound)
		}},
		{"message updated, message gone", entity.CRUDEvent{Action: entity.ActionMessageUpdate, ResourceType: entity.ResourceMessage, ResourceID: 5}, func(f *flowFixture) {
			f.repo.EXPECT().SystemGetMessage(gomock.Any(), int64(5)).Return(model.Message{}, errNotFound)
		}},
		{"message deleted", entity.CRUDEvent{Action: entity.ActionTaskCreate, ResourceType: entity.ResourceMessage, ResourceID: 5}, nil},
		{"user created", entity.CRUDEvent{Action: entity.ActionUserCreate, ResourceType: entity.ResourceUser, ResourceID: 1}, nil},
		{"agent asking", entity.CRUDEvent{Action: entity.ActionSessionAsking, ResourceType: entity.ResourceSession, ResourceID: 3, WorkspaceID: 42}, nil},
		{"session other", entity.CRUDEvent{Action: entity.ActionMachineSessionClose, ResourceType: entity.ResourceSession, ResourceID: 3, WorkspaceID: 42}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFlowFixture(t)
			f.slack.disabled = true
			if tt.setup != nil {
				tt.setup(f)
			}
			f.controller().processEvent(context.Background(), tt.event)
		})
	}
}

// ─── An agent waiting on a person ──────────────────────────────────────────────

// needsYouWorkspace asks to hear of its agent waiting on a person, or not.
func needsYouWorkspace(on bool) model.Workspace {
	return model.Workspace{ID: 42, UserID: 7, NotificationSettings: datatypes.JSON(fmt.Sprintf(`{"AgentNeedsInput":%t}`, on))}
}

// The agent's question on its terminal goes to the thread of the task it works
// on, linking to the task.
func TestOnAgentAskingPostsInTheTasksThread(t *testing.T) {
	f := newFlowFixture(t)
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(needsYouWorkspace(true), nil)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)
	f.repo.EXPECT().LatestOngoingAgentTasks(gomock.Any(), int64(7)).Return(map[int64]int64{42: 9}, nil)
	f.repo.EXPECT().GetSlackTaskThreadByTask(gomock.Any(), int64(9)).Return(model.SlackTaskThread{TaskID: 9, SlackChannelID: "C1", ThreadTS: "1.1"}, nil)
	f.controller().onAgentAsking(context.Background(), 42)
	link := "https://app.agentrq.com/workspaces/" + monoflake.ID(42).String() + "/tasks/" + monoflake.ID(9).String()
	if len(f.slack.replies) != 1 || len(f.slack.posts) != 0 || !strings.HasPrefix(f.slack.replies[0], "C1/1.1 ") || !strings.Contains(f.slack.replies[0], link) {
		t.Errorf("replies = %q, posts = %q, want one reply in the thread linking %s", f.slack.replies, f.slack.posts, link)
	}
}

// With no task, or a task with no thread, it goes to the channel instead.
func TestOnAgentAskingPostsInTheChannelWithoutAThread(t *testing.T) {
	for name, setup := range map[string]func(f *flowFixture){
		"no task": func(f *flowFixture) {
			f.repo.EXPECT().LatestOngoingAgentTasks(gomock.Any(), int64(7)).Return(map[int64]int64{}, nil)
		},
		"failed task read": func(f *flowFixture) {
			f.repo.EXPECT().LatestOngoingAgentTasks(gomock.Any(), int64(7)).Return(nil, errNotFound)
		},
		"task with no thread": func(f *flowFixture) {
			f.repo.EXPECT().LatestOngoingAgentTasks(gomock.Any(), int64(7)).Return(map[int64]int64{42: 9}, nil)
			f.repo.EXPECT().GetSlackTaskThreadByTask(gomock.Any(), int64(9)).Return(model.SlackTaskThread{}, errNotFound)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFlowFixture(t)
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(needsYouWorkspace(true), nil)
			f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)
			setup(f)
			f.controller().onAgentAsking(context.Background(), 42)
			if len(f.slack.posts) != 1 || len(f.slack.replies) != 0 || !strings.HasPrefix(f.slack.posts[0], "C1 ") || !strings.Contains(f.slack.posts[0], "question waiting") {
				t.Errorf("posts = %q, replies = %q, want one post in the channel", f.slack.posts, f.slack.replies)
			}
		})
	}
}

// Nothing is posted when Slack is off, the workspace is gone or does not ask
// for it, or it has no channel or no usable token.
func TestOnAgentAskingPostsNothing(t *testing.T) {
	for name, setup := range map[string]func(f *flowFixture){
		"slack disabled": func(f *flowFixture) { f.slack.disabled = true },
		"workspace gone": func(f *flowFixture) {
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{}, errNotFound)
		},
		"setting off": func(f *flowFixture) {
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(needsYouWorkspace(false), nil)
		},
		"no settings": func(f *flowFixture) {
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42}, nil)
		},
		"no channel": func(f *flowFixture) {
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(needsYouWorkspace(true), nil)
			f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, errNotFound)
		},
		"undecryptable token": func(f *flowFixture) {
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(needsYouWorkspace(true), nil)
			f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(undecryptableLink(42), nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFlowFixture(t)
			setup(f)
			f.controller().onAgentAsking(context.Background(), 42)
			if len(f.slack.posts)+len(f.slack.replies) != 0 {
				t.Errorf("posts = %q, replies = %q, want nothing", f.slack.posts, f.slack.replies)
			}
		})
	}
}

// A channel that is gone unlinks the workspace, as for any other post.
func TestOnAgentAskingUnlinksWhenTheChannelIsGone(t *testing.T) {
	f := newFlowFixture(t)
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(needsYouWorkspace(true), nil)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)
	f.repo.EXPECT().LatestOngoingAgentTasks(gomock.Any(), int64(7)).Return(nil, nil)
	f.repo.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(nil, nil)
	f.repo.EXPECT().DeleteSlackWorkspaceLinkTo(gomock.Any(), int64(42), "C1").Return(nil)
	f.slack.postErr = errChannelNotFound
	f.controller().onAgentAsking(context.Background(), 42)
}

// A refused approval names the task in the way, linked, and says what a title
// holds as text.
func TestHandleTaskApprovalNamesTheTaskInTheWay(t *testing.T) {
	for _, tc := range []struct {
		title, want string
	}{
		{"Fix <!channel> & co|now", "⚠️ Action failed: <https://app.agentrq.com/workspaces/%s/tasks/%s|«Fix &lt;!channel&gt; &amp; co|now»> and 2 more are still ongoing in this workspace. Finish them first."},
		{"", "⚠️ Action failed: <https://app.agentrq.com/workspaces/%s/tasks/%s|An untitled task> and 2 more are still ongoing in this workspace. Finish them first."},
	} {
		f := newFlowFixture(t)
		f.crud.respondToTaskFunc = func(context.Context, entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error) {
			return nil, &entity.OngoingTaskError{WorkspaceID: 42, TaskID: 11, Title: tc.title, More: 2}
		}
		f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{UserID: 100}, nil)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil).Times(2)

		c := f.controller()
		if err := c.HandleTaskApproval(context.Background(), approvalAction(42, 9, "allow")); !errors.Is(err, entity.ErrAnotherTaskOngoing) {
			t.Fatalf("err = %v", err)
		}
		want := fmt.Sprintf(tc.want, monoflake.ID(42), monoflake.ID(11))
		if !slices.Equal(f.slack.replies, []string{"C1/5.5 " + want}) {
			t.Errorf("replies = %q, want %q", f.slack.replies, want)
		}
	}
}

// A card stays in the channel it was posted in after the workspace is linked
// to another: a press there is told no other task's name.
func TestHandleTaskApprovalNamesNoTaskInAChannelNoLongerLinked(t *testing.T) {
	f := newFlowFixture(t)
	f.crud.respondToTaskFunc = func(context.Context, entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error) {
		return nil, &entity.OngoingTaskError{WorkspaceID: 42, TaskID: 11, Title: "Kept in the new channel", More: 2}
	}
	link := authorizedLink(t, 42)
	link.SlackChannelID = "C2"
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{UserID: 100}, nil)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(link, nil).AnyTimes()

	c := f.controller()
	if err := c.HandleTaskApproval(context.Background(), approvalAction(42, 9, "allow")); !errors.Is(err, entity.ErrAnotherTaskOngoing) {
		t.Fatalf("err = %v", err)
	}
	if want := []string{"C1/5.5 ⚠️ Action failed: " + entity.ErrAnotherTaskOngoing.Error()}; !slices.Equal(f.slack.replies, want) {
		t.Errorf("replies = %q, want %q", f.slack.replies, want)
	}
}

// One lost connection is no reason to leave a message out of its thread.
func TestAMessageOutlastsALostConnection(t *testing.T) {
	cut := errors.New("terminating connection")
	f := newFlowFixture(t)
	f.params.Repository = noticerepo.New(f.repo)
	gomock.InOrder(
		f.repo.EXPECT().SystemGetTask(gomock.Any(), int64(9)).Return(model.Task{}, cut),
		f.repo.EXPECT().SystemGetTask(gomock.Any(), int64(9)).Return(model.Task{ID: 9, WorkspaceID: 42}, nil),
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, cut),
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, base.ErrNotFound),
	)
	c := f.controller()
	c.processEvent(context.Background(), entity.CRUDEvent{Action: entity.ActionTaskCreate, ResourceType: entity.ResourceTask, ResourceID: 9})
	c.telling.Wait()
}

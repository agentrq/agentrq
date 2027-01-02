// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package slack implements the Slack integration controller.
// It handles workspace channel provisioning, task thread creation,
// bidirectional message sync, and interactive button actions.
package slack

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/controller/slacklinks"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/repository/noticerepo"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/security"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
	"github.com/agentrq/agentrq/backend/internal/service/taskinstruction"
	"github.com/agentrq/agentrq/backend/internal/service/toolinput"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
	slackapi "github.com/slack-go/slack"
)

// MCPManager is a minimal interface so the Slack controller can dispatch
// permission verdicts and channel notifications without importing the full mcp.Manager.
type MCPManager interface {
	SendPermissionVerdict(ctx context.Context, workspaceID int64, userID string, v entity.PermissionVerdict) error
	SendChannelNotification(ctx context.Context, workspaceID int64, userID string, taskID int64, content string, attachments ...entity.Attachment)
	AgentTaskBody(ctx context.Context, workspaceID int64, userID string, taskID, agentNoteID int64, body string) string
}

// CRUDRespondToTask is a minimal interface for responding to tasks.
type CRUDRespondToTask interface {
	RespondToTask(ctx context.Context, req entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error)
	ReplyToTask(ctx context.Context, req entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error)
	CheckWorkspaceAccess(ctx context.Context, id int64, userID string) (bool, error)
	CreateTask(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error)
}

// TaskForker is autofork.Forker.
type TaskForker interface {
	Arriving(taskID int64) (arrived func())
	Take(ctx context.Context, userID string, t entity.Task, resumed bool) (entity.Task, bool)
}

// Params holds constructor dependencies for the Slack controller.
type Params struct {
	Repository base.Repository
	SlackSvc   slacksvc.Service
	Crud       CRUDRespondToTask
	MCPManager MCPManager
	TaskForks  TaskForker
	PubSub     pubsub.Service
	TokenSvc   auth.TokenService
	TokenKey   string
	// TokenOtherKey only opens what TokenKey does not.
	TokenOtherKey string
	BaseURL       string
	// Closed is what a closed account is told: nothing is sent to its channel
	// and nothing from there is taken. Nil, or answering nil, none is.
	Closed func(userID int64) *entity.AccountClosed
}

// ConnectProvider names Slack in the state of a connect.
const ConnectProvider = "slack"

// keepSpentStates outlasts a connect state, whatever the instances' clocks say.
const keepSpentStates = time.Hour

// Controller defines all Slack-related business operations.
type Controller interface {
	Start(ctx context.Context) error

	// Lifecycle hooks (called from notification controller)
	OnWorkspaceCreated(ctx context.Context, workspace entity.Workspace) error
	OnTaskCreated(ctx context.Context, task entity.Task) error
	OnMessageCreated(ctx context.Context, msg entity.Message, task entity.Task) error
	OnMessageUpdated(ctx context.Context, msg entity.Message, task entity.Task) error

	// Channel assignment (called from API handler)
	SetWorkspaceChannel(ctx context.Context, req entity.SetWorkspaceSlackChannelRequest) error
	RemoveWorkspaceChannel(ctx context.Context, req entity.RemoveWorkspaceSlackChannelRequest) error
	// GetWorkspaceSlackConfig's AuthURL is for userID alone to connect with.
	GetWorkspaceSlackConfig(ctx context.Context, workspaceID int64, userID string) (*entity.SlackConfig, error)
	// ConnectWorkspace finishes a connect the same account started.
	ConnectWorkspace(ctx context.Context, req entity.ConnectSlackRequest) error

	// Inbound Slack events
	HandleSlackEvent(ctx context.Context, payload SlackEventPayload) error
	HandleSlashCommand(ctx context.Context, cmd SlackCommand) (responseMsg string, ephemeral bool, err error)

	// Interactive button actions
	HandleTaskApproval(ctx context.Context, action SlackBlockAction) error
	HandleMCPPermission(ctx context.Context, action SlackBlockAction) error
}

// SlackFile maps the file format from Slack's events payload.
type SlackFile struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	MimeType           string `json:"mimetype"`
	URLPrivateDownload string `json:"url_private_download"`
	// A file kept outside Slack: URLPrivate is then an address of whoever
	// added it, anywhere, and there is usually no download address.
	Mode       string `json:"mode"`
	IsExternal bool   `json:"is_external"`
	URLPrivate string `json:"url_private"`
	Permalink  string `json:"permalink"`
	Size       int64  `json:"size"`
}

// SlackEventPayload is the subset of Slack's Events API payload we need.
type SlackEventPayload struct {
	Type      string `json:"type"`
	Challenge string `json:"challenge"`
	// The Slack teams and organisations the event names: where it happened,
	// and the one install of the app Slack tells of.
	TeamID              string `json:"team_id"`
	ContextTeamID       string `json:"context_team_id"`
	ContextEnterpriseID string `json:"context_enterprise_id"`
	Authorizations      []struct {
		TeamID       string `json:"team_id"`
		EnterpriseID string `json:"enterprise_id"`
	} `json:"authorizations"`
	// IsExtSharedChannel is true for a channel shared with another
	// organisation.
	IsExtSharedChannel *bool `json:"is_ext_shared_channel"`
	Event              struct {
		Type string `json:"type"`
		User string `json:"user"`
		// UserTeam is the Slack workspace the sender belongs to.
		UserTeam    string      `json:"user_team"`
		Text        string      `json:"text"`
		Channel     string      `json:"channel"`
		ThreadTS    string      `json:"thread_ts"`
		EventTS     string      `json:"event_ts"`
		ChannelType string      `json:"channel_type"`
		Files       []SlackFile `json:"files"`
	} `json:"event"`
}

// SlackBlockAction represents a single Slack Block Kit button click.
type SlackBlockAction struct {
	ActionID string
	// Value tells buttons with the same action id format apart.
	Value string
	// BlockID is the row the button stands in: slacksvc.InputShown under the
	// whole of what a permission request will run.
	BlockID   string
	ChannelID string
	MessageTS string
	UserName  string
	UserID    string
	// UserTeam is the Slack workspace the presser belongs to.
	UserTeam         string
	WorkspaceOwnerID string // base62 user ID of the workspace owner (resolved from workspace)
	// Teams are the ids the press names its Slack team by: the team, and its
	// organisation, whose id an organisation-wide install is linked by.
	Teams []string
	// ThreadTS is the thread the pressed message is a reply in, empty for one
	// that is not a reply.
	ThreadTS string
	// ResponseURL answers the presser without the workspace's token.
	ResponseURL string
}

type controller struct {
	closed    func(userID int64) *entity.AccountClosed
	links     slacklinks.Controller
	repo      base.Repository
	slack     slacksvc.Service
	crud      CRUDRespondToTask
	mcp       MCPManager
	taskForks TaskForker
	pubsub    pubsub.Service
	tokenSvc  auth.TokenService
	tokenKey  string
	otherKey  string
	baseURL   string
	// telling are the posts to Slack under way.
	telling sync.WaitGroup
	// threads holds, by task id, a channel that closes once the task's thread
	// is posted, or could not be.
	threads sync.Map
	// held is what closed accounts have still to be told.
	held held
}

func (c *controller) keys() security.Keys {
	return security.Keys{Current: c.tokenKey, Other: c.otherKey}
}

// New creates a new Slack controller.
func New(p Params) Controller {
	return &controller{
		closed:    p.Closed,
		links:     slacklinks.New(slacklinks.Params{Repository: p.Repository, SlackSvc: p.SlackSvc, TokenKey: p.TokenKey, TokenOtherKey: p.TokenOtherKey}),
		repo:      p.Repository,
		slack:     p.SlackSvc,
		crud:      p.Crud,
		mcp:       p.MCPManager,
		taskForks: p.TaskForks,
		pubsub:    p.PubSub,
		tokenSvc:  p.TokenSvc,
		tokenKey:  p.TokenKey,
		otherKey:  p.TokenOtherKey,
		baseURL:   p.BaseURL,
	}
}

// ─── Lifecycle hooks ───────────────────────────────────────────────────────────

// OnWorkspaceCreated is called after a workspace is persisted.
// In multi-tenant mode, this is a no-op because Slack is authorized later by the user.
func (c *controller) OnWorkspaceCreated(ctx context.Context, workspace entity.Workspace) error {
	return nil
}

// OnTaskCreated posts the task as a new Slack thread message using the workspace bot token.
// If the task is pending approval (assignee=agent, status=notstarted), approval buttons are included.
func (c *controller) OnTaskCreated(ctx context.Context, task entity.Task) error {
	if !c.slack.IsEnabled() || c.accountClosed(task.UserID) {
		return nil
	}
	link, err := c.repo.GetSlackWorkspaceLink(ctx, task.WorkspaceID)
	if err != nil || link.AccessToken == "" {
		unread(err, "channel link", task.WorkspaceID)
		return nil // no channel configured or authorized — silently skip
	}

	decryptedToken, err := c.keys().Decrypt(link.AccessToken, link.TokenNonce)
	if err != nil {
		zlog.Error().Err(err).Int64("workspaceID", task.WorkspaceID).Msg("[slack] failed to decrypt workspace bot token")
		return err
	}

	workspaceID62 := monoflake.ID(task.WorkspaceID).String()
	taskID62 := monoflake.ID(task.ID).String()
	needsApproval := task.Assignee == "agent" && task.Status == "notstarted" && task.CreatedBy != "human"

	blocks := slacksvc.BuildTaskBlocks(workspaceID62, taskID62, task.Title, task.Body, needsApproval)
	ts, err := c.slack.PostMessage(ctx, decryptedToken, link.SlackChannelID, blocks)
	if err != nil {
		zlog.Warn().Err(err).Int64("taskID", task.ID).Msg("[slack] failed to post task message")
		c.handleSlackError(ctx, task.WorkspaceID, link.SlackChannelID, err)
		return err
	}

	if err := c.repo.UpsertSlackTaskThread(ctx, model.SlackTaskThread{
		TaskID:         task.ID,
		WorkspaceID:    task.WorkspaceID,
		SlackChannelID: link.SlackChannelID,
		ThreadTS:       ts,
	}); err != nil {
		zlog.Error().Err(err).Int64("taskID", task.ID).Msg("[slack] failed to upsert task thread")
	} else {
		instruction := "💡 To send replies to this task, please use `@agentrq <message>` in this thread."
		if link.BotUserID != "" {
			instruction = fmt.Sprintf("💡 To send replies to this task, please use <@%s> <message> in this thread.", link.BotUserID)
		}
		sysBlocks := slacksvc.BuildSystemMessageBlocks(instruction)
		if _, err := c.slack.PostThreadReply(ctx, decryptedToken, link.SlackChannelID, ts, sysBlocks); err != nil {
			zlog.Warn().Err(err).Int64("taskID", task.ID).Msg("[slack] failed to post initial thread instruction reply")
			c.handleSlackError(ctx, task.WorkspaceID, link.SlackChannelID, err)
		}
	}
	return nil
}

// OnMessageCreated posts all messages to the Slack thread for the task using the workspace bot token.
// For pending MCP permission_request messages, it also posts interactive Allow/Deny buttons.
func (c *controller) OnMessageCreated(ctx context.Context, msg entity.Message, task entity.Task) error {
	if !c.slack.IsEnabled() || isEmptyTurnEnd(msg) || c.accountClosed(task.UserID) {
		return nil
	}
	thread, err := c.repo.GetSlackTaskThreadByTask(ctx, task.ID)
	if err != nil {
		unread(err, "thread", task.ID)
		return nil // no thread — silently skip
	}

	link, err := c.repo.GetSlackWorkspaceLink(ctx, task.WorkspaceID)
	if err != nil || link.AccessToken == "" {
		unread(err, "channel link", task.WorkspaceID)
		return nil // not configured or authorized
	}

	decryptedToken, err := c.keys().Decrypt(link.AccessToken, link.TokenNonce)
	if err != nil {
		zlog.Error().Err(err).Int64("workspaceID", task.WorkspaceID).Msg("[slack] failed to decrypt workspace bot token")
		return err
	}

	// Post the message text as a thread reply
	senderName := msg.Sender
	if msg.Sender == "human" && msg.UserID != 0 {
		u, err := c.repo.SystemGetUser(ctx, msg.UserID)
		if err == nil && u.Name != "" {
			senderName = u.Name
		}
	}

	// A pending permission request is one message, with its buttons: its text, the
	// agent's description, would read as what will run if it stood alone.
	asks := isPermissionRequest(msg) && permissionRequestID(msg) != ""
	if !asks && !c.postCard(ctx, decryptedToken, thread, senderName, msg, task) {
		blocks := slacksvc.BuildMessageBlocks(senderName, msg.Text)
		if _, err := c.slack.PostThreadReply(ctx, decryptedToken, thread.SlackChannelID, thread.ThreadTS, blocks); err != nil {
			zlog.Warn().Err(err).Int64("taskID", task.ID).Msg("[slack] failed to post thread reply")
			c.handleSlackError(ctx, task.WorkspaceID, thread.SlackChannelID, err)
		}
	}

	if asks {
		ts, err := c.slack.PostThreadReply(ctx, decryptedToken, thread.SlackChannelID, thread.ThreadTS, c.permissionBlocks(task.WorkspaceID, task.ID, msg.ID, msg.Metadata, ""))
		if err != nil {
			zlog.Warn().Err(err).Msg("[slack] failed to post permission request buttons")
			c.handleSlackError(ctx, task.WorkspaceID, thread.SlackChannelID, err)
			// The agent waits: say so in a message Slack has less to refuse in.
			if _, err := c.slack.PostThreadReply(ctx, decryptedToken, thread.SlackChannelID, thread.ThreadTS,
				slacksvc.BuildSystemMessageBlocks("🔧 The agent asks for an approval. Open the task to answer it: "+c.taskURL(task.WorkspaceID, task.ID))); err != nil {
				zlog.Warn().Err(err).Int64("taskID", task.ID).Msg("[slack] failed to say that an approval is waiting")
			}
		} else if ts != "" {
			// Kept on the card, so its verdict can replace the buttons. Only
			// these keys: the card may have been answered since msg was read.
			stored, updateErr := c.repo.MergeMessageMetadata(ctx, task.ID, msg.ID, func(card map[string]any) error {
				card["slack_channel_id"] = thread.SlackChannelID
				card["slack_message_ts"] = ts
				return nil
			})
			if updateErr != nil {
				zlog.Error().Err(updateErr).Int64("messageID", msg.ID).Msg("[slack] failed to update message metadata with slack details")
				return nil
			}
			// An answer given before the coordinates were saved found no
			// buttons to replace.
			var card map[string]any
			if json.Unmarshal(stored.Metadata, &card) == nil {
				msg.Metadata = card
				return c.OnMessageUpdated(ctx, msg, task)
			}
		}
	}
	return nil
}

func (c *controller) taskURL(workspaceID, taskID int64) string {
	return c.baseURL + "/workspaces/" + monoflake.ID(workspaceID).String() + "/tasks/" + monoflake.ID(taskID).String()
}

// inputRows is how much of a request's input a message shows. Slack takes more,
// but nobody reads to the end of it before pressing Allow.
const inputRows = 14

// permissionBlocks are the permission card cardID, which holds metadata, with
// its buttons, or with result, what became of it, in their place. Allow is among
// them only when the message shows the whole input.
func (c *controller) permissionBlocks(workspaceID, taskID, cardID int64, metadata any, result string) []slackapi.Block {
	in := toolinput.OfCard(metadata)
	main, allMain := toolinput.Cut(in.Main, inputRows)
	args, allArgs := toolinput.Cut(in.Args, inputRows)
	return slacksvc.BuildPermissionRequestBlocks(slacksvc.PermissionRequest{
		WorkspaceID: monoflake.ID(workspaceID).String(), TaskID: monoflake.ID(taskID).String(), CardID: monoflake.ID(cardID).String(),
		TaskURL: c.taskURL(workspaceID, taskID),
		Tool:    in.Tool, Label: in.Label, Main: main, Args: args, Agent: in.Agent,
		Whole: in.Whole && allMain && allArgs, Result: result,
	})
}

// postCard posts a message's A2UI card to the thread as Block Kit; false when
// it has none to show or Slack refused it (an image it could not fetch), and
// the text is posted instead.
func (c *controller) postCard(ctx context.Context, token string, thread model.SlackTaskThread, sender string, msg entity.Message, task entity.Task) bool {
	blocks := slacksvc.BuildCardBlocks(sender, msg.Text, msg.Metadata, c.taskURL(task.WorkspaceID, task.ID))
	if blocks == nil {
		return false
	}
	if _, err := c.slack.PostThreadReply(ctx, token, thread.SlackChannelID, thread.ThreadTS, blocks); err != nil {
		zlog.Warn().Err(err).Int64("messageID", msg.ID).Msg("[slack] card refused, posting its text")
		return false
	}
	c.pubsub.Publish(ctx, pubsub.PublishRequest{
		PubSubID: entity.PubSubTopicCRUD,
		Event: entity.CRUDEvent{
			Action:       entity.ActionA2UISlack,
			WorkspaceID:  task.WorkspaceID,
			UserID:       task.UserID,
			ResourceType: entity.ResourceMessage,
			ResourceID:   msg.ID,
			Actor:        entity.ActorAgent,
			Origin:       entity.OriginSlack,
		},
	})
	return true
}

// OnMessageUpdated processes updates to permission request messages (verdicts) and replaces Slack buttons with static text.
func (c *controller) OnMessageUpdated(ctx context.Context, msg entity.Message, task entity.Task) error {
	if !c.slack.IsEnabled() || c.accountClosed(task.UserID) {
		return nil
	}

	if msg.Metadata == nil {
		return nil
	}

	metaMap, _ := msg.Metadata.(map[string]any)
	if metaMap == nil {
		return nil
	}

	label := settledLabel(metaMap)
	if mType, _ := metaMap["type"].(string); mType != "permission_request" || label == "" {
		return nil
	}
	// An allow its agent is yet to have may still be taken back: the buttons stay
	// until the card says that it has it.
	if held, _ := metaMap["heldForAgent"].(bool); held && strings.HasPrefix(fmt.Sprint(metaMap["status"]), "allow") {
		return nil
	}

	// One answered in Slack is written too: an answer delivered after its click
	// left the message saying that it had not been.
	slackChannelID, _ := metaMap["slack_channel_id"].(string)
	slackMessageTS, _ := metaMap["slack_message_ts"].(string)
	if slackChannelID == "" || slackMessageTS == "" {
		zlog.Debug().Int64("messageID", msg.ID).Msg("[slack] skipping message update because slack coordinates are missing")
		return nil
	}

	link, err := c.messageLink(ctx, task, slackChannelID)
	if err != nil || link.AccessToken == "" {
		unread(err, "channel link", task.WorkspaceID)
		return nil
	}

	decryptedToken, err := c.keys().Decrypt(link.AccessToken, link.TokenNonce)
	if err != nil {
		zlog.Error().Err(err).Int64("workspaceID", link.WorkspaceID).Msg("[slack] failed to decrypt workspace bot token in OnMessageUpdated")
		return err
	}

	updateErr := c.slack.UpdateMessage(ctx, decryptedToken, slackChannelID, slackMessageTS,
		c.permissionBlocks(task.WorkspaceID, task.ID, msg.ID, metaMap, label))
	c.handleSlackError(ctx, link.WorkspaceID, slackChannelID, updateErr)
	return updateErr
}

// ─── Channel assignment ────────────────────────────────────────────────────────

// checkAccess answers entity.ErrNotFound for a workspace the user may not
// open, the same as for one that is not there.
func (c *controller) checkAccess(ctx context.Context, workspaceID int64, userID string) error {
	ok, err := c.crud.CheckWorkspaceAccess(ctx, workspaceID, userID)
	if err != nil {
		return err
	}
	if !ok {
		return entity.ErrNotFound
	}
	return nil
}

func (c *controller) SetWorkspaceChannel(ctx context.Context, req entity.SetWorkspaceSlackChannelRequest) error {
	if err := c.checkAccess(ctx, req.WorkspaceID, req.UserID); err != nil {
		return err
	}
	link, err := c.repo.GetSlackWorkspaceLink(ctx, req.WorkspaceID)
	if err != nil {
		return entity.ErrSlackNotAuthorized
	}
	// The channel alone: the link's token, written back, could be one under
	// the key the server is moving from.
	saved := true
	if link.SlackChannelID == req.ChannelID {
		// It stays, even if another account has it too.
		err = c.repo.SetSlackWorkspaceChannel(ctx, req.WorkspaceID, req.ChannelID, req.ChannelName, req.AutoCreated || link.AutoCreated)
	} else {
		saved, err = c.claimChannel(ctx, link, req)
	}
	if errors.Is(err, base.ErrNotFound) {
		return entity.ErrSlackNotAuthorized // disconnected meanwhile
	}
	if err != nil {
		return err
	}
	if !saved {
		return entity.ErrSlackChannelTaken
	}
	audit.SuccessFromContext(ctx, audit.WorkspaceSlackChannelUpdate).Str("workspace_id", monoflake.ID(req.WorkspaceID).String()).Msg("slack channel set")
	return nil
}

func (c *controller) RemoveWorkspaceChannel(ctx context.Context, req entity.RemoveWorkspaceSlackChannelRequest) error {
	if err := c.checkAccess(ctx, req.WorkspaceID, req.UserID); err != nil {
		return err
	}

	// Try to send a disconnect notification to the Slack channel
	link, err := c.repo.GetSlackWorkspaceLink(ctx, req.WorkspaceID)
	if err == nil && link.AccessToken != "" && link.SlackChannelID != "" {
		decryptedToken, decErr := c.keys().Decrypt(link.AccessToken, link.TokenNonce)
		if decErr == nil {
			blocks := slacksvc.BuildResultBlocks("🔌 *AgentRQ has been unlinked from this channel.* Tasks will no longer be synchronized here.")
			_, postErr := c.slack.PostMessage(ctx, decryptedToken, link.SlackChannelID, blocks)
			if postErr != nil {
				zlog.Warn().Err(postErr).Int64("workspaceID", req.WorkspaceID).Msg("[slack] failed to send disconnect farewell message to channel")
			}
		} else {
			zlog.Warn().Err(decErr).Int64("workspaceID", req.WorkspaceID).Msg("[slack] failed to decrypt token during disconnect")
		}
	}

	c.endToken(ctx, req.WorkspaceID)
	if err := c.repo.DeleteSlackWorkspaceLink(ctx, req.WorkspaceID); err != nil {
		return err
	}
	audit.SuccessFromContext(ctx, audit.WorkspaceSlackDisconnect).Str("workspace_id", monoflake.ID(req.WorkspaceID).String()).Msg("slack channel removed")
	return nil
}

func (c *controller) GetWorkspaceSlackConfig(ctx context.Context, workspaceID int64, userID string) (*entity.SlackConfig, error) {
	if !c.slack.IsEnabled() {
		return &entity.SlackConfig{Enabled: false}, nil
	}

	link, err := c.repo.GetSlackWorkspaceLink(ctx, workspaceID)
	installed := err == nil && link.AccessToken != ""

	state, err := c.tokenSvc.CreateConnectStateToken(userID, monoflake.ID(workspaceID).String(), ConnectProvider)
	if err != nil {
		zlog.Error().Err(err).Int64("workspaceID", workspaceID).Msg("[slack] failed to generate oauth state token")
		return nil, fmt.Errorf("failed to generate oauth state")
	}

	authURL := fmt.Sprintf(
		"https://slack.com/oauth/v2/authorize?client_id=%s&scope=%s&redirect_uri=%s&state=%s",
		c.slack.ClientID(),
		botScopes,
		url.QueryEscape(c.redirectURI()),
		url.QueryEscape(state),
	)

	// Connected, Slack is told which team or organisation it is, so that adding
	// it again keeps the channel. Slack takes it as a hint.
	if installed && link.TeamID != "" {
		authURL += "&team=" + url.QueryEscape(link.TeamID)
	}

	cfg := &entity.SlackConfig{
		Enabled:   true,
		Installed: installed,
		ClientID:  c.slack.ClientID(),
		AuthURL:   authURL,
	}

	if installed {
		cfg.ChannelID = link.SlackChannelID
		cfg.ChannelName = link.SlackChannelName
		cfg.AutoCreated = link.AutoCreated
	}
	return cfg, nil
}

// botScopes are what connecting Slack asks for; docs/SLACK.md lists them for
// the Slack app.
const botScopes = "groups:write,groups:read,chat:write,app_mentions:read,commands,files:read"

// redirectURI is where Slack sends a person back to: the address the Slack app
// was registered with.
func (c *controller) redirectURI() string { return c.baseURL + "/slack/oauth/callback" }

// startedConnect refuses a connect that req's account did not start, or not for
// this workspace, or too long ago, and answers its state.
func (c *controller) startedConnect(req entity.ConnectSlackRequest) (auth.ConnectState, error) {
	state, err := c.tokenSvc.ValidateConnectStateToken(req.State, ConnectProvider)
	switch {
	case err != nil:
		return state, fmt.Errorf("%w: %w", entity.ErrSlackConnectExpired, err)
	case state.UserID != req.UserID:
		return state, entity.ErrSlackConnectAccount
	case state.WorkspaceID != monoflake.ID(req.WorkspaceID).String():
		return state, entity.ErrSlackConnectExpired
	}
	return state, nil
}

// ConnectWorkspace exchanges the code Slack sent the person back with, encrypts
// the access token, makes a private channel unless the workspace has one, and
// saves the link. The state counts once, on whichever instance it comes back
// to, and is spent only by the account that started.
func (c *controller) ConnectWorkspace(ctx context.Context, req entity.ConnectSlackRequest) error {
	workspaceID := req.WorkspaceID
	state, err := c.startedConnect(req)
	if err != nil {
		return err
	}
	if !c.slack.IsEnabled() {
		return entity.ErrSlackConnectOff
	}
	if err := c.checkAccess(ctx, workspaceID, req.UserID); err != nil {
		return err
	}
	ws, err := c.repo.SystemGetWorkspace(ctx, workspaceID)
	if err != nil {
		return fmt.Errorf("slack: workspace not found: %w", err)
	}
	now := time.Now()
	first, err := c.repo.RedeemOAuthCode(ctx, model.OAuthCodeRedemption{CodeID: state.ID, RedeemedAt: now}, now.Add(-keepSpentStates))
	if err != nil {
		return fmt.Errorf("slack: failed to spend the connect state: %w", err)
	}
	if !first {
		return entity.ErrSlackConnectUsed
	}

	in, err := c.slack.ExchangeCode(ctx, req.Code, c.redirectURI())
	if err != nil {
		return fmt.Errorf("%w: slack: oauth exchange failed: %w", entity.ErrSlackConnectFailed, err)
	}

	encToken, nonce, err := c.keys().Encrypt(in.Token)
	if err != nil {
		return fmt.Errorf("slack: failed to encrypt token: %w", err)
	}

	// Resolve existing link to preserve manual channel configurations if any
	link, err := c.repo.GetSlackWorkspaceLink(ctx, workspaceID)
	switch {
	case errors.Is(err, base.ErrNotFound):
		link = model.SlackWorkspaceLink{WorkspaceID: workspaceID}
	case err != nil:
		// Read as no link, it would give a connected workspace a new channel.
		return fmt.Errorf("slack: failed to read the workspace link: %w", err)
	}

	link.OwnerID = ws.UserID
	old := link
	moved := link.TeamID != in.TeamID
	link.AccessToken = encToken
	link.TokenNonce = nonce
	link.TeamID = in.TeamID
	link.EnterpriseID = &in.EnterpriseID
	link.BotUserID = in.BotUserID

	// A connected workspace moves only to a team, or a bot, that sees its
	// channel: nothing could be posted by another, and its tasks' threads would
	// be lost. A
	// link of an older release has no team, and is checked the same way. The
	// refused token is not ended: the same team's may be connecting elsewhere
	// right now, and Slack has one bot for both.
	if (moved || old.BotUserID != in.BotUserID) && old.AccessToken != "" && old.SlackChannelID != "" {
		asked, cancel := context.WithTimeout(ctx, sideDeadline)
		defer cancel()
		if err := c.slack.CheckChannel(asked, in.Token, old.SlackChannelID); err != nil {
			// missing_scope is a public channel AgentRQ may not read: nothing
			// shows the new bot could post in it.
			if slacksvc.IsMissingScope(err) || strings.Contains(err.Error(), "channel_not_found") {
				unseen := entity.ErrSlackConnectOtherTeam
				if !moved {
					unseen = entity.ErrSlackConnectOtherBot
				}
				return fmt.Errorf("%w: %w", unseen, err)
			}
			return fmt.Errorf("%w: slack: could not check the channel: %w", entity.ErrSlackConnectFailed, err)
		}
	}

	// The channel it has already is kept, unless the link moves to another
	// team and another account has the channel there.
	saved := false
	err = nil // of a link not there yet
	if link.SlackChannelID != "" {
		if saved, err = c.saveLink(ctx, link, old); err != nil {
			return err
		}
	}
	if !saved {
		if link, err = c.linkNewChannel(ctx, link, old, slacksvc.BuildChannelNameFromWorkspace(ws.Name, workspaceID), in); err != nil {
			return err
		}
	}
	// The token of the team it moved from is nobody's now.
	if moved && old.AccessToken != "" {
		c.links.EndReplaced(ctx, mapper.FromSlackWorkspaceLinkModelToSlackLinkEntity(old))
	}
	audit.SuccessFromContext(ctx, audit.WorkspaceSlackConnect).Str("workspace_id", monoflake.ID(workspaceID).String()).Str("slack_team_id", in.TeamID).Msg("slack connected")

	zlog.Info().Int64("workspaceID", workspaceID).Str("channel", link.SlackChannelName).Msg("[slack] successfully completed dynamic multi-tenant installation")
	return nil
}

// saveLink writes the link of a connect over old, the link read before, or as
// a new one when there was none: false is a channel another account has. One
// disconnected or changed since it was read stays as it is now.
func (c *controller) saveLink(ctx context.Context, link, old model.SlackWorkspaceLink) (bool, error) {
	var saved bool
	var err error
	if old.AccessToken == "" {
		saved, err = c.repo.ClaimSlackWorkspaceLink(ctx, link)
	} else {
		saved, err = c.repo.ReplaceSlackWorkspaceLink(ctx, link, old)
	}
	if errors.Is(err, base.ErrNotFound) {
		// %v: a link gone is no "not found" of the request's.
		return false, fmt.Errorf("%w: slack: the link changed while Slack was added (%v)", entity.ErrSlackConnectFailed, err)
	}
	if err != nil {
		return false, fmt.Errorf("slack: failed to save workspace link: %w", err)
	}
	return saved, nil
}

// linkNewChannel links the workspace to a private channel made for it. A
// channel left from an earlier install has the name and is taken again,
// unless another account has linked it since: then one is made under a name
// of its own.
func (c *controller) linkNewChannel(ctx context.Context, link, old model.SlackWorkspaceLink, name string, in slacksvc.Installation) (model.SlackWorkspaceLink, error) {
	own := fmt.Sprintf("%s-%05d", name[:min(len(name), 74)], time.Now().Unix()%100000) // Slack allows 80 characters
	for _, name := range []string{name, own} {
		channelID, err := c.slack.CreatePrivateChannel(ctx, in.Token, name)
		if err != nil {
			return link, fmt.Errorf("%w: slack: failed to auto-provision channel: %w", entity.ErrSlackConnectFailed, err)
		}
		link.SlackChannelID = channelID
		link.SlackChannelName = name
		link.AutoCreated = true
		saved, err := c.saveLink(ctx, link, old)
		if err != nil {
			return link, err
		}
		if !saved {
			continue
		}
		// Invite the installing user so they can see the channel
		if in.InstallerID != "" {
			if err := c.slack.InviteUsersToChannel(ctx, in.Token, channelID, []string{in.InstallerID}); err != nil {
				zlog.Warn().Err(err).Str("slackUserID", in.InstallerID).Msg("[slack] failed to invite installing user to channel")
			}
		}
		return link, nil
	}
	return link, entity.ErrSlackChannelTaken
}

// ─── Inbound Slack events ──────────────────────────────────────────────────────

// HandleSlackEvent processes incoming Events API payloads.
// It handles app_mention events in threads, routing the message text to ReplyToTask,
// and drops dead links when the app is removed from a team.
func (c *controller) HandleSlackEvent(ctx context.Context, payload SlackEventPayload) error {
	ev := payload.Event
	if ev.Type == "app_uninstalled" || ev.Type == "tokens_revoked" {
		return c.dropRevokedLinks(ctx, payload)
	}
	if ev.Type != "app_mention" {
		return nil
	}
	// Mentions in threads have a thread_ts; top-level mentions are ignored.
	if ev.ThreadTS == "" {
		zlog.Debug().Msg("[slack] ignoring top-level app_mention (no thread_ts)")
		return nil
	}

	thread, err := c.repo.GetSlackTaskThreadByChannel(ctx, ev.Channel, ev.ThreadTS)
	if err != nil {
		zlog.Warn().Str("channel", ev.Channel).Str("threadTS", ev.ThreadTS).
			Msg("[slack] received mention in unknown thread")
		return nil
	}

	ws, err := c.repo.SystemGetWorkspace(ctx, thread.WorkspaceID)
	if err != nil {
		return fmt.Errorf("[slack] failed to get workspace: %w", err)
	}
	link, found, err := c.mentionLink(ctx, payload, thread, ws.UserID)
	if err != nil {
		return fmt.Errorf("slack: failed to read the workspace link: %w", err)
	}
	if !found {
		zlog.Warn().Int64("workspaceID", thread.WorkspaceID).Str("slackTeamID", payload.TeamID).
			Msg("[slack] ignoring a mention from a slack team the workspace is not linked to")
		return nil
	}
	decryptedToken := ""
	if link.AccessToken != "" {
		dec, decErr := c.keys().Decrypt(link.AccessToken, link.TokenNonce)
		if decErr == nil {
			decryptedToken = dec
		} else {
			zlog.Warn().Err(decErr).Int64("workspaceID", thread.WorkspaceID).Msg("[slack] failed to decrypt token in event handler")
		}
	}

	// Strip the bot mention (<@BOTID>) from the text
	text := stripBotMention(ev.Text, link.BotUserID)
	if strings.TrimSpace(text) == "" && len(ev.Files) == 0 {
		return nil
	}

	if why := c.sideRefusal(ctx, link, decryptedToken, ev.UserTeam, payload.IsExtSharedChannel, c.taskURL(thread.WorkspaceID, thread.TaskID)); why != "" {
		if err := c.slack.PostEphemeral(ctx, decryptedToken, ev.Channel, ev.User, ev.ThreadTS, why); err != nil {
			zlog.Warn().Err(err).Int64("workspaceID", thread.WorkspaceID).Msg("[slack] could not tell a person their answer was refused")
		}
		return nil
	}

	// After the sides: a person of the other one is told nothing of the account.
	if no := c.closedNotice(ws.UserID); no != nil {
		if _, err := c.slack.PostThreadReply(ctx, decryptedToken, ev.Channel, ev.ThreadTS, slacksvc.BuildSystemMessageBlocks("⚠️ "+no.Message)); err != nil {
			zlog.Warn().Err(err).Int64("workspaceID", thread.WorkspaceID).Msg("[slack] could not answer a mention")
		}
		return nil
	}

	attachments, left, noAccess := c.slackFiles(ctx, decryptedToken, ev.Files)
	if len(left) > 0 {
		text = strings.TrimSpace(text + "\n" + strings.Join(left, "\n"))
	}

	// Resolve workspace owner to use as UserID for ReplyToTask
	ownerID := monoflake.ID(ws.UserID).String()

	ctx = fromSlack(ctx, ownerID)
	reply := entity.ReplyToTaskRequest{
		WorkspaceID: thread.WorkspaceID,
		TaskID:      thread.TaskID,
		Text:        text,
		UserID:      ownerID,
		SlackUser:   ev.User,
		Attachments: attachments,
	}
	arrived := func() {}
	if c.taskForks != nil {
		arrived = c.taskForks.Arriving(thread.TaskID)
	}
	defer func() { arrived() }()
	resp, err := c.replyWhereItIs(ctx, &thread, ev.ThreadTS, reply)
	if errors.Is(err, entity.ErrAttachmentNotStored) {
		// The words arrive all the same, as with a file that was left out.
		text = strings.TrimSpace(text + "\n[The files of this message could not be stored]")
		attachments = nil
		reply.Text, reply.Attachments = text, nil
		resp, err = c.replyWhereItIs(ctx, &thread, ev.ThreadTS, reply)
	}
	if err != nil {
		zlog.Error().Err(err).Int64("taskID", thread.TaskID).Msg("[slack] failed to reply to task from Slack")
		return err
	}

	// With its agent on another task, it goes to a fork or waits its turn.
	taken := false
	if c.taskForks != nil {
		if !resp.Resumed {
			arrived()
		}
		_, taken = c.taskForks.Take(ctx, ownerID, resp.Task, resp.Resumed)
	}
	if c.mcp != nil && !taken {
		content := fmt.Sprintf("[Reply to task %s] %s", monoflake.ID(thread.TaskID).String(), text)
		// ReplyToTask saved the files and wrote their IDs into attachments.
		if atts := formatSlackAttachments(attachments); atts != "" {
			content += "\n" + atts
		}
		if resp.Reopened {
			content += "\n" + entity.TaskReopenedNotice
		}
		c.mcp.SendChannelNotification(agentlink.WithMessages(ctx, resp.MessageID), thread.WorkspaceID, ownerID, thread.TaskID, content, attachments...)
	}
	// Said after the reply reached the task: a Slack that does not answer
	// holds none of it back.
	if noAccess {
		c.askToReconnect(ctx, thread, link.WorkspaceID, decryptedToken)
	}
	return nil
}

// How often, and how far apart, a thread is read again for where its task went.
const (
	movedLooks = 5
	movedPause = 100 * time.Millisecond
)

// replyWhereItIs posts a reply in the thread's task. One that has moved since
// the thread was read, as to a fork of its own, is followed: nobody in Slack
// would send the words again. The thread is written just after its task.
func (c *controller) replyWhereItIs(ctx context.Context, thread *model.SlackTaskThread, threadTS string, reply entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
	reply.WorkspaceID = thread.WorkspaceID
	resp, err := c.crud.ReplyToTask(ctx, reply)
	for look := 0; errors.Is(err, base.ErrNotFound) && look < movedLooks; look++ {
		time.Sleep(movedPause)
		now, readErr := c.repo.GetSlackTaskThreadByChannel(ctx, thread.SlackChannelID, threadTS)
		if readErr != nil {
			return nil, err
		}
		if now.WorkspaceID != thread.WorkspaceID {
			*thread, reply.WorkspaceID = now, now.WorkspaceID
			return c.crud.ReplyToTask(ctx, reply)
		}
	}
	return resp, err
}

// HandleSlashCommand creates a new AgentRQ task inside the workspace the command's own Slack team connected to the channel.
func (c *controller) HandleSlashCommand(ctx context.Context, cmd SlackCommand) (string, bool, error) {
	links, err := c.repo.ListSlackWorkspaceLinksByChannel(ctx, cmd.ChannelID)
	c.learnTeams(ctx, links, noTeam)
	link, found, shared := commandLink(links, cmd)
	if shared {
		return "⚠️ Two AgentRQ accounts have linked this channel, so no task was created. Link one of the two workspaces to another channel in its settings.", true, nil
	}
	if !found && slices.ContainsFunc(links, noTeam) {
		return "⚠️ AgentRQ could not find out which Slack workspace linked this channel, so no task was created. Try again. If it stays so, connect Slack again in the settings of the AgentRQ workspace.", true, nil
	}
	if err != nil || !found {
		return "⚠️ This channel is not connected to any AgentRQ workspace. Please link it first in settings.", true, err
	}

	// Normalize smart/curly double quotes to straight double quotes for iOS/macOS compatibility
	normalizedText := strings.ReplaceAll(cmd.Text, "“", "\"")
	normalizedText = strings.ReplaceAll(normalizedText, "”", "\"")

	trimmedText := strings.TrimSpace(normalizedText)
	if trimmedText == "" {
		return "⚠️ Task description cannot be empty. Usage: `/t <task description>` or `/t \"<title>\" \"<description>\"`", true, nil
	}

	ws, err := c.repo.SystemGetWorkspace(ctx, link.WorkspaceID)
	if err != nil {
		return "⚠️ Failed to resolve linked workspace.", true, err
	}
	if no := c.closedNotice(ws.UserID); no != nil {
		return "⚠️ " + no.Message, true, nil
	}
	ownerID := monoflake.ID(ws.UserID).String()

	title := trimmedText
	body := trimmedText

	// Parse quoted parameters if present: /t "<title>" "<description>"
	if strings.HasPrefix(trimmedText, `"`) {
		endQuoteIdx := strings.Index(trimmedText[1:], `"`)
		if endQuoteIdx != -1 {
			titleVal := trimmedText[1 : endQuoteIdx+1]
			bodyVal := strings.TrimSpace(trimmedText[endQuoteIdx+2:])
			if bodyVal != "" {
				// Strip surrounding quotes from description if present
				if strings.HasPrefix(bodyVal, `"`) && strings.HasSuffix(bodyVal, `"`) && len(bodyVal) >= 2 {
					bodyVal = bodyVal[1 : len(bodyVal)-1]
				}
				title = titleVal
				body = bodyVal
			}
		}
	}

	// Cut by characters, not bytes, so a multi-byte character is never split.
	if r := []rune(title); len(r) > 60 {
		title = string(r[:60]) + "..."
	}

	ctx = fromSlack(ctx, ownerID)
	resp, err := c.crud.CreateTask(ctx, entity.CreateTaskRequest{
		UserID: ownerID,
		Task: entity.Task{
			WorkspaceID: link.WorkspaceID,
			UserID:      ws.UserID,
			CreatedBy:   "human",
			Assignee:    "agent",
			Status:      "notstarted",
			Title:       title,
			Body:        body,
		},
	})
	if err != nil {
		note := taskNotCreated
		if reason, ok := c.refusal(err); ok {
			note = "⚠️ Failed to create task: " + reason
		}
		return note, true, err
	}

	if c.mcp != nil && resp != nil {
		shouldNotifyMCP := true
		// Asked by status, as a list of every task holds only the newest 100;
		// two rows, one perhaps the new task. A failed list holds nothing back.
		for _, busy := range []base.TaskFilter{
			{Status: []string{"ongoing"}},
			{Status: []string{"notstarted"}, Assignee: "agent"},
		} {
			busy.WorkspaceID, busy.Limit = link.WorkspaceID, 2
			rows, err := c.repo.ListTasks(ctx, busy, ws.UserID)
			if err == nil && slices.ContainsFunc(rows, func(t model.Task) bool { return t.ID != resp.Task.ID }) {
				shouldNotifyMCP = false
				break
			}
		}

		if shouldNotifyMCP {
			taskID := monoflake.ID(resp.Task.ID).String()
			content := fmt.Sprintf("[Task %s]%s\n%s", taskID, taskinstruction.Start(taskID), c.mcp.AgentTaskBody(ctx, link.WorkspaceID, ownerID, resp.Task.ID, resp.Task.AgentNoteID, resp.Task.Body))
			if atts := formatSlackAttachments(resp.Task.Attachments); atts != "" {
				content += "\n" + atts
			}
			c.mcp.SendChannelNotification(agentlink.WithTaskOffer(ctx, resp.Task.Body), link.WorkspaceID, ownerID, resp.Task.ID, content, resp.Task.Attachments...)
		}
	}

	return fmt.Sprintf("🚀 *Task created successfully:* %s", title), false, nil
}

// ─── Interactive button handlers ───────────────────────────────────────────────

// HandleTaskApproval processes block_actions with action_id prefix "task_respond:".
// action_id format: task_respond:<base62WorkspaceID>:<base62TaskID>:<action>
func (c *controller) HandleTaskApproval(ctx context.Context, action SlackBlockAction) error {
	parts := strings.SplitN(action.ActionID, ":", 4)
	if len(parts) != 4 {
		return fmt.Errorf("slack: invalid task_respond action_id: %s", action.ActionID)
	}
	workspaceID62, taskID62, taskAction := parts[1], parts[2], parts[3]
	workspaceID := monoflake.IDFromBase62(workspaceID62).Int64()
	taskID := monoflake.IDFromBase62(taskID62).Int64()

	if workspaceID == 0 || taskID == 0 {
		return fmt.Errorf("slack: invalid IDs in action_id")
	}

	ws, err := c.repo.SystemGetWorkspace(ctx, workspaceID)
	if err != nil {
		c.unanswered(ctx, action, err)
		return fmt.Errorf("slack: workspace not found: %w", err)
	}
	ownerID := monoflake.ID(ws.UserID).String()

	// Credentials first: an approval that cannot be shown in Slack is not applied.
	link, decryptedToken, err := c.botToken(ctx, workspaceID, action.Teams)
	if err != nil {
		c.unanswered(ctx, action, err)
		return err
	}
	if !c.ownSidePressed(ctx, link, decryptedToken, action, c.taskURL(workspaceID, taskID)) {
		return nil
	}
	// Asked after the team and the side are, so that only a press from the
	// connected one hears of it. The card keeps its buttons: what waits is not answered.
	if no := c.closedNotice(ws.UserID); no != nil {
		c.answerClosed(ctx, action, no)
		return nil
	}

	ctx = fromSlack(ctx, ownerID)
	if _, err := c.crud.RespondToTask(ctx, entity.RespondToTaskRequest{
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		Action:      taskAction,
		UserID:      ownerID,
	}); err != nil {
		var updateErr error
		if final, ok := finalRefusal(err); ok {
			updateErr = c.slack.UpdateMessage(ctx, decryptedToken, action.ChannelID, action.MessageTS,
				slacksvc.BuildResultBlocks(final))
		} else {
			note := answerNotSaved
			if reason, ok := c.pressRefusal(ctx, workspaceID, action.ChannelID, err); ok {
				note = "⚠️ Action failed: " + reason
			}
			// Under the card, which keeps its buttons for the next try.
			_, updateErr = c.slack.PostThreadReply(ctx, decryptedToken, action.ChannelID, action.MessageTS,
				slacksvc.BuildResultBlocks(note))
		}
		c.handleSlackError(ctx, workspaceID, action.ChannelID, updateErr)
		return err
	}

	actionLabel := map[string]string{
		"allow":     "✅ Approved",
		"allow_all": "🚀 Approved (Allow All Commands)",
		"reject":    "❌ Rejected",
	}[taskAction]
	if actionLabel == "" {
		actionLabel = "✅ Done"
	}
	label := fmt.Sprintf("%s by <@%s>", actionLabel, action.UserID)
	updateErr := c.slack.UpdateMessage(ctx, decryptedToken, action.ChannelID, action.MessageTS,
		slacksvc.BuildResultBlocks(label))
	c.handleSlackError(ctx, workspaceID, action.ChannelID, updateErr)
	return updateErr
}

// HandleMCPPermission processes block_actions with action_id prefix "task_permission:".
// action_id format: task_permission:<base62WorkspaceID>:<base62TaskID>:<requestID>:<behavior>
func (c *controller) HandleMCPPermission(ctx context.Context, action SlackBlockAction) error {
	// A button posted before cards were named has a request id, which may hold
	// colons of its own: the behavior is what follows the last one.
	last := max(strings.LastIndex(action.ActionID, ":"), 0)
	parts := strings.SplitN(action.ActionID[:last], ":", 4)
	if len(parts) != 4 {
		return fmt.Errorf("slack: invalid task_permission action_id: %s", action.ActionID)
	}
	workspaceID62, taskID62, asked, behavior := parts[1], parts[2], parts[3], action.ActionID[last+1:]
	workspaceID := monoflake.IDFromBase62(workspaceID62).Int64()
	taskID := monoflake.IDFromBase62(taskID62).Int64()

	if workspaceID == 0 {
		return fmt.Errorf("slack: invalid workspaceID in action_id")
	}

	ws, err := c.repo.SystemGetWorkspace(ctx, workspaceID)
	if err != nil {
		c.unanswered(ctx, action, err)
		return fmt.Errorf("slack: workspace not found: %w", err)
	}
	ownerID := monoflake.ID(ws.UserID).String()

	link, decryptedToken, err := c.botToken(ctx, workspaceID, action.Teams)
	if err != nil {
		c.unanswered(ctx, action, err)
		return err
	}
	if !c.ownSidePressed(ctx, link, decryptedToken, action, c.taskURL(workspaceID, taskID)) {
		return nil
	}
	// As at an approval: after the team and the side, and the card keeps its
	// buttons.
	if no := c.closedNotice(ws.UserID); no != nil {
		c.answerClosed(ctx, action, no)
		return nil
	}

	if c.mcp == nil {
		return fmt.Errorf("slack: MCP manager not available")
	}

	if behavior != "deny" && action.BlockID != slacksvc.InputShown {
		return c.showInput(ctx, decryptedToken, workspaceID, taskID, monoflake.IDFromBase62(asked).Int64(), action)
	}

	v := entity.PermissionVerdict{TaskID: taskID, Behavior: behavior, SlackUserID: action.UserID, SlackUserName: action.UserName}
	if action.Value == slacksvc.PermissionButtonOfCard {
		v.CardID = monoflake.IDFromBase62(asked).Int64()
	} else {
		v.RequestID = asked
	}
	verdictErr := c.mcp.SendPermissionVerdict(ctx, workspaceID, ownerID, v)
	var blocks []slackapi.Block
	if verdictErr == nil {
		result := settledLabel(map[string]any{"status": behavior, "decided_in_slack": true, "slack_user_id": action.UserID})
		if cardID, card := c.buttonCard(ctx, v, action.MessageTS); card != nil {
			blocks = c.permissionBlocks(workspaceID, taskID, cardID, card, result)
		} else {
			blocks = slacksvc.BuildResultBlocks(result)
		}
	} else {
		blocks = c.refusedBlocks(ctx, v, action.MessageTS, workspaceID, verdictErr)
	}
	var updateErr error
	if blocks == nil {
		// The message is left as it is, with its buttons for the next try.
		_, updateErr = c.slack.PostThreadReply(ctx, decryptedToken, action.ChannelID,
			cmp.Or(action.ThreadTS, action.MessageTS), slacksvc.BuildResultBlocks(answerNotSaved))
	} else {
		updateErr = c.slack.UpdateMessage(ctx, decryptedToken, action.ChannelID, action.MessageTS, blocks)
	}
	c.handleSlackError(ctx, workspaceID, action.ChannelID, updateErr)
	if verdictErr != nil {
		return verdictErr
	}
	return updateErr
}

// showInput shows what will run in a message whose Allow was pressed and that did
// not say so, as those of before v0.33 did not: the answer is not taken.
func (c *controller) showInput(ctx context.Context, token string, workspaceID, taskID, cardID int64, action SlackBlockAction) error {
	v := entity.PermissionVerdict{TaskID: taskID}
	if action.Value == slacksvc.PermissionButtonOfCard {
		v.CardID = cardID
	}
	cardID, card := c.buttonCard(ctx, v, action.MessageTS)
	var err error
	if card == nil {
		_, err = c.slack.PostThreadReply(ctx, token, action.ChannelID, cmp.Or(action.ThreadTS, action.MessageTS),
			slacksvc.BuildResultBlocks(askInTask+c.taskURL(workspaceID, taskID)))
	} else {
		label := settledLabel(card)
		blocks := c.permissionBlocks(workspaceID, taskID, cardID, card, label)
		if label == "" {
			blocks = append(blocks, slacksvc.BuildResultBlocks(askAgain)...)
		}
		err = c.slack.UpdateMessage(ctx, token, action.ChannelID, action.MessageTS, blocks)
	}
	c.handleSlackError(ctx, workspaceID, action.ChannelID, err)
	return err
}

// settledLabel says what became of a permission card, "" while it waits.
func settledLabel(card map[string]any) string {
	by := "operator (via Web UI)"
	if inSlack, _ := card["decided_in_slack"].(bool); inSlack {
		by = fmt.Sprintf("<@%v>", card["slack_user_id"])
	}
	switch card["status"] {
	case "allow", "allow_always":
		return "✅ Allowed by " + by
	case "deny":
		if closed, _ := card["taskClosed"].(string); closed != "" {
			return "❌ Denied: the task was " + closed + "."
		}
		return "❌ Denied by " + by
	case "cancelled":
		if closed, _ := card["taskClosed"].(string); closed != "" {
			return "🚫 Stopped: the task was " + closed + "."
		}
		return "🚫 Closed: the agent no longer waits for an answer."
	}
	return ""
}

// refusedBlocks is what the message of a refused click says. A card that still
// waits keeps its buttons: its agent may ask again, after a restart or on
// another server, and no new ones are posted for that. It is nil when the
// server failed and the card cannot be read, as it may still wait.
func (c *controller) refusedBlocks(ctx context.Context, v entity.PermissionVerdict, ts string, workspaceID int64, verdictErr error) []slackapi.Block {
	// Refused as expired: answered or closed before this click, or nobody waits
	// for the card here and now.
	expired := strings.Contains(verdictErr.Error(), "(expired)")
	note := answerNotSaved
	var refusal entity.AnswerRefusal
	if errors.As(verdictErr, &refusal) {
		note = "⚠️ Failed: " + refusal.Error()
	}
	cardID, card := c.buttonCard(ctx, v, ts)
	// So does one that reads as answered by an answer that could not be saved:
	// it is put back to waiting.
	unsaved := errors.Is(verdictErr, entity.ErrAnswerNotSaved) && card != nil && card["taskClosed"] == nil
	if card["status"] == "pending" || unsaved {
		if expired {
			note = "⚠️ Your answer was not used: the agent is not connected right now. Try again once it is back."
		}
		return append(c.permissionBlocks(workspaceID, v.TaskID, cardID, card, ""),
			slacksvc.BuildResultBlocks(note)...)
	}
	if card == nil && !expired && (note == answerNotSaved || errors.Is(verdictErr, entity.ErrAnswerNotSaved)) {
		return nil
	}
	if expired {
		// What became of it stays.
		if note = settledLabel(card); note != "" {
			return c.permissionBlocks(workspaceID, v.TaskID, cardID, card, note)
		}
		note = "⚠️ This permission request has expired (agent was restarted)."
		if card == nil {
			if _, err := c.repo.SystemGetTask(ctx, v.TaskID); errors.Is(err, base.ErrNotFound) {
				note = taskGone
			}
		}
	}
	if card != nil {
		return c.permissionBlocks(workspaceID, v.TaskID, cardID, card, note)
	}
	return slacksvc.BuildResultBlocks(note)
}

// buttonCard is the card whose buttons are the Slack message ts, nil when it
// cannot be read.
func (c *controller) buttonCard(ctx context.Context, v entity.PermissionVerdict, ts string) (int64, map[string]any) {
	messages, err := c.repo.ListMessages(ctx, v.TaskID)
	if err != nil {
		zlog.Error().Err(err).Int64("taskID", v.TaskID).Msg("[slack] failed to read the card of a button")
		return 0, nil
	}
	for _, m := range messages {
		card := map[string]any{}
		_ = json.Unmarshal(m.Metadata, &card)
		if card["type"] == "permission_request" && (m.ID == v.CardID || card["slack_message_ts"] == ts) {
			return m.ID, card
		}
	}
	return 0, nil
}

// ─── Helpers ───────────────────────────────────────────────────────────────────

// unanswered tells whoever pressed a button that nothing was done with it,
// when the workspace or its token could not be read: the message itself cannot
// be changed then. A press from a team the workspace is not linked to is not
// answered.
func (c *controller) unanswered(ctx context.Context, action SlackBlockAction, cause error) {
	if action.ResponseURL == "" || errors.Is(cause, errOtherTeam) {
		return
	}
	if err := c.slack.Respond(ctx, action.ResponseURL, action.ThreadTS, answerNotSaved); err != nil {
		zlog.Warn().Err(err).Msg("[slack] could not answer a press")
	}
}

func (c *controller) closedNotice(userID int64) *entity.AccountClosed {
	if c.closed == nil {
		return nil
	}
	return c.closed(userID)
}

func (c *controller) accountClosed(userID int64) bool { return c.closedNotice(userID) != nil }

// answerClosed tells who pressed a button that the account is closed.
func (c *controller) answerClosed(ctx context.Context, action SlackBlockAction, no *entity.AccountClosed) {
	if action.ResponseURL == "" {
		return
	}
	if err := c.slack.Respond(ctx, action.ResponseURL, action.ThreadTS, "⚠️ "+no.Message); err != nil {
		zlog.Warn().Err(err).Msg("[slack] could not answer a press")
	}
}

// botToken is the workspace's link and its decrypted Slack bot token, for a
// button pressed in teams; errOtherTeam when the workspace is linked to none
// of them.
func (c *controller) botToken(ctx context.Context, workspaceID int64, teams []string) (model.SlackWorkspaceLink, string, error) {
	link, err := c.repo.GetSlackWorkspaceLink(ctx, workspaceID)
	if err != nil {
		return link, "", fmt.Errorf("slack workspace credentials not found: %w", err)
	}
	if !ofTeam(link, teams) {
		return link, "", errOtherTeam
	}
	if link.AccessToken == "" {
		return link, "", fmt.Errorf("slack workspace credentials not found: the link has no bot token")
	}
	token, err := c.keys().Decrypt(link.AccessToken, link.TokenNonce)
	if err != nil {
		return link, "", fmt.Errorf("slack decryption failed: %w", err)
	}
	return link, token, nil
}

func stripBotMention(text, botUserID string) string {
	if botUserID == "" {
		return text
	}
	// Slack mentions look like <@UXXXXXXXXX>
	mention := "<@" + botUserID + ">"
	return strings.TrimSpace(strings.ReplaceAll(text, mention, ""))
}

// A whole mention is held to one attachment's limit, even if Slack
// sends more files than usual.
const maxFiles = 10

// filesTimeout bounds the downloads of one message together: its text waits
// for them.
var filesTimeout = time.Minute

// slackFiles is a mention's files as attachments, and a line for the message
// naming each that did not arrive.
// noAccess says the token may not read files at all.
func (c *controller) slackFiles(ctx context.Context, token string, files []SlackFile) (attachments []entity.Attachment, left []string, noAccess bool) {
	// The link stands outside the bracket, or the bracket is read as its end.
	leave := func(f SlackFile, why, link string) {
		// One named by its id alone has no name to show.
		line := fmt.Sprintf("[File not downloaded: %q %s]", cmp.Or(f.Name, "unnamed file"), why)
		if link = webAddress(link); link != "" {
			line += " " + link
		}
		left = append(left, line)
	}
	const failed = "could not be downloaded"
	ctx, cancel := context.WithTimeout(ctx, filesTimeout)
	defer cancel()
	// ask is Slack on a file, noting a token that may not read any.
	ask := func(f SlackFile) (slacksvc.File, error) {
		info, err := c.slack.FileInfo(ctx, token, f.ID)
		switch {
		case errors.Is(err, slacksvc.ErrNoFileAccess):
			noAccess = true
		case err != nil:
			zlog.Warn().Err(err).Str("fileID", f.ID).Msg("[slack] could not ask Slack about a file")
		}
		return info, err
	}
	// Asked about after the downloads, or a slow answer takes the next file's time.
	var refused []SlackFile
	budget := slacksvc.FileBudget{Remaining: int64(entity.AttachmentMaxBytes())}
	tooLarge := fmt.Sprintf("would exceed the %d MiB limit for this message", entity.AttachmentMaxMB)
	for i, f := range files {
		if i == maxFiles {
			left = append(left, fmt.Sprintf("[Files not downloaded: only the first %d files are considered]", maxFiles))
			break
		}
		// A file uploaded in a channel shared with another organisation
		// comes with its id alone: the rest is asked for.
		if f.URLPrivateDownload == "" && !f.IsExternal && f.Mode != "external" && token != "" && f.ID != "" && !noAccess {
			if info, err := ask(f); err == nil {
				f.Name, f.MimeType = info.Name, info.MimeType
				f.URLPrivateDownload, f.URLPrivate, f.Permalink = info.URLPrivateDownload, info.URLPrivate, info.Permalink
				f.Mode, f.IsExternal, f.Size = info.Mode, info.IsExternal, info.Size
			}
		}
		if f.IsExternal || f.Mode == "external" {
			leave(f, "is kept outside Slack", cmp.Or(webAddress(f.URLPrivate), f.Permalink))
			continue
		}
		if token == "" || f.URLPrivateDownload == "" {
			leave(f, failed, f.Permalink)
			continue
		}
		// A file Slack says cannot fit is not read, so it takes nothing from
		// the files after it.
		if budget.Remaining == 0 || f.Size > budget.Remaining {
			leave(f, tooLarge, f.Permalink)
			continue
		}
		data, err := c.slack.DownloadFile(ctx, token, f.URLPrivateDownload, &budget)
		if err != nil {
			zlog.Warn().Err(err).Str("fileID", f.ID).Msg("[slack] failed to download attachment from Slack")
			switch {
			case errors.Is(err, slacksvc.ErrFileTooLarge):
				leave(f, tooLarge, f.Permalink)
			case errors.Is(err, slacksvc.ErrNotFileHost):
				leave(f, "has an address that is not Slack's", cmp.Or(f.Permalink, f.URLPrivate))
			default:
				leave(f, failed, f.Permalink)
				refused = append(refused, f)
			}
			continue
		}
		attachments = append(attachments, entity.Attachment{
			Filename: f.Name,
			MimeType: f.MimeType,
			Raw:      &data,
		})
	}
	for _, f := range refused {
		if !noAccess {
			_, _ = ask(f) // whether it is the permission
		}
	}
	return attachments, left, noAccess
}

// askToReconnect says in the thread, once, that files need Slack added again
// to the workspace whose token could not read them.
func (c *controller) askToReconnect(ctx context.Context, thread model.SlackTaskThread, workspaceID int64, token string) {
	first, err := c.repo.ClaimSlackFilesNotice(ctx, thread.TaskID)
	if err != nil {
		zlog.Warn().Err(err).Int64("taskID", thread.TaskID).Msg("[slack] could not note that files were asked for")
		return
	}
	if !first {
		return
	}
	text := fmt.Sprintf("📎 AgentRQ does not have permission to read files here yet, so the file did not reach the agent. To allow it, open <%s/workspaces/%s/settings?tab=slack|the workspace's Slack settings> and choose *Add to Slack again*.",
		c.baseURL, monoflake.ID(workspaceID).String())
	if _, err := c.slack.PostThreadReply(ctx, token, thread.SlackChannelID, thread.ThreadTS, slacksvc.BuildSystemMessageBlocks(text)); err != nil {
		zlog.Warn().Err(err).Int64("taskID", thread.TaskID).Msg("[slack] could not ask for Slack to be added again")
		// Kept when Slack may have it all the same: none is better than two.
		if !slacksvc.IsRefusal(err) {
			return
		}
		// Not said: the next file may say it.
		if err := c.repo.ReleaseSlackFilesNotice(ctx, thread.TaskID); err != nil {
			zlog.Warn().Err(err).Int64("taskID", thread.TaskID).Msg("[slack] could not note that files were not asked for")
		}
	}
}

// webAddress is address as a link to write into a message: an http or https
// one, as parsed, or nothing, so that it cannot pass for more of the message.
func webAddress(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return ""
	}
	// The one part a parsed address keeps as written, so every space and
	// every byte outside printable ASCII is encoded here.
	var query strings.Builder
	for _, b := range []byte(u.RawQuery) {
		if b <= ' ' || b > '~' {
			fmt.Fprintf(&query, "%%%02X", b)
		} else {
			query.WriteByte(b)
		}
	}
	u.RawQuery = query.String()
	return u.String()
}

// isEmptyTurnEnd is a usage footer with nothing in it: how the native ACP
// engine marks a turn's end for an agent that reports no usage. It has
// nothing to say in a Slack thread.
func isEmptyTurnEnd(msg entity.Message) bool {
	if strings.TrimSpace(msg.Text) != "" || len(msg.Attachments) > 0 || msg.Metadata == nil {
		return false
	}
	b, err := json.Marshal(msg.Metadata)
	if err != nil {
		return false
	}
	var m struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(b, &m) == nil && m.Type == "agent_usage"
}

// isPermissionRequest returns true if the message metadata indicates a pending MCP permission request.
func isPermissionRequest(msg entity.Message) bool {
	if msg.Metadata == nil {
		return false
	}
	b, err := json.Marshal(msg.Metadata)
	if err != nil {
		return false
	}
	var m struct {
		Type   string `json:"type"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return false
	}
	return m.Type == "permission_request" && m.Status == "pending"
}

// permissionRequestID is the request id a permission card's metadata holds.
func permissionRequestID(msg entity.Message) string {
	var m struct {
		RequestID  string `json:"requestId"`
		RequestID2 string `json:"request_id"`
	}
	b, _ := json.Marshal(msg.Metadata)
	_ = json.Unmarshal(b, &m)
	return cmp.Or(m.RequestID, m.RequestID2)
}

func (c *controller) Start(ctx context.Context) error {
	if !c.slack.IsEnabled() {
		return nil
	}
	// A card posted is published, to be counted.
	res, err := c.pubsub.Subscribe(ctx, pubsub.SubscribeRequest{PubSubID: entity.PubSubTopicCRUD, Tells: 1, Buffer: noticerepo.Buffer})
	if err != nil {
		return fmt.Errorf("failed to subscribe to CRUD topic: %w", err)
	}

	zlog.Info().Msg("[slack] started controller background loop")

	go func() {
		var look <-chan time.Time
		if c.closed != nil {
			ticker := time.NewTicker(closedLook)
			defer ticker.Stop()
			look = ticker.C
		}
		// What was held is posted only while events are taken, or a stop would
		// wait for all of it, a second each.
		posting, stopPosting := context.WithCancel(ctx)
		defer func() {
			stopPosting()
			c.telling.Wait()
			res.Done()
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case <-look:
				c.postHeld(posting)
			case msg, ok := <-res.Events:
				if !ok {
					zlog.Info().Msg("[slack] pubsub channel closed")
					return
				}

				event, ok := msg.(entity.CRUDEvent)
				if !ok {
					zlog.Error().Msg("[slack] received invalid event type")
					continue
				}

				c.processEvent(ctx, event)
			}
		}
	}()

	return nil
}

func (c *controller) processEvent(ctx context.Context, event entity.CRUDEvent) {
	defer recovery.Log("[slack] handling an event")
	c.handle(ctx, event, false)
}

// handle tells Slack of an event, on goroutines of its own unless it was held:
// held ones are posted one after another.
func (c *controller) handle(ctx context.Context, event entity.CRUDEvent, wasHeld bool) {
	defer recovery.Log("[slack] handling an event")
	ctx = noticerepo.Event(ctx)
	start := c.tell
	if wasHeld {
		start = func(_ string, f func()) { f() }
	}
	if event.Origin == entity.OriginSlack && event.ResourceType == entity.ResourceMessage {
		zlog.Debug().Interface("event", event).Msg("[slack] skipping message event originating from slack to prevent echoing")
		return
	}
	switch event.ResourceType {
	case entity.ResourceTask:
		if event.Action == entity.ActionTaskCreate || event.Action == entity.ActionTaskFromScheduled {
			t, err := c.repo.SystemGetTask(ctx, event.ResourceID)
			if err == nil {
				task := c.fromModelTaskToEntity(t)
				if !wasHeld && c.hold(task.UserID, event) {
					return
				}
				posted := make(chan struct{})
				c.threads.Store(task.ID, posted)
				// Deferred, so that a panic leaves no message waiting on the thread.
				start("[slack] telling of a task created", func() {
					defer close(posted)
					defer c.threads.Delete(task.ID)
					c.OnTaskCreated(ctx, task)
				})
			} else {
				unread(err, "task", event.ResourceID)
			}
		}
	case entity.ResourceWorkspace:
		if event.Action == entity.ActionWorkspaceCreate {
			w, err := c.repo.SystemGetWorkspace(ctx, event.ResourceID)
			if err == nil {
				workspace := c.fromModelWorkspaceToEntity(w)
				start("[slack] telling of a workspace created", func() { c.OnWorkspaceCreated(ctx, workspace) })
			} else {
				unread(err, "workspace", event.ResourceID)
			}
		}
	case entity.ResourceMessage:
		if event.Action == entity.ActionMessageCreate {
			m, err := c.repo.SystemGetMessage(ctx, event.ResourceID)
			if err == nil {
				t, err := c.repo.SystemGetTask(ctx, m.TaskID)
				if err == nil {
					message := c.fromModelMessageToEntity(m)
					task := c.fromModelTaskToEntity(t)
					if !wasHeld && c.hold(task.UserID, event) {
						return
					}
					// Of a task just created: its thread is still being posted.
					posted, _ := c.threads.Load(task.ID)
					start("[slack] telling of a message created", func() {
						if posted, ok := posted.(chan struct{}); ok {
							<-posted
						}
						c.OnMessageCreated(ctx, message, task)
					})
				} else {
					unread(err, "task", m.TaskID)
				}
			} else {
				unread(err, "message", event.ResourceID)
			}
		} else if event.Action == entity.ActionMessageUpdate {
			m, err := c.repo.SystemGetMessage(ctx, event.ResourceID)
			if err == nil {
				t, err := c.repo.SystemGetTask(ctx, m.TaskID)
				if err == nil {
					message := c.fromModelMessageToEntity(m)
					task := c.fromModelTaskToEntity(t)
					if !wasHeld && c.hold(task.UserID, event) {
						return
					}
					start("[slack] telling of a message updated", func() { c.OnMessageUpdated(ctx, message, task) })
				} else {
					unread(err, "task", m.TaskID)
				}
			} else {
				unread(err, "message", event.ResourceID)
			}
		}
	case entity.ResourceSession:
		if event.Action == entity.ActionSessionAsking {
			start("[slack] telling of an agent asking", func() { c.onAgentAsking(ctx, event.WorkspaceID) })
		}
	}
}

// tell runs f, which posts to Slack, apart from the event loop.
func (c *controller) tell(what string, f func()) {
	c.telling.Go(func() {
		defer recovery.Log(what)
		f()
	})
}

// unread logs what a failed read kept from Slack. A row that is not there is none: a
// task with no thread, a workspace with no channel.
func unread(err error, what string, id int64) {
	if err != nil && !errors.Is(err, base.ErrNotFound) {
		zlog.Error().Err(err).Int64("id", id).Msg("[slack] failed to get " + what + ": Slack not updated")
	}
}

// agentAskingText is the line posted when the agent's question waits on its
// terminal.
const agentAskingText = "⏳ The agent has a question waiting for you in its terminal: <%s|answer it>."

// onAgentAsking tells the workspace's Slack channel that its agent has a
// question waiting on its terminal, when the workspace asks for it: in the
// thread of the task the agent works on, or the channel when it has none.
func (c *controller) onAgentAsking(ctx context.Context, workspaceID int64) {
	if !c.slack.IsEnabled() {
		return
	}
	w, err := c.repo.SystemGetWorkspace(ctx, workspaceID)
	if err != nil {
		unread(err, "workspace", workspaceID)
		return
	}
	if c.accountClosed(w.UserID) {
		return
	}
	var ns struct{ AgentNeedsInput bool }
	if json.Unmarshal(w.NotificationSettings, &ns) != nil || !ns.AgentNeedsInput {
		return
	}
	link, err := c.repo.GetSlackWorkspaceLink(ctx, workspaceID)
	if err != nil || link.AccessToken == "" {
		unread(err, "channel link", workspaceID)
		return
	}
	token, err := c.keys().Decrypt(link.AccessToken, link.TokenNonce)
	if err != nil {
		zlog.Error().Err(err).Int64("workspaceID", workspaceID).Msg("[slack] failed to decrypt workspace bot token")
		return
	}
	url := c.baseURL + "/workspaces/" + monoflake.ID(workspaceID).String()
	var thread model.SlackTaskThread
	if tasks, err := c.repo.LatestOngoingAgentTasks(ctx, w.UserID); err == nil && tasks[workspaceID] != 0 {
		url += "/tasks/" + monoflake.ID(tasks[workspaceID]).String()
		if thread, err = c.repo.GetSlackTaskThreadByTask(ctx, tasks[workspaceID]); err != nil && !errors.Is(err, base.ErrNotFound) {
			zlog.Warn().Err(err).Int64("taskID", tasks[workspaceID]).Msg("[slack] failed to get the task's thread: posting to the channel")
		}
	}
	blocks := slacksvc.BuildSystemMessageBlocks(fmt.Sprintf(agentAskingText, url))
	channelID := link.SlackChannelID
	if thread.ThreadTS != "" {
		channelID = thread.SlackChannelID
		_, err = c.slack.PostThreadReply(ctx, token, channelID, thread.ThreadTS, blocks)
	} else {
		_, err = c.slack.PostMessage(ctx, token, channelID, blocks)
	}
	if err != nil {
		zlog.Warn().Err(err).Int64("workspaceID", workspaceID).Msg("[slack] failed to post that the agent is asking")
		c.handleSlackError(ctx, workspaceID, channelID, err)
	}
}

func (c *controller) fromModelWorkspaceToEntity(m model.Workspace) entity.Workspace {
	return entity.Workspace{
		ID:          m.ID,
		CreatedAt:   m.CreatedAt,
		UpdatedAt:   m.UpdatedAt,
		UserID:      m.UserID,
		Name:        m.Name,
		Description: m.Description,
		Icon:        m.Icon,
		ArchivedAt:  m.ArchivedAt,
	}
}

func (c *controller) fromModelTaskToEntity(m model.Task) entity.Task {
	return entity.Task{
		ID:               m.ID,
		CreatedAt:        m.CreatedAt,
		UpdatedAt:        m.UpdatedAt,
		WorkspaceID:      m.WorkspaceID,
		UserID:           m.UserID,
		CreatedBy:        m.CreatedBy,
		Assignee:         m.Assignee,
		Status:           m.Status,
		Title:            m.Title,
		Body:             m.Body,
		CronSchedule:     m.CronSchedule,
		AllowAllCommands: m.AllowAllCommands,
	}
}

func (c *controller) fromModelMessageToEntity(m model.Message) entity.Message {
	res := entity.Message{
		ID:        m.ID,
		CreatedAt: m.CreatedAt,
		TaskID:    m.TaskID,
		UserID:    m.UserID,
		Sender:    m.Sender,
		Text:      m.Text,
	}
	if len(m.Metadata) > 0 {
		var meta map[string]any
		if err := json.Unmarshal(m.Metadata, &meta); err == nil {
			res.Metadata = meta
		}
	}
	if res.Metadata == nil {
		res.Metadata = make(map[string]any)
	}
	return res
}

// handleSlackError drops the workspace's link when Slack says its token
// works no more, or that channelID is gone and it is the link's own: a moved
// task's thread is in a channel the link's team may not have.
func (c *controller) handleSlackError(ctx context.Context, workspaceID int64, channelID string, err error) {
	if err == nil {
		return
	}
	if slacksvc.IsTokenDead(err) {
		if link, err := c.repo.GetSlackWorkspaceLink(ctx, workspaceID); err == nil {
			c.dropDeadLink(ctx, link)
		}
		return
	}
	if strings.Contains(err.Error(), "channel_not_found") {
		zlog.Warn().Int64("workspaceID", workspaceID).Msg("[slack] channel_not_found received, deleting slack connection for workspace")
		c.links.End(ctx, func(l entity.SlackLink) bool {
			return l.WorkspaceID == workspaceID && l.ChannelID == channelID
		})
		if delErr := c.repo.DeleteSlackWorkspaceLinkTo(ctx, workspaceID, channelID); delErr != nil {
			zlog.Error().Err(delErr).Int64("workspaceID", workspaceID).Msg("[slack] failed to delete slack workspace link after channel_not_found")
		}
	}
}

// endToken ends the token of the workspace's link, which is about to be
// deleted.
func (c *controller) endToken(ctx context.Context, workspaceID int64) {
	c.links.End(ctx, func(l entity.SlackLink) bool { return l.WorkspaceID == workspaceID })
}

// deadCheckTimeout bounds asking Slack whether a token still works.
const deadCheckTimeout = 5 * time.Second

// dropDeadLink deletes link if Slack says its token works no more: asked, as
// the app may have been installed again since.
func (c *controller) dropDeadLink(ctx context.Context, link model.SlackWorkspaceLink) {
	token, err := c.keys().Decrypt(link.AccessToken, link.TokenNonce)
	if err != nil {
		return
	}
	asked, cancel := context.WithTimeout(ctx, deadCheckTimeout)
	_, _, err = c.slack.TeamOf(asked, token)
	cancel()
	if !slacksvc.IsTokenDead(err) {
		return
	}
	// Not a link connected again while Slack was asked.
	gone, err := c.repo.DeleteSlackWorkspaceLinkWithToken(ctx, link.WorkspaceID, link.AccessToken)
	if err != nil {
		zlog.Warn().Err(err).Int64("workspaceID", link.WorkspaceID).Msg("[slack] could not remove a link whose token Slack ended")
		return
	}
	if !gone {
		return
	}
	line := audit.SuccessFromContext(ctx, audit.WorkspaceSlackDisconnect).Str("workspace_id", monoflake.ID(link.WorkspaceID).String()).Str("reason", "token_revoked")
	// No client is behind an event or a post: the line names the owner itself.
	if ws, err := c.repo.SystemGetWorkspace(ctx, link.WorkspaceID); err == nil {
		line = line.Str("user_id", monoflake.ID(ws.UserID).String())
	}
	line.Msg("slack token ended at slack")
}

// dropRevokedLinks deletes the links of an event's teams whose tokens Slack
// ended: the app was removed there.
func (c *controller) dropRevokedLinks(ctx context.Context, p SlackEventPayload) error {
	links, err := c.repo.ListSlackWorkspaceLinks(ctx)
	if err != nil {
		return fmt.Errorf("slack: failed to read the workspace links: %w", err)
	}
	teams, _ := p.teams()
	for _, l := range links {
		if ofTeam(l.SlackWorkspaceLink, teams) {
			c.dropDeadLink(ctx, l.SlackWorkspaceLink)
		}
	}
	return nil
}

func formatSlackAttachments(atts []entity.Attachment) string {
	if len(atts) == 0 {
		return ""
	}
	parts := make([]string, 0, len(atts))
	for _, a := range atts {
		if a.ID != "" {
			parts = append(parts, fmt.Sprintf("  - id=%s name=%s type=%s", a.ID, a.Filename, a.MimeType))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "Attachments:\n" + strings.Join(parts, "\n")
}

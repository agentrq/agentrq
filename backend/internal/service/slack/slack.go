// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	slackapi "github.com/slack-go/slack"
)

type err string

func (e err) Error() string { return string(e) }

// responseHost is where Slack takes an answer to a press, by the URL the press
// carried.
const responseHost = "hooks.slack.com"

// respondTimeout is how long that answer may take; Slack's URL needs no token.
const respondTimeout = 10 * time.Second

// postTimeout bounds each post and edit: Slack's client has no limit of its
// own, and one that never answers would hold its caller for good.
var postTimeout = 10 * time.Second

const (
	errResponseURL err = "slack: not a response URL of Slack's"
	errDisabled    err = "slack: service disabled"
	errNoTeam      err = "slack: the token names no team"
)

// Config holds Slack app credentials loaded from YAML config.
type Config struct {
	Enabled       bool   `yaml:"enabled"`
	SigningSecret string `yaml:"signingSecret"`
	AppID         string `yaml:"appId"`
	ClientID      string `yaml:"clientId"`
	ClientSecret  string `yaml:"clientSecret"`
}

// Installation is the app as a person installed it.
type Installation struct {
	Token string
	// TeamID is the Slack team; the organisation's id for an
	// organisation-wide install, which names no team.
	TeamID string
	// EnterpriseID is the team's organisation, empty when it has none.
	EnterpriseID string
	BotUserID    string
	// InstallerID is the Slack user who installed it.
	InstallerID string
}

// Service defines the Slack API operations needed by AgentRQ.
type Service interface {
	IsEnabled() bool
	ClientID() string

	// Channel management
	CreatePrivateChannel(ctx context.Context, token string, name string) (channelID string, err error)
	InviteUsersToChannel(ctx context.Context, token string, channelID string, userIDs []string) error

	// Messaging
	PostMessage(ctx context.Context, token string, channelID string, blocks []slackapi.Block) (ts string, err error)
	PostThreadReply(ctx context.Context, token string, channelID, threadTS string, blocks []slackapi.Block) (ts string, err error)
	UpdateMessage(ctx context.Context, token string, channelID, ts string, blocks []slackapi.Block) error
	// Respond tells the person who pressed a button, and nobody else, text:
	// by the press's response URL, which needs no token. In the thread
	// threadTS, if the message was in one.
	Respond(ctx context.Context, responseURL, threadTS, text string) error

	// DownloadFile reads a file Slack keeps within the shared budget, with the
	// bot token. An address that is not Slack's file host is ErrNotFileHost, a
	// longer file ErrFileTooLarge. A redirect off the host is not followed.
	DownloadFile(ctx context.Context, token, fileURL string, budget *FileBudget) ([]byte, error)
	// FileInfo asks Slack about a file. A token that may not read files is
	// ErrNoFileAccess.
	FileInfo(ctx context.Context, token, fileID string) (File, error)

	// OAuth v2 Flow
	ExchangeCode(ctx context.Context, code string, redirectURI string) (Installation, error)
	// TeamOf is the team a bot token is of, as Installation has it, and that
	// team's organisation.
	TeamOf(ctx context.Context, token string) (teamID, enterpriseID string, err error)
	// CheckChannel is nil when the token may read the channel.
	CheckChannel(ctx context.Context, token, channelID string) error
	// OrganisationTeams are the workspaces of its organisation that an
	// organisation-wide install's token is approved for.
	OrganisationTeams(ctx context.Context, token string) ([]string, error)
	// PostEphemeral posts text in the thread for userID alone.
	PostEphemeral(ctx context.Context, token, channelID, userID, threadTS, text string) error
	// RevokeToken ends a bot token at Slack; its bot leaves its channels.
	RevokeToken(ctx context.Context, token string) error

	// Security
	VerifyRequest(r *http.Request, body []byte) error
}

type service struct {
	cfg Config
	// files carries the requests for files; nil is http.DefaultTransport.
	files http.RoundTripper
}

// New returns a new Slack Service. When Slack is disabled the service
// still satisfies the interface but all operations are no-ops.
func New(cfg Config) Service {
	return &service{cfg: cfg}
}

func (s *service) IsEnabled() bool {
	return s.cfg.Enabled && s.cfg.ClientID != "" && s.cfg.ClientSecret != ""
}

func (s *service) ClientID() string {
	return s.cfg.ClientID
}

// CreatePrivateChannel creates a private Slack channel with the given name.
// If the channel name is already taken (e.g. from a previous install):
//  1. It tries to find and reuse the existing channel via conversations.list (requires groups:read).
//  2. If that fails (missing scope or bot not a member), it creates a new channel with a unique timestamp suffix.
func (s *service) CreatePrivateChannel(ctx context.Context, token, name string) (string, error) {
	if !s.IsEnabled() {
		return "", fmt.Errorf("slack: service disabled")
	}
	client := slackapi.New(token)
	return createPrivateChannelWithFallback(ctx, client, name)
}

// createPrivateChannelWithFallback handles name_taken gracefully.
func createPrivateChannelWithFallback(ctx context.Context, client *slackapi.Client, name string) (string, error) {
	ch, err := client.CreateConversationContext(ctx, slackapi.CreateConversationParams{
		ChannelName: name,
		IsPrivate:   true,
	})
	if err == nil {
		return ch.ID, nil
	}

	if !strings.Contains(err.Error(), "name_taken") {
		return "", fmt.Errorf("slack: create channel %q: %w", name, err)
	}

	// Channel already exists from a prior install — try to find and reuse it.
	if id, findErr := findChannelByName(ctx, client, name); findErr == nil {
		return id, nil
	}

	// Can't find the channel (missing groups:read scope or bot not a member).
	// Fall back to a unique name using a short timestamp suffix.
	uniqueName := fmt.Sprintf("%s-%d", name, time.Now().Unix()%100000)
	ch, err = client.CreateConversationContext(ctx, slackapi.CreateConversationParams{
		ChannelName: uniqueName,
		IsPrivate:   true,
	})
	if err != nil {
		return "", fmt.Errorf("slack: create channel %q (fallback %q): %w", name, uniqueName, err)
	}
	return ch.ID, nil
}

// findChannelByName iterates the bot's visible private channels to locate one by exact name.
// Requires the groups:read scope.
func findChannelByName(ctx context.Context, client *slackapi.Client, name string) (string, error) {
	params := &slackapi.GetConversationsParameters{
		Types:           []string{"private_channel"},
		ExcludeArchived: false,
	}
	for {
		channels, cursor, err := client.GetConversationsContext(ctx, params)
		if err != nil {
			return "", fmt.Errorf("slack: cannot list channels: %w", err)
		}
		for _, ch := range channels {
			if ch.Name == name {
				return ch.ID, nil
			}
		}
		if cursor == "" {
			break
		}
		params.Cursor = cursor
	}
	return "", fmt.Errorf("slack: channel %q not visible to bot", name)
}

// InviteUsersToChannel invites one or more Slack users into a channel by their user IDs.
// It silently ignores "already_in_channel" errors.
func (s *service) InviteUsersToChannel(ctx context.Context, token, channelID string, userIDs []string) error {
	if !s.IsEnabled() {
		return fmt.Errorf("slack: service disabled")
	}
	client := slackapi.New(token)
	_, err := client.InviteUsersToConversationContext(ctx, channelID, userIDs...)
	if err != nil && !strings.Contains(err.Error(), "already_in_channel") {
		return fmt.Errorf("slack: invite users to channel %s: %w", channelID, err)
	}
	return nil
}

// PostMessage posts a Block Kit message to a channel and returns the message timestamp.
func (s *service) PostMessage(ctx context.Context, token, channelID string, blocks []slackapi.Block) (string, error) {
	if !s.IsEnabled() {
		return "", fmt.Errorf("slack: service disabled")
	}
	ctx, cancel := context.WithTimeout(ctx, postTimeout)
	defer cancel()
	client := slackapi.New(token)
	_, ts, err := client.PostMessageContext(ctx, channelID,
		slackapi.MsgOptionBlocks(blocks...),
	)
	if err != nil {
		return "", fmt.Errorf("slack: post message to %s: %w", channelID, err)
	}
	return ts, nil
}

// PostThreadReply posts a Block Kit reply inside an existing thread.
func (s *service) PostThreadReply(ctx context.Context, token, channelID, threadTS string, blocks []slackapi.Block) (string, error) {
	if !s.IsEnabled() {
		return "", fmt.Errorf("slack: service disabled")
	}
	ctx, cancel := context.WithTimeout(ctx, postTimeout)
	defer cancel()
	client := slackapi.New(token)
	_, ts, err := client.PostMessageContext(ctx, channelID,
		slackapi.MsgOptionBlocks(blocks...),
		slackapi.MsgOptionTS(threadTS),
	)
	if err != nil {
		return "", fmt.Errorf("slack: post thread reply to %s/%s: %w", channelID, threadTS, err)
	}
	return ts, nil
}

func (s *service) PostEphemeral(ctx context.Context, token, channelID, userID, threadTS, text string) error {
	if !s.IsEnabled() {
		return errDisabled
	}
	ctx, cancel := context.WithTimeout(ctx, postTimeout)
	defer cancel()
	_, err := slackapi.New(token).PostEphemeralContext(ctx, channelID, userID,
		slackapi.MsgOptionText(text, false), slackapi.MsgOptionTS(threadTS))
	if err != nil {
		return fmt.Errorf("slack: post for one person in %s: %w", channelID, err)
	}
	return nil
}

func (s *service) CheckChannel(ctx context.Context, token, channelID string) error {
	if !s.IsEnabled() {
		return errDisabled
	}
	if _, err := slackapi.New(token).GetConversationInfoContext(ctx, &slackapi.GetConversationInfoInput{ChannelID: channelID}); err != nil {
		return fmt.Errorf("slack: conversation info of %s: %w", channelID, err)
	}
	return nil
}

// IsMissingScope reports whether err is Slack refusing what the app was not
// granted.
func IsMissingScope(err error) bool {
	return err != nil && strings.Contains(err.Error(), "missing_scope")
}

// IsRefusal reports whether Slack answered that it did not do what it was
// asked. Without an answer, or with one that says something broke part way, it
// may have.
func IsRefusal(err error) bool {
	var limited *slackapi.RateLimitedError
	if errors.As(err, &limited) {
		return true
	}
	var answer slackapi.SlackErrorResponse
	if !errors.As(err, &answer) {
		return false
	}
	switch answer.Err {
	case "internal_error", "fatal_error", "request_timeout", "service_unavailable":
		return false
	}
	return true
}

func (s *service) OrganisationTeams(ctx context.Context, token string) ([]string, error) {
	if !s.IsEnabled() {
		return nil, errDisabled
	}
	client := slackapi.New(token)
	var ids []string
	for cursor := ""; ; {
		teams, next, err := client.ListTeamsContext(ctx, slackapi.ListTeamsParameters{Cursor: cursor})
		if err != nil {
			return nil, fmt.Errorf("slack: list the organisation's teams: %w", err)
		}
		for _, t := range teams {
			ids = append(ids, t.ID)
		}
		if next == "" {
			return ids, nil
		}
		cursor = next
	}
}

// UpdateMessage replaces the blocks of an existing message.
func (s *service) UpdateMessage(ctx context.Context, token, channelID, ts string, blocks []slackapi.Block) error {
	if !s.IsEnabled() {
		return fmt.Errorf("slack: service disabled")
	}
	ctx, cancel := context.WithTimeout(ctx, postTimeout)
	defer cancel()
	client := slackapi.New(token)
	_, _, _, err := client.UpdateMessageContext(ctx, channelID, ts,
		slackapi.MsgOptionBlocks(blocks...),
	)
	if err != nil {
		return fmt.Errorf("slack: update message %s/%s: %w", channelID, ts, err)
	}
	return nil
}

func (s *service) Respond(ctx context.Context, responseURL, threadTS, text string) error {
	if !s.IsEnabled() {
		return errDisabled
	}
	u, err := url.Parse(responseURL)
	if err != nil || u.Scheme != "https" || u.Host != responseHost {
		return errResponseURL
	}
	ctx, cancel := context.WithTimeout(ctx, respondTimeout)
	defer cancel()
	err = slackapi.PostWebhookContext(ctx, u.String(), &slackapi.WebhookMessage{
		ResponseType: slackapi.ResponseTypeEphemeral, Text: text, ThreadTimestamp: threadTS,
	})
	// The URL lets its holder post in the channel: it stays out of the log.
	var failed *url.Error
	if errors.As(err, &failed) {
		err = failed.Err
	}
	if err != nil {
		return fmt.Errorf("slack: respond to a press: %w", err)
	}
	return nil
}

// exchangeTimeout bounds the exchange, which somebody signing in waits for.
const exchangeTimeout = 30 * time.Second

// ExchangeCode exchanges a temporary OAuth code for the installation it stands for.
func (s *service) ExchangeCode(ctx context.Context, code, redirectURI string) (Installation, error) {
	if !s.IsEnabled() {
		return Installation{}, fmt.Errorf("slack: service disabled")
	}
	resp, err := slackapi.GetOAuthV2ResponseContext(ctx, &http.Client{Timeout: exchangeTimeout}, s.cfg.ClientID, s.cfg.ClientSecret, code, redirectURI)
	if err != nil {
		return Installation{}, fmt.Errorf("slack: oauth exchange failed: %w", err)
	}
	if !resp.Ok {
		return Installation{}, fmt.Errorf("slack: oauth exchange response error: %s", resp.Error)
	}
	in := Installation{Token: resp.AccessToken, TeamID: resp.Team.ID, EnterpriseID: resp.Enterprise.ID, BotUserID: resp.BotUserID, InstallerID: resp.AuthedUser.ID}
	if in.TeamID == "" {
		in.TeamID = in.EnterpriseID
	}
	return in, nil
}

func (s *service) TeamOf(ctx context.Context, token string) (string, string, error) {
	if !s.IsEnabled() {
		return "", "", errDisabled
	}
	resp, err := slackapi.New(token).AuthTestContext(ctx)
	if err != nil {
		return "", "", fmt.Errorf("slack: auth test: %w", err)
	}
	// Only an organisation-wide install's link has no team stored.
	team := resp.EnterpriseID
	if team == "" {
		team = resp.TeamID
	}
	if team == "" {
		return "", "", errNoTeam
	}
	return team, resp.EnterpriseID, nil
}

func (s *service) RevokeToken(ctx context.Context, token string) error {
	if !s.IsEnabled() {
		return errDisabled
	}
	if _, err := slackapi.New(token).SendAuthRevokeContext(ctx, token); err != nil {
		return fmt.Errorf("slack: auth revoke: %w", err)
	}
	return nil
}

// IsTokenDead reports whether err is Slack saying the token it was asked with
// works no more, and never will.
func IsTokenDead(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "token_revoked") || strings.Contains(err.Error(), "account_inactive"))
}

// RetryAfter is how long Slack asks to wait, when err is its rate limit.
func RetryAfter(err error) (time.Duration, bool) {
	var limited *slackapi.RateLimitedError
	if errors.As(err, &limited) {
		return limited.RetryAfter, true
	}
	return 0, false
}

// VerifyRequest validates a Slack webhook request using HMAC-SHA256.
// It reads the X-Slack-Request-Timestamp and X-Slack-Signature headers.
func (s *service) VerifyRequest(r *http.Request, body []byte) error {
	if s.cfg.SigningSecret == "" {
		return fmt.Errorf("slack: signing secret not configured")
	}
	tsStr := r.Header.Get("X-Slack-Request-Timestamp")
	if tsStr == "" {
		return fmt.Errorf("slack: missing X-Slack-Request-Timestamp header")
	}
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return fmt.Errorf("slack: invalid timestamp: %w", err)
	}
	// Reject replayed requests older than 5 minutes
	if time.Now().Unix()-ts > 300 {
		return fmt.Errorf("slack: request timestamp too old")
	}

	sigBase := "v0:" + tsStr + ":" + string(body)
	mac := hmac.New(sha256.New, []byte(s.cfg.SigningSecret))
	mac.Write([]byte(sigBase))
	expected := "v0=" + hex.EncodeToString(mac.Sum(nil))

	got := r.Header.Get("X-Slack-Signature")
	if !hmac.Equal([]byte(expected), []byte(got)) {
		return fmt.Errorf("slack: invalid signature")
	}
	return nil
}

// ─── Block Kit helpers ────────────────────────────────────────────────────────

// BuildTaskBlocks builds the initial message blocks for a new task.
// If needsApproval is true (task assignee=agent, status=notstarted), it
// appends Allow / Allow All / Reject action buttons.
func BuildTaskBlocks(workspaceID, taskID, title, body string, needsApproval bool) []slackapi.Block {
	header := slackapi.NewSectionBlock(
		slackapi.NewTextBlockObject(slackapi.MarkdownType,
			fmt.Sprintf("*📋 New Task: %s*\n%s", escapeMarkdown(title), escapeMarkdown(body)), false, false),
		nil, nil,
	)
	blocks := []slackapi.Block{header, slackapi.NewDividerBlock()}

	if needsApproval {
		blocks = append(blocks, slackapi.NewActionBlock("",
			slackapi.NewButtonBlockElement(
				fmt.Sprintf("task_respond:%s:%s:allow", workspaceID, taskID),
				"allow",
				slackapi.NewTextBlockObject(slackapi.PlainTextType, "✅ Allow", true, false),
			),
			slackapi.NewButtonBlockElement(
				fmt.Sprintf("task_respond:%s:%s:allow_all", workspaceID, taskID),
				"allow_all",
				slackapi.NewTextBlockObject(slackapi.PlainTextType, "🚀 Allow All Commands", true, false),
			),
			slackapi.NewButtonBlockElement(
				fmt.Sprintf("task_respond:%s:%s:reject", workspaceID, taskID),
				"reject",
				slackapi.NewTextBlockObject(slackapi.PlainTextType, "❌ Reject", true, false),
			),
		))
	}
	return blocks
}

// BuildMessageBlocks builds a simple text thread-reply block.
func BuildMessageBlocks(sender, text string) []slackapi.Block {
	return []slackapi.Block{
		slackapi.NewSectionBlock(
			slackapi.NewTextBlockObject(slackapi.MarkdownType,
				senderPrefix(sender)+escapeMarkdown(text), false, false),
			nil, nil,
		),
	}
}

// BuildSystemMessageBlocks builds a system message reply block without escaping markdown so mentions render correctly.
func BuildSystemMessageBlocks(text string) []slackapi.Block {
	return []slackapi.Block{
		slackapi.NewSectionBlock(
			slackapi.NewTextBlockObject(slackapi.MarkdownType,
				text, false, false),
			nil, nil,
		),
	}
}

// PermissionButtonOfCard is the value of a permission button whose action id
// names a card. Those posted before have a request id there, and the answer as
// their value.
const PermissionButtonOfCard = "card"

// InputShown is the block_id of the buttons under a request's whole input. Not
// their value: a server of before it takes any but PermissionButtonOfCard for a
// request id.
const InputShown = "input_shown"

// PermissionRequest is a permission card as its message shows it.
type PermissionRequest struct {
	WorkspaceID, TaskID string
	CardID              string // the message that shows it, which its buttons name
	TaskURL             string
	Tool                string
	Label, Main         string // the command, path or address, and which it is
	Args                string
	Agent               string // the agent's own words
	// Whole says that all of the input is in Main and Args. Allow is offered
	// then alone; otherwise a link to the task is.
	Whole bool
	// Result is what became of it. It takes the place of the buttons.
	Result string
}

const (
	notWhole = "⚠️ This is not all of it. Open the task to read the rest before you allow it."
	noInput  = "⚠️ The agent did not send what it will do. Open the task to decide."
	// The same, once it is answered.
	wasNotWhole = "This is not all of it. The task has the rest."
	hadNoInput  = "The agent did not send what it would do."
)

// BuildPermissionRequestBlocks draws a permission request: what will run, the
// agent's words apart from it, and its buttons. The agent's own request id is
// not in them: it may be longer than Slack takes.
//
// All of it is plain text or preformatted, where Slack reads no marks, links or
// mentions.
func BuildPermissionRequestBlocks(r PermissionRequest) []slackapi.Block {
	blocks := []slackapi.Block{slackapi.NewSectionBlock(plainText("🔧 Tool call request: "+r.Tool), nil, nil)}
	code := func(label, text string) {
		if text != "" {
			blocks = append(blocks, slackapi.NewContextBlock("", plainText(label)),
				slackapi.NewRichTextBlock("", &slackapi.RichTextPreformatted{Type: slackapi.RTEPreformatted,
					Elements: []slackapi.RichTextSectionElement{slackapi.NewRichTextSectionTextElement(text, nil)}}))
		}
	}
	code(r.Label, r.Main)
	if r.Main == "" {
		code("Arguments", r.Args)
	} else {
		code("Other arguments", r.Args)
	}
	missing := ""
	switch settled := r.Result != ""; {
	case r.Main+r.Args == "" && settled:
		missing = hadNoInput
	case r.Main+r.Args == "":
		missing = noInput
	case !r.Whole && settled:
		missing = wasNotWhole
	case !r.Whole:
		missing = notWhole
	}
	if missing != "" {
		blocks = append(blocks, slackapi.NewSectionBlock(plainText(missing), nil, nil))
	}
	if r.Agent != "" {
		blocks = append(blocks, slackapi.NewContextBlock("", plainText("The agent's own words: "+r.Agent)))
	}
	if r.Result != "" {
		return append(blocks, BuildResultBlocks(r.Result)...)
	}
	answer := func(label, behavior string) slackapi.BlockElement {
		return slackapi.NewButtonBlockElement(fmt.Sprintf("task_permission:%s:%s:%s:%s", r.WorkspaceID, r.TaskID, r.CardID, behavior),
			PermissionButtonOfCard, slackapi.NewTextBlockObject(slackapi.PlainTextType, label, true, false))
	}
	if r.Whole {
		return append(blocks, slackapi.NewActionBlock(InputShown, answer("✅ Allow", "allow"), answer("❌ Deny", "deny")))
	}
	return append(blocks, slackapi.NewActionBlock("", answer("❌ Deny", "deny"), openButton(r.TaskURL)))
}

// plainText shows s as it is, ":emoji:" included.
func plainText(s string) *slackapi.TextBlockObject {
	return slackapi.NewTextBlockObject(slackapi.PlainTextType, s, false, false)
}

// BuildResultBlocks builds a simple outcome block replacing interactive buttons.
func BuildResultBlocks(text string) []slackapi.Block {
	return []slackapi.Block{
		slackapi.NewSectionBlock(
			slackapi.NewTextBlockObject(slackapi.MarkdownType, text, false, false),
			nil, nil,
		),
	}
}

// Link is label linked to url, in mrkdwn.
func Link(url, label string) string {
	return "<" + url + "|" + escapeMarkdown(label) + ">"
}

// BuildChannelNameFromWorkspace generates a Slack-safe private channel name.
// Format: agentrq-<slug(name, 60 chars)>-<base36(workspaceID)>
// The slug gives way so that the whole fits in Slack's 80 characters.
func BuildChannelNameFromWorkspace(name string, workspaceID int64) string {
	id36 := strings.ToLower(strconv.FormatInt(workspaceID, 36))
	slug := slugify(name)
	slug = slug[:min(len(slug), 60, 80-len("agentrq--")-len(id36))]
	// Trim trailing hyphens from truncation
	slug = strings.TrimRight(slug, "-")
	return fmt.Sprintf("agentrq-%s-%s", slug, id36)
}

// slugify converts a string to a Slack-safe slug (lowercase, alphanumeric + hyphens).
func slugify(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == ' ' || r == '_' || r == '-':
			b.WriteRune('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

func escapeMarkdown(s string) string {
	// Slack mrkdwn only needs minimal escaping
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package audit writes the audit trail: zerolog lines labelled "audit":1,
// so a log pipeline can keep them apart with one filter. Each line says who
// (user_id, base62, or actor), did what (action), to what, from where (ip)
// and with what outcome; never an email, a name, a token, a secret or a
// config value.
//
// Public, not internal, so an add-on in another module logs the same way.
package audit

import (
	"net"
	"net/http"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// Action names what was done. The constants below are the trail's whole
// vocabulary in core; an add-on names its own the same way.
type Action string

// Authentication.
const (
	AuthLogin   Action = "auth.login"
	AuthLogout  Action = "auth.logout"
	AdminLogin  Action = "admin.login"
	AdminLogout Action = "admin.logout"
)

// Access an app or an agent is given to a workspace.
const (
	OAuthConsentDecide  Action = "oauth.consent_decide"
	OAuthTokenIssue     Action = "oauth.token_issue"
	WorkspaceTokenIssue Action = "workspace.token_issue"
	WorkspaceIDReset    Action = "workspace.id_reset"
)

// Teams: everything done to one or for its members is team.<action>, so one
// prefix finds all of it.
const (
	TeamCreate            Action = "team.create"
	TeamRename            Action = "team.rename"
	TeamDelete            Action = "team.delete"
	TeamMemberRemove      Action = "team.member_remove"
	TeamLeave             Action = "team.leave"
	TeamInvitationCreate  Action = "team.invitation_create"
	TeamInvitationRevoke  Action = "team.invitation_revoke"
	TeamInvitationAccept  Action = "team.invitation_accept"
	TeamInvitationDecline Action = "team.invitation_decline"
	// TeamInvitationExpire is the server's: invitations past their time.
	TeamInvitationExpire Action = "team.invitation_expire"
	// TeamWorkspaceUpdate sets the mission and note a team workspace gives
	// the agents of the workspaces shared into it.
	TeamWorkspaceUpdate Action = "team.workspace_update"
	// What the team's agents get: its skills, and its Git Sync.
	TeamSkillGive            Action = "team.skill_give"
	TeamSkillImport          Action = "team.skill_import"
	TeamSkillDelete          Action = "team.skill_delete"
	TeamSkillFileSave        Action = "team.skill_file_save"
	TeamSkillFileDelete      Action = "team.skill_file_delete"
	TeamWorkspaceSkillUpdate Action = "team.workspace_skill_update"
	TeamGitSyncSave          Action = "team.git_sync_save"
	TeamGitSyncDelete        Action = "team.git_sync_delete"
)

// Credentials and integrations.
const (
	HookRegistrationCreate Action = "hook.registration_create"
	HookRegistrationDelete Action = "hook.registration_delete"
	HookTokenRotate        Action = "hook.token_rotate"
	GitHubConnect          Action = "github.connect"
	GitHubDisconnect       Action = "github.disconnect"
	GitLabConnect          Action = "gitlab.connect"
	GitLabDisconnect       Action = "gitlab.disconnect"
)

// The operator's actions and the server's configuration.
const (
	AdminConfigUpdate    Action = "admin.config_update"
	AdminLoginIconUpload Action = "admin.login_icon_upload"
	AdminHookCreate      Action = "admin.hook_create"
	AdminHookUpgrade     Action = "admin.hook_upgrade"
	AdminHookEnable      Action = "admin.hook_enable"
	AdminHookDelete      Action = "admin.hook_delete"
)

// Data leaving the server or being destroyed.
const (
	AccountExport      Action = "account.export"
	WorkspaceDelete    Action = "workspace.delete"
	WorkspaceArchive   Action = "workspace.archive"
	WorkspaceUnarchive Action = "workspace.unarchive"
)

// Machines: everything done on or to one is machine.<action>, so one prefix
// finds all of it.
const (
	// MachineEnrolmentCodeCreate mints the one-time code that adds a machine.
	MachineEnrolmentCodeCreate Action = "machine.enrolment_code_create"
	MachineEnrol               Action = "machine.enrol"
	MachineSettingsUpdate      Action = "machine.settings_update"
	MachineDelete              Action = "machine.delete"
	// MachineConnect is an agentrqd connecting with its machine token, or
	// refused; MachineDisconnect its connection ending.
	MachineConnect    Action = "machine.connect"
	MachineDisconnect Action = "machine.disconnect"
	// The machine's agentrqd, restarted or updated at somebody's request.
	MachineDaemonRestart Action = "machine.daemon_restart"
	MachineDaemonUpdate  Action = "machine.daemon_update"
	// Terminals: an agent's process on the machine and its screen.
	MachineTerminalStart       Action = "machine.terminal_start"
	MachineTerminalStop        Action = "machine.terminal_stop"
	MachineTerminalTicketIssue Action = "machine.terminal_ticket_issue"
	MachineTerminalAttach      Action = "machine.terminal_attach"
	MachineTerminalDetach      Action = "machine.terminal_detach"
	// MachineTerminalSweep is the server's own: terminals marked away, and
	// the records of lost and finished ones deleted.
	MachineTerminalSweep Action = "machine.terminal_sweep"
	// MachineForkFolderDelete is a merged fork's folder removed from the
	// machine.
	MachineForkFolderDelete Action = "machine.fork_folder_delete"
	// The agent CLIs on the machine: a sign-in, an API key, a custom agent,
	// the ACP gateway program.
	MachineAgentSignIn       Action = "machine.agent_sign_in"
	MachineAgentKeySave      Action = "machine.agent_key_save"
	MachineAgentKeyDelete    Action = "machine.agent_key_delete"
	MachineCustomAgentSave   Action = "machine.custom_agent_save"
	MachineCustomAgentDelete Action = "machine.custom_agent_delete"
	MachineACPGatewayUpdate  Action = "machine.acp_gateway_update"
	// HookRequestReceive is a request to a hook URL: accepted, with its delivery,
	// or refused, with why.
	HookRequestReceive Action = "hook.request_receive"
)

// Who acted, for the actor field: a person, the operator, an agent working
// for a person (user_id says whom), a machine, or the server itself.
const (
	ActorUser = "user"
	// ActorAdmin is the operator, signed in with the root access token.
	ActorAdmin = "admin"
	// ActorAgent is an agent, through MCP, acting for the user in user_id.
	ActorAgent = "agent"
	// ActorMachine is an agentrqd, enrolling with a code.
	ActorMachine = "machine"
	// ActorService is an outside service, calling a hook URL.
	ActorService = "service"
	// ActorSystem is the server acting on its own.
	ActorSystem = "system"
)

// Where a request came from, for the request_source field.
const (
	// RequestSourceAPI is the REST API: the app, the admin pages, scripts, agentrqd.
	RequestSourceAPI = "api"
	// RequestSourceMCP is a workspace's MCP server, and its OAuth.
	RequestSourceMCP = "mcp"
	// RequestSourceCoreMCP is the account-wide MCP server the supervisor uses.
	RequestSourceCoreMCP = "coremcp"
	// RequestSourceWebhook is a hook URL an outside service calls.
	RequestSourceWebhook = "webhook"
	// RequestSourceEvent is an event trigger, fired by an event another
	// workspace published.
	RequestSourceEvent = "event"
	// RequestSourceWorkflowStep is a step of a workflow, run as the one
	// before it ended.
	RequestSourceWorkflowStep = "workflow_step"
	// RequestSourceScheduler is a scheduled (cron) task coming due.
	RequestSourceScheduler = "scheduler"
	// RequestSourceSlack is a message from Slack.
	RequestSourceSlack = "slack"
	// RequestSourceInternal is the server's own work, on no request: a job, a worker.
	RequestSourceInternal = "internal"
)

// Success starts the audit line of an action that went through, at info,
// done by actor (ActorUser and the rest), from source (RequestSourceAPI and
// the rest). Add the fields that say who and to what, then call Msg.
//
// Built on zlog's global logger at each call, never on a copy taken
// earlier: the server replaces it at start, and tests swap it. A pooled
// event and appended bytes, so it allocates nothing.
func Success(a Action, actor, source string) *zerolog.Event {
	return log.Info().Int("audit", 1).Str("action", string(a)).Str("outcome", "success").Str("actor", actor).Str("request_source", source)
}

// Failure starts the audit line of an action that was refused or failed, at
// warn. reason is a short fixed code, like invalid_token: never text the
// client sent.
func Failure(a Action, actor, source, reason string) *zerolog.Event {
	return log.Warn().Int("audit", 1).Str("action", string(a)).Str("outcome", "failure").Str("actor", actor).Str("request_source", source).Str("reason", reason)
}

// RequestSuccess is Success for the net/http request r, with its client.
func RequestSuccess(r *http.Request, a Action, actor, source string) *zerolog.Event {
	return client(Success(a, actor, source), r)
}

// RequestFailure is Failure for the net/http request r, with its client;
// nil past the client's limit of refusal lines (ClientFailure).
func RequestFailure(r *http.Request, a Action, actor, source, reason string) *zerolog.Event {
	return ClientFailure(remoteIP(r), a, actor, source, reason).Str("user_agent", TrimUserAgent(r.UserAgent()))
}

// client adds where r came from: its address, from RemoteAddr, which the
// trusted-proxy middleware has already set to the client (no header is read
// for it), and the user agent it gave.
func client(e *zerolog.Event, r *http.Request) *zerolog.Event {
	return e.Str("ip", remoteIP(r)).Str("user_agent", TrimUserAgent(r.UserAgent()))
}

// remoteIP slices the address out of RemoteAddr, so nothing is allocated.
func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

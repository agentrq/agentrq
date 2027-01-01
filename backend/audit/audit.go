// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package audit writes the audit trail: zerolog lines labelled "audit":1,
// so a log pipeline can keep them apart with one filter. Each line says who
// (user_id, base62, or actor), did what (action), to what, from where (ip)
// and with what outcome; never an email, a name, a token, a secret or a
// config value. A signed-in person's line also says whose account they work
// on (account_id), which an add-on can make another than their own.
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
// vocabulary in core; an add-on names its own the same way, as Teams' do
// (team.create, team.workspace.skill.give ...).
type Action string

// Authentication.
const (
	AuthLogin  Action = "auth.login"
	AuthLogout Action = "auth.logout"
	// The session put on another account the person may work on, or back.
	AuthAccountSwitch Action = "auth.account.switch"
	AdminLogin        Action = "admin.login"
	AdminLogout       Action = "admin.logout"
)

// A signed-in person refused by the add-on that decides what they may do;
// only a refusal is written, with the scope asked about.
const AuthAccessDecide Action = "auth.access.decide"

// Access an app or an agent is given to a workspace.
const (
	AuthOAuthConsentDecide Action = "auth.oauth.consent.decide"
	AuthOAuthTokenIssue    Action = "auth.oauth.token.issue"
	WorkspaceTokenIssue    Action = "workspace.token.issue"
	WorkspaceIDReset       Action = "workspace.id.reset"
)

// Credentials and integrations.
const (
	AccountHookRegistrationCreate Action = "account.hook.registration.create"
	AccountHookRegistrationDelete Action = "account.hook.registration.delete"
	AccountHookTokenRotate        Action = "account.hook.token.rotate"
	AccountAgentTokensRevoke      Action = "account.agent_tokens.revoke"
	AccountGitHubConnect          Action = "account.github.connect"
	AccountGitHubDisconnect       Action = "account.github.disconnect"
	AccountGitLabConnect          Action = "account.gitlab.connect"
	AccountGitLabDisconnect       Action = "account.gitlab.disconnect"
)

// The operator's actions and the server's configuration.
const (
	AdminConfigUpdate       Action = "admin.config.update"
	AdminConfigRollback     Action = "admin.config.rollback"
	AdminConfigAdopt        Action = "admin.config.adopt"
	AdminConfigSecretRotate Action = "admin.config.secret.rotate"
	AdminLoginIconUpload    Action = "admin.login_icon.upload"
	AdminHookCreate         Action = "admin.hook.create"
	AdminHookUpgrade        Action = "admin.hook.upgrade"
	AdminHookEnable         Action = "admin.hook.enable"
	AdminHookDelete         Action = "admin.hook.delete"
	// Who may sign in to the admin pages, and the provider they do it with.
	AdminUserCreate    Action = "admin.user.create"
	AdminUserDelete    Action = "admin.user.delete"
	AdminOidcUpdate    Action = "admin.oidc.update"
	AdminTestEmailSend Action = "admin.test_email.send"
	// An email to every account: its test, its start and end, and how fast
	// they go.
	AdminMailingTestSend   Action = "admin.mailing_test.send"
	AdminMailingSend       Action = "admin.mailing.send"
	AdminMailingStop       Action = "admin.mailing.stop"
	AdminMailingRateUpdate Action = "admin.mailing.rate.update"
	// Everything stored encrypted was encrypted with a new key.
	AdminEncryptionKeyRotate Action = "admin.encryption_key.rotate"
	// Maintenance mode, in which only an admin writes.
	AdminMaintenanceStart  Action = "admin.maintenance.start"
	AdminMaintenanceUpdate Action = "admin.maintenance.update"
	AdminMaintenanceStop   Action = "admin.maintenance.stop"
)

// Data coming into the server.
const (
	// AccountImport is how an import ended, once for each that was approved, or
	// twice when the reply to its end was lost.
	AccountImport        Action = "account.import"
	AccountImportApprove Action = "account.import.approve"
	// AccountImportFileAdd is how the files an import had fetched ended,
	// once for all of them.
	AccountImportFileAdd Action = "account.import_file.add"
	// AccountImportFileStop is a person who stopped that.
	AccountImportFileStop Action = "account.import_file.stop"
	// The same of a file of an add-on's kind.
	AccountDataFileImport        Action = "account.data_file.import"
	AccountDataFileImportApprove Action = "account.data_file.import.approve"
	// The uploaded file of either, which waits in the file store.
	AccountImportFileStore  Action = "account.import.file.store"
	AccountImportFileDelete Action = "account.import.file.delete"
)

// Data leaving the server or being destroyed.
const (
	// AccountExport is how an export ended: taken whole, or broken off.
	AccountExport      Action = "account.export"
	AccountExportStart Action = "account.export.start"
	// The same of a file of an add-on's kind, such as a team's.
	AccountDataFileExport      Action = "account.data_file.export"
	AccountDataFileExportStart Action = "account.data_file.export.start"
	// AccountDelete is an account deleted by its owner.
	AccountDelete Action = "account.delete"
	// AccountDataDelete is everything an account owned deleted, the account
	// kept.
	AccountDataDelete Action = "account.data.delete"
	// AccountMoveStart is an account whose agents are being stopped for a move,
	// and AccountMove everything it had given to another account.
	AccountMoveStart Action = "account.move.start"
	AccountMove      Action = "account.move"
	WorkspaceDelete  Action = "workspace.delete"
	WorkspaceArchive Action = "workspace.archive"
	// WorkspaceMove is a workspace given to another account of its person's.
	WorkspaceMove Action = "workspace.move"
	// WorkspaceMerge is a workspace taken in by another of its name.
	WorkspaceMerge     Action = "workspace.merge"
	WorkspaceUnarchive Action = "workspace.unarchive"
)

// Machines: everything done on or to one is machine.<action>, so one prefix
// finds all of it.
const (
	// MachineEnrolmentCodeCreate mints the one-time code that adds a machine.
	MachineEnrolmentCodeCreate Action = "machine.enrolment_code.create"
	MachineEnrol               Action = "machine.enrol"
	MachineSettingsUpdate      Action = "machine.settings.update"
	MachineDelete              Action = "machine.delete"
	// Sent after somebody left the account, and replaced once it is used.
	MachineCredentialSend    Action = "machine.credential.send"
	MachineCredentialReplace Action = "machine.credential.replace"
	MachineCredentialRevoke  Action = "machine.credential.revoke"
	// The account's person said a held machine is theirs.
	MachineAccept Action = "machine.accept"
	// MachineConnect is an agentrqd connecting with its machine token, or
	// refused; MachineDisconnect its connection ending.
	MachineConnect    Action = "machine.connect"
	MachineDisconnect Action = "machine.disconnect"
	// The machine's agentrqd, restarted or updated at somebody's request.
	MachineDaemonRestart Action = "machine.daemon.restart"
	MachineDaemonUpdate  Action = "machine.daemon.update"
	// Terminals: an agent's process on the machine and its screen.
	MachineTerminalStart       Action = "machine.terminal.start"
	MachineTerminalStop        Action = "machine.terminal.stop"
	MachineTerminalInterrupt   Action = "machine.terminal.interrupt"
	MachineTerminalTicketIssue Action = "machine.terminal.ticket.issue"
	MachineTerminalAttach      Action = "machine.terminal.attach"
	MachineTerminalDetach      Action = "machine.terminal.detach"
	// MachineTerminalSweep is the server's own: terminals marked away, and
	// the records of lost and finished ones deleted.
	MachineTerminalSweep Action = "machine.terminal.sweep"
	// MachineForkFolderDelete is a merged fork's folder removed from the
	// machine.
	MachineForkFolderDelete Action = "machine.fork_folder.delete"
	// The agent CLIs on the machine: a sign-in, an API key, a custom agent,
	// the ACP gateway program.
	MachineAgentSignIn       Action = "machine.agent.sign_in"
	MachineAgentKeySave      Action = "machine.agent_key.save"
	MachineAgentKeyDelete    Action = "machine.agent_key.delete"
	MachineCustomAgentSave   Action = "machine.custom_agent.save"
	MachineCustomAgentDelete Action = "machine.custom_agent.delete"
	MachineACPGatewayUpdate  Action = "machine.acp_gateway.update"
	// AccountHookRequestReceive is a request to a hook URL: accepted, with its delivery,
	// or refused, with why.
	AccountHookRequestReceive Action = "account.hook.request.receive"
)

// Who acted, for the actor field: a person, the operator, an agent working
// for a person (user_id says whom), a machine, or the server itself.
const (
	ActorUser = "user"
	// ActorSysSuperAdmin is the operator, signed in with the root access token:
	// user_id 00000000001.
	ActorSysSuperAdmin = "sys_superadmin"
	// ActorSysAdmin is an admin the superadmin added, signed in with OIDC;
	// user_id is its id in _app_admins.
	ActorSysAdmin = "sys_admin"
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

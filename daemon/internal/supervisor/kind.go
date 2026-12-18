// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

// Package supervisor starts and stops agent processes.
//
// The daemon runs exactly three kinds of process, and this package is where a
// kind becomes a command line. That translation lives here, on the machine,
// rather than coming from the backend — the start request names a *kind* and
// carries validated parameters, never an argv. A backend that has been taken
// over therefore cannot ask for /bin/sh.
//
// Be clear-eyed about the size of that boundary. It genuinely stops "the
// server said run X". It does nothing about typing `sh` into a running
// claude-code session, which can run commands by design. Both halves are true
// and the second is not a reason to skip the first.
package supervisor

import (
	"errors"
	"fmt"
	"regexp"
)

// Kind is an agent this daemon knows how to run.
type Kind string

const (
	// KindClaudeCode mirrors the repository's `remote-claude` make target.
	KindClaudeCode Kind = "claude-code"
	// KindACPGateway mirrors `remote-agy`.
	KindACPGateway Kind = "acp-gateway"
	// KindACPLogin signs an acp-gateway agent in: `acp-gateway --login`, the
	// agent's own login in a terminal, and nothing else.
	KindACPLogin Kind = "acp-login"
)

// Errors from turning a request into a command.
var (
	ErrUnknownKind  = errors.New("supervisor: unknown agent kind")
	ErrBadParameter = errors.New("supervisor: parameter is not acceptable")
	ErrMissingParam = errors.New("supervisor: required parameter missing")
)

// Params are the values the backend may influence, and the only ones.
type Params struct {
	// Profile is the account the launch is for, whose custom agents an
	// acp-gateway agent id may name. [Supervisor.Start] sets it.
	Profile string
	// Workspace is the workspace name claude-code reports itself as.
	Workspace string
	// ServerName is the MCP server's name in .mcp.json, which is also what
	// `server:<name>` refers to on the command line. One decision, not two.
	ServerName string
	// Model is either kind's model, blank for the agent's own default.
	Model string
	// Effort is the reasoning level, blank for the agent's own default:
	// claude-code's, or a native ACP gateway's.
	Effort string
	// Autocompact is claude-code's auto-compact window, such as "600k",
	// blank for [DefaultAutocompact].
	Autocompact string
	// Agent is the acp-gateway's selection.
	Agent string
	// Mode is the session mode the acp-gateway's agent opens its sessions in,
	// blank for the agent's own.
	Mode string
	// AllowUnverified lets the acp-gateway install an agent with no checksum.
	AllowUnverified bool
	// AuthMethod is the sign-in method an acp-login session runs, and the one
	// an acp-gateway agent with a kept key signs in with.
	AuthMethod string
	// ACPVersion is the ACP version the acp-gateway runs: "1", the only one,
	// or blank for it.
	ACPVersion string
}

// safeParam is what an *identifier* may contain.
//
// Deliberately narrow, and checked rather than escaped. These values are
// destined for an argv, and while Go's exec does not go through a shell — so
// there is no quoting to get wrong — a parameter carrying a leading dash would
// be read as a flag by the program being run, which is its own way of turning
// a value into an instruction.
var safeParam = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// safeModel is what a *model id* may contain. The id comes from the agent's
// own list, and agents make them up: Cursor's are variant strings from its
// server, so an allow-list of characters refused them. It starts with a letter
// or digit, so it never arrives as a flag, and holds no control character, nor
// any character cmd.exe or a shell gives a meaning (npx is npx.cmd on Windows).
var safeModel = regexp.MustCompile("^[A-Za-z0-9][^\\x00-\\x1f\\x7f\"'`$%^&|<>!;\\\\]{0,255}$")

// safeName is what a *display name* may contain.
//
// Wider than safeParam, and it has to be: a workspace is called "Terminal
// probe" or "Q3 migration", because a person named it, and refusing every name
// with a space in it means refusing most real ones. Applying the identifier
// rule here was a genuine bug — the first launch against a real workspace
// failed on the space in its name.
//
// What it still refuses is what could change the meaning of the command
// rather than merely being unusual: a first character that is not a letter or
// digit (so a name can never arrive as a flag), and any control character (so
// a name cannot forge a line in a log or move a terminal's cursor). Everything
// between those is a name, and there is no shell for it to be dangerous in.
var safeName = regexp.MustCompile("^[\\p{L}\\p{N}][^\\x00-\\x1f\\x7f]{0,127}$")

// claudeEfforts are the levels `claude --effort` accepts.
var claudeEfforts = map[string]bool{"low": true, "medium": true, "high": true, "xhigh": true, "max": true}

// DefaultAutocompact is the auto-compact window claude-code starts with when
// the launch names none.
const DefaultAutocompact = "400k"

// claudeAutocompact is what this daemon lets `claude --autocompact` be: whole
// hundreds of thousands of tokens, from 100k to 900k.
var claudeAutocompact = regexp.MustCompile(`^[1-9]00k$`)

// checkParam validates an identifier, naming the field so a refusal is
// actionable.
func checkParam(field, value string) error {
	return check(safeParam, field, value)
}

// checkOptionalModel validates a model id's shape only when one was given.
// A field that is not mandatory must not gain a mandatory shape the moment
// it is empty.
func checkOptionalModel(value string) error {
	if value == "" {
		return nil
	}
	return check(safeModel, "model", value)
}

// checkName validates a human-chosen name.
func checkName(field, value string) error {
	return check(safeName, field, value)
}

func check(pattern *regexp.Regexp, field, value string) error {
	if value == "" {
		return fmt.Errorf("%w: %s", ErrMissingParam, field)
	}
	if !pattern.MatchString(value) {
		return fmt.Errorf("%w: %s=%q", ErrBadParameter, field, value)
	}
	return nil
}

// Command is the process to run.
type Command struct {
	Argv []string
	// NeedsMCPConfig reports whether this kind reads .mcp.json from its
	// working directory, and therefore whether the daemon has to write one
	// before starting it.
	//
	// Both kinds do. That is worth saying because it is easy to assume only
	// claude-code cares — the gateway takes its agent (and optionally a model)
	// on the command line, so it looks self-contained — and it is not: it
	// reads the workspace from the same file.
	NeedsMCPConfig bool
	// NeedsClaudeSettings reports whether this kind reads
	// .claude/settings.local.json, and therefore whether the daemon has to
	// pre-approve its MCP servers there before starting it.
	//
	// Only claude-code does, and this is where the two kinds part company. The
	// gateway asks for permission over ACP, which the workspace answers; it
	// never reads that file, so writing one for it would leave a folder
	// claiming settings nothing applies.
	NeedsClaudeSettings bool
}

// Resolve turns a kind and its parameters into a command line.
func Resolve(kind Kind, p Params) (Command, error) {
	switch kind {
	case KindClaudeCode:
		if err := checkName("workspace", p.Workspace); err != nil {
			return Command{}, err
		}
		if err := checkParam("serverName", p.ServerName); err != nil {
			return Command{}, err
		}
		if err := checkOptionalModel(p.Model); err != nil {
			return Command{}, err
		}
		if p.Effort != "" && !claudeEfforts[p.Effort] {
			return Command{}, fmt.Errorf("%w: effort=%q", ErrBadParameter, p.Effort)
		}
		autocompact := p.Autocompact
		if autocompact == "" {
			autocompact = DefaultAutocompact
		}
		if !claudeAutocompact.MatchString(autocompact) {
			return Command{}, fmt.Errorf("%w: autocompact=%q", ErrBadParameter, p.Autocompact)
		}
		// Native ACP is the gateway's mode; it means nothing to Claude Code.
		if p.ACPVersion != "" {
			return Command{}, fmt.Errorf("%w: acpVersion=%q", ErrBadParameter, p.ACPVersion)
		}
		// --dangerously-load-development-channels is always passed, confirmed
		// by the owner on 2026-09-15 when I asked whether a daemon should.
		//
		// It is what loads the `server:<name>` channel, which is the mechanism
		// by which the agent receives tasks at all — so without it this kind
		// starts and then does nothing, which is a worse failure than it
		// sounds because it looks like success.
		//
		// Recording that it was asked and answered rather than leaving it to
		// be rediscovered: a flag named "dangerously" appearing unconditionally
		// in a daemon should make a reader stop, and this comment is the answer
		// to why it is there.
		//
		// `server:<name>` names the MCP server in .mcp.json, which is why the
		// daemon writes that file and passes this argument as one step.
		argv := []string{"claude", "--name", p.Workspace}
		if p.Model != "" {
			argv = append(argv, "--model", p.Model)
		}
		if p.Effort != "" {
			argv = append(argv, "--effort", p.Effort)
		}
		argv = append(argv, "--autocompact", autocompact)
		return Command{
			Argv: append(argv,
				"--dangerously-load-development-channels",
				DevChannel(p),
			),
			NeedsMCPConfig:      true,
			NeedsClaudeSettings: true,
		}, nil

	case KindACPGateway:
		if err := checkParam("agent", p.Agent); err != nil {
			return Command{}, err
		}
		// Model is the gateway's own default when none is given — only the
		// agent picks which process runs at all, so it is the one parameter
		// this daemon can't leave unresolved.
		if err := checkOptionalModel(p.Model); err != nil {
			return Command{}, err
		}
		if p.Effort != "" && !claudeEfforts[p.Effort] {
			return Command{}, fmt.Errorf("%w: effort=%q", ErrBadParameter, p.Effort)
		}
		// ACP v1 is the gateway's only mode, so it needs no flag; blank, or a
		// session saved with "1", starts it the same way.
		if p.ACPVersion != "" && p.ACPVersion != "1" {
			return Command{}, fmt.Errorf("%w: acpVersion=%q", ErrBadParameter, p.ACPVersion)
		}
		if p.Mode != "" {
			if err := checkParam("mode", p.Mode); err != nil {
				return Command{}, err
			}
		}
		// A custom agent is started from its own command, which goes last,
		// after `--`; a registry agent by its id.
		head, tail := gatewayAgentArgs(p.Profile, p.Agent)
		argv := append(gatewayArgv(p.Profile), head...)
		if p.Model != "" {
			argv = append(argv, "--model", p.Model)
		}
		// The gateway hands it to AgentRQ in its upgrade headers.
		if p.Effort != "" {
			argv = append(argv, "--effort", p.Effort)
		}
		// Also handed to AgentRQ in the upgrade headers, which opens each
		// session in it.
		if p.Mode != "" {
			argv = append(argv, "--mode", p.Mode)
		}
		// Only an install from the registry is checked against a checksum.
		if p.AllowUnverified && tail == nil {
			argv = append(argv, "--allow-unverified-agent")
		}
		// The method a kept key signs it in with; the key is in its env.
		if p.AuthMethod != "" {
			if err := checkParam("authMethod", p.AuthMethod); err != nil {
				return Command{}, err
			}
			argv = append(argv, "--auth-method", p.AuthMethod)
		}
		argv = append(argv, tail...)
		// The gateway reads .mcp.json from its working directory, exactly as
		// claude-code does — `make remote-agy` works only because it is run
		// from the repository root, which has one. Without it the gateway
		// starts, prints "Could not find .mcp.json" and dies, which is a
		// launch that looks like it worked for about a second.
		return Command{
			Argv:           argv,
			NeedsMCPConfig: true,
		}, nil

	case KindACPLogin:
		if err := checkParam("agent", p.Agent); err != nil {
			return Command{}, err
		}
		if err := checkParam("authMethod", p.AuthMethod); err != nil {
			return Command{}, err
		}
		head, tail := gatewayAgentArgs(p.Profile, p.Agent)
		argv := append(gatewayArgv(p.Profile), head...)
		argv = append(argv, "--login", p.AuthMethod)
		if p.AllowUnverified && tail == nil {
			argv = append(argv, "--allow-unverified-agent")
		}
		// A login deals with the agent alone and reads no workspace's
		// config, so the folder is left as it is.
		return Command{Argv: append(argv, tail...)}, nil

	default:
		return Command{}, fmt.Errorf("%w: %q", ErrUnknownKind, kind)
	}
}

// DevChannel is the one channel a Claude Code session is started with: its
// workspace's MCP server. The development-channels warning is confirmed for
// it alone (#1446).
func DevChannel(p Params) string { return "server:" + p.ServerName }

// Kinds lists what this daemon will run, for `agentrqd status` and for
// answering the backend when it asks.
func Kinds() []Kind { return []Kind{KindClaudeCode, KindACPGateway, KindACPLogin} }

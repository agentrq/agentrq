// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// The command lines mirror the repository's own make targets, which is what
// keeps the first version honest: the daemon automates exactly what a person
// does by hand today.
func TestResolveMatchesTheMakeTargets(t *testing.T) {
	c, err := Resolve(KindClaudeCode, Params{Workspace: "agentrq-code", ServerName: "agentrq-workspace"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want := "claude --name agentrq-code --autocompact 400k --dangerously-load-development-channels server:agentrq-workspace"
	if got := strings.Join(c.Argv, " "); got != want {
		t.Errorf("argv = %q, want %q", got, want)
	}
	if !c.NeedsMCPConfig {
		t.Error("claude-code reads .mcp.json and must be marked as needing it")
	}

	g, err := Resolve(KindACPGateway, Params{Model: "gemini-3.8-flash-high", Agent: "antigravity-acp"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want = "npx -y @agentrq/acp-gateway@latest --agent antigravity-acp --model gemini-3.8-flash-high"
	if got := strings.Join(g.Argv, " "); got != want {
		t.Errorf("argv = %q, want %q", got, want)
	}
	g, err = Resolve(KindACPGateway, Params{Agent: "crow-cli", AllowUnverified: true})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want = "npx -y @agentrq/acp-gateway@latest --agent crow-cli --allow-unverified-agent"
	if got := strings.Join(g.Argv, " "); got != want {
		t.Errorf("argv = %q, want %q", got, want)
	}
	// Both kinds read it. `make remote-agy` works only because it is run from
	// the repository root, which has a .mcp.json — which is exactly why this
	// was easy to get wrong.
	if !g.NeedsMCPConfig {
		t.Error("acp-gateway does not ask for .mcp.json, and dies without one")
	}
}

// Confirmed by the owner: the daemon always passes it. The flag is what loads
// the `server:<name>` channel, which is how the agent receives tasks — without
// it the process starts and then does nothing, which is a worse failure than
// it sounds because it looks like success.
func TestDevelopmentChannelsFlagIsAlwaysPassedToClaude(t *testing.T) {
	c, err := Resolve(KindClaudeCode, Params{Workspace: "w", ServerName: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(c.Argv, " "), "--dangerously-load-development-channels") {
		t.Error("the flag is required for the channel to load, and was not passed")
	}

	// And only to claude-code: the gateway has no such flag, and passing an
	// unknown one to it would be a startup failure.
	g, err := Resolve(KindACPGateway, Params{Model: "m", Agent: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(g.Argv, " "), "dangerously") {
		t.Error("the flag leaked into the acp-gateway command")
	}
}

func TestResolveRefusesAnUnknownKind(t *testing.T) {
	for _, k := range []Kind{"", "bash", "sh", "claude", "acp"} {
		if _, err := Resolve(k, Params{}); !errors.Is(err, ErrUnknownKind) {
			t.Errorf("Resolve(%q) error = %v, want ErrUnknownKind", k, err)
		}
	}
}

func TestResolveRequiresItsParameters(t *testing.T) {
	tests := []struct {
		name string
		kind Kind
		p    Params
	}{
		{"claude without workspace", KindClaudeCode, Params{ServerName: "s"}},
		{"claude without server name", KindClaudeCode, Params{Workspace: "w"}},
		{"gateway without agent", KindACPGateway, Params{Model: "m"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Resolve(tc.kind, tc.p); !errors.Is(err, ErrMissingParam) {
				t.Errorf("error = %v, want ErrMissingParam", err)
			}
		})
	}
}

// Only the agent is mandatory: the model is the gateway's own selection to
// make when nobody names one, so a launch without it must succeed and must
// not emit a --model flag the gateway never asked for.
func TestGatewayWithoutModelIsAccepted(t *testing.T) {
	c, err := Resolve(KindACPGateway, Params{Agent: "a"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want := "npx -y @agentrq/acp-gateway@latest --agent a"
	if got := strings.Join(c.Argv, " "); got != want {
		t.Errorf("argv = %q, want %q", got, want)
	}
}

// A chosen model goes before the channel flag, and a blank one adds nothing,
// so Claude Code starts on its own default exactly as it did before.
func TestClaudeCodeTakesAnOptionalModel(t *testing.T) {
	c, err := Resolve(KindClaudeCode, Params{Workspace: "w", ServerName: "s", Model: "opus"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want := "claude --name w --model opus --autocompact 400k --dangerously-load-development-channels server:s"
	if got := strings.Join(c.Argv, " "); got != want {
		t.Errorf("argv = %q, want %q", got, want)
	}

	c, err = Resolve(KindClaudeCode, Params{Workspace: "w", ServerName: "s"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got := strings.Join(c.Argv, " "); strings.Contains(got, "--model") || strings.Contains(got, "--effort") {
		t.Errorf("argv = %q, want no --model or --effort when neither was chosen", got)
	}
}

// Every level Claude Code accepts is passed on, after the model.
func TestClaudeCodeTakesAnOptionalEffort(t *testing.T) {
	for _, effort := range []string{"low", "medium", "high", "xhigh", "max"} {
		c, err := Resolve(KindClaudeCode, Params{Workspace: "w", ServerName: "s", Model: "opus", Effort: effort})
		if err != nil {
			t.Fatalf("Resolve with effort %q: %v", effort, err)
		}
		want := "claude --name w --model opus --effort " + effort + " --autocompact 400k --dangerously-load-development-channels server:s"
		if got := strings.Join(c.Argv, " "); got != want {
			t.Errorf("argv = %q, want %q", got, want)
		}
	}
}

// A chosen auto-compact window replaces the 400k default, after the effort.
func TestClaudeCodeTakesAnAutocompactWindow(t *testing.T) {
	for _, window := range []string{"100k", "400k", "900k"} {
		c, err := Resolve(KindClaudeCode, Params{Workspace: "w", ServerName: "s", Effort: "high", Autocompact: window})
		if err != nil {
			t.Fatalf("Resolve with autocompact %q: %v", window, err)
		}
		want := "claude --name w --effort high --autocompact " + window + " --dangerously-load-development-channels server:s"
		if got := strings.Join(c.Argv, " "); got != want {
			t.Errorf("argv = %q, want %q", got, want)
		}
	}
}

// The window is whole hundreds of thousands up to 900k, so anything else is
// refused rather than passed on.
func TestClaudeCodeRefusesAnAutocompactWindowOutOfRange(t *testing.T) {
	for _, window := range []string{"auto", "50k", "1000k", "1m", "450k", "400", "--400k", "400K"} {
		if _, err := Resolve(KindClaudeCode, Params{Workspace: "w", ServerName: "s", Autocompact: window}); !errors.Is(err, ErrBadParameter) {
			t.Errorf("Resolve accepted autocompact %q, error = %v", window, err)
		}
	}
}

// Effort is a closed list, so anything else is refused rather than passed on.
func TestClaudeCodeRefusesAnUnknownEffort(t *testing.T) {
	for _, effort := range []string{"ultra", "HIGH", "--max", "high max"} {
		if _, err := Resolve(KindClaudeCode, Params{Workspace: "w", ServerName: "s", Effort: effort}); !errors.Is(err, ErrBadParameter) {
			t.Errorf("Resolve accepted effort %q, error = %v", effort, err)
		}
	}
}

// The values reach an argv. Go's exec does not go through a shell, so there is
// no quoting to get wrong — but a value starting with a dash would be read as
// a flag by the program being run, which is its own way of turning a parameter
// into an instruction.
func TestIdentifiersThatCouldBecomeFlagsOrWorseAreRefused(t *testing.T) {
	bad := []string{
		"--dangerously-skip-permissions", "-x", // would be read as flags
		"a b", "a;b", "a|b", "a&b", "$(id)", "`id`", // shell-shaped, refused anyway
		"a\nb", "a\x00b", // control characters
		"../escape", "/abs", // path-shaped
		strings.Repeat("a", 200), // absurd length
	}
	for _, v := range bad {
		if _, err := Resolve(KindACPGateway, Params{Model: v, Agent: "a"}); err == nil {
			t.Errorf("Resolve accepted model=%q", v)
		}
		if _, err := Resolve(KindClaudeCode, Params{Model: v, Workspace: "w", ServerName: "s"}); !errors.Is(err, ErrBadParameter) {
			t.Errorf("Resolve accepted a claude-code model=%q, error = %v", v, err)
		}
	}

	// Unlike a bad shape, an absent model is not refused — it is optional, and
	// an empty string is how "nobody chose one" arrives.
	if _, err := Resolve(KindACPGateway, Params{Model: "", Agent: "a"}); err != nil {
		t.Errorf("Resolve refused an absent model: %v", err)
	}
}

// Gateways name models `provider/model:variant`, and the launch form offers
// those ids from the agent's own list, so a launch with one must start
// (#1421). The agent stays an identifier.
func TestModelIdsTheGatewayReportsAreAccepted(t *testing.T) {
	for _, model := range []string{
		"openrouter/anthropic/claude-haiku-5.5", "Qwen/Qwen3-Coder", "llama3.2:latest",
		"openrouter/meta/llama:free", "model@2026-01-01", "a+b", "gemini-3.8-flash-high",
	} {
		cmd, err := Resolve(KindACPGateway, Params{Model: model, Agent: "a"})
		if err != nil {
			t.Errorf("Resolve refused gateway model=%q: %v", model, err)
		} else if !slices.Contains(cmd.Argv, model) {
			t.Errorf("argv %q does not pass model %q", cmd.Argv, model)
		}
		if _, err := Resolve(KindClaudeCode, Params{Model: model, Workspace: "w", ServerName: "s"}); err != nil {
			t.Errorf("Resolve refused claude-code model=%q: %v", model, err)
		}
	}
	if _, err := Resolve(KindACPGateway, Params{Agent: "a/b"}); !errors.Is(err, ErrBadParameter) {
		t.Errorf("Resolve accepted agent=%q, error = %v", "a/b", err)
	}
}

// A workspace name is chosen by a person, so the identifier rule is the wrong
// rule for it — the first launch against a real workspace failed on the space
// in "Terminal probe". What is still refused is what could change the meaning
// of the command rather than what is merely unusual.
func TestANameIsAllowedToLookLikeAName(t *testing.T) {
	good := []string{
		"Terminal probe", "Q3 migration", "AgentRQ — daemon", "客户端", "a b c",
		"it's mine", "release/2.0", "10% faster",
	}
	for _, v := range good {
		if _, err := Resolve(KindClaudeCode, Params{Workspace: v, ServerName: "s"}); err != nil {
			t.Errorf("Resolve refused the workspace name %q: %v", v, err)
		}
	}

	bad := map[string]string{
		"a leading dash arrives as a flag":   "--dangerously-skip-permissions",
		"a leading dash, however short":      "-x",
		"a newline can forge a log line":     "a\nb",
		"a NUL truncates":                    "a\x00b",
		"an escape can move a real terminal": "a\x1b[2Jb",
		"an absurd length":                   strings.Repeat("a", 200),
		"nothing at all":                     "",
	}
	for why, v := range bad {
		if _, err := Resolve(KindClaudeCode, Params{Workspace: v, ServerName: "s"}); err == nil {
			t.Errorf("Resolve accepted %q — %s", v, why)
		}
	}
}

func TestReasonableParametersAreAccepted(t *testing.T) {
	good := []string{"agentrq-code", "gemini-3.8-flash-high", "antigravity-acp", "a", "A1", "x.y_z-1"}
	for _, v := range good {
		if _, err := Resolve(KindACPGateway, Params{Model: v, Agent: v}); err != nil {
			t.Errorf("Resolve refused a reasonable value %q: %v", v, err)
		}
	}
}

// The refusal has to name the field, or somebody reads "parameter is not
// acceptable" and starts guessing which one.
func TestRefusalNamesTheParameter(t *testing.T) {
	_, err := Resolve(KindACPGateway, Params{Model: "a b", Agent: "ok"})
	if err == nil || !strings.Contains(err.Error(), "model") {
		t.Errorf("error = %v, want it to name the model parameter", err)
	}
}

func TestKindsListsWhatWillRun(t *testing.T) {
	ks := Kinds()
	if len(ks) != 3 {
		t.Fatalf("Kinds() = %v, want exactly the three the daemon runs", ks)
	}
}

// A sign-in runs the gateway's login and nothing else, and writes no config:
// it never reads a workspace.
func TestALoginRunsTheGatewaysLoginAndNothingElse(t *testing.T) {
	c, err := Resolve(KindACPLogin, Params{Agent: "claude-acp", AuthMethod: "claude-login"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(c.Argv, " "), "npx -y @agentrq/acp-gateway@latest --login claude-login --agent claude-acp"; got != want {
		t.Errorf("argv = %q, want %q", got, want)
	}
	if c.NeedsMCPConfig || c.NeedsClaudeSettings {
		t.Errorf("a login writes no config: %+v", c)
	}
	c, err = Resolve(KindACPLogin, Params{Agent: "crow-cli", AuthMethod: "login", AllowUnverified: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Argv[len(c.Argv)-1]; got != "--allow-unverified-agent" {
		t.Errorf("last arg = %q, want the unverified consent passed on", got)
	}
}

// No method installs the agent: its download shown, a login offered if it
// asks, its models listed at the end.
func TestALoginWithNoMethodInstallsTheAgent(t *testing.T) {
	c, err := Resolve(KindACPLogin, Params{Agent: "antigravity-acp"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(c.Argv, " "), "npx -y @agentrq/acp-gateway@latest --list-models --agent antigravity-acp"; got != want {
		t.Errorf("argv = %q, want %q", got, want)
	}
	if c.NeedsMCPConfig || c.NeedsClaudeSettings {
		t.Errorf("an install writes no config: %+v", c)
	}
}

func TestALoginNeedsASafeAgentAndMethod(t *testing.T) {
	for _, p := range []Params{
		{AuthMethod: "login"},
		{Agent: "-x", AuthMethod: "login"},
		{Agent: "claude-acp", AuthMethod: "--allow-unverified-agent"},
		{Agent: "claude-acp", AuthMethod: "a b"},
	} {
		if _, err := Resolve(KindACPLogin, p); err == nil {
			t.Errorf("Resolve(%+v) accepted it", p)
		}
	}
}

// ACP v1 is the gateway's only mode, so blank and "1" pass no flag.
func TestTheGatewayStartsInNativeACPMode(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    Params
		want string
	}{
		{"blank is v1", Params{Agent: "codex-acp"},
			"npx -y @agentrq/acp-gateway@latest --agent codex-acp"},
		{"v1 passes no flag", Params{Agent: "codex-acp", ACPVersion: "1", Model: "gpt-5"},
			"npx -y @agentrq/acp-gateway@latest --agent codex-acp --model gpt-5"},
		{"v1 passes the effort", Params{Agent: "claude-acp", ACPVersion: "1", Model: "opus", Effort: "high"},
			"npx -y @agentrq/acp-gateway@latest --agent claude-acp --model opus --effort high"},
		{"blank passes the effort too", Params{Agent: "claude-acp", Effort: "high"},
			"npx -y @agentrq/acp-gateway@latest --agent claude-acp --effort high"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Resolve(KindACPGateway, tc.p)
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if got := strings.Join(c.Argv, " "); got != tc.want {
				t.Errorf("argv = %q, want %q", got, tc.want)
			}
		})
	}
}

// Any other version is refused rather than passed on, and so is a version on
// Claude Code, where it means nothing.
func TestANativeACPVersionIsRefusedWhereItMeansNothing(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind Kind
		p    Params
	}{
		{"v2 is refused", KindACPGateway, Params{Agent: "a", ACPVersion: "2"}},
		{"any other version is refused", KindACPGateway, Params{Agent: "a", ACPVersion: "3"}},
		{"a flag is refused", KindACPGateway, Params{Agent: "a", ACPVersion: "--1"}},
		{"claude-code ignores nothing silently", KindClaudeCode, Params{Workspace: "w", ServerName: "s", ACPVersion: "1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Resolve(tc.kind, tc.p)
			if !errors.Is(err, ErrBadParameter) || !strings.Contains(err.Error(), "acpVersion") {
				t.Errorf("Resolve said %v, want a bad parameter naming acpVersion", err)
			}
		})
	}
}

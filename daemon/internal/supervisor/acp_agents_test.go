// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/agentrq/agentrq/daemon/wire"
)

// fakeNpx puts an executable called "npx" ahead of the real PATH that prints
// stdout verbatim and exits 0 — standing in for the real gateway so the
// decode path can be tested without a network. The real PATH stays behind it
// so the script's own "#!/bin/sh" and "cat" still resolve; only "npx" itself
// is shadowed.
func fakeNpx(t *testing.T, stdout string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fakeNpx writes a POSIX shell script")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\ncat <<'ACPGATEWAYJSON'\n" + stdout + "\nACPGATEWAYJSON\n"
	path := filepath.Join(dir, "npx")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake npx: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// A missing npx must answer with an empty list, never an error or a panic —
// this backs an autocomplete a person can always bypass by typing.
func TestListAcpAgentsFailsOpenWithNoNpx(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // a directory with nothing runnable in it
	if got := ListAcpAgents(context.Background()); got != nil {
		t.Errorf("ListAcpAgents = %v, want nil with no npx on PATH", got)
	}
}

func TestListAcpModelsFailsOpenWithNoNpx(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if got := ListAcpModels(context.Background(), t.TempDir(), "codex-acp", nil); !reflect.DeepEqual(got, wire.AcpModelsList{Agent: "codex-acp"}) {
		t.Errorf("ListAcpModels = %+v, want an empty answer with no npx on PATH", got)
	}
}

func TestListAcpAgentsParsesTheGatewaysJSON(t *testing.T) {
	fakeNpx(t, `{"agents":[{"id":"codex-acp","name":"Codex","runtimes":["npx"]},{"id":"kilo","name":"Kilo","runtimes":["npx","binary"]},{"id":"crow-cli","name":"crow-cli","runtimes":["binary"],"unverified":true}]}`)

	got := ListAcpAgents(context.Background())
	want := []wire.AcpAgent{
		{ID: "codex-acp", Name: "Codex", Runtimes: []string{"npx"}},
		{ID: "kilo", Name: "Kilo", Runtimes: []string{"npx", "binary"}},
		{ID: "crow-cli", Name: "crow-cli", Runtimes: []string{"binary"}, Unverified: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ListAcpAgents = %+v, want %+v", got, want)
	}
}

// Output this parser does not recognise — a gateway too old to know --json,
// which prints its table instead — is the same empty-list outcome as any
// other failure, not a crash.
func TestListAcpAgentsFailsOpenOnUnparseableOutput(t *testing.T) {
	fakeNpx(t, "  codex-acp   Codex — npx\n")

	if got := ListAcpAgents(context.Background()); got != nil {
		t.Errorf("ListAcpAgents = %v, want nil for output this daemon cannot parse", got)
	}
}

func TestListAcpModelsParsesTheGatewaysJSON(t *testing.T) {
	fakeNpx(t, `{"agent":"codex-acp","models":[{"id":"gpt-5.6-terra","name":"5.6 Terra","description":"Balanced","current":false},{"id":"gpt-5.5","name":"5.5","description":"","current":true}]}`)

	got := ListAcpModels(context.Background(), t.TempDir(), "codex-acp", nil).Models
	want := []wire.AcpModel{
		{ID: "gpt-5.6-terra", Name: "5.6 Terra", Description: "Balanced", Current: false},
		{ID: "gpt-5.5", Name: "5.5", Current: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ListAcpModels = %+v, want %+v", got, want)
	}
}

// Output this daemon cannot parse claims nothing about the agent.
func TestListAcpModelsFailsOpenOnUnparseableOutput(t *testing.T) {
	fakeNpx(t, "Models supported by codex-acp:\n")

	if got := ListAcpModels(context.Background(), t.TempDir(), "codex-acp", nil); !reflect.DeepEqual(got, wire.AcpModelsList{Agent: "codex-acp"}) {
		t.Errorf("ListAcpModels = %+v, want an empty answer", got)
	}
}

// The gateway's check answers for an agent it would not install or sign in.
func TestListAcpModelsReportsAnAgentNotReady(t *testing.T) {
	for _, tc := range []struct {
		out  string
		want wire.AcpModelsList
	}{
		{`{"agent":"cursor","models":[],"installed":false}`, wire.AcpModelsList{Agent: "cursor", Models: []wire.AcpModel{}, NotInstalled: true}},
		{`{"agent":"npx --no x","models":[],"signInRequired":true}`, wire.AcpModelsList{Agent: "cursor", Models: []wire.AcpModel{}, SignInRequired: true}},
		{`{"agent":"x","models":[],"installed":true}`, wire.AcpModelsList{Agent: "cursor", Models: []wire.AcpModel{}}},
	} {
		fakeNpx(t, tc.out)
		if got := ListAcpModels(context.Background(), t.TempDir(), "cursor", nil); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("ListAcpModels for %s = %+v, want %+v", tc.out, got, tc.want)
		}
	}
}

// agent reaches an argv exactly as the launch path's own --agent does, so a
// value that could be read as a flag is refused before os/exec ever sees it —
// checked here rather than assumed, because this is the one place besides the
// launch path itself that puts a value there.
func TestListAcpModelsRefusesAnUnsafeAgentWithoutRunningAnything(t *testing.T) {
	t.Setenv("PATH", "") // if this ran anything, there would be nothing to run it with
	for _, agent := range []string{"", "-x", "--dangerously-skip-permissions", "a b"} {
		if got := ListAcpModels(context.Background(), t.TempDir(), agent, nil); got.Models != nil || got.NotInstalled || got.SignInRequired {
			t.Errorf("ListAcpModels(%q) = %+v, want an empty answer", agent, got)
		}
	}
}

// scriptNpx puts a shell script called "npx" first on PATH, for a test that
// needs what the gateway was given, not only what it printed.
func scriptNpx(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("scriptNpx writes a POSIX shell script")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "npx"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatalf("write fake npx: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// An agent that needs its key to open a session gets it to list its models.
func TestListAcpModelsGivesTheAgentItsSavedKeys(t *testing.T) {
	scriptNpx(t, `printf '{"models":[{"id":"%s"}]}' "$MY_KEY"`)

	got := ListAcpModels(context.Background(), t.TempDir(), "codex-acp", []string{"MY_KEY=from-the-store"}).Models
	if len(got) != 1 || got[0].ID != "from-the-store" {
		t.Errorf("ListAcpModels = %+v, want the key reaching the gateway", got)
	}
}

func TestListAcpAuthMethodsParsesTheGatewaysJSON(t *testing.T) {
	fakeNpx(t, `{"agent":"npx -y glm","authMethods":[{"id":"z-ai","name":"Z.AI","description":"Set it","type":"agent"},{"id":"z_key","name":"Key","description":"","type":"env_var","vars":[{"name":"Z_AI_API_KEY","label":"Z.AI key","secret":true,"optional":false}],"link":"https://example.test/keys"}],"logout":true}`)

	got := ListAcpAuthMethods(context.Background(), "glm-acp-agent")
	want := wire.AcpAuthMethodsList{
		Agent: "glm-acp-agent",
		Methods: []wire.AcpAuthMethod{
			{ID: "z-ai", Name: "Z.AI", Description: "Set it", Type: "agent"},
			{ID: "z_key", Name: "Key", Type: "env_var", Link: "https://example.test/keys",
				Vars: []wire.AcpAuthVar{{Name: "Z_AI_API_KEY", Label: "Z.AI key", Secret: true}}},
		},
		Logout: true,
		Listed: true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ListAcpAuthMethods = %+v, want %+v", got, want)
	}
}

func TestListAcpAuthMethodsAsksTheGatewayForJSON(t *testing.T) {
	scriptNpx(t, `printf '{"authMethods":[{"id":"%s","name":"args","type":"agent"}]}' "$*"`)

	got := ListAcpAuthMethods(context.Background(), "claude-acp")
	if want := "-y @agentrq/acp-gateway@latest --list-auth-methods --agent claude-acp --json"; len(got.Methods) != 1 || got.Methods[0].ID != want {
		t.Errorf("the gateway was run with %+v, want %q", got.Methods, want)
	}
}

// Every failure is an empty answer that does not say it was listed, so the
// server keeps none of them.
func TestListAcpAuthMethodsFailsOpen(t *testing.T) {
	t.Run("no npx", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if got := ListAcpAuthMethods(context.Background(), "claude-acp"); got.Listed || got.Methods != nil {
			t.Errorf("ListAcpAuthMethods = %+v, want an unlisted empty answer", got)
		}
	})
	t.Run("a gateway too old for --json", func(t *testing.T) {
		fakeNpx(t, "  1. Log in (login) [terminal login]\n")
		if got := ListAcpAuthMethods(context.Background(), "claude-acp"); got.Listed || got.Methods != nil {
			t.Errorf("ListAcpAuthMethods = %+v, want an unlisted empty answer", got)
		}
	})
	t.Run("an agent that could be a flag", func(t *testing.T) {
		t.Setenv("PATH", "")
		for _, agent := range []string{"", "-x", "a b"} {
			if got := ListAcpAuthMethods(context.Background(), agent); got.Listed || got.Agent != agent {
				t.Errorf("ListAcpAuthMethods(%q) = %+v, want an unlisted empty answer", agent, got)
			}
		}
	})
}

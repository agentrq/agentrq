// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/agentrq/agentrq/daemon/wire"
)

// useGateway makes path the gateway for one test.
func useGateway(t *testing.T, path string) {
	t.Helper()
	SetGatewayProgram(path)
	t.Cleanup(func() { SetGatewayProgram("") })
}

// gatewayScript writes an executable acp-gateway that prints its own
// arguments as the one model, or agent, it knows.
func gatewayScript(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("writes a POSIX shell script")
	}
	path := filepath.Join(t.TempDir(), "acp-gateway")
	script := "#!/bin/sh\nprintf '{\"agents\":[{\"id\":\"%s\"}],\"models\":[{\"id\":\"%s\"}]}' \"$*\" \"$*\"\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCheckGatewayProgram(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX paths and modes")
	}
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(plain, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := CheckGatewayProgram(gatewayScript(t)); err != nil {
		t.Errorf("an executable: %v", err)
	}
	if err := CheckGatewayProgram("acp-gateway"); !errors.Is(err, ErrNotFullPath) {
		t.Errorf("a bare name: %v", err)
	}
	for _, bad := range []string{dir + "/a|b", dir, plain} {
		if err := CheckGatewayProgram(bad); !errors.Is(err, ErrBadParameter) {
			t.Errorf("%q: %v, want ErrBadParameter", bad, err)
		}
	}
	if err := CheckGatewayProgram(filepath.Join(dir, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing program: %v", err)
	}
}

// Every launch and lookup runs the program given instead of npx.
func TestAGivenGatewayReplacesNpx(t *testing.T) {
	gw := gatewayScript(t)
	useGateway(t, gw)
	t.Setenv("PATH", t.TempDir()) // no npx to fall back on

	cmd, err := Resolve(KindACPGateway, Params{Agent: "codex-acp", Model: "gpt-5"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{gw, "--agent", "codex-acp", "--model", "gpt-5"}; !reflect.DeepEqual(cmd.Argv, want) {
		t.Errorf("argv = %q, want %q", cmd.Argv, want)
	}
	if got := ListAcpAgents(context.Background(), ""); !reflect.DeepEqual(got, []wire.AcpAgent{{ID: "--list-agents --json"}}) {
		t.Errorf("agents = %+v", got)
	}
	got := ListAcpModels(context.Background(), "", t.TempDir(), "gemini")
	if len(got.Models) != 1 || got.Models[0].ID != "--list-models --agent gemini --json" {
		t.Errorf("models = %+v", got.Models)
	}

	useGateway(t, "")
	if got := gatewayArgv(); !reflect.DeepEqual(got, gatewayNpx) {
		t.Errorf("with none given = %q, want npx", got)
	}
}

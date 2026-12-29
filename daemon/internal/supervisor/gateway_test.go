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
	"strings"
	"testing"
	"time"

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
	if got := gatewayArgv(""); !reflect.DeepEqual(got, gatewayNpx) {
		t.Errorf("with none given = %q, want npx", got)
	}
}

// useGatewayDir points the profiles' settings at a fresh folder for one test.
func useGatewayDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "gateway")
	SetGatewayDir(dir)
	t.Cleanup(func() { SetGatewayDir("") })
	return dir
}

// A profile's own program wins over the machine's, which wins over npx, and
// only for that profile.
func TestAProfilesGatewayIsItsOwn(t *testing.T) {
	mine, machine := gatewayScript(t), gatewayScript(t)
	useGatewayDir(t)
	useGateway(t, machine)

	if err := SetProfileGateway("work", mine); err != nil {
		t.Fatal(err)
	}
	if got := gatewayArgv("work"); !reflect.DeepEqual(got, []string{mine}) {
		t.Errorf("work = %q, want its own", got)
	}
	if got := gatewayArgv("home"); !reflect.DeepEqual(got, []string{machine}) {
		t.Errorf("home = %q, want the machine's", got)
	}
	cmd, err := Resolve(KindACPGateway, Params{Profile: "work", Agent: "codex-acp"})
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Argv[0] != mine {
		t.Errorf("launch argv = %q", cmd.Argv)
	}
	if got := ListAcpAgents(context.Background(), "work"); len(got) != 1 || got[0].ID != "--list-agents --json" {
		t.Errorf("agents = %+v", got)
	}
	if got, err := ProfileGateway("work"); got != mine || err != nil {
		t.Errorf("ProfileGateway = %q, %v", got, err)
	}
	if GatewayDefault() != machine {
		t.Errorf("default = %q", GatewayDefault())
	}

	// Cleared, twice: the second finds nothing to remove.
	for range 2 {
		if err := SetProfileGateway("work", ""); err != nil {
			t.Fatal(err)
		}
	}
	if got := gatewayArgv("work"); !reflect.DeepEqual(got, []string{machine}) {
		t.Errorf("cleared = %q, want the machine's", got)
	}
}

func TestSetProfileGatewayRefuses(t *testing.T) {
	if err := SetProfileGateway("work", "acp-gateway"); !errors.Is(err, ErrNotFullPath) {
		t.Errorf("a bare name: %v", err)
	}
	// No folder given.
	if err := SetProfileGateway("work", ""); !errors.Is(err, ErrNoGatewayFile) {
		t.Errorf("no folder: %v", err)
	}
	useGatewayDir(t)
	if err := SetProfileGateway("../x", ""); !errors.Is(err, ErrNoGatewayFile) {
		t.Errorf("a profile with no file: %v", err)
	}
	if got, err := ProfileGateway("../x"); got != "" || err != nil {
		t.Errorf("ProfileGateway(no file) = %q, %v", got, err)
	}
}

func TestSetProfileGatewayCannotWrite(t *testing.T) {
	gw := gatewayScript(t)
	// The folder is a file: nothing can be made in it.
	blocker := filepath.Join(t.TempDir(), "gateway")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	SetGatewayDir(blocker)
	t.Cleanup(func() { SetGatewayDir("") })
	if err := SetProfileGateway("work", gw); err == nil {
		t.Error("set in a folder that is a file: no error")
	}
	// Nor removed from: the path under it is not a folder.
	if err := SetProfileGateway("work", ""); err == nil {
		t.Error("clear in a folder that is a file: no error")
	}
}

// A file that cannot be read, or names a program that cannot run, is no
// setting: the machine's program runs, and the read says why.
func TestAnUnreadableProfileGatewayIsNone(t *testing.T) {
	dir := useGatewayDir(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "work.json")
	for name, body := range map[string]string{
		"not JSON":      "{",
		"not a program": `{"program": "relative/acp-gateway"}`,
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := ProfileGateway("work"); got != "" || err == nil {
			t.Errorf("%s: ProfileGateway = %q, %v", name, got, err)
		}
		if got := gatewayArgv("work"); !reflect.DeepEqual(got, gatewayNpx) {
			t.Errorf("%s: argv = %q, want npx", name, got)
		}
	}
	// A folder where the file should be cannot be read at all.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ProfileGateway("work"); err == nil {
		t.Error("a folder: no error")
	}
}

func TestForgetProfile(t *testing.T) {
	// No folders given: nothing to remove.
	if err := ForgetProfile("work"); err != nil {
		t.Fatal(err)
	}
	gwDir := useGatewayDir(t)
	agentsDir := filepath.Join(t.TempDir(), "agents")
	SetCustomAgentsDir(agentsDir)
	t.Cleanup(func() { SetCustomAgentsDir("") })
	keysDir := useKeysDir(t)
	for _, d := range []string{gwDir, agentsDir, keysDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{"work", "home"} {
			if err := os.WriteFile(filepath.Join(d, p+".json"), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := ForgetProfile("work"); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{gwDir, agentsDir, keysDir} {
		if _, err := os.Stat(filepath.Join(d, "work.json")); !os.IsNotExist(err) {
			t.Errorf("%s/work.json left: %v", d, err)
		}
		if _, err := os.Stat(filepath.Join(d, "home.json")); err != nil {
			t.Errorf("%s/home.json removed: %v", d, err)
		}
	}
	// Twice: nothing left is no error.
	if err := ForgetProfile("work"); err != nil {
		t.Fatal(err)
	}
}

var realGatewayNodeVersion = GatewayNodeVersion

func TestGatewayNodeVersions(t *testing.T) {
	was := GatewayNodeVersion
	t.Cleanup(func() { GatewayNodeVersion = was })
	for _, tt := range []struct {
		version string
		want    string
	}{
		{"v22.0.0\n", ""},
		{"v24.11.1\r\n", ""},
		{"v21.7.3", "Found v21.7.3"},
		{"v9.0.0", "Found v9.0.0"},
		{"v25.0.0-nightly20250901abcdef\n", ""},
		{"Using node v18.0.0\nv22.11.0\n", ""},
		{"v21.0.0-custom-secret", "Found v21.0.0."},
		{"v99999999999999999999.0.0", "Found v9999"},
		{"v22.bad", ""},
		{"", ""},
	} {
		GatewayNodeVersion = func(context.Context, string, []string) ([]byte, error) {
			return []byte(tt.version), nil
		}
		err := checkGatewayNode(t.Context(), "", nil)
		if tt.want == "" {
			if err != nil {
				t.Errorf("%q: %v", tt.version, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: got %v, want %q", tt.version, err, tt.want)
		}
	}
}

// A check that ran out of time says nothing about Node, so npx still starts.
func TestASlowNodeCheckRefusesNothing(t *testing.T) {
	was := gatewayNodeWait
	gatewayNodeWait = 50 * time.Millisecond
	t.Cleanup(func() { gatewayNodeWait = was })
	bin := t.TempDir()
	// Windows ends the script alone, so what it waits on must end by itself.
	writeNode(t, bin, "sleep 30", "ping -n 3 127.0.0.1 >nul")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	env := os.Environ()
	if _, err := realGatewayNodeVersion(t.Context(), bin, env); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a check that ran out of time = %v", err)
	}
	use(t, realGatewayNodeVersion)
	if err := checkGatewayNode(t.Context(), bin, env); err != nil {
		t.Fatalf("a slow check refused the launch: %v", err)
	}
}

// writeNode puts a node in bin that runs the script for this system.
func writeNode(t *testing.T, bin, sh, bat string) {
	t.Helper()
	name, script := "node", "#!/bin/sh\n"+sh+"\n"
	if runtime.GOOS == "windows" {
		name, script = "node.bat", "@echo off\r\n"+bat+"\r\n"
	}
	if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func use(t *testing.T, version func(context.Context, string, []string) ([]byte, error)) {
	t.Helper()
	was := GatewayNodeVersion
	GatewayNodeVersion = version
	t.Cleanup(func() { GatewayNodeVersion = was })
}

// Refused before its folder is made: the server never hears of a folder left
// by a launch that did not run, so nothing would remove it.
func TestAForkRefusedForItsNodeLeavesNoFolder(t *testing.T) {
	parent := t.TempDir()
	var asked string
	use(t, func(_ context.Context, dir string, _ []string) ([]byte, error) {
		asked = dir
		return []byte("v20.19.0"), nil
	})
	s := New(nil, 0, 0)
	s.Home = t.TempDir()
	s.PrepareDir = func(context.Context, string, string, string, Progress) (string, error) {
		t.Error("made the folder of a fork that was then refused")
		return "", errors.New("made")
	}
	req := gatewayRequest(t, 1)
	req.Dir, req.Fork = "", &wire.ForkSpec{ID: "0jUM5wEc1Hl", From: parent}
	if _, err := s.Start(t.Context(), "work", req); err == nil || !strings.Contains(err.Error(), "v20.19.0") {
		t.Fatalf("Start = %v", err)
	}
	if asked != parent || s.Count() != 0 {
		t.Fatalf("checked %q, want %q; sessions = %d", asked, parent, s.Count())
	}
}

// Restores run on the link's frame loop, which must not wait for Node.
func TestARestoredGatewayIsNotCheckedAgain(t *testing.T) {
	use(t, func(context.Context, string, []string) ([]byte, error) {
		t.Error("asked Node its version for a restored agent")
		return nil, nil
	})
	st := &recordingStarter{}
	req := gatewayRequest(t, 1)
	req.Restored = true
	if _, err := New(st.start, 0, 0).Start(t.Context(), "work", req); err != nil {
		t.Fatal(err)
	}
	_, tty := st.last()
	tty.exit(0, nil)
}

func TestGatewayChecksNodeBeforeLaunch(t *testing.T) {
	use(t, realGatewayNodeVersion)
	dir := t.TempDir()
	bin := t.TempDir()
	if runtime.GOOS == "windows" {
		t.Setenv("PATH", bin) // no login shell is read there
	} else {
		t.Setenv("PATH", t.TempDir())
		withProfileEnv(t, "PATH="+bin)
	}
	// What tells the script it runs in the launch folder.
	if err := os.WriteFile(filepath.Join(dir, "here"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	st := &recordingStarter{}
	s := New(st.start, 1, 1)
	req := wire.StartSession{
		SessionID: 7, Kind: string(KindACPGateway), Agent: "a", Dir: dir,
		MCPURL: testURL, ServerName: "agentrq-workspace",
	}
	start := func(want string) wire.SessionState {
		t.Helper()
		rep := &recordingReporter{}
		if err := s.Handle(t.Context(), "work", control(t, wire.OpStartSession, req), rep); err != nil {
			t.Fatal(err)
		}
		return rep.waitFor(t, want)
	}
	node := func(says, status string) {
		t.Helper()
		writeNode(t, bin,
			"[ \"$1\" = --version ] && [ -f here ] || exit 1\necho "+says+"\nexit "+status,
			"if not \"%~1\"==\"--version\" exit /b 1\r\nif not exist here exit /b 1\r\necho "+says+"\r\nexit /b "+status)
	}
	if got := start("failed"); !strings.Contains(got.Error, "Node.js 22") {
		t.Fatalf("missing node: %+v", got)
	}
	node("private-output", "1")
	if got := start("failed"); !strings.Contains(got.Error, "node --version") || strings.Contains(got.Error, "private-output") {
		t.Fatalf("failed probe: %+v", got)
	}
	node("v20.19.0", "0")
	if got := start("failed"); !strings.Contains(got.Error, "Node.js 22") || !strings.Contains(got.Error, "v20.19.0") {
		t.Fatalf("old node: %+v", got)
	}
	if len(st.specs) != 0 || s.Owns("work", req.SessionID) {
		t.Fatal("refused launch spawned a terminal or kept the reservation")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("refused launch left %v, %v", entries, err)
	}
	node("v22.0.0", "0")
	start("running")
	_, tty := st.last()
	tty.exit(0, nil)
}

func TestOnlyNpxLaunchesCheckNode(t *testing.T) {
	was := GatewayNodeVersion
	t.Cleanup(func() { GatewayNodeVersion = was })
	GatewayNodeVersion = func(context.Context, string, []string) ([]byte, error) {
		return []byte("v18.0.0"), nil
	}
	st := &recordingStarter{}
	s := New(st.start, 0, 0)
	login := gatewayRequest(t, 1)
	login.Kind, login.Params.AuthMethod = KindACPLogin, "terminal-login"
	if _, err := s.Start(t.Context(), "work", login); err == nil || !strings.Contains(err.Error(), "v18.0.0") {
		t.Fatalf("sign-in with old node: %v", err)
	}
	useGateway(t, os.Args[0])
	for _, req := range []Request{login, gatewayRequest(t, 2), claudeRequest(t, 3)} {
		if _, err := s.Start(t.Context(), "work", req); err != nil {
			t.Fatalf("%s: %v", req.Kind, err)
		}
		_, tty := st.last()
		tty.exit(0, nil)
	}
}

func TestStopDuringGatewayNodeCheck(t *testing.T) {
	was := GatewayNodeVersion
	t.Cleanup(func() { GatewayNodeVersion = was })
	s := New(nil, 0, 0)
	GatewayNodeVersion = func(ctx context.Context, _ string, _ []string) ([]byte, error) {
		if err := s.Kill(1); err != nil {
			t.Fatal(err)
		}
		return nil, ctx.Err()
	}
	_, err := s.Start(t.Context(), "work", gatewayRequest(t, 1))
	if !errors.Is(err, ErrStoppedWhileStarting) || s.Count() != 0 {
		t.Fatalf("Start = %v, sessions = %d", err, s.Count())
	}
}

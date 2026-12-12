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
	"strconv"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/daemon/wire"
)

// me is the profile these tests keep custom agents for.
const me = "me"

// abs is a full path to a program, on the OS the test runs on.
func abs(elem ...string) string {
	root := "/opt/agents"
	if runtime.GOOS == "windows" {
		root = `C:\agents`
	}
	return filepath.Join(append([]string{root}, elem...)...)
}

// useAgentsFile points the package at a fresh folder, answers the file of
// profile me, and takes any program for one that exists unless a test says
// otherwise.
func useAgentsFile(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "agents")
	SetCustomAgentsDir(dir)
	exists := programExists
	programExists = func(string) bool { return true }
	t.Cleanup(func() {
		SetCustomAgentsDir("")
		programExists = exists
	})
	return filepath.Join(dir, me+".json")
}

func mustSave(t *testing.T, a wire.CustomAgent) []wire.CustomAgent {
	t.Helper()
	agents, err := SaveCustomAgent(me, a)
	if err != nil {
		t.Fatalf("SaveCustomAgent(%+v): %v", a, err)
	}
	return agents
}

func TestCheckCustomAgent(t *testing.T) {
	long := make([]string, 65)
	for i := range long {
		long[i] = "x"
	}
	for _, tc := range []struct {
		name string
		a    wire.CustomAgent
		err  error
	}{
		{"a plain agent", wire.CustomAgent{ID: "bub", Name: "Bub ACP", Command: []string{abs("bub-acp-server"), "--port", "0"}}, nil},
		{"a full path with a space", wire.CustomAgent{ID: "bub", Command: []string{abs("Program Files", "bub", "bub.exe")}}, nil},
		{"a name on PATH", wire.CustomAgent{ID: "bub", Command: []string{"bub-acp-server"}}, ErrNotFullPath},
		{"a relative path", wire.CustomAgent{ID: "bub", Command: []string{"./bub-acp-server"}}, ErrNotFullPath},
		{"no id", wire.CustomAgent{Command: []string{abs("bub")}}, ErrMissingParam},
		{"an id that is a flag", wire.CustomAgent{ID: "--agent", Command: []string{abs("bub")}}, ErrBadParameter},
		{"a name with a control character", wire.CustomAgent{ID: "bub", Name: "Bub\nx", Command: []string{abs("bub")}}, ErrBadParameter},
		{"no command", wire.CustomAgent{ID: "bub"}, ErrMissingParam},
		{"an empty program", wire.CustomAgent{ID: "bub", Command: []string{""}}, ErrMissingParam},
		{"a program that is a flag", wire.CustomAgent{ID: "bub", Command: []string{"--agent"}}, ErrNotFullPath},
		{"an empty word", wire.CustomAgent{ID: "bub", Command: []string{abs("bub"), ""}}, ErrBadParameter},
		{"a shell pipe", wire.CustomAgent{ID: "bub", Command: []string{abs("bub"), "|", "sh"}}, ErrBadParameter},
		{"a cmd.exe variable", wire.CustomAgent{ID: "bub", Command: []string{abs("bub"), "%PATH%"}}, ErrBadParameter},
		{"a quote", wire.CustomAgent{ID: "bub", Command: []string{abs("bub"), `x"`}}, ErrBadParameter},
		{"a word too long", wire.CustomAgent{ID: "bub", Command: []string{abs("bub"), strings.Repeat("a", 1025)}}, ErrBadParameter},
		{"too many words", wire.CustomAgent{ID: "bub", Command: long}, ErrBadParameter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := CheckCustomAgent(tc.a); !errors.Is(err, tc.err) {
				t.Errorf("CheckCustomAgent = %v, want %v", err, tc.err)
			}
		})
	}
}

func TestCustomAgentsAreKeptInTheirFile(t *testing.T) {
	path := useAgentsFile(t)

	if agents, err := CustomAgents(me); err != nil || len(agents) != 0 {
		t.Fatalf("a machine with no file listed %v, %v", agents, err)
	}
	mustSave(t, wire.CustomAgent{ID: "bub", Name: "Bub", Command: []string{abs("bub-acp-server")}})
	mustSave(t, wire.CustomAgent{ID: "other", Command: []string{abs("other-acp")}})
	// The same id again replaces it, where it was.
	got := mustSave(t, wire.CustomAgent{ID: "bub", Name: "Bub 2", Command: []string{abs("bub-acp-server"), "--v2"}})
	want := []wire.CustomAgent{
		{ID: "bub", Name: "Bub 2", Command: []string{abs("bub-acp-server"), "--v2"}},
		{ID: "other", Command: []string{abs("other-acp")}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("saved %+v, want %+v", got, want)
	}
	if read, err := CustomAgents(me); err != nil || !reflect.DeepEqual(read, want) {
		t.Errorf("read back %+v, %v", read, err)
	}

	got, err := RemoveCustomAgent(me, "bub")
	if err != nil || !reflect.DeepEqual(got, want[1:]) {
		t.Errorf("RemoveCustomAgent = %+v, %v", got, err)
	}
	// Removing what is not there is no error.
	if got, err := RemoveCustomAgent(me, "bub"); err != nil || len(got) != 1 {
		t.Errorf("removing it twice = %+v, %v", got, err)
	}
	if fi, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0) {
		t.Errorf("agents.json: %v, %v", fi, err)
	}
}

func TestSavingRefusesAProgramNotOnTheMachine(t *testing.T) {
	path := useAgentsFile(t)
	programExists = func(string) bool { return false }
	if _, err := SaveCustomAgent(me, wire.CustomAgent{ID: "bub", Command: []string{abs("bub-acp-server")}}); !errors.Is(err, ErrProgramNotFound) {
		t.Errorf("SaveCustomAgent = %v, want ErrProgramNotFound", err)
	}
	if _, err := SaveCustomAgent(me, wire.CustomAgent{ID: "bub"}); !errors.Is(err, ErrMissingParam) {
		t.Errorf("an agent with no command = %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("a refused save wrote the file: %v", err)
	}
}

func TestSavingIsBounded(t *testing.T) {
	useAgentsFile(t)
	for i := range MaxCustomAgents {
		mustSave(t, wire.CustomAgent{ID: "a" + strings.Repeat("x", i), Command: []string{abs("p")}})
	}
	if _, err := SaveCustomAgent(me, wire.CustomAgent{ID: "one-more", Command: []string{abs("p")}}); !errors.Is(err, ErrBadParameter) {
		t.Errorf("one past the cap = %v", err)
	}
	// Replacing one is still allowed at the cap.
	mustSave(t, wire.CustomAgent{ID: "a", Command: []string{abs("q")}})
}

func TestChangesNeedAFile(t *testing.T) {
	if _, err := SaveCustomAgent(me, wire.CustomAgent{ID: "bub", Command: []string{abs("bub")}}); !errors.Is(err, ErrNoCustomAgentsFile) {
		t.Errorf("SaveCustomAgent with no folder = %v", err)
	}
	if _, err := RemoveCustomAgent(me, "bub"); !errors.Is(err, ErrNoCustomAgentsFile) {
		t.Errorf("RemoveCustomAgent with no folder = %v", err)
	}
	if agents, err := CustomAgents(me); err != nil || agents != nil {
		t.Errorf("CustomAgents with no folder = %v, %v", agents, err)
	}
	// A profile that cannot name a file has none, even with a folder.
	useAgentsFile(t)
	if _, err := SaveCustomAgent("../x", wire.CustomAgent{ID: "bub", Command: []string{abs("bub")}}); !errors.Is(err, ErrNoCustomAgentsFile) {
		t.Errorf("SaveCustomAgent for ../x = %v", err)
	}
}

// One account's custom agents are never another's, on the same machine.
func TestCustomAgentsAreKeptPerProfile(t *testing.T) {
	useAgentsFile(t)
	mustSave(t, wire.CustomAgent{ID: "codex-acp", Command: []string{abs("my-codex")}})

	if agents, err := CustomAgents("other"); err != nil || len(agents) != 0 {
		t.Errorf("another profile lists %+v, %v", agents, err)
	}
	if got := withCustomAgents("other", []wire.AcpAgent{{ID: "codex-acp", Name: "Codex"}}); len(got) != 1 || got[0].Name != "Codex" {
		t.Errorf("another profile's list = %+v", got)
	}
	cmd, err := Resolve(KindACPGateway, Params{Profile: "other", Agent: "codex-acp"})
	if err != nil || !strings.Contains(strings.Join(cmd.Argv, " "), "--agent codex-acp") {
		t.Errorf("another profile launches %v, %v", cmd.Argv, err)
	}
	cmd, _ = Resolve(KindACPGateway, Params{Profile: me, Agent: "codex-acp"})
	if !strings.HasSuffix(strings.Join(cmd.Argv, " "), "-- "+abs("my-codex")) {
		t.Errorf("the profile that added it launches %v", cmd.Argv)
	}
}

func TestAFileThatIsNotJSONIsReportedAndLeftAlone(t *testing.T) {
	path := useAgentsFile(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := CustomAgents(me); err == nil {
		t.Error("CustomAgents read a file that is not JSON")
	}
	if _, err := SaveCustomAgent(me, wire.CustomAgent{ID: "y", Command: []string{abs("p")}}); err == nil {
		t.Error("a save replaced a file that is not JSON")
	}
	if b, _ := os.ReadFile(path); string(b) != "{" {
		t.Errorf("the file is now %q", b)
	}
	cmd, err := Resolve(KindACPGateway, Params{Profile: me, Agent: "codex-acp"})
	if err != nil || !strings.Contains(strings.Join(cmd.Argv, " "), "--agent codex-acp") {
		t.Errorf("a registry agent = %v, %v", cmd.Argv, err)
	}
}

// An entry that cannot run, such as a hand edit, is left out, and takes
// none of the others with it; the next change clears it.
func TestABadEntryIsLeftOutAndTheRestStillRun(t *testing.T) {
	path := useAgentsFile(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	content := `{"agents":[{"id":"--x","command":["p"]},{"id":"bub","command":[` + strconv.Quote(abs("bub-acp-server")) + `]},{"id":"x","command":["p|q"]}]}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	agents, err := CustomAgents(me)
	if err == nil || !strings.Contains(err.Error(), "left out 2 agent(s)") || len(agents) != 1 || agents[0].ID != "bub" {
		t.Errorf("CustomAgents = %+v, %v", agents, err)
	}
	cmd, _ := Resolve(KindACPGateway, Params{Profile: me, Agent: "bub"})
	if !strings.HasSuffix(strings.Join(cmd.Argv, " "), "-- "+abs("bub-acp-server")) {
		t.Errorf("the good agent launches %v", cmd.Argv)
	}
	if got, err := RemoveCustomAgent(me, "x"); err != nil || len(got) != 1 {
		t.Errorf("RemoveCustomAgent = %+v, %v", got, err)
	}
	if agents, err := CustomAgents(me); err != nil || len(agents) != 1 {
		t.Errorf("after a change: %+v, %v", agents, err)
	}

	// With every entry bad, a change still clears them.
	if err := os.WriteFile(path, []byte(`{"agents":[{"id":"--x","command":["p"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := mustSave(t, wire.CustomAgent{ID: "y", Command: []string{abs("p")}}); len(got) != 1 || got[0].ID != "y" {
		t.Errorf("a save over only bad entries = %+v", got)
	}
}

func TestAFileThatCannotBeReadOrWritten(t *testing.T) {
	path := useAgentsFile(t)
	// A folder where the file should be: reading it fails, and so does the
	// rename that would replace it.
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := CustomAgents(me); err == nil {
		t.Error("read a folder as the agents file")
	}
	if _, err := RemoveCustomAgent(me, "x"); err == nil {
		t.Error("changed a folder as the agents file")
	}
	dir := t.TempDir()
	if err := saveCustomAgents(dir, nil); err == nil {
		t.Error("replaced a folder with agents.json")
	}
	// A parent that is a file cannot be made.
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := saveCustomAgents(filepath.Join(file, "agents.json"), nil); err == nil {
		t.Error("saved under a file")
	}
}

func TestACustomAgentLaunchesFromItsCommand(t *testing.T) {
	useAgentsFile(t)
	mustSave(t, wire.CustomAgent{ID: "bub", Command: []string{abs("bub-acp-server"), "--stdio"}})

	cmd, err := Resolve(KindACPGateway, Params{Profile: me, Agent: "bub", Model: "m1", Effort: "high", Mode: "plan", AllowUnverified: true})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"npx", "-y", "@agentrq/acp-gateway@latest", "--model", "m1", "--effort", "high", "--mode", "plan",
		"--", abs("bub-acp-server"), "--stdio"}
	if !reflect.DeepEqual(cmd.Argv, want) {
		t.Errorf("argv = %q, want %q", cmd.Argv, want)
	}
	// Any other id is still the registry's.
	cmd, _ = Resolve(KindACPGateway, Params{Profile: me, Agent: "codex-acp", AllowUnverified: true})
	if want := []string{"npx", "-y", "@agentrq/acp-gateway@latest", "--agent", "codex-acp", "--allow-unverified-agent"}; !reflect.DeepEqual(cmd.Argv, want) {
		t.Errorf("argv = %q, want %q", cmd.Argv, want)
	}
}

func TestCustomAgentsAreListedAfterTheRegistrys(t *testing.T) {
	useAgentsFile(t)
	if got := withCustomAgents(me, []wire.AcpAgent{{ID: "a"}}); len(got) != 1 {
		t.Errorf("with none = %v", got)
	}
	mustSave(t, wire.CustomAgent{ID: "bub", Name: "Bub", Command: []string{abs("bub")}})
	mustSave(t, wire.CustomAgent{ID: "codex-acp", Command: []string{abs("my-codex")}})
	got := withCustomAgents(me, []wire.AcpAgent{{ID: "codex-acp", Name: "Codex", Runtimes: []string{"npx"}}, {ID: "gemini"}})
	want := []wire.AcpAgent{
		{ID: "gemini"},
		{ID: "bub", Name: "Bub", Runtimes: []string{CustomAgentRuntime}},
		{ID: "codex-acp", Runtimes: []string{CustomAgentRuntime}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("withCustomAgents = %+v, want %+v", got, want)
	}

	// With no gateway to ask, the custom ones are still there.
	t.Setenv("PATH", t.TempDir())
	if got := ListAcpAgents(context.Background(), me); len(got) != 2 || got[0].ID != "bub" {
		t.Errorf("ListAcpAgents with no npx = %+v", got)
	}
}

func TestACustomAgentsModelsAreAskedOfItsCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("writes a POSIX shell script")
	}
	useAgentsFile(t)
	mustSave(t, wire.CustomAgent{ID: "bub", Command: []string{abs("bub-acp-server"), "--stdio"}})

	// A fake npx that answers with the arguments it was given as a model id.
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf '{\"models\":[{\"id\":\"%s\"}]}' \"$*\"\n"
	if err := os.WriteFile(filepath.Join(dir, "npx"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	got := ListAcpModels(context.Background(), me, t.TempDir(), "bub")
	if len(got.Models) != 1 || got.Models[0].ID != "-y @agentrq/acp-gateway@latest --list-models --json -- "+abs("bub-acp-server")+" --stdio" {
		t.Errorf("models = %+v", got.Models)
	}
	got = ListAcpModels(context.Background(), me, t.TempDir(), "gemini")
	if len(got.Models) != 1 || got.Models[0].ID != "-y @agentrq/acp-gateway@latest --list-models --agent gemini --json" {
		t.Errorf("models = %+v", got.Models)
	}
}

func TestFindProgram(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX modes")
	}
	dir := t.TempDir()
	run := filepath.Join(dir, "bub-acp-server")
	plain := filepath.Join(dir, "notes")
	if err := os.WriteFile(run, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plain, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{
		run:                        true,
		plain:                      false, // not executable
		filepath.Join(dir, "gone"): false,
		dir:                        false, // a folder
		"bub-acp-server":           false, // a name, not a path
		"./bub-acp-server":         false, // relative to each workspace's folder
		run + "/../bub-acp-server": false, // climbs out
	} {
		if got := findProgram("linux", name); got != want {
			t.Errorf("findProgram(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestFindProgramOnWindows(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"bub.cmd", "shim"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if !findProgram("windows", filepath.Join(dir, "bub.cmd")) {
		t.Error("bub.cmd was not found")
	}
	// An extensionless file, like npm's shell shim, is never run there.
	if findProgram("windows", filepath.Join(dir, "shim")) {
		t.Error("took an extensionless file for a program")
	}
	if findProgram("windows", filepath.Join(dir, "other.exe")) {
		t.Error("found a program that is not there")
	}
}

func TestProgramExistsOnThisMachine(t *testing.T) {
	if programExists(abs("no-such-program-agentrq-test")) {
		t.Error("found a program that is not there")
	}
}

func TestAFailedWriteKeepsThePreviousFile(t *testing.T) {
	path := useAgentsFile(t)
	mustSave(t, wire.CustomAgent{ID: "bub", Command: []string{abs("bub")}})
	write := writeAndClose
	writeAndClose = func(f *os.File, _ []byte) error { _ = f.Close(); return errors.New("disk full") }
	t.Cleanup(func() { writeAndClose = write })

	if _, err := SaveCustomAgent(me, wire.CustomAgent{ID: "other", Command: []string{abs("other")}}); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Errorf("SaveCustomAgent = %v, want the write's error", err)
	}
	if agents, err := loadCustomAgents(path); err != nil || len(agents) != 1 {
		t.Errorf("after a failed write: %+v, %v", agents, err)
	}
}

func TestAFolderThatCannotBeWritten(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX modes, and a user they apply to")
	}
	path := useAgentsFile(t)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if _, err := SaveCustomAgent(me, wire.CustomAgent{ID: "bub", Command: []string{abs("bub")}}); err == nil {
		t.Error("saved into a folder that cannot be written")
	}
}

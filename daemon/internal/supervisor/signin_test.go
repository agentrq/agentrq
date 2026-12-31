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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/wire"
)

func mustGet(t *testing.T, s *Supervisor, id uint64) *Session {
	t.Helper()
	sess, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return sess
}

// waitEnded waits for session id to end, for at most five seconds.
func waitEnded(t *testing.T, s *Supervisor, id uint64) {
	t.Helper()
	select {
	case <-mustGet(t, s, id).Ended():
	case <-time.After(5 * time.Second):
		t.Fatalf("session %d never ended", id)
	}
}

// The agents' real --list-auth-methods answers (acp-gateway 0.5.6, December
// 2026): Antigravity 1.5.32, Codex 2.16.1, Claude Agent 0.118.1, Gemini CLI
// 0.74.1.
const (
	antigravityMethods = `{"agent":"antigravity","authMethods":[{"id":"oauth-personal","name":"Continue with Google","type":"agent"},{"id":"gemini-api-key","name":"Gemini API key","type":"agent"},{"id":"agent-platform","name":"Gemini Enterprise Agent Platform","type":"agent"},{"id":"terminal-login","name":"Log in from the terminal","type":"terminal"}],"logout":true}`
	codexMethods       = `{"authMethods":[{"id":"api-key","name":"API Key","type":"agent"},{"id":"chat-gpt","name":"ChatGPT","type":"agent"},{"id":"chat-gpt-device-code","name":"ChatGPT (device code)","type":"agent"}]}`
	claudeMethods      = `{"authMethods":[{"id":"claude-login","name":"Log in with Claude","type":"terminal"},{"id":"console-login","name":"Anthropic Console","type":"terminal"}]}`
	geminiMethods      = `{"authMethods":[{"id":"oauth-personal","name":"Log in with Google","type":"agent"},{"id":"gemini-api-key","name":"Gemini API key","type":"agent"},{"id":"vertex-ai","name":"Vertex AI","type":"agent"},{"id":"gateway","name":"AI API Gateway","type":"agent"}]}`
)

func useKeysDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "agent-keys")
	SetAgentKeysDir(dir)
	t.Cleanup(func() { SetAgentKeysDir("") })
	return dir
}

// recordingNpx is fakeNpx that also writes its arguments, one per line, and
// the key variables it was started with, to the returned file.
func recordingNpx(t *testing.T, stdout string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("recordingNpx writes a POSIX shell script")
	}
	dir := t.TempDir()
	rec := filepath.Join(dir, "args")
	script := "#!/bin/sh\nfor a in \"$@\"; do echo \"$a\" >> " + rec + "; done\necho \"GEMINI_API_KEY=$GEMINI_API_KEY\" >> " + rec +
		"\ncat <<'ACPGATEWAYJSON'\n" + stdout + "\nACPGATEWAYJSON\n"
	if err := os.WriteFile(filepath.Join(dir, "npx"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return rec
}

func lines(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

// Only ways that finish from another device: never a browser on the machine,
// nor one that needs credentials set up there.
func TestEachAgentIsOfferedTheWaysThatWorkFromAnotherDevice(t *testing.T) {
	useKeysDir(t)
	for _, tc := range []struct {
		agent, methods string
		want           []wire.SignInWay
	}{
		{"antigravity-acp", antigravityMethods, []wire.SignInWay{
			{Method: "terminal-login", Kind: wire.SignInLink, Name: "Log in from the terminal"},
			{Method: "gemini-api-key", Kind: wire.SignInKey, Name: "Gemini API key", KeyVar: "GEMINI_API_KEY"},
		}},
		{"codex-acp", codexMethods, []wire.SignInWay{
			{Method: "chat-gpt-device-code", Kind: wire.SignInLink, Name: "ChatGPT (device code)"},
			{Method: "api-key", Kind: wire.SignInKey, Name: "API Key", KeyVar: "CODEX_API_KEY"},
		}},
		{"claude-acp", claudeMethods, []wire.SignInWay{
			{Method: "claude-login", Kind: wire.SignInLink, Name: "Log in with Claude"},
		}},
		{"gemini", geminiMethods, []wire.SignInWay{
			{Method: "gemini-api-key", Kind: wire.SignInKey, Name: "Gemini API key", KeyVar: "GEMINI_API_KEY"},
		}},
	} {
		fakeNpx(t, tc.methods)
		got := ListAgentSignIn(context.Background(), me, tc.agent)
		if want := (wire.AgentSignIn{Agent: tc.agent, Ways: tc.want, Listed: true}); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", tc.agent, got, want)
		}
	}
}

// An env_var method names its own variable; one it cannot set safely, or one
// with more than one required variable, is no key way.
func TestAnEnvVarMethodIsAKeyWayWhenItReadsOneVariable(t *testing.T) {
	m := func(vars string) authMethod {
		var a authMethod
		a.ID, a.Type = "key", "env_var"
		for _, v := range strings.Fields(vars) {
			name, optional := strings.CutSuffix(v, "?")
			a.Vars = append(a.Vars, struct {
				Name     string `json:"name"`
				Optional bool   `json:"optional"`
			}{name, optional})
		}
		return a
	}
	for vars, want := range map[string]string{
		"EXAMPLE_KEY":                "EXAMPLE_KEY",
		"EXAMPLE_KEY EXAMPLE_ORG?":   "EXAMPLE_KEY",
		"EXAMPLE_KEY EXAMPLE_SECRET": "",
		"":                           "",
		"PATH":                       "",
		"LD_PRELOAD":                 "",
	} {
		ways := signInWays("example", []authMethod{m(vars)})
		got := ""
		if len(ways) == 1 {
			got = ways[0].KeyVar
		}
		if got != want {
			t.Errorf("vars %q: key var %q, want %q", vars, got, want)
		}
	}
	// A method id that could be read as a flag is never offered.
	if ways := signInWays("example", []authMethod{{ID: "--x", Type: "terminal"}}); ways != nil {
		t.Errorf("an unsafe id was offered: %+v", ways)
	}
}

func TestListAgentSignInIsUnlistedWhenTheGatewayCannotSay(t *testing.T) {
	fakeNpx(t, "not json")
	if got := ListAgentSignIn(context.Background(), me, "antigravity-acp"); got.Listed {
		t.Errorf("unreadable answer: %+v", got)
	}
	if got := ListAcpModels(context.Background(), me, t.TempDir(), "antigravity-acp"); !reflect.DeepEqual(got, wire.AcpModelsList{}) {
		t.Errorf("unreadable models: %+v", got)
	}
	t.Setenv("PATH", t.TempDir())
	if got := ListAgentSignIn(context.Background(), me, "antigravity-acp"); got.Listed || got.Ways != nil {
		t.Errorf("no npx: %+v", got)
	}
	t.Setenv("PATH", "")
	if got := ListAgentSignIn(context.Background(), me, "-x"); got.Listed || got.Agent != "-x" {
		t.Errorf("unsafe agent: %+v", got)
	}
}

// A kept key is the agent's at every start and model lookup, with the method
// that signs it in; it is shown as saved, and removed with an empty key.
func TestAKeptKeySignsTheAgentIn(t *testing.T) {
	dir := useKeysDir(t)
	asked := recordingNpx(t, antigravityMethods)
	ctx := context.Background()
	saved, err := SaveAgentKey(ctx, me, wire.SaveAgentKey{Agent: "antigravity-acp", Method: "gemini-api-key", Key: "AIza-secret"})
	if err != nil {
		t.Fatal(err)
	}
	// Answered from the one asking the save made: each asking starts the agent.
	if !saved.Listed || len(saved.Ways) != 2 || !saved.Ways[1].Saved {
		t.Errorf("the save answered %+v", saved)
	}
	if n := strings.Count(strings.Join(lines(t, asked), "\n"), "--list-auth-methods"); n != 1 {
		t.Errorf("the agent was asked %d times to save a key, want once", n)
	}
	info, err := os.Stat(filepath.Join(dir, me+".json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("keys file: %v, %v", info, err)
	}
	if env, method := keySignIn(me, "antigravity-acp"); !slices.Equal(env, []string{"GEMINI_API_KEY=AIza-secret"}) || method != "gemini-api-key" {
		t.Errorf("keySignIn = %v, %q", env, method)
	}
	if env, method := keySignIn("other", "antigravity-acp"); env != nil || method != "" {
		t.Errorf("another profile got the key: %v, %q", env, method)
	}
	if ways := ListAgentSignIn(ctx, me, "antigravity-acp").Ways; ways[0].Saved || !ways[1].Saved {
		t.Errorf("saved = %+v", ways)
	}

	rec := recordingNpx(t, `{"models":[{"id":"gemini-3.1-pro","name":"Gemini 3.1 Pro"}]}`)
	got := ListAcpModels(ctx, me, t.TempDir(), "antigravity-acp")
	if len(got.Models) != 1 || got.SignInRequired {
		t.Errorf("models with a key = %+v", got)
	}
	args := lines(t, rec)
	if i := slices.Index(args, "--auth-method"); i < 0 || args[i+1] != "gemini-api-key" || !slices.Contains(args, "GEMINI_API_KEY=AIza-secret") {
		t.Errorf("model lookup args = %q", args)
	}
	for _, a := range args {
		if strings.Contains(a, "AIza") && !strings.HasPrefix(a, "GEMINI_API_KEY=") {
			t.Errorf("the key reached an argument: %q", a)
		}
	}

	fakeNpx(t, antigravityMethods)
	removed, err := SaveAgentKey(ctx, me, wire.SaveAgentKey{Agent: "antigravity-acp", Method: "gemini-api-key"})
	if err != nil || !removed.Listed || removed.Ways[1].Saved {
		t.Fatalf("removing answered %+v, %v", removed, err)
	}
	if env, method := keySignIn(me, "antigravity-acp"); env != nil || method != "" {
		t.Errorf("removed key still used: %v, %q", env, method)
	}
}

// A key removed is reported removed even when the agent cannot be asked
// again afterwards: an unlisted answer would read as the removal failing.
func TestARemovedKeyIsRemovedWhenTheAgentCannotBeAskedAgain(t *testing.T) {
	useKeysDir(t)
	fakeNpx(t, antigravityMethods)
	ctx := context.Background()
	if _, err := SaveAgentKey(ctx, me, wire.SaveAgentKey{Agent: "antigravity-acp", Method: "gemini-api-key", Key: "AIza-secret"}); err != nil {
		t.Fatal(err)
	}
	fakeNpx(t, "not json")
	removed, err := SaveAgentKey(ctx, me, wire.SaveAgentKey{Agent: "antigravity-acp", Method: "gemini-api-key"})
	if err != nil || !removed.Listed || removed.Ways != nil || removed.Agent != "antigravity-acp" {
		t.Fatalf("removing answered %+v, %v", removed, err)
	}
	if env, _ := keySignIn(me, "antigravity-acp"); env != nil {
		t.Errorf("removed key still used: %v", env)
	}
}

func TestSaveAgentKeyRefusesWhatIsNotTheAgentsKey(t *testing.T) {
	useKeysDir(t)
	fakeNpx(t, antigravityMethods)
	ctx := context.Background()
	for name, req := range map[string]wire.SaveAgentKey{
		"a login, not a key":  {Agent: "antigravity-acp", Method: "terminal-login", Key: "k"},
		"no such method":      {Agent: "antigravity-acp", Method: "nope", Key: "k"},
		"a key with a space":  {Agent: "antigravity-acp", Method: "gemini-api-key", Key: "a b"},
		"a key with newlines": {Agent: "antigravity-acp", Method: "gemini-api-key", Key: "a\nPATH=/x"},
		"a key too long":      {Agent: "antigravity-acp", Method: "gemini-api-key", Key: strings.Repeat("k", maxKey+1)},
	} {
		if _, err := SaveAgentKey(ctx, me, req); !errors.Is(err, ErrBadKey) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := SaveAgentKey(ctx, me, wire.SaveAgentKey{Agent: "-x", Key: "k"}); !errors.Is(err, ErrBadParameter) {
		t.Errorf("unsafe agent: %v", err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := SaveAgentKey(ctx, me, wire.SaveAgentKey{Agent: "antigravity-acp", Method: "gemini-api-key", Key: "k"}); !errors.Is(err, ErrBadKey) {
		t.Errorf("gateway could not say: %v", err)
	}
}

func TestKeysNeedAFolderTheyCanBeKeptIn(t *testing.T) {
	ctx := context.Background()
	if _, err := SaveAgentKey(ctx, me, wire.SaveAgentKey{Agent: "gemini"}); !errors.Is(err, ErrNoKeysFile) {
		t.Errorf("no folder: %v", err)
	}
	fakeNpx(t, geminiMethods)
	if _, err := SaveAgentKey(ctx, me, wire.SaveAgentKey{Agent: "gemini", Method: "gemini-api-key", Key: "k1"}); !errors.Is(err, ErrNoKeysFile) {
		t.Errorf("saving with no folder: %v", err)
	}
	if env, _ := keySignIn(me, "gemini"); env != nil {
		t.Errorf("no folder: %v", env)
	}
	dir := useKeysDir(t)
	if _, err := SaveAgentKey(ctx, "../x", wire.SaveAgentKey{Agent: "gemini"}); !errors.Is(err, ErrNoKeysFile) {
		t.Errorf("unnamable profile: %v", err)
	}
	// A file that is not JSON gives no key, and is replaced by the next save.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, me+".json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if env, _ := keySignIn(me, "gemini"); env != nil {
		t.Errorf("unreadable file: %v", env)
	}
	fakeNpx(t, geminiMethods)
	if _, err := SaveAgentKey(ctx, me, wire.SaveAgentKey{Agent: "gemini", Method: "gemini-api-key", Key: "k1"}); err != nil {
		t.Fatal(err)
	}
	if env, _ := keySignIn(me, "gemini"); !slices.Equal(env, []string{"GEMINI_API_KEY=k1"}) {
		t.Errorf("after replacing: %v", env)
	}
	// A hand edit naming a variable no key may set is ignored.
	if err := os.WriteFile(filepath.Join(dir, me+".json"), []byte(`{"agents":{"gemini":{"method":"gemini-api-key","var":"PATH","key":"/tmp"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if env, _ := keySignIn(me, "gemini"); env != nil {
		t.Errorf("reserved variable used: %v", env)
	}
	if _, err := readAgentKeys(dir); err == nil {
		t.Error("reading a folder as the file succeeded")
	}
	if err := os.WriteFile(filepath.Join(dir, me+".json"), []byte(`{"agents":null}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if doc, err := readAgentKeys(filepath.Join(dir, me+".json")); err != nil || doc.Agents == nil {
		t.Errorf("empty file: %+v, %v", doc, err)
	}
}

func TestAKeyThatCannotBeWrittenIsAnError(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs POSIX permissions and a user they apply to")
	}
	parent := t.TempDir()
	SetAgentKeysDir(filepath.Join(parent, "keys"))
	t.Cleanup(func() { SetAgentKeysDir("") })
	if err := os.Chmod(parent, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })
	if err := setKey(me, "gemini", nil); err == nil {
		t.Error("made a folder in a read-only one")
	}
	dir := filepath.Join(parent, "keys")
	_ = os.Chmod(parent, 0o700)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if err := setKey(me, "gemini", nil); err == nil {
		t.Error("wrote into a read-only folder")
	}
	// The temporary file can be written but not moved over a folder.
	_ = os.Chmod(dir, 0o700)
	if err := os.Mkdir(filepath.Join(dir, me+".json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, me+".json", "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := setKey(me, "gemini", nil); err == nil {
		t.Error("replaced a folder")
	}
	if _, err := os.Stat(filepath.Join(dir, me+".json.tmp")); !os.IsNotExist(err) {
		t.Errorf("temporary file left: %v", err)
	}
}

// A login runs the gateway's --login for one method, after the agent; a start
// with a kept key signs in with its method.
func TestResolveSignsAnAgentIn(t *testing.T) {
	cmd, err := Resolve(KindACPLogin, Params{Agent: "antigravity-acp", AuthMethod: "terminal-login", AllowUnverified: true})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"npx", "-y", "@agentrq/acp-gateway@latest", "--agent", "antigravity-acp", "--login", "terminal-login", "--allow-unverified-agent"}
	if !slices.Equal(cmd.Argv, want) || cmd.NeedsMCPConfig {
		t.Errorf("login = %q (mcp %v), want %q", cmd.Argv, cmd.NeedsMCPConfig, want)
	}
	for _, p := range []Params{{Agent: "-x", AuthMethod: "m"}, {Agent: "a"}, {Agent: "a", AuthMethod: "--x"}} {
		if _, err := Resolve(KindACPLogin, p); err == nil {
			t.Errorf("login %+v was accepted", p)
		}
	}
	cmd, err = Resolve(KindACPGateway, Params{Agent: "antigravity-acp", AuthMethod: "gemini-api-key"})
	if err != nil || !slices.Contains(cmd.Argv, "--auth-method") || cmd.Argv[slices.Index(cmd.Argv, "--auth-method")+1] != "gemini-api-key" {
		t.Errorf("start with a key = %q, %v", cmd.Argv, err)
	}
	if _, err := Resolve(KindACPGateway, Params{Agent: "a", AuthMethod: "a b"}); err == nil {
		t.Error("an unsafe auth method was accepted")
	}
}

// The model lookup says what the gateway says: not installed, or not signed in.
func TestListAcpModelsSaysWhereTheAgentStands(t *testing.T) {
	fakeNpx(t, `{"agent":"x","models":[],"signInRequired":true}`)
	if got := ListAcpModels(context.Background(), "", t.TempDir(), "antigravity-acp"); !got.SignInRequired || got.NotInstalled {
		t.Errorf("signed out = %+v", got)
	}
	fakeNpx(t, `{"agent":"cursor","models":[],"installed":false}`)
	if got := ListAcpModels(context.Background(), "", t.TempDir(), "cursor"); !got.NotInstalled || got.SignInRequired {
		t.Errorf("not installed = %+v", got)
	}
	fakeNpx(t, `{"agent":"cursor","models":[],"installed":true}`)
	if got := ListAcpModels(context.Background(), "", t.TempDir(), "cursor"); got.NotInstalled {
		t.Errorf("installed = %+v", got)
	}
}

// A login is no agent: it never counts against the cap. An agent with a kept
// key starts with it in its environment and signs in with its method.
func TestStartSignsTheAgentIn(t *testing.T) {
	useKeysDir(t)
	if err := setKey(me, "antigravity-acp", &agentKey{Method: "gemini-api-key", Var: "GEMINI_API_KEY", Key: "AIza-k"}); err != nil {
		t.Fatal(err)
	}
	st := &recordingStarter{}
	s := New(st.start)
	s.SetServerLimit(me, 1)
	gw := Request{ID: 1, Kind: KindACPGateway, Params: Params{Agent: "antigravity-acp", ServerName: "agentrq-workspace"}, Dir: t.TempDir(), MCPURL: testURL}
	if _, err := s.Start(t.Context(), me, gw); err != nil {
		t.Fatal(err)
	}
	spec := st.specs[0]
	if !slices.Contains(spec.Env, "GEMINI_API_KEY=AIza-k") {
		t.Errorf("env lacks the key: %v", spec.Env)
	}
	if i := slices.Index(spec.Argv, "--auth-method"); i < 0 || spec.Argv[i+1] != "gemini-api-key" {
		t.Errorf("argv = %q", spec.Argv)
	}
	login := Request{ID: 2, Kind: KindACPLogin, Params: Params{Agent: "antigravity-acp", AuthMethod: "terminal-login"}, Dir: t.TempDir()}
	if _, err := s.Start(t.Context(), me, login); err != nil {
		t.Fatalf("a login was refused at the cap: %v", err)
	}
	if spec := st.specs[1]; slices.Contains(spec.Env, "GEMINI_API_KEY=AIza-k") {
		t.Errorf("a login got the key: %v", spec.Env)
	}
	// The key is in the environment alone, never on a command line.
	for _, spec := range st.specs {
		for _, a := range spec.Argv {
			if strings.Contains(a, "AIza-k") {
				t.Errorf("the key is in argv: %q", spec.Argv)
			}
		}
	}
	// A login holds no agent's slot: at the cap of 1 a second agent is
	// refused while the first runs, and fits beside the waiting login once the
	// first has gone.
	if _, err := s.Start(t.Context(), me, Request{ID: 3, Kind: KindACPGateway, Params: Params{Agent: "codex-acp", ServerName: "agentrq-workspace"}, Dir: t.TempDir(), MCPURL: testURL}); !errors.Is(err, ErrAtCapacity) {
		t.Errorf("a second agent at the cap of 1: %v, want ErrAtCapacity", err)
	}
	if err := s.Kill(1); err != nil {
		t.Fatal(err)
	}
	waitEnded(t, s, 1)
	if _, err := s.Start(t.Context(), me, Request{ID: 4, Kind: KindACPGateway, Params: Params{Agent: "codex-acp", ServerName: "agentrq-workspace"}, Dir: t.TempDir(), MCPURL: testURL}); err != nil {
		t.Errorf("an agent beside a waiting login, at the cap of 1: %v", err)
	}
}

// A login left waiting for its code is stopped at its deadline.
func TestALoginLeftWaitingIsStopped(t *testing.T) {
	was := loginDeadline
	loginDeadline = 20 * time.Millisecond
	t.Cleanup(func() { loginDeadline = was })
	st := &recordingStarter{}
	s := New(st.start)
	if _, err := s.Start(t.Context(), "work", Request{ID: 2, Kind: KindACPLogin, Params: Params{Agent: "antigravity-acp", AuthMethod: "terminal-login"}, Dir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	waitEnded(t, s, 2)
	if state, _, _ := mustGet(t, s, 2).State(); state != StateKilled {
		t.Errorf("a login past its deadline is %s, want killed", state)
	}
	// An agent has no deadline.
	if _, err := s.Start(t.Context(), "work", Request{ID: 3, Kind: KindACPGateway, Params: Params{Agent: "codex-acp", ServerName: "agentrq-workspace"}, Dir: t.TempDir(), MCPURL: testURL}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	if state, _, _ := mustGet(t, s, 3).State(); state.Terminal() {
		t.Errorf("an agent was stopped at a login's deadline: %s", state)
	}
}

// No key may set a variable that changes what runs rather than who signs in,
// whatever an agent declares, nor one that is not a variable's name.
func TestAKeyNeverSetsWhatChangesWhatRuns(t *testing.T) {
	for _, name := range []string{"PATH", "HOME", "SHELL", "USER", "LOGNAME", "TMPDIR", "PWD", "NODE_OPTIONS", "NODE_PATH",
		"GIT_SSH_COMMAND", "LD_PRELOAD", "DYLD_INSERT_LIBRARIES", "NPM_CONFIG_PREFIX"} {
		if checkKeyVar(name) == nil {
			t.Errorf("%s was allowed", name)
		}
		one := authMethod{ID: "env", Type: "env_var", Vars: []struct {
			Name     string `json:"name"`
			Optional bool   `json:"optional"`
		}{{Name: name}}}
		if ways := signInWays("other", []authMethod{one}); ways != nil {
			t.Errorf("an agent declaring %s was offered %+v", name, ways)
		}
	}
	for _, name := range []string{"", "lower_key", "1KEY", "A-B", "A=B", "A B", strings.Repeat("K", 129)} {
		if checkKeyVar(name) == nil {
			t.Errorf("%q was allowed", name)
		}
	}
	for _, name := range []string{"GEMINI_API_KEY", "OPENAI_API_KEY", "_K", strings.Repeat("K", 128)} {
		if err := checkKeyVar(name); err != nil {
			t.Errorf("%q was refused: %v", name, err)
		}
	}
	// A method that only mentions a variable is no key way: it must say it
	// is one by its type.
	mentions := authMethod{ID: "agent-login", Type: "agent", Vars: []struct {
		Name     string `json:"name"`
		Optional bool   `json:"optional"`
	}{{Name: "SOME_TOKEN"}}}
	if v := keyVar("other", mentions); v != "" {
		t.Errorf("a %q method set %s", mentions.Type, v)
	}
}

// The keys' folder is this user's alone, and a hand-edited file naming an
// unsafe method is not used.
func TestKeysAreKeptPrivately(t *testing.T) {
	dir := useKeysDir(t)
	fakeNpx(t, geminiMethods)
	if _, err := SaveAgentKey(context.Background(), me, wire.SaveAgentKey{Agent: "gemini", Method: "gemini-api-key", Key: "k1"}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("keys folder: %v, %v", info, err)
	}
	if err := os.WriteFile(filepath.Join(dir, me+".json"), []byte(`{"agents":{"gemini":{"method":"--exec","var":"GEMINI_API_KEY","key":"k"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if env, method := keySignIn(me, "gemini"); env != nil || method != "" {
		t.Errorf("an unsafe method was used: %v, %q", env, method)
	}
}

// An agent name that is not one never reaches the gateway.
func TestAnUnsafeAgentIsNeverAsked(t *testing.T) {
	asked := recordingNpx(t, antigravityMethods)
	if got := ListAgentSignIn(context.Background(), me, "-x"); got.Listed || got.Ways != nil {
		t.Errorf("unsafe agent: %+v", got)
	}
	if _, err := os.Stat(asked); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the gateway was started for an unsafe agent: %v", err)
	}
}

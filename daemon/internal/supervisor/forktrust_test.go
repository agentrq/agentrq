// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// trustHome is a home folder, by its real path, with no agent's own variables
// set that would send the code to the developer's.
func trustHome(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"CURSOR_DATA_DIR", "GEMINI_CLI_HOME", "GEMINI_CLI_TRUSTED_FOLDERS_PATH"} {
		t.Setenv(name, "")
	}
	return realPath(t.TempDir())
}

func mkdirs(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

// trustInCursor writes the marker Cursor does when the person says yes.
func trustInCursor(t *testing.T, home, dir string) {
	t.Helper()
	marker := cursorMarker(filepath.Join(home, ".cursor", "projects"), dir)
	mkdirs(t, filepath.Dir(marker))
	writeFile(t, marker, "{}")
}

// trustInGemini writes Gemini's list of trusted folders.
func trustInGemini(t *testing.T, home string, rules map[string]string) string {
	t.Helper()
	path := filepath.Join(home, ".gemini", "trustedFolders.json")
	mkdirs(t, filepath.Dir(path))
	body, _ := json.Marshal(rules)
	writeFile(t, path, string(body))
	return path
}

func geminiRules(t *testing.T, path string) map[string]string {
	t.Helper()
	rules := map[string]string{}
	if err := json.Unmarshal([]byte(readFile(t, path)), &rules); err != nil {
		t.Fatal(err)
	}
	return rules
}

// forkFolders are a parent's folder and its fork's.
func forkFolders(t *testing.T, home string) (from, top string) {
	t.Helper()
	from, top = filepath.Join(home, "code", "app"), filepath.Join(forksIn(home), forkID)
	mkdirs(t, from, top)
	return from, top
}

// The slugs are the ones Cursor 2026.12.15 made for these folders.
func TestTheCursorMarkerIsWhereCursorLooks(t *testing.T) {
	for dir, slug := range map[string]string{
		"/work/repo":                             "work-repo",
		"/home/agent/.agentrq/forks/0nAbCdEfGhI": "home-agent-agentrq-forks-0nAbCdEfGhI",
		"/tmp/acp-gateway-list-models-DWUrFo":    "tmp-acp-gateway-list-models-DWUrFo",
		`C:\Users\me\my app`:                     "C-Users-me-my-app",
	} {
		if got, want := cursorMarker("p", dir), filepath.Join("p", slug, ".workspace-trusted"); got != want {
			t.Errorf("marker of %s = %s, want %s", dir, got, want)
		}
	}
}

func TestAForkInheritsItsParentsTrust(t *testing.T) {
	home := trustHome(t)
	from, top := forkFolders(t, home)
	trustInCursor(t, home, from)
	list := trustInGemini(t, home, map[string]string{from: geminiTrustFolder})

	agents, err := inheritTrust(nil, home, from, top, top)
	if err != nil || !slices.Equal(agents, []string{"Cursor", "Gemini"}) {
		t.Fatalf("inheritTrust = %v, %v", agents, err)
	}
	var marker map[string]string
	if err := json.Unmarshal([]byte(readFile(t, cursorMarker(filepath.Join(home, ".cursor", "projects"), top))), &marker); err != nil {
		t.Fatal(err)
	}
	if marker["workspacePath"] != top || marker["sourceWorkspacePath"] != from || marker["trustMethod"] != "inherited" || marker["trustedAt"] == "" {
		t.Errorf("marker = %v", marker)
	}
	if rules := geminiRules(t, list); rules[top] != geminiTrustFolder || rules[from] != geminiTrustFolder {
		t.Errorf("gemini rules = %v", rules)
	}

	// A relaunch has nothing left to do.
	if agents, err := inheritTrust(nil, home, from, top, top); err != nil || agents != nil {
		t.Errorf("again: %v, %v", agents, err)
	}
}

func TestAForkOfAnUntrustedParentIsNotTrusted(t *testing.T) {
	home := trustHome(t)
	from, top := forkFolders(t, home)

	// No agent has any record at all.
	if agents, err := inheritTrust(nil, home, from, top, top); err != nil || agents != nil {
		t.Fatalf("no records: %v, %v", agents, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".cursor")); err == nil {
		t.Error("made a Cursor folder for somebody who may not use Cursor")
	}

	// Records, but none that trusts the parent.
	other := filepath.Join(home, "code", "other")
	trustInCursor(t, home, other)
	for _, rules := range []map[string]string{
		{other: geminiTrustFolder},
		{from: "DO_NOT_TRUST", filepath.Dir(from): geminiTrustFolder},
	} {
		list := trustInGemini(t, home, rules)
		if agents, err := inheritTrust(nil, home, from, top, top); err != nil || agents != nil {
			t.Errorf("%v: %v, %v", rules, agents, err)
		}
		if got := geminiRules(t, list); len(got) != len(rules) {
			t.Errorf("rules changed to %v", got)
		}
	}
}

// A person who told Gemini not to trust forks keeps that.
func TestAGeminiRuleForTheForkIsKept(t *testing.T) {
	home := trustHome(t)
	from, top := forkFolders(t, home)
	trustInGemini(t, home, map[string]string{from: geminiTrustFolder, forksIn(home): "DO_NOT_TRUST"})
	if agents, err := inheritTrust(nil, home, from, top, top); err != nil || agents != nil {
		t.Errorf("inheritTrust = %v, %v", agents, err)
	}
}

func TestTrustInAFolderAboveTheParentCounts(t *testing.T) {
	home := trustHome(t)
	from, top := forkFolders(t, home)
	trustInCursor(t, home, filepath.Dir(from))
	trustInGemini(t, home, map[string]string{from: geminiTrustParent})
	agents, err := inheritTrust(nil, home, from, top, top)
	if err != nil || !slices.Equal(agents, []string{"Cursor", "Gemini"}) {
		t.Errorf("inheritTrust = %v, %v", agents, err)
	}
}

// Cursor does not take trust in the home folder as trust in all of it.
func TestCursorTrustInTheHomeFolderDoesNotCount(t *testing.T) {
	home := trustHome(t)
	from, top := forkFolders(t, home)
	trustInCursor(t, home, home)
	trustInCursor(t, home, filepath.Dir(home))
	if agents, err := inheritTrust(nil, home, from, top, top); err != nil || agents != nil {
		t.Errorf("inheritTrust = %v, %v", agents, err)
	}
}

// A workspace in a subfolder of its repository: Cursor wants the repository's
// own folder trusted too when that is where its .cursor is.
func TestAForkOfASubfolderInheritsTheRepositorysTrust(t *testing.T) {
	home := trustHome(t)
	repo, top := forkFolders(t, home)
	from, dir := filepath.Join(repo, "services", "api"), filepath.Join(top, "services", "api")
	mkdirs(t, from, dir)
	trustInCursor(t, home, repo)

	if agents, err := inheritTrust(nil, home, from, dir, top); err != nil || !slices.Equal(agents, []string{"Cursor"}) {
		t.Fatalf("inheritTrust = %v, %v", agents, err)
	}
	projects := filepath.Join(home, ".cursor", "projects")
	for _, want := range []string{dir, top} {
		if !isFile(cursorMarker(projects, want)) {
			t.Errorf("%s is not trusted", want)
		}
	}
	if isFile(cursorMarker(projects, forksIn(home))) {
		t.Error("every fork was trusted, not this one")
	}
}

func TestTheAgentsOwnFoldersAreFollowed(t *testing.T) {
	home := trustHome(t)
	from, top := forkFolders(t, home)
	elsewhere := realPath(t.TempDir())
	marker := cursorMarker(filepath.Join(elsewhere, "projects"), from)
	mkdirs(t, filepath.Dir(marker))
	writeFile(t, marker, "{}")
	trustInGemini(t, elsewhere, map[string]string{from: geminiTrustFolder})

	env := []string{"CURSOR_DATA_DIR=/ignored", "CURSOR_DATA_DIR=" + elsewhere, "GEMINI_CLI_HOME=" + elsewhere}
	agents, err := inheritTrust(env, home, from, top, top)
	if err != nil || !slices.Equal(agents, []string{"Cursor", "Gemini"}) {
		t.Fatalf("inheritTrust = %v, %v", agents, err)
	}

	list := filepath.Join(elsewhere, "list.json")
	body, _ := json.Marshal(map[string]string{from: geminiTrustFolder})
	writeFile(t, list, string(body))
	env = append(env, "GEMINI_CLI_TRUSTED_FOLDERS_PATH="+list)
	if agents, err := inheritTrust(env, home, from, top, top); err != nil || !slices.Equal(agents, []string{"Gemini"}) {
		t.Errorf("a list of its own: %v, %v", agents, err)
	}
}

func TestTrustThatCannotBePassedOnSaysWhy(t *testing.T) {
	home := trustHome(t)
	from, top := forkFolders(t, home)

	// Gemini reads comments and this does not: the file is left as it is.
	list := trustInGemini(t, home, nil)
	commented := "{\n  // mine\n  \"" + filepath.ToSlash(from) + "\": \"TRUST_FOLDER\"\n}"
	writeFile(t, list, commented)
	if agents, err := inheritTrust(nil, home, from, top, top); err == nil || agents != nil {
		t.Errorf("a list with comments: %v, %v", agents, err)
	}
	if readFile(t, list) != commented {
		t.Error("the list with comments was rewritten")
	}

	// A list that cannot be read.
	if err := os.Remove(list); err != nil {
		t.Fatal(err)
	}
	mkdirs(t, list)
	if _, err := inheritTrust(nil, home, from, top, top); err == nil {
		t.Error("a folder where the list should be: no error")
	}
	if err := os.Remove(list); err != nil {
		t.Fatal(err)
	}

	// Something in the way of Cursor's marker: first of its folder, then of
	// the file.
	trustInCursor(t, home, from)
	marker := cursorMarker(filepath.Join(home, ".cursor", "projects"), top)
	writeFile(t, filepath.Dir(marker), "a file")
	if agents, err := inheritTrust(nil, home, from, top, top); err == nil || agents != nil {
		t.Errorf("a file where the project's folder goes: %v, %v", agents, err)
	}
	if err := os.Remove(filepath.Dir(marker)); err != nil {
		t.Fatal(err)
	}
	mkdirs(t, filepath.Join(marker, "in the way"))
	if agents, err := inheritTrust(nil, home, from, top, top); err == nil || agents != nil {
		t.Errorf("a folder where the marker goes: %v, %v", agents, err)
	}
}

func TestTrustIsNotPassedOnThroughADotDotPath(t *testing.T) {
	home := trustHome(t)
	from, top := forkFolders(t, home)
	for _, pair := range [][2]string{{dotDotDir(t), top}, {from, dotDotDir(t)}} {
		if agents, err := inheritTrust(nil, home, pair[0], pair[1], pair[1]); !errors.Is(err, ErrBadFork) || agents != nil {
			t.Errorf("%v: %v, %v", pair, agents, err)
		}
	}
}

func TestPathsAreComparedAsThePlatformDoes(t *testing.T) {
	for goos, want := range map[string]string{"darwin": "/users/me", "windows": "/users/me", "linux": "/Users/Me"} {
		if got := foldPath(goos, "/Users/Me"); got != want {
			t.Errorf("%s: %s, want %s", goos, got, want)
		}
	}
	if got := realPath(filepath.Join(t.TempDir(), "gone")); !strings.HasSuffix(got, "gone") {
		t.Errorf("a path that does not exist became %s", got)
	}
}

// gatewayFork is a launch of a fork whose agent runs through the gateway.
func gatewayFork(t *testing.T, id uint64, from string) Request {
	t.Helper()
	req := forkRequest(t, id, from)
	req.Kind = KindACPGateway
	req.Params = Params{Agent: "cursor", ServerName: req.Params.ServerName}
	return req
}

func TestLaunchingAForkPassesOnTrust(t *testing.T) {
	st := &recordingStarter{}
	s := New(st.start, 0, 0)
	s.Home = trustHome(t)
	from := filepath.Join(s.Home, "code", "app")
	mkdirs(t, from)

	sess, err := s.Start(t.Context(), "work", gatewayFork(t, 1, from))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if noticeWith(sess, "trust") != "" {
		t.Errorf("an untrusted parent: %q", sess.Notices())
	}

	// The person trusts the parent, and starts the same fork again.
	trustInCursor(t, s.Home, from)
	trustInGemini(t, s.Home, map[string]string{from: geminiTrustFolder})
	sess, err = s.Start(t.Context(), "work", gatewayFork(t, 2, from))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if noticeWith(sess, "trusted this fork's folder in Cursor and Gemini") == "" {
		t.Errorf("notices = %q", sess.Notices())
	}
	if !isFile(cursorMarker(filepath.Join(s.Home, ".cursor", "projects"), sess.Dir)) {
		t.Error("the fork's folder is not trusted")
	}
}

// Claude Code asks in its terminal, where the person can answer.
func TestLaunchingAClaudeForkPassesOnNoTrust(t *testing.T) {
	st := &recordingStarter{}
	s := New(st.start, 0, 0)
	s.Home = trustHome(t)
	from := filepath.Join(s.Home, "code", "app")
	mkdirs(t, from)
	trustInCursor(t, s.Home, from)
	sess, err := s.Start(t.Context(), "work", forkRequest(t, 1, from))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if noticeWith(sess, "trust") != "" {
		t.Errorf("notices = %q", sess.Notices())
	}
}

func TestAForkStartsWhenItsTrustCannotBePassedOn(t *testing.T) {
	st := &recordingStarter{}
	s := New(st.start, 0, 0)
	s.Home = trustHome(t)
	from := filepath.Join(s.Home, "code", "app")
	mkdirs(t, from)
	writeFile(t, trustInGemini(t, s.Home, nil), "not json")
	sess, err := s.Start(t.Context(), "work", gatewayFork(t, 1, from))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if noticeWith(sess, "could not pass the parent folder's trust on") == "" {
		t.Errorf("notices = %q", sess.Notices())
	}
}

// A fork's folder is reused as it is, so one copied while the parent's folder
// was another holds that folder's files, which the new parent's trust is not for.
func TestTrustIsNotPassedOnToAFolderMadeFromAnotherParent(t *testing.T) {
	st := &recordingStarter{}
	s := New(st.start, 0, 0)
	s.Home = trustHome(t)
	untrusted, trusted := filepath.Join(s.Home, "downloads", "repo"), filepath.Join(s.Home, "code", "app")
	mkdirs(t, untrusted, trusted)
	trustInCursor(t, s.Home, trusted)
	list := trustInGemini(t, s.Home, map[string]string{trusted: geminiTrustFolder})
	if _, err := s.Start(t.Context(), "work", gatewayFork(t, 1, untrusted)); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// The parent's folder is changed to a trusted one, and the fork started again.
	sess, err := s.Start(t.Context(), "work", gatewayFork(t, 2, trusted))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if noticeWith(sess, "trust") != "" {
		t.Errorf("notices = %q", sess.Notices())
	}
	if isFile(cursorMarker(filepath.Join(s.Home, ".cursor", "projects"), sess.Dir)) {
		t.Error("Cursor trusts a copy of a folder nobody trusted")
	}
	if rules := geminiRules(t, list); len(rules) != 1 {
		t.Errorf("gemini rules = %v", rules)
	}

	// Made again from the trusted folder, it is that folder's.
	if err := RemoveForkDir(forksIn(s.Home), forkID); err != nil {
		t.Fatal(err)
	}
	sess, err = s.Start(t.Context(), "work", gatewayFork(t, 3, trusted))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if noticeWith(sess, "trusted this fork's folder in Cursor and Gemini") == "" {
		t.Errorf("notices = %q", sess.Notices())
	}
}

func TestAForkFolderMadeElsewhereIsNotTrusted(t *testing.T) {
	st := &recordingStarter{}
	s := New(st.start, 0, 0)
	s.Home = trustHome(t)
	from := filepath.Join(s.Home, "code", "app")
	mkdirs(t, from)
	trustInCursor(t, s.Home, from)
	// A folder made by an older agentrqd, or by hand, names no origin.
	s.PrepareDir = func(_ context.Context, forks, _, id string, _ Progress) (string, error) {
		dir := filepath.Join(forks, id)
		mkdirs(t, dir)
		return dir, nil
	}
	sess, err := s.Start(t.Context(), "work", gatewayFork(t, 1, from))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if noticeWith(sess, "trust") != "" || isFile(cursorMarker(filepath.Join(s.Home, ".cursor", "projects"), sess.Dir)) {
		t.Errorf("a folder of no known origin was trusted: %q", sess.Notices())
	}
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/agentrq/agentrq/daemon/internal/link"
	"github.com/agentrq/agentrq/daemon/internal/localstatus"
	"github.com/agentrq/agentrq/daemon/internal/pty"
	"github.com/agentrq/agentrq/daemon/internal/supervisor"
	"github.com/agentrq/agentrq/daemon/internal/update"
)

// releaseFeed serves a signed manifest for version and a stub binary that
// reports it, and installs the signing key for the test.
type releaseFeed struct {
	manifest, artifact string
	paths              []string
	err                error
}

func (f *releaseFeed) Do(r *http.Request) (*http.Response, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.paths = append(f.paths, r.URL.Path)
	body := f.artifact
	if strings.HasSuffix(r.URL.Path, ".json") {
		body = f.manifest
	}
	return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body))}, nil
}

func newReleaseFeed(t *testing.T, version string) *releaseFeed {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	previous := update.ReleaseKey
	update.ReleaseKey = hex.EncodeToString(pub)
	t.Cleanup(func() { update.ReleaseKey = previous })

	body := "#!/bin/sh\necho 'agentrqd " + version + "'\n"
	if runtime.GOOS == "windows" {
		body = "@echo off\r\necho agentrqd " + version + "\r\n"
	}
	h := sha256.Sum256([]byte(body))
	artifacts := map[string]update.Artifact{
		runtime.GOOS + "/" + runtime.GOARCH: {URL: "https://releases.example/agentrqd", SHA256: hex.EncodeToString(h[:])},
	}
	raw, err := json.Marshal(struct {
		Version   string                     `json:"version"`
		Artifacts map[string]update.Artifact `json:"artifacts"`
	}{version, artifacts})
	if err != nil {
		t.Fatal(err)
	}
	m, err := json.Marshal(update.Manifest{Version: version, Artifacts: artifacts, Signature: hex.EncodeToString(ed25519.Sign(priv, raw))})
	if err != nil {
		t.Fatal(err)
	}
	return &releaseFeed{manifest: string(m), artifact: body}
}

const testFeed = "https://github.com/agentrq/agentrq/releases/latest/download/agentrqd.json"

// stubBinary is the binary being replaced, with the extension Windows needs
// to run the staged script that replaces it.
func stubBinary(t *testing.T) string {
	t.Helper()
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".bat"
	}
	path := filepath.Join(t.TempDir(), "agentrqd"+suffix)
	if err := os.WriteFile(path, []byte("v-old"), 0o755); err != nil {
		t.Fatal(err)
	}
	executable = func() (string, error) { return path, nil }
	t.Cleanup(func() { executable = os.Executable })
	return path
}

func runningAs(t *testing.T, v string) {
	t.Helper()
	previous := version
	version = v
	t.Cleanup(func() { version = previous })
}

// fastWaits shortens the command's waits for the test.
func fastWaits(t *testing.T, pickup, total time.Duration) {
	t.Helper()
	p, u, poll, req := pickupWait, updateWait, updatePoll, requestPoll
	t.Cleanup(func() { pickupWait, updateWait, updatePoll, requestPoll = p, u, poll, req })
	pickupWait, updateWait, updatePoll, requestPoll = pickup, total, 5*time.Millisecond, 5*time.Millisecond
}

// aDaemonRunning writes the report of a live daemon running v.
func aDaemonRunning(t *testing.T, dir, v string) {
	t.Helper()
	if err := localstatus.Write(dir, localstatus.File{PID: os.Getpid(), Version: v}); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateRefusesABuildWithNoReleaseKey(t *testing.T) {
	previous := update.ReleaseKey
	update.ReleaseKey = ""
	t.Cleanup(func() { update.ReleaseKey = previous })
	if err := updateDaemon(context.Background(), t.TempDir(), testFeed, "", &releaseFeed{}, time.Now()); !errors.Is(err, update.ErrNoReleaseKey) {
		t.Errorf("error = %v, want ErrNoReleaseKey", err)
	}
}

func TestUpdateRefusesAnUnusableVersion(t *testing.T) {
	f := newReleaseFeed(t, "0.8.0")
	if err := updateDaemon(context.Background(), t.TempDir(), testFeed, "0.8", f, time.Now()); !errors.Is(err, update.ErrBadVersion) {
		t.Errorf("error = %v, want ErrBadVersion", err)
	}
}

func TestUpdateReportsAnUnreachableFeed(t *testing.T) {
	f := newReleaseFeed(t, "0.8.0")
	f.err = errors.New("no route to host")
	if err := updateDaemon(context.Background(), t.TempDir(), testFeed, "", f, time.Now()); err == nil {
		t.Error("an unreachable feed was not an error")
	}
}

func TestUpdateDoesNothingWhenTheDaemonIsNewest(t *testing.T) {
	dir := t.TempDir()
	aDaemonRunning(t, dir, "0.8.0")
	f := newReleaseFeed(t, "0.8.0")

	out := captureStdout(t, func() {
		if err := updateDaemon(context.Background(), dir, testFeed, "", f, time.Now()); err != nil {
			t.Error(err)
		}
	})
	if !strings.Contains(out, "0.8.0 is the newest release") {
		t.Errorf("printed %q", out)
	}
	if localstatus.RequestPending(dir) {
		t.Error("asked the daemon to update to what it runs")
	}
}

func TestUpdateToAnOlderVersionPointsAtRollback(t *testing.T) {
	dir := t.TempDir()
	aDaemonRunning(t, dir, "0.8.0")
	f := newReleaseFeed(t, "0.7.0")

	out := captureStdout(t, func() {
		if err := updateDaemon(context.Background(), dir, testFeed, "0.7.0", f, time.Now()); err != nil {
			t.Error(err)
		}
	})
	if !strings.Contains(out, "agentrqd rollback") {
		t.Errorf("printed %q", out)
	}
	if got := f.paths[0]; got != "/agentrq/agentrq/releases/download/v0.7.0/agentrqd.json" {
		t.Errorf("read %s, want v0.7.0's feed", got)
	}
}

// actAsDaemon takes the request and does what answer says.
func actAsDaemon(t *testing.T, dir string, answer func(localstatus.UpdateRequest)) {
	t.Helper()
	done := make(chan struct{})
	t.Cleanup(func() { <-done })
	go func() {
		defer close(done)
		for i := 0; i < 400; i++ {
			if r, ok, _ := localstatus.TakeRequest(dir); ok {
				answer(r)
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
}

func TestUpdateAsksTheRunningDaemonAndWaitsForItToComeBack(t *testing.T) {
	dir := t.TempDir()
	aDaemonRunning(t, dir, "0.7.0")
	fastWaits(t, time.Second, 2*time.Second)
	var asked localstatus.UpdateRequest
	actAsDaemon(t, dir, func(r localstatus.UpdateRequest) {
		asked = r
		aDaemonRunning(t, dir, "0.8.0")
	})

	out := captureStdout(t, func() {
		if err := updateDaemon(context.Background(), dir, testFeed, "", newReleaseFeed(t, "0.8.0"), time.Now()); err != nil {
			t.Error(err)
		}
	})
	if asked.Version != "" {
		t.Errorf("asked for %q, want the newest", asked.Version)
	}
	if !strings.Contains(out, "agentrqd 0.8.0 is running") {
		t.Errorf("printed %q", out)
	}
}

func TestUpdateSaysWhyTheDaemonDidNotUpdate(t *testing.T) {
	dir := t.TempDir()
	aDaemonRunning(t, dir, "0.7.0")
	fastWaits(t, time.Second, 2*time.Second)
	actAsDaemon(t, dir, func(r localstatus.UpdateRequest) {
		if r.Version != "0.8.0" {
			t.Errorf("asked for %q, want 0.8.0", r.Version)
		}
		_ = localstatus.WriteResult(dir, "not connected to the backend")
	})

	err := updateDaemon(context.Background(), dir, testFeed, "0.8.0", newReleaseFeed(t, "0.8.0"), time.Now())
	if err == nil || !strings.Contains(err.Error(), "not connected to the backend") {
		t.Errorf("error = %v", err)
	}
}

// A daemon older than the command never reads the request.
func TestUpdateGivesUpOnADaemonThatDoesNotTakeTheRequest(t *testing.T) {
	dir := t.TempDir()
	aDaemonRunning(t, dir, "0.7.0")
	fastWaits(t, 20*time.Millisecond, 2*time.Second)

	err := updateDaemon(context.Background(), dir, testFeed, "", newReleaseFeed(t, "0.8.0"), time.Now())
	if err == nil || !strings.Contains(err.Error(), "agentrqd stop") {
		t.Errorf("error = %v", err)
	}
	if localstatus.RequestPending(dir) {
		t.Error("the request was left for a later daemon to act on")
	}
}

func TestUpdateStopsWaitingForADaemonThatDoesNotComeBack(t *testing.T) {
	dir := t.TempDir()
	aDaemonRunning(t, dir, "0.7.0")
	fastWaits(t, time.Second, 50*time.Millisecond)
	actAsDaemon(t, dir, func(localstatus.UpdateRequest) {})

	err := updateDaemon(context.Background(), dir, testFeed, "", newReleaseFeed(t, "0.8.0"), time.Now())
	if err == nil || !strings.Contains(err.Error(), "has not come back") {
		t.Errorf("error = %v", err)
	}
}

func TestUpdateReportsARequestItCannotWrite(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := askDaemon(filepath.Join(blocker, "under"), localstatus.File{}, "", "0.8.0"); err == nil {
		t.Error("a request nobody could write was not an error")
	}
}

// With no daemon running, the binary is replaced and the old one kept.
func TestUpdateWithNoDaemonReplacesTheBinary(t *testing.T) {
	runningAs(t, "0.7.0")
	self := stubBinary(t)

	out := captureStdout(t, func() {
		if err := updateDaemon(context.Background(), t.TempDir(), testFeed, "", newReleaseFeed(t, "0.8.0"), time.Now()); err != nil {
			t.Error(err)
		}
	})
	if b, _ := os.ReadFile(self); string(b) == "v-old" {
		t.Error("the binary was not replaced")
	}
	if b, _ := os.ReadFile(self + update.OldSuffix); string(b) != "v-old" {
		t.Errorf("the previous binary was not kept for rollback: %q", b)
	}
	if !strings.Contains(out, "Updated agentrqd 0.7.0 to 0.8.0") {
		t.Errorf("printed %q", out)
	}
}

// A daemon that was killed leaves a report behind; it is not running.
func TestUpdateWithADeadDaemonReplacesTheBinary(t *testing.T) {
	runningAs(t, "0.7.0")
	self := stubBinary(t)
	dir := t.TempDir()
	if err := localstatus.Write(dir, localstatus.File{PID: gonePID, Version: "0.7.0"}); err != nil {
		t.Fatal(err)
	}

	captureStdout(t, func() {
		if err := updateDaemon(context.Background(), dir, testFeed, "", newReleaseFeed(t, "0.8.0"), time.Now()); err != nil {
			t.Error(err)
		}
	})
	if b, _ := os.ReadFile(self); string(b) == "v-old" {
		t.Error("the binary was not replaced")
	}
	if localstatus.RequestPending(dir) {
		t.Error("asked a dead daemon to update")
	}
}

func TestUpdateWithNoDaemonRefusesAReleaseThatIsNotTheOneAskedFor(t *testing.T) {
	runningAs(t, "0.7.0")
	self := stubBinary(t)

	err := updateInPlace(context.Background(), newReleaseFeed(t, "0.9.0"), testFeed, "0.8.0")
	if err == nil {
		t.Fatal("installed a release nobody asked for")
	}
	if b, _ := os.ReadFile(self); string(b) != "v-old" {
		t.Errorf("the binary is %q", b)
	}
}

func TestUpdateWithNoDaemonReportsAReleaseThatDoesNotRun(t *testing.T) {
	runningAs(t, "0.7.0")
	self := stubBinary(t)
	f := newReleaseFeed(t, "0.8.0")
	f.manifest = strings.Replace(f.manifest, `"0.8.0"`, `"0.8.1"`, 1) // breaks the signature

	if err := updateInPlace(context.Background(), f, testFeed, ""); err == nil {
		t.Fatal("installed a release whose signature does not verify")
	}
	if b, _ := os.ReadFile(self); string(b) != "v-old" {
		t.Errorf("the binary is %q", b)
	}
}

func TestUpdateWithNoDaemonReportsASwapThatFails(t *testing.T) {
	runningAs(t, "0.7.0")
	self := stubBinary(t)
	// A previous binary the swap cannot clear out of the way.
	if err := os.MkdirAll(filepath.Join(self+update.OldSuffix, "busy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := updateInPlace(context.Background(), newReleaseFeed(t, "0.8.0"), testFeed, ""); err == nil {
		t.Fatal("a failed swap was not an error")
	}
	if b, _ := os.ReadFile(self); string(b) != "v-old" {
		t.Errorf("the binary is %q", b)
	}
}

func TestUpdateWithNoDaemonNeedsToFindItself(t *testing.T) {
	executable = func() (string, error) { return "", errors.New("no /proc here") }
	t.Cleanup(func() { executable = os.Executable })
	if err := updateInPlace(context.Background(), newReleaseFeed(t, "0.8.0"), testFeed, ""); err == nil {
		t.Error("updated a binary it could not find")
	}
}

func TestCmdUpdate(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("APPDATA", dir)

	if err := run(context.Background(), []string{"update", "0.8.0", "0.9.0"}); err == nil {
		t.Error("two versions were accepted")
	}
	if err := cmdUpdate(context.Background(), []string{"--no-such-flag"}); err == nil {
		t.Error("an unknown flag was accepted")
	}
	// The test binary has no release key, so this stops before the network.
	if err := cmdUpdate(context.Background(), []string{"v0.8.0"}); !errors.Is(err, update.ErrNoReleaseKey) {
		t.Errorf("error = %v, want ErrNoReleaseKey", err)
	}

	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv("APPDATA", "")
	t.Setenv("USERPROFILE", "")
	if err := cmdUpdate(context.Background(), nil); err == nil {
		t.Error("cmdUpdate succeeded without a user config directory")
	}
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// connectedLink is a link held open by a backend that only listens.
func connectedLink(t *testing.T, options ...func(*link.Link)) *link.Link {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	sup := supervisor.New(pty.Start, 0, 0)
	l := link.New("work", "ws"+strings.TrimPrefix(srv.URL, "http"), link.Identity{Version: "0.7.0"}, dialer{}, sup, quietLogger())
	for _, o := range options {
		o(l)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = l.Run(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for !l.Connected() {
		if time.Now().After(deadline) {
			t.Fatal("the link never connected")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return l
}

func TestTheDaemonAnswersARequestItCannotAct(t *testing.T) {
	dir := t.TempDir()
	if err := localstatus.RequestUpdate(dir, ""); err != nil {
		t.Fatal(err)
	}
	takeUpdateRequest(dir, nil, quietLogger())
	if reason, ok := localstatus.TakeResult(dir); !ok || reason != link.ErrOffline.Error() {
		t.Errorf("answer = %q, %v; want %q", reason, ok, link.ErrOffline)
	}
}

func TestTheDaemonIgnoresNoRequest(t *testing.T) {
	dir := t.TempDir()
	takeUpdateRequest(dir, nil, quietLogger())
	if _, ok := localstatus.TakeResult(dir); ok {
		t.Error("answered a request nobody made")
	}
}

func TestTheDaemonAnswersAnUnreadableRequest(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, localstatus.RequestName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	takeUpdateRequest(dir, nil, quietLogger())
	if _, ok := localstatus.TakeResult(dir); !ok {
		t.Error("an unreadable request went unanswered")
	}
}

// The answer cannot be written where the request could be read: logged.
func TestTheDaemonLogsAnAnswerItCannotWrite(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory this user cannot write")
	}
	dir := t.TempDir()
	if err := localstatus.RequestUpdate(dir, ""); err != nil {
		t.Fatal(err)
	}
	// Readable and removable is not what is needed: the request goes when
	// taken, so the folder is closed to writing from the inside.
	var logged strings.Builder
	log := slog.New(slog.NewTextHandler(&logged, nil))
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	takeUpdateRequest(dir, nil, log)
	if !strings.Contains(logged.String(), "could not answer") {
		t.Errorf("logged %q", logged.String())
	}
}

func TestTheDaemonUpdatesThroughAConnectedLink(t *testing.T) {
	dir := t.TempDir()
	offline := link.New("other", "ws://127.0.0.1:1", link.Identity{}, dialer{}, nil, quietLogger())
	cannot := connectedLink(t)
	if err := localstatus.RequestUpdate(dir, ""); err != nil {
		t.Fatal(err)
	}
	takeUpdateRequest(dir, []*link.Link{offline, cannot}, quietLogger())
	if reason, ok := localstatus.TakeResult(dir); !ok || reason != link.ErrCannotUpdate.Error() {
		t.Errorf("answer = %q, %v; want %q", reason, ok, link.ErrCannotUpdate)
	}
}

func TestTheDaemonSaysNothingWhenItUpdates(t *testing.T) {
	dir := t.TempDir()
	f := newReleaseFeed(t, "0.8.0")
	restarted := make(chan struct{}, 1)
	l := connectedLink(t, func(l *link.Link) {
		l.Restarter = &link.Restarter{
			BinaryPath: stubBinary(t),
			Version:    "0.7.0",
			StateDir:   t.TempDir(),
			Supervisor: l.Supervisor,
			Log:        quietLogger(),
			Mode:       update.ModeReexec,
			Restart: func(update.Mode, string, []string) error {
				restarted <- struct{}{}
				return nil
			},
		}
		l.Updater = &link.Updater{ManifestURL: testFeed, Client: f, Log: quietLogger(), GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Restarter: l.Restarter}
	})
	if err := localstatus.RequestUpdate(dir, ""); err != nil {
		t.Fatal(err)
	}
	takeUpdateRequest(dir, []*link.Link{l}, quietLogger())
	select {
	case <-restarted:
	default:
		t.Error("the daemon did not hand over")
	}
	if reason, ok := localstatus.TakeResult(dir); ok {
		t.Errorf("answered %q to an update that happened", reason)
	}
}

func TestWatchUpdateRequests(t *testing.T) {
	dir := t.TempDir()
	fastWaits(t, time.Second, time.Second)
	// Left by an earlier daemon: nobody's request now.
	if err := localstatus.RequestUpdate(dir, ""); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchUpdateRequests(ctx, dir, nil, quietLogger())
	}()
	time.Sleep(20 * time.Millisecond)
	if _, ok := localstatus.TakeResult(dir); ok {
		t.Error("acted on a request left by an earlier daemon")
	}

	if err := localstatus.RequestUpdate(dir, ""); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, ok := localstatus.TakeResult(dir); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the request was never taken")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
}

func TestCmdRollback(t *testing.T) {
	self := stubBinary(t)
	if err := os.WriteFile(self+update.OldSuffix, []byte("v-previous"), 0o755); err != nil {
		t.Fatal(err)
	}
	captureStdout(t, func() {
		if err := cmdRollback(); err != nil {
			t.Error(err)
		}
	})
	if b, _ := os.ReadFile(self); string(b) != "v-previous" {
		t.Errorf("the binary is %q after a rollback", b)
	}

	executable = func() (string, error) { return "", errors.New("no /proc here") }
	if err := cmdRollback(); err == nil {
		t.Error("rolled back a binary it could not find")
	}
}

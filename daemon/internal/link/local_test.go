// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/agentrq/agentrq/daemon/internal/supervisor"
	"github.com/agentrq/agentrq/daemon/internal/update"
)

// seenFeed records the paths a feed was asked for.
type seenFeed struct {
	*feed
	mu    sync.Mutex
	paths []string
}

func (s *seenFeed) Do(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	s.paths = append(s.paths, r.URL.Path)
	s.mu.Unlock()
	return s.feed.Do(r)
}

// last is the most recent path asked for: the connection's own check reads
// the newest release's feed first.
func (s *seenFeed) last() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.paths) - 1; i >= 0; i-- {
		if strings.HasSuffix(s.paths[i], ".json") {
			return s.paths[i]
		}
	}
	return ""
}

const latestFeed = "https://github.com/agentrq/agentrq/releases/latest/download/agentrqd.json"

// startUpdatable connects a link running 0.7.0 that can update from f.
func startUpdatable(t *testing.T, rig *restartRig, f update.Fetcher) *harness {
	t.Helper()
	h := start(t, newBackend(t), rig.option, func(l *Link) {
		l.Restarter.Version = "0.7.0"
		l.Restarter.BinaryPath = filepath.Join(t.TempDir(), "agentrqd"+stubSuffix())
		l.Updater = &Updater{ManifestURL: latestFeed, Client: f, Log: quietLog(), Restarter: l.Restarter, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH}
	})
	if err := os.WriteFile(h.link.Restarter.BinaryPath, []byte("v-old"), 0o755); err != nil {
		t.Fatal(err)
	}
	waitFor(t, h.link.Connected, "the link never said it was connected")
	return h
}

func TestALinkWithNoConnectionDoesNotUpdate(t *testing.T) {
	l := New("work", "wss://agentrq.example", Identity{}, realDialer{}, nil, quietLog())
	if err := l.UpdateLocally(""); !errors.Is(err, ErrOffline) {
		t.Errorf("error = %v, want ErrOffline", err)
	}
}

func TestALinkThatCannotUpdateSaysSo(t *testing.T) {
	h := start(t, newBackend(t))
	waitFor(t, h.link.Connected, "the link never said it was connected")
	if err := h.link.UpdateLocally(""); !errors.Is(err, ErrCannotUpdate) {
		t.Errorf("error = %v, want ErrCannotUpdate", err)
	}
}

func TestADroppedConnectionIsNotConnected(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)
	waitFor(t, h.link.Connected, "the link never said it was connected")
	h.cancel()
	waitFor(t, func() bool { return !h.link.Connected() }, "still connected after the connection ended")
}

// With no version, the newest release, whatever the panel was offered.
func TestAnUpdateAskedOnTheMachineInstallsTheNewest(t *testing.T) {
	rig := &restartRig{state: t.TempDir()}
	f := &seenFeed{feed: signedFeed(t, "0.8.0", "0.8.0")}
	h := startUpdatable(t, rig, f)

	if err := h.link.UpdateLocally(""); err != nil {
		t.Fatal(err)
	}
	if rig.count() != 1 {
		t.Errorf("restarts = %d, want 1", rig.count())
	}
	if got := f.last(); got != "/agentrq/agentrq/releases/latest/download/agentrqd.json" {
		t.Errorf("read %s, want the newest release's feed", got)
	}
	if b, _ := os.ReadFile(h.link.Restarter.BinaryPath); string(b) == "v-old" {
		t.Error("the binary was not replaced")
	}
}

func TestAnUpdateAskedForAVersionReadsThatRelease(t *testing.T) {
	rig := &restartRig{state: t.TempDir()}
	f := &seenFeed{feed: signedFeed(t, "0.7.1", "0.7.1")}
	h := startUpdatable(t, rig, f)

	if err := h.link.UpdateLocally("0.7.1"); err != nil {
		t.Fatal(err)
	}
	if got := f.last(); got != "/agentrq/agentrq/releases/download/v0.7.1/agentrqd.json" {
		t.Errorf("read %s, want v0.7.1's feed", got)
	}
}

// The release's own manifest must name the version asked for.
func TestAnUpdateToAVersionTheReleaseDoesNotNameIsRefused(t *testing.T) {
	rig := &restartRig{state: t.TempDir()}
	h := startUpdatable(t, rig, signedFeed(t, "0.8.0", "0.8.0"))

	if err := h.link.UpdateLocally("0.7.1"); !errors.Is(err, ErrNotWhatWasApproved) {
		t.Errorf("error = %v, want ErrNotWhatWasApproved", err)
	}
	if rig.count() != 0 {
		t.Error("restarted for a version nobody asked for")
	}
}

func TestAnUpdateToAnUnusableVersionIsRefused(t *testing.T) {
	rig := &restartRig{state: t.TempDir()}
	h := startUpdatable(t, rig, signedFeed(t, "0.8.0", "0.8.0"))

	if err := h.link.UpdateLocally("../0.8.0"); !errors.Is(err, update.ErrBadVersion) {
		t.Errorf("error = %v, want ErrBadVersion", err)
	}
}

// As after the panel's button: a restart that fails brings the agents back.
func TestAFailedUpdateAskedOnTheMachineBringsTheAgentsBack(t *testing.T) {
	rig := &restartRig{state: t.TempDir(), err: errors.New("exec format error")}
	h := startUpdatable(t, rig, signedFeed(t, "0.8.0", "0.8.0"))
	launch(t, h.backend, h, 7)

	if err := h.link.UpdateLocally(""); !errors.Is(err, ErrNotRestarted) {
		t.Fatalf("error = %v, want ErrNotRestarted", err)
	}
	waitFor(t, func() bool {
		for _, st := range states(t, h.backend, 7) {
			if st.Restored && st.State == string(supervisor.StateRunning) {
				return true
			}
		}
		return false
	}, "the session never came back")
}

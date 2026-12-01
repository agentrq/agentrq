// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/link"
	"github.com/agentrq/agentrq/daemon/internal/localstatus"
	"github.com/agentrq/agentrq/daemon/internal/update"
)

// Seams for the tests: how long `agentrqd update` waits for the daemon to take
// its request, and to come back updated.
var (
	pickupWait = 10 * time.Second
	updateWait = 3 * time.Minute
	updatePoll = 250 * time.Millisecond
	// requestPoll is how often a running daemon looks for a request.
	requestPoll = time.Second
)

// cmdUpdate installs the newest release, or the version named.
//
// It always installs what the feed offers now, not what the panel was offered:
// a stale offer is what this command exists to get past.
func cmdUpdate(ctx context.Context, args []string) error {
	fs := newFlags("update")
	feed := fs.String("release-feed", DefaultManifestURL, "where to look for newer releases")
	proxySettings := proxyFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	via, err := proxySettings()
	if err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return errors.New("update takes at most one version")
	}
	dir, err := configDir()
	if err != nil {
		return err
	}
	want := strings.TrimPrefix(fs.Arg(0), "v")
	return updateDaemon(ctx, dir, *feed, want, &httpClient{timeout: dialTimeout, transport: proxied(via)}, time.Now())
}

// updateDaemon has a running daemon update itself, so its agents come back as
// after the panel's Update daemon, or replaces the binary when none runs.
func updateDaemon(ctx context.Context, dir, feed, want string, client update.Fetcher, now time.Time) error {
	if update.ReleaseKey == "" {
		return update.ErrNoReleaseKey
	}
	if want != "" {
		var err error
		if feed, err = update.ReleaseFeed(feed, want); err != nil {
			return err
		}
	}
	m, err := update.FetchManifest(ctx, client, feed)
	if err != nil {
		return err
	}

	f, statusErr := localstatus.Read(dir, now)
	running := statusErr == nil && processAlive(f.PID)
	current := version
	if running {
		current = f.Version
	}
	if !update.Newer(current, m.Version) {
		if want != "" {
			fmt.Printf("agentrqd %s is not newer than the %s here. To go back, run: agentrqd rollback\n", m.Version, current)
		} else {
			fmt.Printf("agentrqd %s is the newest release; nothing to do.\n", current)
		}
		return nil
	}

	if running {
		return askDaemon(dir, f, want, m.Version)
	}
	return updateInPlace(ctx, client, feed, want)
}

// askDaemon leaves a request for the running daemon and waits for it to come
// back as the new version, or to say why not.
func askDaemon(dir string, f localstatus.File, want, target string) error {
	if err := localstatus.RequestUpdate(dir, want); err != nil {
		return err
	}
	fmt.Printf("Asked agentrqd %s (pid %d) to update to %s. Its agents stop and start again.\n", f.Version, f.PID, target)

	start := time.Now()
	for time.Since(start) < updateWait {
		if reason, ok := localstatus.TakeResult(dir); ok {
			return fmt.Errorf("the daemon did not update: %s", reason)
		}
		if s, err := localstatus.Read(dir, time.Now()); err == nil && update.Newer(f.Version, s.Version) {
			fmt.Printf("agentrqd %s is running (pid %d).\n", s.Version, s.PID)
			return nil
		}
		if time.Since(start) > pickupWait && localstatus.RequestPending(dir) {
			localstatus.CancelRequest(dir)
			return errors.New("the running daemon did not take the request, so it may be older than this command.\n" +
				"Update it from the panel, or run agentrqd stop, then agentrqd update, then agentrqd serve")
		}
		time.Sleep(updatePoll)
	}
	return fmt.Errorf("agentrqd has not come back as %s yet; see its log", target)
}

// updateInPlace verifies and installs the release with no daemon running,
// keeping the binary it replaces for `agentrqd rollback`.
func updateInPlace(ctx context.Context, client update.Fetcher, feed, want string) error {
	self, err := selfPath()
	if err != nil {
		return err
	}
	plan, err := update.Prepare(ctx, client, feed, version, runtime.GOOS, runtime.GOARCH, self)
	if err != nil {
		return err
	}
	if want != "" && plan.Version != want {
		plan.Abandon()
		return fmt.Errorf("update: asked for %s, the release is %s", want, plan.Version)
	}
	if err := update.Swap(self, plan.Staged); err != nil {
		plan.Abandon()
		return err
	}
	fmt.Printf("Updated agentrqd %s to %s at %s.\n", version, plan.Version, self)
	fmt.Println("The previous one is kept; agentrqd rollback puts it back.")
	return nil
}

// watchUpdateRequests acts on `agentrqd update` for the life of the daemon.
func watchUpdateRequests(ctx context.Context, dir string, links []*link.Link, log *slog.Logger) {
	// One left behind by an earlier daemon is nobody's request now.
	localstatus.CancelRequest(dir)
	t := time.NewTicker(requestPoll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			takeUpdateRequest(dir, links, log)
		}
	}
}

// takeUpdateRequest runs a waiting request on a connected link, as the panel's
// Update daemon would. It returns only on failure, saying why for the command.
func takeUpdateRequest(dir string, links []*link.Link, log *slog.Logger) {
	req, ok, err := localstatus.TakeRequest(dir)
	if !ok && err == nil {
		return
	}
	if err == nil {
		log.Info("asked on this machine to update", "version", req.Version)
		err = updateLocally(links, req.Version)
	}
	if err == nil {
		return
	}
	log.Error("update refused", "error", err)
	if werr := localstatus.WriteResult(dir, err.Error()); werr != nil {
		log.Warn("could not answer agentrqd update", "error", werr)
	}
}

// updateLocally updates through the first connected link.
func updateLocally(links []*link.Link, version string) error {
	for _, l := range links {
		if l.Connected() {
			return l.UpdateLocally(version)
		}
	}
	return link.ErrOffline
}

// selfPath is this binary, symlinks resolved: replacing a symlink with a
// binary is not what anybody meant by updating.
func selfPath() (string, error) {
	self, err := executable()
	if err != nil {
		return "", fmt.Errorf("cannot locate this binary: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}
	return self, nil
}

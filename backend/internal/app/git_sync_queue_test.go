// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// The queue keeps what was pushed to it across a reopen, as across a restart.
func TestGitSyncQueueOutlivesARestart(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	q, err := newGitSyncQueue(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Push(ctx, 1, []byte("account")); err != nil {
		t.Fatal(err)
	}
	q.Close(ctx)

	q, err = newGitSyncQueue(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close(ctx)
	if got, err := q.Pop(ctx, 1); err != nil || string(got) != "account" {
		t.Fatalf("after a reopen: %q, %v", got, err)
	}
	if fi, err := os.Stat(filepath.Join(dir, queueDir)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("queue dir: %v, %v", fi, err)
	}
}

func TestGitSyncQueueFailures(t *testing.T) {
	// The storage directory is a file.
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newGitSyncQueue(file); err == nil {
		t.Error("a storage directory that is a file")
	}
	// The queue's own file is a directory.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, queueDir, "git-sync.bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := newGitSyncQueue(dir); err == nil {
		t.Error("a queue that cannot open its metadata")
	}
}

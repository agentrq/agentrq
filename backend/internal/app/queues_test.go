// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Each queue keeps what was pushed to it across a reopen, as across a restart.
func TestQueuesOutliveARestart(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	q, err := newQueues(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint8{1, 2} {
		if err := q.Push(ctx, id, []byte{'a', id}); err != nil {
			t.Fatal(err)
		}
	}
	q.Close(ctx)

	q, err = newQueues(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close(ctx)
	for _, id := range []uint8{1, 2} {
		if got, err := q.Pop(ctx, id); err != nil || string(got) != string([]byte{'a', id}) {
			t.Fatalf("queue %d after a reopen: %q, %v", id, got, err)
		}
	}
	if fi, err := os.Stat(filepath.Join(dir, queueDir)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("queue dir: %v, %v", fi, err)
	}
}

func TestQueuesFailures(t *testing.T) {
	// The storage directory is a file.
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newQueues(file); err == nil {
		t.Error("a storage directory that is a file")
	}
	// The queue's own file is a directory.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, queueDir, "git-sync.bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := newQueues(dir); err == nil {
		t.Error("a queue that cannot open its metadata")
	}
}

// A server that cannot keep its queues does not start: it would lose them.
func TestAServerWithoutItsQueuesDoesNotStart(t *testing.T) {
	cfg := testConfig(t)
	if err := os.WriteFile(filepath.Join(cfg.Storage.StorageDir, queueDir), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(cfg); err == nil || !strings.HasPrefix(err.Error(), "queues: ") {
		t.Errorf("New = %v, want it to say its queues cannot be kept", err)
	}
}

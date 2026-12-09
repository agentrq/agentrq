// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"os"
	"path/filepath"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/controller/webhook"
	"github.com/mustafaturan/fq"
)

// queueDir is the storage directory's folder for queues kept on disk. No
// public link reaches it, and the attachment cleanup leaves it alone.
const queueDir = "queues"

// newGitSyncQueue opens the git sync's queue under storageDir, so the pushes
// queued before a restart are made after it.
func newGitSyncQueue(storageDir string) (fq.FileQueue, error) {
	dir := filepath.Join(storageDir, queueDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return fq.New(fq.Params{Path: dir, Queues: crud.GitSyncQueues})
}

// webhookQueueDir is the queue folder's subfolder the webhooks' queue keeps
// its files in, apart from the git sync's.
const webhookQueueDir = "webhooks"

// newWebhookQueue opens the webhooks' queue under storageDir, so the
// deliveries queued before a restart are sent after it.
func newWebhookQueue(storageDir string) (fq.FileQueue, error) {
	dir := filepath.Join(storageDir, queueDir, webhookQueueDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return fq.New(fq.Params{Path: dir, Queues: webhook.Queues})
}

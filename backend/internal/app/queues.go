// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"os"
	"path/filepath"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/mustafaturan/fq"
)

// queueDir is the storage directory's folder for queues kept on disk. No
// public link reaches it, and the attachment cleanup leaves it alone.
const queueDir = "queues"

// newQueues opens the controller's queues under storageDir, so what was
// queued before a restart, a push or an account's deletion, is done after it.
func newQueues(storageDir string) (fq.FileQueue, error) {
	dir := filepath.Join(storageDir, queueDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return fq.New(fq.Params{Path: dir, Queues: crud.Queues})
}

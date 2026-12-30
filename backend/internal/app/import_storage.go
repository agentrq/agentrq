// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// importStorageDir is the storage directory's folder, and importS3Namespace the
// bucket's key prefix, of the uploads that wait to be imported. No public link
// reaches either, and the attachment cleanup leaves the folder alone.
const (
	importStorageDir  = "imports"
	importS3Namespace = "imports"
)

// importTransfer is how long the largest upload may take to or from the bucket:
// at 2 Mbit/s it does.
const importTransfer = 2*time.Minute + 30*time.Second

// newImportStorage keeps them in the bucket whenever the s3 section names one,
// where any instance can run the import, and under localDir otherwise. Those
// that wait on disk as a bucket is set are still found.
func newImportStorage(c config.Service, localDir string) (storage.Service, error) {
	local, err := storage.NewNested(localDir)
	if err != nil {
		return nil, err
	}
	params, ok, err := bucketConfig(c)
	if err != nil || !ok {
		return local, err
	}
	client, err := newS3(params)
	if err != nil {
		return nil, fmt.Errorf("s3: %w", err)
	}
	return storage.WithFallback(storage.NewS3Large(client, importS3Namespace, importTransfer), local), nil
}

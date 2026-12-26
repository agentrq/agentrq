// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"

	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// loginIconS3Namespace is the key prefix sign-in providers' icons get in the
// bucket.
const loginIconS3Namespace = "login-icons"

// newLoginIconStorage keeps sign-in providers' icons in the bucket under
// login-icons when the s3 section names a bucket, as sign-in pictures are,
// and under localDir otherwise. Either way they are linked at urlBase, unless
// the bucket has a publicUrl.
func newLoginIconStorage(c config.Service, localDir, urlBase string) (storage.Service, error) {
	cfg, ok, err := bucketConfig(c)
	if err != nil {
		return nil, err
	}
	if !ok {
		return storage.NewNestedPublic(localDir, urlBase)
	}
	client, err := newS3(cfg)
	if err != nil {
		return nil, fmt.Errorf("s3: %w", err)
	}
	// Icons a server kept on disk before it had a bucket are still read there.
	local, err := storage.NewNestedPublic(localDir, urlBase)
	if err != nil {
		return nil, err
	}
	return storage.WithFallback(storage.NewS3Public(client, loginIconS3Namespace, urlBase), local), nil
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package storage

import (
	"crypto/rand"
	"fmt"
	"io/fs"
	"sync"
	"time"
)

// refusalsKnownFor is how long Refusals goes by one probe: its rights may be
// taken from a running server.
const refusalsKnownFor = time.Minute

// Refusals loads from a bucket that may refuse a file it does not hold, as one
// without s3:ListBucket does, and tells that from one it will not let read.
type Refusals struct {
	mu    sync.Mutex
	until time.Time
}

// LoadRaw is svc's, but answers fs.ErrNotExist for a missing file even where
// the bucket refuses it.
func (r *Refusals) LoadRaw(svc Service, key string) ([]byte, error) {
	data, err := svc.LoadRaw(key)
	if !Refused(err) {
		return data, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !time.Now().Before(r.until) {
		// A key of its own: another instance may probe at the same time.
		if probed := RefusalMeansMissing(svc, "probe/"+rand.Text()); probed != nil {
			return nil, fmt.Errorf("%w (is it missing? %v)", err, probed)
		}
		r.until = time.Now().Add(refusalsKnownFor)
	}
	return nil, fmt.Errorf("the bucket refuses what it does not hold: %w", fs.ErrNotExist)
}

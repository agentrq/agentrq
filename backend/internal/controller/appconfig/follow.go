// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"context"

	"github.com/agentrq/agentrq/backend/internal/repository/appconfigs"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// Follow hands Params.Saved what is stored for the block key where it is not
// what this server last got: another server on the same database saved it.
func (c *controller) Follow(ctx context.Context, key string) error {
	c.telling.Lock()
	told := c.told
	c.telling.Unlock()
	next, err := c.Stored(appconfigs.Quiet(ctx))
	if err != nil {
		return err
	}
	c.telling.Lock()
	defer c.telling.Unlock()
	// A save put in use here while this read is newer than what was read:
	// the next read sees it.
	if c.told == told && c.isNew(key, next) {
		c.tell(key, next)
	}
	return nil
}

// isNew is whether the block key under next differs from what Params.Saved
// last got, or before that from what Load gave; false before Load. Not from
// the block in use: where Saved takes only part of a save, that one stays,
// and a save back to it would read as no change.
func (c *controller) isNew(key string, next config.Service) bool {
	c.running.mu.RLock()
	defer c.running.mu.RUnlock()
	if c.running.blocks == nil {
		return false
	}
	last, ok := c.handed[key]
	if !ok {
		last = c.running.blocks[key]
	}
	return len(c.changes(key, last, next)) > 0
}

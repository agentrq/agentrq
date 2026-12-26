// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"reflect"
	"sync"

	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// inUse is the config this process runs with, whatever is stored by now: the
// blocks as Load gave them, and since then each a save put in use at once.
// Another process on the same database has its own.
type inUse struct {
	mu     sync.RWMutex
	blocks map[string]map[string]any // nil until Load
	cfg    config.Service
}

// started records the config Load gives the server.
func (u *inUse) started(stored map[string][]byte, cfg config.Service) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.blocks, u.cfg = make(map[string]map[string]any, len(stored)), cfg
	for key, val := range stored {
		u.blocks[key], _ = decodeObject(val) // read from the database just now
	}
}

// tellSaved hands the block key, saved as val, to Params.Saved, and records it
// as in use where that took it.
func (c *controller) tellSaved(key string, val []byte, next config.Service) {
	if c.saved == nil || !c.saved(key, next) {
		return
	}
	c.running.mu.Lock()
	defer c.running.mu.Unlock()
	if c.running.blocks != nil {
		c.running.blocks[key], _ = decodeObject(val)
	}
}

// waiting names the settings of the block key, stored as val under cfg, that
// this server does not use until it restarts, by dotted path within the block;
// a list as a whole. Never a value: one may be a secret. Nil before Load.
func (c *controller) waiting(key string, val []byte, cfg config.Service) []string {
	c.running.mu.RLock()
	defer c.running.mu.RUnlock()
	if c.running.blocks == nil {
		return nil
	}
	block, _ := decodeObject(val)
	out := []string{}
	eachChange("", c.running.blocks[key], block, func(path, _ string, before, after any) {
		switch {
		case unset(before) && unset(after): // null and "" read the same
		case path == "enabled" && c.turnedOn(key): // on, whatever is stored
		case key == "app" && path == "baseUrl" && c.atDefaultURL(c.running.cfg) && c.atDefaultURL(cfg):
		default:
			out = append(out, path)
		}
	})
	return out
}

// atDefaultURL is whether app.baseUrl is left at its default under cfg, which
// may be stored as "" or as the default itself.
func (c *controller) atDefaultURL(cfg config.Service) bool {
	if c.defURL == nil {
		return false
	}
	_, inUse := c.defURL(cfg)
	return inUse
}

// eachChange calls visit for each setting that differs between two forms of a
// block, by dotted path, in order, with its own name.
func eachChange(prefix string, before, after map[string]any, visit func(path, key string, before, after any)) {
	for _, k := range bothKeys(before, after) {
		b, a := before[k], after[k]
		bg, bIsGroup := b.(map[string]any)
		ag, aIsGroup := a.(map[string]any)
		if bIsGroup && aIsGroup {
			eachChange(prefix+k+".", bg, ag, visit)
			continue
		}
		if !reflect.DeepEqual(b, a) {
			visit(prefix+k, k, b, a)
		}
	}
}

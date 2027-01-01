// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"reflect"
	"strings"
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

// effective is the block key as a server under cfg reads it: what is stored,
// with yaml's value for each setting left out.
func effective(cfg config.Service, key string) map[string]any {
	block := map[string]any{}
	_ = cfg.Populate(key, &block) // a block that does not read stops config.Overlay
	return block
}

// started records the config Load gives the server.
func (u *inUse) started(keys []string, cfg config.Service) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.blocks, u.cfg = make(map[string]map[string]any, len(keys)), cfg
	for _, key := range keys {
		u.blocks[key] = effective(cfg, key)
	}
}

// tellSaved hands the block key, as saved in next, to Params.Saved, and
// records it as in use where that took all of it.
func (c *controller) tellSaved(key string, next config.Service) {
	c.telling.Lock()
	defer c.telling.Unlock()
	c.tell(key, next)
}

// tell is tellSaved, under telling.
func (c *controller) tell(key string, next config.Service) {
	c.told++
	if c.saved == nil {
		return
	}
	if c.handed == nil {
		c.handed = map[string]map[string]any{}
	}
	// Cloned: a request's own memory is used again after it.
	key = strings.Clone(key)
	c.handed[key] = effective(next, key)
	if !c.saved(key, next) {
		return
	}
	c.running.mu.Lock()
	defer c.running.mu.Unlock()
	if c.running.blocks != nil {
		c.running.blocks[key] = effective(next, key)
	}
}

// waiting names the settings of the block key under cfg, the config as
// stored, that this server does not use until it restarts, by dotted path
// within the block; a list as a whole. Never a value: one may be a secret.
// Nil before Load.
func (c *controller) waiting(key string, cfg config.Service) []string {
	c.running.mu.RLock()
	defer c.running.mu.RUnlock()
	if c.running.blocks == nil {
		return nil
	}
	return c.changes(key, c.running.blocks[key], cfg)
}

// changes names the settings of the block key under cfg that differ from
// block, under running.mu.
func (c *controller) changes(key string, block map[string]any, cfg config.Service) []string {
	out := []string{}
	eachChange("", block, effective(cfg, key), func(path, _ string, before, after any) {
		switch {
		case unset(before) && unset(after): // null and "" read the same
		case key == "app" && path == "baseUrl" && c.atRegionsURL(c.running.cfg) && c.atRegionsURL(cfg):
		default:
			out = append(out, path)
		}
	})
	return out
}

// atRegionsURL is whether app.baseUrl is left at its default under cfg in a
// region: the region's address, whether stored as "" or as the default itself.
func (c *controller) atRegionsURL(cfg config.Service) bool {
	if c.defURL == nil {
		return false
	}
	url, inUse := c.defURL(cfg)
	return inUse && url != ""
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

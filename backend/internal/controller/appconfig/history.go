// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

const (
	// maxHistories is how many replaced versions are kept.
	maxHistories = 25
	// maxReason is the characters a reason has room for, prefix included.
	maxReason = 255
	// rollbackPrefix starts the reason of a rollback.
	rollbackPrefix = "[ROLLBACK] "

	errNoReason      err = "say why: a change to the config needs a reason"
	errReasonTooLong err = "the reason is too long"
	errChangedSince  err = "the config was changed meanwhile, by another save or a restart: reload the page and try again"
	errDropped       err = "the server no longer has a setting this save changes: reload the page and try again"
	errSameAsCurrent err = "the config in use is already the same"
	errHistoryUnread err = "cannot be read"
)

// historyBlock is one block in AppConfigurationHistory.Val, by its key.
type historyBlock struct {
	Val   string `json:"val"`
	Nonce string `json:"nonce"`
}

// reasonFor is the reason to store: prefix, then what the admin wrote.
func reasonFor(prefix, reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "", &entity.AppConfigurationError{Message: errNoReason.Error()}
	}
	if room := maxReason - len(prefix); utf8.RuneCountInString(reason) > room {
		return "", &entity.AppConfigurationError{Message: fmt.Sprintf("%s: at most %d characters", errReasonTooLong, room)}
	}
	return prefix + reason, nil
}

// replace stores the changed blocks, and the rows they replace as a version
// of the history.
func (c *controller) replace(ctx context.Context, rows, changed []model.AppConfiguration, adminID int64, reason string) error {
	blocks := make(map[string]historyBlock, len(rows))
	for _, r := range rows {
		blocks[r.ConfigKey] = historyBlock{Val: r.Val, Nonce: r.Nonce}
	}
	val, _ := json.Marshal(blocks) // plain data
	ok, err := c.repo.Replace(ctx, rows, changed, model.AppConfigurationHistory{
		Val: val, OverriddenAt: time.Now().UTC(), OverriddenBy: adminID, OverrideReason: reason,
	}, maxHistories)
	if err == nil && !ok {
		return &entity.AppConfigurationError{Message: errChangedSince.Error()}
	}
	return err
}

func (c *controller) Histories(ctx context.Context) (*entity.AppConfigurationHistories, error) {
	rows, err := c.repo.Histories(ctx)
	if err != nil {
		return nil, err
	}
	out := entity.AppConfigurationHistories{CurrentVersion: 1, Histories: make([]entity.AppConfigurationHistory, len(rows))}
	for i, r := range rows {
		out.Histories[i] = entity.AppConfigurationHistory{Version: r.Version, OverriddenAt: r.OverriddenAt.UTC(), OverriddenBy: r.OverriddenBy, OverrideReason: r.OverrideReason}
	}
	if len(rows) > 0 {
		out.CurrentVersion = rows[0].Version + 1
	}
	return &out, nil
}

func (c *controller) Rollback(ctx context.Context, rq entity.RollbackAppConfigurationRequest) (*entity.RollbackAppConfigurationResponse, error) {
	reason, err := reasonFor(rollbackPrefix, rq.Reason)
	if err != nil {
		return nil, err
	}
	history, err := c.repo.History(ctx, rq.Version)
	if err != nil {
		return nil, err
	}
	if history == nil {
		return nil, base.ErrNotFound
	}
	was, err := c.decodeHistory(history.Val)
	if err != nil {
		return nil, fmt.Errorf("config version %d %w: %w", rq.Version, errHistoryUnread, err)
	}
	then, err := adoptions(was)
	if err != nil {
		return nil, fmt.Errorf("config version %d %w: %w", rq.Version, errHistoryUnread, err)
	}
	rows, stored, err := c.stored(ctx)
	if err != nil {
		return nil, err
	}
	raw, _ := c.decrypt(rows) // stored did already
	state, err := adoptions(raw)
	if err != nil {
		return nil, err
	}

	var changed []model.AppConfiguration
	var keys []string
	diffs := map[string]json.RawMessage{}
	for _, key := range c.keys() {
		val, ok := was[key]
		if !ok {
			continue // a block added since keeps its settings
		}
		yaml, err := c.yamlBlock(key)
		if err != nil {
			return nil, err
		}
		old, _ := decodeObject(val)
		current := map[string]any{}
		if val, ok := stored[key]; ok {
			current, _ = decodeObject(val)
		}
		c.rollBackAdoptions(state, then, was, raw, key, old, current)
		if c.enabledEnv(key) != "" {
			delete(old, "enabled") // as a save: the env var holds it on
		}
		// As at a start: a setting added since that version keeps its value,
		// and one the server no longer reads stays as it is, unread.
		block := reconcile(old, reconcile(current, yaml))
		keepOwnSecrets(key, block, current)
		next, _ := json.Marshal(block)
		if bytes.Equal(next, stored[key]) {
			continue
		}
		stored[key] = next
		block, _ = decodeObject(next)
		changed = append(changed, c.blockRow(rows, key, block))
		keys = append(keys, key)
		diffs[key] = changes(current, block)
	}
	if len(changed) == 0 {
		return nil, &entity.AppConfigurationError{Message: errSameAsCurrent.Error()}
	}
	// A held add-on is not checked as on, as a save of its block is: a rollback
	// undoes other settings too, and must not fail for it.
	next, err := c.overlay(stored)
	if err == nil {
		err = c.check(next)
	}
	if err != nil {
		return nil, &entity.AppConfigurationError{Message: err.Error()}
	}
	if _, ok := raw[adoptedKey]; ok || len(state) > 0 {
		changed = c.changedRow(changed, raw, adoptedKey, state)
	}
	if err := c.replace(ctx, rows, changed, rq.AdminID, reason); err != nil {
		return nil, err
	}
	if c.saved != nil {
		for _, key := range keys {
			c.saved(key, next)
		}
	}
	all, _ := json.Marshal(diffs) // JSON already
	return &entity.RollbackAppConfigurationResponse{Changes: all}, nil
}

// decodeHistory is each block of a version, decrypted, as stored reads the
// config in use.
func (c *controller) decodeHistory(val []byte) (map[string][]byte, error) {
	var blocks map[string]historyBlock
	if err := json.Unmarshal(val, &blocks); err != nil {
		return nil, err
	}
	rows := make([]model.AppConfiguration, 0, len(blocks))
	for key, b := range blocks {
		rows = append(rows, model.AppConfiguration{ConfigKey: key, Val: b.Val, Nonce: b.Nonce})
	}
	return c.decrypt(rows)
}

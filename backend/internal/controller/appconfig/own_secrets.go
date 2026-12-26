// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"context"
	"fmt"
	"slices"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

const (
	errNewServerSecret err = "AGENTRQ_AUTH_JWT_SECRET must be set to a value of your own before the server first starts: a blank one, or an example from a guide, does not count. " +
		"Make one with: openssl rand -hex 32"
	errSavedSecret err = "must be a value of your own: a blank one, or an example from a guide, does not count. Use Generate, or make one with: openssl rand -hex 32"
)

// ownSecrets are the settings, by block, that have to be the operator's own.
// A server that already runs with an example keeps it, and is told to replace
// it: refusing it would lock everybody out.
var ownSecrets = map[string][]string{"auth": {"apiJwtSecret", "mcpJwtSecret"}}

// notOwn are the ownSecrets of the block key that it has a value for that is
// not the operator's own. A mask is no such value.
func notOwn(key string, block map[string]any) []string {
	var out []string
	for _, field := range ownSecrets[key] {
		if v, ok := block[field]; ok && (v == nil || !security.UsableJWTSecret(fmt.Sprint(v))) {
			out = append(out, field)
		}
	}
	return out
}

// secretsToReplace are the stored blocks' secrets that are not the operator's
// own, by block.
func secretsToReplace(stored map[string][]byte) map[string][]string {
	out := map[string][]string{}
	for key := range ownSecrets {
		block, _ := decodeObject(stored[key])
		if fields := notOwn(key, block); len(fields) > 0 {
			out[key] = fields
		}
	}
	return out
}

// without are the fields that are not in others.
func without(fields, others []string) []string {
	var out []string
	for _, f := range fields {
		if !slices.Contains(others, f) {
			out = append(out, f)
		}
	}
	return out
}

// checkNewServer refuses to store the first config of a server that has
// nothing yet with an example for a secret: nobody holds anything signed with
// it, so nobody is locked out.
func (c *controller) checkNewServer(ctx context.Context) error {
	unused, err := c.repo.Unused(ctx)
	if err != nil {
		return fmt.Errorf("read config: %w", err)
	}
	if !unused {
		return nil
	}
	for key := range ownSecrets {
		block, err := c.yamlBlock(key)
		if err != nil {
			return err
		}
		if len(notOwn(key, block)) > 0 {
			return errNewServerSecret
		}
	}
	return nil
}

// fillUnsetSecrets takes yaml's secret where none is stored. No server ran on
// that: releases before v0.29.0 stored a blank one and then refused to start,
// and would go on refusing once the operator set it.
func fillUnsetSecrets(key string, block, yaml map[string]any) {
	for _, field := range ownSecrets[key] {
		if v, ok := block[field]; ok && (v == nil || v == "") && security.UsableJWTSecret(fmt.Sprint(yaml[field])) && yaml[field] != nil {
			block[field] = yaml[field]
		}
	}
}

// checkSentSecrets refuses a save of the block key that sets a secret to a
// value that is not the operator's own. One sent back masked, or left out,
// stays as it is stored, whatever that is.
func checkSentSecrets(key string, sent map[string]any) error {
	if fields := notOwn(key, sent); len(fields) > 0 {
		return &entity.AppConfigurationError{Message: fmt.Sprintf("%s.%s: %s", key, fields[0], errSavedSecret)}
	}
	return nil
}

// keepOwnSecrets leaves a secret in use as it is where a rollback would put
// one back that is not the operator's own.
func keepOwnSecrets(key string, block, current map[string]any) {
	for _, field := range notOwn(key, block) {
		if v, ok := current[field]; ok {
			block[field] = v
		}
	}
}

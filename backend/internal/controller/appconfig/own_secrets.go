// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

const (
	errNewServerSecret err = "AGENTRQ_AUTH_JWT_SECRET must be set to a value of your own before the server first starts: a blank one, or an example from a guide, does not count. " +
		"Make one with: openssl rand -hex 32"
	errNewServerKey err = "AGENTRQ_SECRETS_ENCRYPTION_KEY must be set to a key of your own before the server first starts: a blank one, or an example from a guide, does not count. " +
		"Make one with: openssl rand -hex 16, and keep it: without it nothing the server stores can be read"
	errSavedSecret err = "must be a value of your own: a blank one, or an example from a guide, does not count. Use Generate, or make one with: openssl rand -hex 32"
)

// ownSecrets are the settings, by block, that have to be the operator's own.
// A new server is refused without; one that has run before makes new ones.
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

// checkNewServer refuses to store the first config of a server that has
// nothing yet with an example for a secret or for the encryption key: nobody
// holds anything signed or encrypted with it, so nobody is locked out.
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
	if security.IsPublishedKey(c.key) {
		return errNewServerKey
	}
	return nil
}

// fillUnsetSecrets takes yaml's secret where none is stored, rather than a
// random one: releases before v0.29.0 stored a blank one and then refused to
// start, and the operator may have set it since.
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

// renewSecrets puts a random secret in blocks wherever one is not the
// operator's own, and names the settings it did. Load stores them under the
// lock every instance takes, so all that start from then on run with the first
// one's; one still running keeps the former until it restarts.
func renewSecrets(blocks map[string]map[string]any) []string {
	var renewed []string
	for _, key := range slices.Sorted(maps.Keys(ownSecrets)) {
		for _, field := range notOwn(key, blocks[key]) {
			random := make([]byte, 48) // as Generate on the config page
			rand.Read(random)          // never fails
			blocks[key][field] = base64.RawURLEncoding.EncodeToString(random)
			renewed = append(renewed, key+"."+field)
		}
	}
	return renewed
}

// afterRenewal is who has to do what once a secret is a new one.
var afterRenewal = map[string]string{
	"auth.apiJwtSecret": "Everybody signs in again. ",
	"auth.mcpJwtSecret": "The agents of a machine start again by themselves once it connects. Start any other agent again, and connect every MCP client again. ",
}

func logRenewed(ctx context.Context, settings []string) {
	var after string
	for _, s := range settings {
		after += afterRenewal[s]
	}
	audit.SuccessFromContext(ctx, audit.AdminConfigSecretRotate).Strs("settings", settings).
		Msg("config: the server made and stored a new " + strings.Join(settings, " and ") + ", as a blank secret, or an example from a guide, does not count as one of your own. " +
			"Restart every other instance that is still running. " + after +
			"See https://github.com/agentrq/agentrq/blob/main/docs/SETUP_PRODUCTION.md#replace-a-secret")
}

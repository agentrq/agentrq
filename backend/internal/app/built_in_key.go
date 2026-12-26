// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import "github.com/agentrq/agentrq/backend/internal/service/security"

// orBuiltInKey gives a server that set no key, or an empty one, the built-in
// one it has run with. A new server is refused with it, by appconfig.
func orBuiltInKey(cfg *Config) {
	if cfg.Auth.SecretsEncryptionKey == "" {
		cfg.Auth.SecretsEncryptionKey = security.BuiltInKey
	}
}

// ownKeySet is whether the env or yaml gave a key other than the built-in one.
func ownKeySet(cfg Config) bool {
	return cfg.Auth.SecretsEncryptionKey != security.BuiltInKey
}

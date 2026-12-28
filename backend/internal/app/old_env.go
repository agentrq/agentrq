// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// warnOldEnv tells an operator who still sets a renamed env var its new name.
// The encryption key's old one is taken without a word.
func warnOldEnv() {
	for _, r := range config.OldEnvInUse() {
		if r.New == config.SecretsKeyEnv {
			continue
		}
		zlog.Warn().Msg(r.Old + " was renamed to " + r.New + ": set the same value under the new name and remove the old one. The old name still works")
	}
}

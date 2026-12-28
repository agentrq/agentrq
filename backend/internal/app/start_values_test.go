// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"strings"
	"testing"
)

// A value the server would not start with is not stored: once it was, it would
// win over the env var, and mending that would change nothing.
func TestARefusedEnvValueIsNotStored(t *testing.T) {
	for _, tc := range []struct{ env, bad, mended, setting string }{
		{"AGENTRQ_APP_DRAIN_DELAY", "-1s", "5s", "app.drainDelay"},
		{"AGENTRQ_MEMORY_MAX_FILE_SIZE", "-1", "100", "memory.maxFileSize"},
		{"AGENTRQ_SKILLS_MAX_FILES", "-1", "10", "skills.maxFiles"},
		{"AGENTRQ_PANO_MAX_TTL_DAYS", "-1", "30", "pano.maxTtlDays"},
		{"AGENTRQ_MACHINES_MAX_SESSIONS", "-1", "2", "machines.maxSessions"},
		{"AGENTRQ_ACCOUNT_MAX_EXPORTS_PER_DAY", "-1", "1", "account.maxExportsPerDay"},
		{"AGENTRQ_HOOKS_DELIVERY_RETENTION", "soon", "7d", "hooks."},
		{"AGENTRQ_TRUSTED_PROXIES", "nonsense", "10.0.0.2", "network.trustedProxies"},
		{"AGENTRQ_SENTRY_ENABLED", "true", "false", "sentry."},
		{"AGENTRQ_SKILLS_STORAGE", "floppy", "local", "skills storage"},
		{"AGENTRQ_APP_ATTACHMENT_RETENTION", "soon", "7d", ""},
	} {
		t.Run(tc.env, func(t *testing.T) {
			for name, useDB := range configDatabases(t) {
				t.Run(name, func(t *testing.T) {
					setConfigEnv(t)
					useDB(t)
					t.Setenv(tc.env, tc.bad)
					if _, err := Load(bundledConfig(t)); err == nil || !strings.Contains(err.Error(), tc.setting) {
						t.Fatalf("Load with %s=%s: %v", tc.env, tc.bad, err)
					}
					t.Setenv(tc.env, tc.mended)
					cfg, err := Load(bundledConfig(t))
					if err != nil {
						t.Fatalf("mended: %v", err)
					}
					if err := checkConfig(cfg.ConfigSvc); err != nil {
						t.Errorf("mended, the stored config still refuses: %v", err)
					}
				})
			}
		})
	}
}

// What only an admin's save refuses is stored as before: the server starts with
// it, and the admin page is where it is mended.
func TestAValueTheServerStartsWithIsStored(t *testing.T) {
	for _, env := range []map[string]string{
		{"AGENTRQ_PROMETHEUS_ENABLED": "true", "AGENTRQ_PROMETHEUS_TOKEN": "short"},
		{"AGENTRQ_LICENSE_EDITION": "commercial", "AGENTRQ_LICENSE_KEY": "not-a-key"},
		{"AGENTRQ_SENTRY_FRONTEND_ENABLED": "true"},
	} {
		t.Run("", func(t *testing.T) {
			setConfigEnv(t)
			for k, v := range env {
				t.Setenv(k, v)
			}
			cfg, err := Load(bundledConfig(t))
			if err != nil {
				t.Fatalf("Load with %v: %v", env, err)
			}
			if err := checkConfig(cfg.ConfigSvc); err == nil {
				t.Errorf("%v: a save should still refuse it", env)
			}
		})
	}
}

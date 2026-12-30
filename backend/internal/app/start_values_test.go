// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"
	"strings"
	"testing"
)

// A value the server would not start with is not stored: once it was, it would
// win over the env var, and mending that would change nothing.
func TestARefusedEnvValueIsNotStored(t *testing.T) {
	ssl := map[string]string{"AGENTRQ_SSL_ENABLED": "true"}
	for i, tc := range []struct {
		env, bad, mended, setting string
		also                      map[string]string
	}{
		{"AGENTRQ_APP_DRAIN_DELAY", "-1s", "5s", "app.drainDelay", nil},
		{"AGENTRQ_MEMORY_MAX_FILE_SIZE", "-1", "100", "memory.maxFileSize", nil},
		{"AGENTRQ_SKILLS_MAX_FILES", "-1", "10", "skills.maxFiles", nil},
		{"AGENTRQ_PANO_MAX_TTL_DAYS", "-1", "30", "pano.maxTtlDays", nil},
		{"AGENTRQ_MACHINES_MAX_SESSIONS", "-1", "2", "machines.maxSessions", nil},
		{"AGENTRQ_ACCOUNT_MAX_EXPORTS_PER_DAY", "-1", "1", "account.maxExportsPerDay", nil},
		{"AGENTRQ_ACCOUNT_MAX_IMPORTS_PER_DAY", "-1", "1", "account.maxImportsPerDay", nil},
		{"AGENTRQ_STORAGE_ATTACHMENT_MAX_MB", "17", "16", "storage.attachmentMaxMb", nil},
		{"AGENTRQ_ACCOUNT_IMPORT_MAX_MB", "257", "64", "account.importMaxMb", nil},
		{"AGENTRQ_ACCOUNT_IMPORT_FILE_HOSTS", "*.example.com", "files.example.com", "account.importFileHosts", nil},
		{"AGENTRQ_ACCOUNT_IMPORT_MAX_FILES", "100001", "100", "account.importMaxFiles", nil},
		{"AGENTRQ_ACCOUNT_IMPORT_FILES_MAX_MB", "-1", "100", "account.importFilesMaxMb", nil},
		{"AGENTRQ_HOOKS_DELIVERY_RETENTION", "soon", "7d", "hooks.", nil},
		{"AGENTRQ_TRUSTED_PROXIES", "nonsense", "10.0.0.2", "network.trustedProxies", nil},
		{"AGENTRQ_SENTRY_ENABLED", "true", "false", "sentry.", nil},
		{"AGENTRQ_SKILLS_STORAGE", "floppy", "local", "skills storage", nil},
		{"AGENTRQ_APP_ATTACHMENT_RETENTION", "soon", "7d", "retention", nil},
		{"AGENTRQ_DOMAIN", "", "example.com", "app.domain", ssl},
		{"AGENTRQ_DOMAIN", "nonsense value", "example.com", "is not a domain name", nil},
		{"AGENTRQ_DOMAIN", "http://bad host/%zz", "example.com", "is not a domain name", nil},
		{"AGENTRQ_AUTH_ALLOWED_REDIRECT_DOMAINS", "nonsense value", "app.example.com", "auth.allowedRedirectDomains", nil},
		{"PORT", "-1", "3000", "app.port", nil},
		{"PORT", "99999999", "3000", "app.port", nil},
	} {
		// Numbered by hand: the "#01" go test adds to a second name ends a SQLite
		// database's path there.
		t.Run(fmt.Sprintf("%d-%s", i, tc.env), func(t *testing.T) {
			for name, useDB := range configDatabases(t) {
				t.Run(name, func(t *testing.T) {
					setConfigEnv(t)
					useDB(t)
					for k, v := range tc.also {
						t.Setenv(k, v)
					}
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
	for _, tc := range []struct {
		setting string
		env     map[string]string
	}{
		{"prometheus.token", map[string]string{"AGENTRQ_PROMETHEUS_ENABLED": "true", "AGENTRQ_PROMETHEUS_TOKEN": "short"}},
		{"license.key", map[string]string{"AGENTRQ_LICENSE_EDITION": "commercial", "AGENTRQ_LICENSE_KEY": "not-a-key"}},
		{"sentryFrontend.", map[string]string{"AGENTRQ_SENTRY_FRONTEND_ENABLED": "true"}},
	} {
		t.Run(tc.setting, func(t *testing.T) {
			for name, useDB := range configDatabases(t) {
				t.Run(name, func(t *testing.T) {
					setConfigEnv(t)
					useDB(t)
					for k, v := range tc.env {
						t.Setenv(k, v)
					}
					cfg, err := Load(bundledConfig(t))
					if err != nil {
						t.Fatalf("Load: %v", err)
					}
					if err := checkConfig(cfg.ConfigSvc); err == nil || !strings.Contains(err.Error(), tc.setting) {
						t.Errorf("a save should still refuse it: %v", err)
					}
				})
			}
		})
	}
}

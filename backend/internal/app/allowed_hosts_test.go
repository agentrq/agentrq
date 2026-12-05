// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"slices"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// The env var reaches app.allowedHosts through the real base.yaml.
func TestAllowedHostsFromEnv(t *testing.T) {
	for _, tt := range []struct {
		env  string
		want []string
	}{
		{"", nil},
		{"192.168.1.5, *.example.com", []string{"192.168.1.5", "*.example.com"}},
	} {
		t.Run(tt.env, func(t *testing.T) {
			t.Setenv("ENV", "development")
			t.Setenv("AGENTRQ_APP_ALLOWED_HOSTS", tt.env)
			t.Chdir("../../cmd/server")
			svc, err := config.New()
			if err != nil {
				t.Fatal(err)
			}
			var cfg Config
			if err := svc.Populate("app", &cfg.App); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(cfg.App.AllowedHosts, tt.want) {
				t.Errorf("AGENTRQ_APP_ALLOWED_HOSTS=%q gave %q, want %q", tt.env, cfg.App.AllowedHosts, tt.want)
			}
		})
	}
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// The env vars reach app.termsUrl and app.privacyUrl through the real
// base.yaml, and unset they are empty.
func TestLegalLinksFromEnv(t *testing.T) {
	for _, want := range [][2]string{{"", ""}, {"https://example.com/terms", "https://example.com/privacy"}} {
		t.Run(want[0], func(t *testing.T) {
			setConfigEnv(t)
			t.Setenv("AGENTRQ_APP_TERMS_URL", want[0])
			t.Setenv("AGENTRQ_APP_PRIVACY_URL", want[1])
			var cfg Config
			if err := bundledConfig(t).Populate("app", &cfg.App); err != nil {
				t.Fatal(err)
			}
			if got := [2]string{cfg.App.TermsURL, cfg.App.PrivacyURL}; got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

// An address the sign-in page could not link to is refused at a save, and at a
// start.
func TestCheckLegalLinks(t *testing.T) {
	setConfigEnv(t)
	base := bundledConfig(t)
	for _, tt := range []struct{ block, want string }{
		{`{"termsUrl":"https://example.com/terms","privacyUrl":"https://example.com/privacy#top"}`, ""},
		{`{"termsUrl":"","privacyUrl":""}`, ""},
		{`{"termsUrl":"http://example.com/terms"}`, "app.termsUrl: "},
		{`{"termsUrl":"javascript:alert(1)"}`, "app.termsUrl: "},
		{`{"termsUrl":"https:///terms"}`, "app.termsUrl: "},
		{`{"termsUrl":"example.com/terms"}`, "app.termsUrl: "},
		{`{"termsUrl":"https://example.com/%zz"}`, "app.termsUrl: "},
		{`{"privacyUrl":"http://example.com/privacy"}`, "app.privacyUrl: "},
	} {
		svc, err := config.Overlay(base, map[string][]byte{"app": []byte(tt.block)})
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadConfig(svc)
		if err != nil {
			t.Fatal(err)
		}
		errs := map[string]error{"save": checkConfig(svc)}
		if tt.want != "" {
			_, errs["start"] = New(cfg)
		}
		for when, err := range errs {
			if (err == nil) != (tt.want == "") || (err != nil && !strings.HasPrefix(err.Error(), tt.want)) {
				t.Errorf("%s at a %s: %v, want %q", tt.block, when, err, tt.want)
			}
		}
	}
}

// A mistyped env var is refused before it is stored: the stored config wins
// over env vars, so mending the variable would not start the server again.
func TestABadLegalLinkIsNotStored(t *testing.T) {
	for name, useDB := range configDatabases(t) {
		t.Run(name, func(t *testing.T) {
			setConfigEnv(t)
			useDB(t)
			t.Setenv("AGENTRQ_APP_TERMS_URL", "example.com/terms")
			if _, err := Load(bundledConfig(t)); err == nil || !strings.HasPrefix(err.Error(), "app.termsUrl: ") {
				t.Errorf("Load with a bad address: %v", err)
			}
			const mended = "https://example.com/terms"
			t.Setenv("AGENTRQ_APP_TERMS_URL", mended)
			cfg, err := Load(bundledConfig(t))
			if err != nil || cfg.App.TermsURL != mended {
				t.Errorf("mended: %q, %v", cfg.App.TermsURL, err)
			}
		})
	}
}

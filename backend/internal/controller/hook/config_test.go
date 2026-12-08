// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hook

import (
	"strings"
	"testing"
	"time"
)

func TestSettingsDefaultsForZeroValues(t *testing.T) {
	s, err := Config{}.Settings()
	if err != nil {
		t.Fatal(err)
	}
	want := Settings{DeliveryRetention: 7 * 24 * time.Hour, MaxPayloadSize: 65536}
	if s != want {
		t.Errorf("settings = %+v, want %+v", s, want)
	}
}

func TestSettingsReadsEveryField(t *testing.T) {
	s, err := Config{AllowUserHooks: true, DeliveryRetention: "36h", MaxPayloadSize: 1024}.Settings()
	if err != nil {
		t.Fatal(err)
	}
	want := Settings{AllowUserHooks: true, DeliveryRetention: 36 * time.Hour, MaxPayloadSize: 1024}
	if s != want {
		t.Errorf("settings = %+v, want %+v", s, want)
	}
}

func TestSettingsReadsTheCatalog(t *testing.T) {
	for _, c := range []Config{
		{CatalogEnabled: true, CatalogURL: "https://raw.githubusercontent.com/agentrq/mesher-hooks/main/mesher-hooks.json"},
		{CatalogEnabled: true, CatalogURL: "https://hooks.example.com/i.json", CatalogReleaseURL: "https://dl.example.com/releases"},
	} {
		s, err := c.Settings()
		if err != nil || s.CatalogURL != c.CatalogURL || s.CatalogReleaseURL != c.CatalogReleaseURL {
			t.Errorf("Settings(%+v) = %+v, %v", c, s, err)
		}
	}
	// Off, the URLs are neither checked nor used.
	if s, err := (Config{CatalogURL: "nonsense"}).Settings(); err != nil || s.CatalogURL != "" {
		t.Errorf("a catalog turned off = %+v, %v", s, err)
	}
}

func TestSettingsAcceptsTheBounds(t *testing.T) {
	for _, c := range []Config{
		{DeliveryRetention: "1d", MaxPayloadSize: MinPayloadSize},
		{DeliveryRetention: "24h", MaxPayloadSize: MaxRequestBodySize},
	} {
		if _, err := c.Settings(); err != nil {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

func TestSettingsRefusesBadValues(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  Config
		want string
	}{
		{"retention not a duration", Config{DeliveryRetention: "week"}, "hooks.deliveryRetention"},
		{"retention under a day", Config{DeliveryRetention: "23h"}, "at least 1d"},
		{"payload under the minimum", Config{MaxPayloadSize: MinPayloadSize - 1}, "hooks.maxPayloadSize"},
		{"payload over the request cap", Config{MaxPayloadSize: MaxRequestBodySize + 1}, "hooks.maxPayloadSize"},
		{"negative payload", Config{MaxPayloadSize: -1}, "hooks.maxPayloadSize"},
		{"no catalog URL", Config{CatalogEnabled: true}, "hooks.catalogURL"},
		{"catalog not a URL", Config{CatalogEnabled: true, CatalogURL: "mesher-hooks.json"}, "hooks.catalogURL"},
		{"releases not a URL", Config{CatalogEnabled: true, CatalogURL: "https://hooks.example.com/i.json", CatalogReleaseURL: "ftp://x"}, "hooks.catalogReleaseURL"},
		{"no releases for another host", Config{CatalogEnabled: true, CatalogURL: "https://hooks.example.com/i.json"}, "hooks.catalogReleaseURL: needed"},
		{"no repository in the path", Config{CatalogEnabled: true, CatalogURL: "https://raw.githubusercontent.com/agentrq/i.json"}, "hooks.catalogReleaseURL: needed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.cfg.Settings()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one naming %q", err, tc.want)
			}
		})
	}
}

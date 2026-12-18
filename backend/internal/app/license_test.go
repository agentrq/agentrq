// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/license"
)

func TestLicenseSavedTakesTheLicenseBlockAtOnce(t *testing.T) {
	setConfigEnv(t)
	base := bundledConfig(t)
	ctx := context.Background()
	lic := license.New(license.Config{}, license.Names("https://a.example"), nil)

	next, _ := config.Overlay(base, map[string][]byte{"license": []byte(`{"edition":"agplv3","key":"k"}`)})
	licenseSaved(lic, "smtp", next)
	if lic.State(ctx).Edition != license.Unset {
		t.Fatal("another block changed the license")
	}
	licenseSaved(nil, "license", next) // no license yet: nothing to tell
	licenseSaved(lic, "license", next)
	if st := lic.State(ctx); st.Edition != license.AGPL || lic.Key(ctx) != "k" {
		t.Fatalf("after the save: %+v", st)
	}
}

func TestAddOnsGetTheServersLicenseKey(t *testing.T) {
	if licenseKey(nil) != "" || licenseEdition(nil) != "" {
		t.Fatal("a key or edition without a license")
	}
	s := &addOnServices{storageDir: t.TempDir()}
	s.cfg.LicenseSvc = license.New(license.Config{Edition: license.Commercial, Key: " jwt "}, nil, nil)
	h, err := s.host(addon.AddOn{Name: "notes"})
	if err != nil || h.LicenseKey != "jwt" || h.LicenseEdition != "commercial" {
		t.Fatalf("key %q, edition %q, %v", h.LicenseKey, h.LicenseEdition, err)
	}
}

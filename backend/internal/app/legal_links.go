// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"
	"net/url"
)

// checkLegalLinks refuses an address of the terms or the privacy policy that
// the sign-in page could not link to.
func checkLegalLinks(cfg Config) error {
	for _, l := range []struct{ name, address string }{
		{"app.termsUrl", cfg.App.TermsURL},
		{"app.privacyUrl", cfg.App.PrivacyURL},
	} {
		if l.address == "" {
			continue
		}
		if u, err := url.Parse(l.address); err != nil || u.Scheme != "https" || u.Host == "" {
			return fmt.Errorf("%s: %q is not an https address like https://example.com/terms", l.name, l.address)
		}
	}
	return nil
}

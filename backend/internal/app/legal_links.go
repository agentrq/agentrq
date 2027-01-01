// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"
	"net/url"
)

// checkLegalLinks refuses an address of the terms, the privacy policy or the
// place to sign up instead that the sign-in page could not link to.
func checkLegalLinks(cfg Config) error {
	for _, l := range []struct{ name, address string }{
		{"app.termsUrl", cfg.App.TermsURL},
		{"app.privacyUrl", cfg.App.PrivacyURL},
		{"account.signUpUrl", cfg.Account.SignUpURL},
	} {
		if l.address == "" {
			continue
		}
		if u, err := url.Parse(l.address); err != nil || u.Scheme != "https" || u.Host == "" {
			return fmt.Errorf("%s: %q is not an https address like https://example.com", l.name, l.address)
		}
	}
	return nil
}

// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/license"
)

// GET /api/v1/version names the build as the log's service.version does: the
// agentrq-pro release only while licensed, and the commit only when there is
// one. Signed out, it is a 401.
func TestTheAppTellsItsVersion(t *testing.T) {
	pro, commit := config.ProVersion, config.Commit
	t.Cleanup(func() { config.ProVersion, config.Commit = pro, commit })
	for _, tc := range []struct {
		name, pro, commit string
		edition           license.Edition
		want              string
	}{
		{"agentrq-pro", "v0.3.5", "1a2b3c4d5e6f", license.Commercial, "v0.3.5-" + config.Release() + "-1a2b3c4"},
		{"agentrq-pro with no commit", "v0.3.5", "", license.Commercial, "v0.3.5-" + config.Release()},
		{"agentrq-pro with no license", "v0.3.5", "1a2b3c4d5e6f", license.AGPL, "v" + config.Release() + "-1a2b3c4"},
		{"agentrq", "", "1a2b3c4d5e6f", license.AGPL, "v" + config.Release() + "-1a2b3c4"},
		{"agentrq with no commit", "", "", license.AGPL, "v" + config.Release()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config.ProVersion, config.Commit = tc.pro, tc.commit
			a := newTestApp(t, keepingAccounts(t), signingIn(t), func(c *Config) {
				c.LicenseSvc = license.New(license.Config{Edition: tc.edition}, nil, nil)
				if tc.edition.Licensed() {
					c.LicenseSvc = limitedLicense{c.LicenseSvc, &atomic.Int64{}}
				}
			})
			if code, body := signedInGet(t, a, "/api/v1/version"); code != http.StatusOK || body != `{"version":"`+tc.want+`"}` {
				t.Errorf("answered %d %s, want %s", code, body, tc.want)
			}
			rec := httptest.NewRecorder()
			a.server.(http.Handler).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://localhost/api/v1/version", nil))
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("signed out: answered %d %s", rec.Code, rec.Body)
			}
		})
	}
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Why an issuer cannot be used. Each reads as the end of a sentence that
// starts with the issuer.
const (
	ErrIssuerURL       err = "must be an https URL (http only for localhost)"
	ErrIssuerUnread    err = "could not be read"
	ErrIssuerMismatch  err = "names another issuer"
	ErrIssuerEndpoints err = "names no usable sign-in, token and userinfo endpoints"
)

// _discoveryLimit caps the document read from an issuer.
const _discoveryLimit = 1 << 20

// OIDCEndpoints are where an issuer signs people in.
type OIDCEndpoints struct {
	AuthURL     string `json:"authorization_endpoint"`
	TokenURL    string `json:"token_endpoint"`
	UserInfoURL string `json:"userinfo_endpoint"`
}

// DiscoverOIDC reads issuer's OpenID Connect discovery document with client.
func DiscoverOIDC(ctx context.Context, client *http.Client, issuer string) (OIDCEndpoints, error) {
	u, err := url.Parse(issuer)
	if !secureURL(issuer) || err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return OIDCEndpoints{}, fmt.Errorf("the issuer %w", ErrIssuerURL)
	}
	// url.Parse took it above, so a request for it is always made.
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(issuer, "/")+"/.well-known/openid-configuration", nil)
	resp, err := providerClient(client).Do(req)
	if err != nil {
		return OIDCEndpoints{}, fmt.Errorf("the issuer's discovery document %w: %w", ErrIssuerUnread, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return OIDCEndpoints{}, fmt.Errorf("the issuer's discovery document %w: status %d", ErrIssuerUnread, resp.StatusCode)
	}
	var doc struct {
		Issuer string `json:"issuer"`
		OIDCEndpoints
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, _discoveryLimit)).Decode(&doc); err != nil {
		return OIDCEndpoints{}, fmt.Errorf("the issuer's discovery document %w: %w", ErrIssuerUnread, err)
	}
	if strings.TrimSuffix(doc.Issuer, "/") != strings.TrimSuffix(issuer, "/") {
		return OIDCEndpoints{}, fmt.Errorf("the issuer's discovery document %w: %q", ErrIssuerMismatch, doc.Issuer)
	}
	if !secureURL(doc.AuthURL) || !secureURL(doc.TokenURL) || !secureURL(doc.UserInfoURL) {
		return OIDCEndpoints{}, fmt.Errorf("the issuer's discovery document %w", ErrIssuerEndpoints)
	}
	return doc.OIDCEndpoints, nil
}

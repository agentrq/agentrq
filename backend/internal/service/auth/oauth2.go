// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"

	"golang.org/x/oauth2"
)

// OAuth2Provider is an OAuth2 server whose userinfo endpoint answers with the
// OpenID Connect claims: the one the admins sign in with.
type OAuth2Provider struct {
	// ID names the provider in this server's errors.
	ID           string
	ClientID     string
	ClientSecret string
	AuthURL      string
	TokenURL     string
	UserInfoURL  string
	Scopes       []string
}

// secureURL is an https URL, or an http one on the loopback interface, where
// a provider under test runs. Codes and tokens cross these.
func secureURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

type oauth2Service struct {
	id          string
	config      *oauth2.Config
	userInfoURL string
}

// NewOAuth2 signs in with p, whose addresses DiscoverOIDC checked.
func NewOAuth2(p OAuth2Provider, redirectURL string) Service {
	return &oauth2Service{
		id:          p.ID,
		userInfoURL: p.UserInfoURL,
		config: &oauth2.Config{
			ClientID:     p.ClientID,
			ClientSecret: p.ClientSecret,
			RedirectURL:  redirectURL,
			Scopes:       p.Scopes,
			Endpoint:     oauth2.Endpoint{AuthURL: p.AuthURL, TokenURL: p.TokenURL},
		},
	}
}

func (s *oauth2Service) GetAuthURL(state, callbackURL string) string {
	return s.config.AuthCodeURL(state, backTo(callbackURL)...)
}

func (s *oauth2Service) Exchange(ctx context.Context, code, callbackURL string) (*User, error) {
	ctx = providerContext(ctx)
	token, err := s.config.Exchange(ctx, code, backTo(callbackURL)...)
	if err != nil {
		return nil, fmt.Errorf("%s oauth exchange: %w", s.id, providerError(err))
	}
	resp, err := s.config.Client(ctx, token).Get(s.userInfoURL)
	if err != nil {
		return nil, fmt.Errorf("%s get userinfo: %w", s.id, providerError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s userinfo status: %d", s.id, resp.StatusCode)
	}

	var info struct {
		Email         string `json:"email"`
		EmailVerified any    `json:"email_verified"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, fmt.Errorf("%s decode userinfo: %w", s.id, providerError(err))
	}
	// Admins are matched by email: only an address the provider says it has
	// verified signs anyone in. Some send the claim as a string.
	if info.Email == "" || (info.EmailVerified != true && info.EmailVerified != "true") {
		return nil, ErrEmailNotVerified
	}
	return &User{Email: info.Email}, nil
}

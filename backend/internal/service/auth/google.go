// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

type googleService struct {
	config *oauth2.Config
}

func NewGoogle(clientID, clientSecret, redirectURL string) Service {
	return &googleService{
		config: &oauth2.Config{
			ClientID:     clientID,
			ClientSecret: clientSecret,
			RedirectURL:  redirectURL,
			Scopes: []string{
				"https://www.googleapis.com/auth/userinfo.email",
				"https://www.googleapis.com/auth/userinfo.profile",
			},
			Endpoint: google.Endpoint,
		},
	}
}

func (s *googleService) GetAuthURL(state, callbackURL string) string {
	return s.config.AuthCodeURL(state, append(backTo(callbackURL), oauth2.AccessTypeOffline)...)
}

func (s *googleService) Exchange(ctx context.Context, code, callbackURL string) (*User, error) {
	ctx = providerContext(ctx)
	token, err := s.config.Exchange(ctx, code, backTo(callbackURL)...)
	if err != nil {
		return nil, fmt.Errorf("google oauth exchange: %w", providerError(err))
	}

	client := s.config.Client(ctx, token)
	resp, err := client.Get("https://www.googleapis.com/oauth2/v2/userinfo")
	if err != nil {
		return nil, fmt.Errorf("google get userinfo: %w", providerError(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("google userinfo status: %d", resp.StatusCode)
	}

	var info struct {
		User
		VerifiedEmail bool `json:"verified_email"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, fmt.Errorf("google decode userinfo: %w", providerError(err))
	}
	// Accounts are matched by email: an address Google has not verified
	// must not sign anyone in.
	if !info.VerifiedEmail {
		return nil, ErrEmailNotVerified
	}

	return &info.User, nil
}

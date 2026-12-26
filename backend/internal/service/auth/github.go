// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/github"
)

type githubService struct {
	config *oauth2.Config
}

// NewGitHub creates a GitHub OAuth service implementing the same Service interface.
func NewGitHub(clientID, clientSecret, redirectURL string) Service {
	return &githubService{
		config: &oauth2.Config{
			ClientID:     clientID,
			ClientSecret: clientSecret,
			RedirectURL:  redirectURL,
			Scopes:       []string{"user:email", "read:user"},
			Endpoint:     github.Endpoint,
		},
	}
}

func (s *githubService) GetAuthURL(state, callbackURL string) string {
	return s.config.AuthCodeURL(state, backTo(callbackURL)...)
}

func (s *githubService) Exchange(ctx context.Context, code, callbackURL string) (*User, error) {
	ctx = providerContext(ctx)
	token, err := s.config.Exchange(ctx, code, backTo(callbackURL)...)
	if err != nil {
		return nil, fmt.Errorf("github oauth exchange: %w", providerError(err))
	}

	client := s.config.Client(ctx, token)

	user, err := s.fetchUser(client)
	if err != nil {
		return nil, err
	}

	email, err := s.fetchVerifiedEmail(client, user.Email)
	if err != nil {
		return nil, err
	}
	user.Email = email

	return user, nil
}

func (s *githubService) fetchUser(client *http.Client) (*User, error) {
	resp, err := client.Get("https://api.github.com/user")
	if err != nil {
		return nil, fmt.Errorf("github get user: %w", providerError(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github user status: %d", resp.StatusCode)
	}

	var gh struct {
		ID        int64  `json:"id"`
		Login     string `json:"login"`
		Name      string `json:"name"`
		Email     string `json:"email"`
		AvatarURL string `json:"avatar_url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&gh); err != nil {
		return nil, fmt.Errorf("github decode user: %w", providerError(err))
	}

	name := gh.Name
	if name == "" {
		name = gh.Login
	}

	return &User{
		ID:      fmt.Sprintf("github:%d", gh.ID),
		Email:   gh.Email,
		Name:    name,
		Picture: gh.AvatarURL,
	}, nil
}

// fetchVerifiedEmail returns a verified address from the account's email
// list: the profile's own address if it is one, then the verified primary,
// then any verified one. Accounts are matched by email, so an address GitHub
// has not verified must never be taken, not even from the profile.
func (s *githubService) fetchVerifiedEmail(client *http.Client, profileEmail string) (string, error) {
	resp, err := client.Get("https://api.github.com/user/emails")
	if err != nil {
		return "", fmt.Errorf("github get emails: %w", providerError(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("github emails status: %d", resp.StatusCode)
	}

	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&emails); err != nil {
		return "", fmt.Errorf("github decode emails: %w", providerError(err))
	}

	var primary, first string
	for _, e := range emails {
		if !e.Verified {
			continue
		}
		if profileEmail != "" && strings.EqualFold(e.Email, profileEmail) {
			return e.Email, nil
		}
		if e.Primary && primary == "" {
			primary = e.Email
		}
		if first == "" {
			first = e.Email
		}
	}
	if primary != "" {
		return primary, nil
	}
	if first != "" {
		return first, nil
	}

	return "", ErrEmailNotVerified
}

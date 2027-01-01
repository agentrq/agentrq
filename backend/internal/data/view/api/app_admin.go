// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import "time"

type (
	// AdminSession answers GET /admin/v1/session: who is signed in.
	AdminSession struct {
		ID string `json:"id"`
		// Role is sys_superadmin or sys_admin.
		Role string `json:"role"`
		// AddOns are those that are on, whose admin pages the web app shows.
		AddOns []string `json:"addons,omitempty"`
	}

	AppAdmin struct {
		ID             string     `json:"id"`
		Email          string     `json:"email"`
		LastSignedInAt *time.Time `json:"lastSignedInAt"`
		CreatedAt      time.Time  `json:"createdAt"`
		DeletedAt      *time.Time `json:"deletedAt"`
	}

	ListAppAdminsResponse struct {
		Admins []AppAdmin `json:"admins"`
	}

	CreateAppAdminRequest struct {
		Email string `json:"email"`
	}

	// AdminOIDC is the admins' provider, for the admin pages: its client
	// secret is never sent, only whether one is set.
	AdminOIDC struct {
		Enabled         bool   `json:"enabled"`
		Name            string `json:"name"`
		Issuer          string `json:"issuer"`
		ClientID        string `json:"clientId"`
		HasClientSecret bool   `json:"hasClientSecret"`
		Scopes          string `json:"scopes"`
		Icon            string `json:"icon"`
		// CallbackURLs are the addresses to register at the provider.
		CallbackURLs []string `json:"callbackUrls"`
	}

	UpdateAdminOIDCRequest struct {
		Enabled      bool   `json:"enabled"`
		Name         string `json:"name"`
		Issuer       string `json:"issuer"`
		ClientID     string `json:"clientId"`
		ClientSecret string `json:"clientSecret"`
		Scopes       string `json:"scopes"`
		Icon         string `json:"icon"`
	}

	// AdminAuthConfig answers GET /auth/admin/config, which needs no session.
	AdminAuthConfig struct {
		// OIDC is null while sign-in with it is off.
		OIDC *AdminOIDCButton `json:"oidc"`
		// Closed is set only while the server has no usable root access token.
		Closed bool `json:"closed,omitempty"`
	}

	AdminOIDCButton struct {
		Name string `json:"name"`
		Icon string `json:"icon"`
	}
)

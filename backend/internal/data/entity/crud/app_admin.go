// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "time"

// SuperAdminID is the superadmin's id: the operator who signs in with the
// root access token, and has no row among the admins. Generated ids are far
// above it.
const SuperAdminID int64 = 1

type (
	// AppAdmin is a person who may sign in to the admin pages with OIDC.
	AppAdmin struct {
		ID int64
		// Email starts with deleted_<base62 id>_ once the admin is deleted.
		Email          string
		LastSignedInAt *time.Time
		CreatedAt      time.Time
		DeletedAt      *time.Time
	}

	CreateAppAdminRequest struct {
		Email string
	}

	DeleteAppAdminRequest struct {
		ID int64
	}

	// AdminOIDC is the provider admins sign in with, without its secret.
	AdminOIDC struct {
		Enabled         bool
		Name            string
		Issuer          string
		ClientID        string
		HasClientSecret bool
		Scopes          string
		// Icon is a PNG data URL, "" for none.
		Icon string
	}

	// UpdateAdminOIDCRequest replaces the provider.
	UpdateAdminOIDCRequest struct {
		Enabled  bool
		Name     string
		Issuer   string
		ClientID string
		// ClientSecret "" keeps the stored one.
		ClientSecret string
		// Scopes "" is the default ones.
		Scopes string
		// Icon is an image data URL: the stored one, or one to replace it
		// with; "" removes it.
		Icon string
	}

	// AdminSession is a signed-in admin: its id, and the provider's SignInID
	// it came in under, 0 for the superadmin.
	AdminSession struct {
		ID       int64
		SignInID int64
	}

	// AdminSignInRequest finishes a sign-in the provider sent back with code.
	// CallbackURL is where it was asked to, "" for the server's own.
	AdminSignInRequest struct {
		Code        string
		CallbackURL string
	}
)

// AppAdminError is a change to the admins or their provider that is refused,
// with a message for the superadmin.
type AppAdminError struct {
	Message string
	// Conflict is an email another active admin has.
	Conflict bool
}

func (e *AppAdminError) Error() string { return e.Message }

// Why an admin's sign-in is refused.
const (
	ErrAdminOIDCOff         err = "admin sign-in with OIDC is off"
	ErrAdminNotAllowed      err = "not an active admin"
	ErrAdminEmailUnverified err = "the provider has no verified email address for the account"
)

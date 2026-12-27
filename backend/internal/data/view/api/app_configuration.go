// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"time"
)

type (
	// AppConfiguration is one block of the server's config: Value is its
	// settings, as a JSON object.
	AppConfiguration struct {
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value"`
		// Revision names the block as it is stored: a save sends it back.
		Revision string `json:"revision,omitempty"`
		// SecretsRenewed names the secrets the server made anew at its start, as
		// they were blank or an example from a guide; never their values.
		SecretsRenewed []string `json:"secretsRenewed,omitempty"`
		// UnusedAccounts is how many accounts besides root are kept and
		// cannot sign in, on the auth block; absent for none.
		UnusedAccounts int64 `json:"unusedAccounts,omitempty"`
		// PublishedEncryptionKey, on the auth block, is a server that encrypts
		// with the built-in key or a guide's example.
		PublishedEncryptionKey bool `json:"publishedEncryptionKey,omitempty"`
		// Env is the block's settings set in env vars, which a save can't
		// change; absent for most blocks.
		Env map[string]any `json:"env,omitempty"`
		// AppURL is the web app's address with the config as stored, on the
		// blocks that decide it: app and regions.
		AppURL string `json:"appUrl,omitempty"`
		// SignInURLs are the web app's addresses a sign-in finishes at,
		// appUrl's first, on the blocks that carry appUrl: a sign-in
		// provider is given a callback URL at each.
		SignInURLs []string `json:"signInUrls,omitempty"`
		// DefaultBaseURL is the address app.baseUrl left at its default
		// takes: the region's own, on the app block of a server in a region,
		// whose baseUrl is then sent empty.
		DefaultBaseURL string `json:"defaultBaseUrl,omitempty"`
		// WaitsForRestart names the settings saved that this server does not
		// use until it restarts, by dotted path within the block, such as
		// s3.bucket; never their values. Empty when it uses all of them. With
		// several servers on one database, each answers for itself.
		WaitsForRestart []string `json:"waitsForRestart,omitzero"`
		// AddOn is the add-on that reads the block; absent for the server's
		// own.
		AddOn *AppConfigurationAddOn `json:"addon,omitempty"`
	}

	// AppConfigurationAddOn is the add-on a block belongs to, and the license
	// it is under when it is not the server's.
	AppConfigurationAddOn struct {
		Name           string `json:"name"`
		License        string `json:"license,omitempty"`
		LicenseURL     string `json:"licenseUrl,omitempty"`
		LicenseEmail   string `json:"licenseEmail,omitempty"`
		LicenseSubject string `json:"licenseSubject,omitempty"`
		// LicenseField is the setting of the block that holds the add-on's own
		// license key, and ServerLicensed whether the server's license, as it
		// is now, covers the add-on, so that the page need not show it.
		LicenseField   string `json:"licenseField,omitempty"`
		ServerLicensed bool   `json:"serverLicensed,omitempty"`
		// EnabledEnv is the env var that turned the add-on on when the server
		// started, whatever the block's enabled says: no save changes it.
		EnabledEnv string `json:"enabledEnv,omitempty"`
		// OffReason is why the server runs without the add-on although it is
		// turned on.
		OffReason string `json:"offReason,omitempty"`
	}

	ListAppConfigurationsResponse struct {
		Configurations []AppConfiguration `json:"configurations"`
	}

	UpdateAppConfigurationRequest struct {
		Value json.RawMessage `json:"value"`
		// Revision, if set, refuses the save once the block has another.
		Revision string `json:"revision"`
		// Reason is why, in at most 255 characters; it may be left out.
		Reason string `json:"reason"`
	}

	// AppConfigurationHistory is a replaced version of the whole config.
	AppConfigurationHistory struct {
		Version      int64     `json:"version"`
		OverriddenAt time.Time `json:"overriddenAt"`
		OverriddenBy string    `json:"overriddenBy"`
		// OverrideReason is empty when none was given, and "[ROLLBACK]" alone
		// for a rollback without one.
		OverrideReason string `json:"overrideReason"`
	}

	ListAppConfigurationHistoriesResponse struct {
		CurrentVersion int64                     `json:"currentVersion"`
		Histories      []AppConfigurationHistory `json:"histories"`
	}

	RollbackAppConfigurationRequest struct {
		// Reason is why, in at most 244 characters; it may be left out.
		Reason string `json:"reason"`
	}
)

// UploadLoginIconResponse is the public link of an uploaded sign-in icon.
type UploadLoginIconResponse struct {
	URL string `json:"url"`
}

// OAuth2LoginProvider is a sign-in button the login page shows.
type OAuth2LoginProvider struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	IconURL string `json:"iconUrl"`
}

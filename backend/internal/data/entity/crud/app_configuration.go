// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"encoding/json"
	"time"
)

// AppConfiguration is one block of the server's config, as stored: Value is
// a JSON object.
type AppConfiguration struct {
	Key   string
	Value json.RawMessage
	// Revision names the block as it is stored, new at every change.
	Revision string
	// SecretsRenewed names the secrets the server made anew at its start, as
	// they were blank or an example from a guide; never their values.
	SecretsRenewed []string
	// UnusedAccounts is how many accounts besides root are kept and cannot
	// sign in, on the auth block.
	UnusedAccounts int64
	// PublishedEncryptionKey, on the auth block, is a server that encrypts
	// with the built-in key or a guide's example.
	PublishedEncryptionKey bool
	// Changes are the settings an update changed, before and after, with
	// secrets masked: for the audit trail, never sent to the page.
	Changes json.RawMessage
	// Env is the block's settings set in env vars, to show and never to
	// change; nil for most blocks.
	Env map[string]any
	// AppURL is the web app's address with the config as stored, for the
	// blocks that decide it: app.baseUrl, or its default. Empty for others.
	AppURL string
	// SignInURLs are the web app's addresses a sign-in finishes at, AppURL's
	// first, on the blocks that carry AppURL: the home region has two.
	SignInURLs []string
	// DefaultBaseURL is the address app.baseUrl left at its default takes:
	// the region's own, on the app block of a server in a region. Empty
	// otherwise, where the default is what it says.
	DefaultBaseURL string
	// WaitsForRestart names the settings stored that the server asked does
	// not use until it restarts, by dotted path within the block; never their
	// values. Nil where it is not known.
	WaitsForRestart []string
	// AddOn is the add-on that reads the block; nil for the server's own.
	AddOn *AppConfigurationAddOn
}

// AppConfigurationAddOn is the add-on a block belongs to, and the license it
// is under when it is not the server's.
type AppConfigurationAddOn struct {
	Name           string
	License        string
	LicenseURL     string
	LicenseEmail   string
	LicenseSubject string
	// LicenseField is the setting of the block that holds the add-on's own
	// license key, if it has one, and ServerLicensed whether it needs none,
	// as the server's license, as it is now, covers the add-on.
	LicenseField   string
	ServerLicensed bool
	// EnabledEnv is the env var that turned the add-on on when the server
	// started, whatever the block's enabled says; empty when none did.
	EnabledEnv string
	// OffReason is why the server runs without the add-on although it is
	// turned on, such as a license that does not cover it; empty otherwise.
	OffReason string
}

// UpdateAppConfigurationRequest replaces the block Key with Value, a JSON
// object, for AdminID, who may give the Reason. Revision, if set, is the one the
// change was made to: another by now refuses it.
type UpdateAppConfigurationRequest struct {
	Key      string
	Value    json.RawMessage
	Revision string
	Reason   string
	AdminID  int64
}

// AppConfigurationHistories are the versions of the config that were
// replaced, newest first, and the version of the one in use.
type AppConfigurationHistories struct {
	CurrentVersion int64
	Histories      []AppConfigurationHistory
}

// AppConfigurationHistory is a version of the whole config, and when, by
// which admin and why it was replaced.
type AppConfigurationHistory struct {
	Version        int64
	OverriddenAt   time.Time
	OverriddenBy   int64
	OverrideReason string
}

// RollbackAppConfigurationRequest puts Version back, for AdminID, who may
// give the Reason.
type RollbackAppConfigurationRequest struct {
	Version int64
	Reason  string
	AdminID int64
}

// RollbackAppConfigurationResponse is what a rollback changed: Changes is
// AppConfiguration.Changes of each block it changed, by key.
type RollbackAppConfigurationResponse struct {
	Changes json.RawMessage
}

// AppConfigurationError is a block refused, with a message for the operator.
type AppConfigurationError struct {
	Message string
}

func (e *AppConfigurationError) Error() string { return e.Message }

// UploadLoginIconRequest is the image a sign-in provider's button shows, as
// uploaded: a PNG, JPEG, GIF or WebP.
type UploadLoginIconRequest struct {
	Data []byte
}

// UploadLoginIconResponse is where the icon, resized, can be read.
type UploadLoginIconResponse struct {
	URL string
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "encoding/json"

// AppConfiguration is one block of the server's config, as stored: Value is
// a JSON object.
type AppConfiguration struct {
	Key   string
	Value json.RawMessage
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
}

// UpdateAppConfigurationRequest replaces the block Key with Value, a JSON
// object.
type UpdateAppConfigurationRequest struct {
	Key   string
	Value json.RawMessage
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

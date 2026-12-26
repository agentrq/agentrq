// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package sitetools

import "encoding/json"

// Frame types. The browser sends announce, withdraw and result; the backend
// sends call, shares and refused.
const (
	FrameAnnounce = "announce"
	FrameWithdraw = "withdraw"
	FrameResult   = "result"
	FramePing     = "ping" // every 20 s, the first after what is shared is announced
	FrameCall     = "call"
	FrameShares   = "shares"
	FrameRefused  = "refused"
)

// Frame is every message on the browser socket; Type selects the fields.
type Frame struct {
	Type        string          `json:"type"`
	Origin      string          `json:"origin,omitempty"`
	WorkspaceID string          `json:"workspaceId,omitempty"` // base62
	LastURL     string          `json:"lastUrl,omitempty"`
	Tools       []Tool          `json:"tools,omitempty"`
	CallID      string          `json:"callId,omitempty"`
	Tool        string          `json:"tool,omitempty"`
	Arguments   json.RawMessage `json:"arguments,omitempty"`
	Text        string          `json:"text,omitempty"`  // result
	Image       *Image          `json:"image,omitempty"` // result of a page tool
	Error       string          `json:"error,omitempty"` // result or refused
	// Retry is a refusal that is not about the site's tools, so sharing it
	// again, or into another workspace, may go through.
	Retry  bool         `json:"retry,omitempty"`
	Shares []ShareState `json:"shares,omitempty"`
}

// ShareState is one share as the backend holds it, sent so the extension can
// drop shares it still remembers but the backend no longer has.
type ShareState struct {
	Origin      string   `json:"origin"`
	WorkspaceID string   `json:"workspaceId"`
	AlwaysAllow []string `json:"alwaysAllow"`
}

// Image is a picture a call returned, such as a page tool's screenshot: the
// image base64-encoded, and its type.
type Image struct {
	Data     string `json:"data"`
	MIMEType string `json:"mimeType"`
}

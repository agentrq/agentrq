// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"strings"

	"github.com/golang-jwt/jwt/v5"
	"github.com/mustafaturan/monoflake"
)

const (
	// ErrNoWorkspace is a token that names no workspace.
	ErrNoWorkspace err = "token names no workspace"
	// ErrWorkspaceMismatch is a token whose wid claim and audience name
	// different workspaces.
	ErrWorkspaceMismatch err = "token's workspace and audience disagree"
)

// WorkspaceClaims name the workspace a token is for and the region it lives
// in. The audience still names the workspace too: instances that predate these
// claims read only that.
type WorkspaceClaims struct {
	// WorkspaceID is base62, empty on a token that is for no workspace and on
	// one minted before the claim existed.
	WorkspaceID string `json:"wid,omitempty"`
	// Region is empty on a deployment without regions.
	Region string `json:"rgn,omitempty"`
}

// workspaceClaims are the claims of a token minted for id, which may also be
// the supervisor's resource: that is no workspace, so it gets no wid.
func (s *tokenService) workspaceClaims(id string) WorkspaceClaims {
	claims := WorkspaceClaims{Region: s.region.ID}
	if isWorkspaceID(id) {
		claims.WorkspaceID = id
	}
	return claims
}

// Validate is called by the jwt parser, so no reader can skip the check.
func (c Claims) Validate() error {
	return c.WorkspaceClaims.agreesWith(c.Audience)
}

// WorkspaceOf is the base62 id of the workspace a token names: its wid claim,
// or its audience when it was minted before the claim existed. It does not say
// what the token may do: a supervisor launch token names a workspace too.
func WorkspaceOf(claims *Claims) (string, error) {
	if claims == nil {
		return "", ErrNoWorkspace
	}
	if err := claims.Validate(); err != nil {
		return "", err
	}
	if claims.WorkspaceID != "" {
		return claims.WorkspaceID, nil
	}
	if id := audienceWorkspace(claims.Audience); id != "" {
		return id, nil
	}
	return "", ErrNoWorkspace
}

// RegionOf is the region a token was minted in, "" when it names none.
func RegionOf(claims *Claims) string {
	if claims == nil {
		return ""
	}
	return claims.Region
}

func (c WorkspaceClaims) agreesWith(audience jwt.ClaimStrings) error {
	if c.WorkspaceID != "" && c.WorkspaceID != audienceWorkspace(audience) {
		return ErrWorkspaceMismatch
	}
	return nil
}

// audienceWorkspace is the workspace an audience names, "" for none.
func audienceWorkspace(audience jwt.ClaimStrings) string {
	for _, aud := range audience {
		if id := strings.TrimPrefix(aud, launchWorkspacePrefix); isWorkspaceID(id) {
			return id
		}
	}
	return ""
}

// isWorkspaceID takes only an id spelled exactly as AgentRQ spells one: type
// markers like "access" and "coremcp" decode to a number too.
func isWorkspaceID(s string) bool {
	id := monoflake.IDFromBase62(s)
	return id > 0 && id.String() == s
}

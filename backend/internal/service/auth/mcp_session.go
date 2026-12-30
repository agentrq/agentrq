// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// mcpSessionKeyLabel names the key MCP session ids are signed with.
const mcpSessionKeyLabel = "agentrq mcp session"

// mcpSessionClaims are an MCP session id's claims: who opened it, on which
// workspace, and how the client introduced itself. Nothing in it grants
// anything.
type mcpSessionClaims struct {
	jwt.RegisteredClaims
	WorkspaceClaims
	ProtocolVersion string `json:"pv,omitempty"`
	ClientName      string `json:"cn,omitempty"`
	ClientVersion   string `json:"cv,omitempty"`
}

// Validate is called by the jwt parser.
func (c mcpSessionClaims) Validate() error {
	return c.WorkspaceClaims.agreesWith(c.Audience)
}

// deriveKey is the key for one use of secret: HMAC-SHA256 of the label.
func deriveKey(secret []byte, label string) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(label))
	return mac.Sum(nil)
}

// CreateMCPSessionToken mints the id of userID's MCP session with
// workspaceID. It never expires: it is no credential, every request is
// authenticated on its own, and a session ends by DELETE.
func (s *tokenService) CreateMCPSessionToken(_ context.Context, userID, workspaceID string, session MCPSession) (string, error) {
	now := time.Now()
	claims := mcpSessionClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			ID:       rand.Text(),
			Subject:  userID,
			Audience: jwt.ClaimStrings{workspaceID},
			IssuedAt: jwt.NewNumericDate(now),
		},
		WorkspaceClaims: s.workspaceClaims(workspaceID),
		ProtocolVersion: session.ProtocolVersion,
		ClientName:      session.ClientName,
		ClientVersion:   session.ClientVersion,
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.sessionKey)
}

// MintedMCPSession is whether id is one CreateMCPSessionToken made, for
// whomever: enough to hold a stream open for, never to let anybody in.
func (s *tokenService) MintedMCPSession(id string) bool {
	_, err := jwt.ParseWithClaims(id, &mcpSessionClaims{}, func(*jwt.Token) (any, error) {
		return s.sessionKey, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))
	return err == nil
}

// ValidateMCPSessionToken reads back an id CreateMCPSessionToken minted for
// userID's session with workspaceID. Any other id is an error, and so is one
// minted when ids still expired, once it has.
func (s *tokenService) ValidateMCPSessionToken(_ context.Context, tokenStr, userID, workspaceID string) (*MCPSession, error) {
	claims := &mcpSessionClaims{}
	_, err := jwt.ParseWithClaims(tokenStr, claims, func(*jwt.Token) (any, error) {
		return s.sessionKey, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithAudience(workspaceID),
	)
	if err != nil {
		return nil, err
	}
	if s.readSubject(&claims.RegisteredClaims); claims.Subject != userID {
		return nil, jwt.ErrTokenInvalidSubject
	}
	return &MCPSession{
		ProtocolVersion: claims.ProtocolVersion,
		ClientName:      claims.ClientName,
		ClientVersion:   claims.ClientVersion,
	}, nil
}

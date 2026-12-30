// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"fmt"
	"slices"
	"strings"

	"github.com/golang-jwt/jwt/v5"
)

const (
	// ErrOtherRegion is a token minted in another region. The whole error is
	// written for whoever sent the token: it says which URL to use.
	ErrOtherRegion err = "this token is from another region"
	// ErrUnknownRegion is one minted in a region this server has no address
	// for. Apart from ErrOtherRegion, as signing in again here is its remedy.
	ErrUnknownRegion err = "this token is from a region this server does not know"
)

type (
	// Region is the region tokens are minted for and accepted in. Empty, the
	// deployment has none.
	Region struct {
		ID string
		// Home is whether it also takes a token that names no region, as
		// those minted before there were any do.
		Home bool
		// Others are the other regions' URLs by id. The home region's are
		// also at "", for a token that names none.
		Others map[string]RegionURLs
	}

	// RegionURLs are where one region is served.
	RegionURLs struct{ App, CoreMCP, WorkspaceMCP string }
)

// accepts is whether a token that names region id is this region's.
func (r Region) accepts(id string) bool {
	return id == r.ID || id == "" && r.Home
}

// check refuses a token minted in another region.
func (r Region) check(claims *Claims) error {
	id := RegionOf(claims)
	if r.accepts(id) {
		return nil
	}
	urls, ok := r.Others[id]
	if !ok {
		return ErrUnknownRegion
	}
	name := id
	if name == "" {
		name = "the home one, as it names none"
	}
	return fmt.Errorf("%w (%s): use %s", ErrOtherRegion, name, urls.of(claims))
}

// hint is check for a token this server's key does not verify, as another
// region's may not. Nothing it says is proven, so it only words the refusal,
// and only when it names a region of the list; nil otherwise.
func (r Region) hint(tokenStr string) error {
	claims := &Claims{}
	if _, _, err := jwt.NewParser().ParseUnverified(tokenStr, claims); err != nil || claims.Region == "" {
		return nil
	}
	if _, ok := r.Others[claims.Region]; !ok {
		return nil
	}
	return r.check(claims)
}

// of is the URL a token like claims is used at.
func (u RegionURLs) of(claims *Claims) string {
	switch {
	case IsSupervisor(claims):
		return u.CoreMCP
	case slices.ContainsFunc(claims.Audience, isPersonsAudience):
		return u.App
	}
	return u.WorkspaceMCP
}

// isPersonsAudience is whether a token with aud is one the web app uses.
func isPersonsAudience(aud string) bool {
	aud = strings.TrimSuffix(aud, accountAudience)
	return aud == ActorHumanAudience || aud == RefreshHumanAudience || aud == TerminalTicketAudience || aud == BrowserTicketAudience
}

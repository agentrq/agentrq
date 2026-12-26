// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// checkOneAuthorizes refuses a config with two add-ons on that decide what a
// person may do.
func checkOneAuthorizes(c config.Service) error {
	first := ""
	for _, a := range addon.Registered() {
		if on, _ := addon.Enabled(c, a); !on || !a.Authorizes {
			continue
		}
		if first != "" {
			return fmt.Errorf("add-on %s: %s already decides what a person may do, turn one off", a.Name, first)
		}
		first = a.Name
	}
	return nil
}

// checkAddOnAuthz refuses an add-on that decides what a person may do when it
// lacks the check, or does not say so where checkOneAuthorizes reads it.
func checkAddOnAuthz(a addon.AddOn, authz *addon.Authz) error {
	switch {
	case (authz != nil) != a.Authorizes:
		return fmt.Errorf("add-on %s: Authorizes and Parts.Authz go together", a.Name)
	case authz != nil && authz.Check == nil:
		return fmt.Errorf("add-on %s: Authz needs Check", a.Name)
	}
	return nil
}

// addOnAuthz is the add-on that decides what a person may do; nil without
// one, as when it is on without its license: the server's own queries still
// hold each person to what is theirs.
func addOnAuthz(built []builtAddOn) *addon.Authz {
	for _, b := range built {
		if b.parts.Authz != nil {
			return b.parts.Authz
		}
	}
	return nil
}

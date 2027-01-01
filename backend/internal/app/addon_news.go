// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/agentrq/agentrq/backend/addon"
)

// addOnNewsRepo is what an add-on's host reads and writes of who refused news.
type addOnNewsRepo interface {
	ListRefused(ctx context.Context) ([]int64, error)
	EndNews(ctx context.Context, userID int64) (bool, error)
}

// checkAddOnNews refuses a News that cannot be asked, or a second one.
func checkAddOnNews(name string, n *addon.News, before []builtAddOn) error {
	if n == nil {
		return nil
	}
	if n.Refused == nil || n.Chose == nil {
		return fmt.Errorf("add-on %s: News needs Refused and Chose", name)
	}
	if n.Everybody && strings.TrimSpace(n.Sender) == "" || strings.ContainsAny(n.Sender, "\r\n") {
		return fmt.Errorf("add-on %s: News to everybody needs a Sender, in one line", name)
	}
	for _, b := range before {
		if b.parts.News != nil {
			return fmt.Errorf("add-on %s: %s has its part in the news already", name, b.name)
		}
	}
	return nil
}

// addOnNews is the add-on's part in who gets news; nil without one.
func addOnNews(built []builtAddOn) *addon.News {
	for _, b := range built {
		if b.parts.News != nil {
			return b.parts.News
		}
	}
	return nil
}

// refuseNews saves the no of somebody who told an add-on.
func (s *addOnServices) refuseNews(ctx context.Context, personID int64) error {
	_, err := s.news.EndNews(ctx, personID)
	return err
}

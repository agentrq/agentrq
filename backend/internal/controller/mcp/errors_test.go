// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"errors"
	"fmt"
	"testing"
)

// The mode's, the model's and the reasoning level's "could not be reached"
// share a text, and the handler answers each with its own refusal, so each
// must match only itself, wrapped or not.
func TestTheSetNotDeliveredErrorsStayDistinct(t *testing.T) {
	sentinels := map[string]error{
		"mode":   ErrModeSetNotDelivered,
		"model":  ErrModelSetNotDelivered,
		"effort": ErrEffortSetNotDelivered,
	}
	for got, err := range sentinels {
		wrapped := fmt.Errorf("session s1: %w", err)
		for want, target := range sentinels {
			if is := errors.Is(wrapped, target); is != (got == want) {
				t.Errorf("errors.Is(%s's, %s's) = %v", got, want, is)
			}
		}
		if err.Error() != "the connected agent could not be reached" {
			t.Errorf("%s's reads %q", got, err.Error())
		}
	}
}

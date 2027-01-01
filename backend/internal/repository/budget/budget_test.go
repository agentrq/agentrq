// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package budget

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestStopped(t *testing.T) {
	up, cancel := With(t.Context(), 0)
	defer cancel()
	running, stop := With(t.Context(), time.Minute)
	defer stop()
	outer, end := context.WithTimeout(t.Context(), 0)
	defer end()
	within, done := With(outer, time.Minute)
	defer done()
	timeout := fmt.Errorf("timeout: %w", context.DeadlineExceeded)
	if why := context.Cause(up); why == nil || why.Error() != string(errUp) {
		t.Errorf("its time is up: ended with %v", why)
	}
	for name, c := range map[string]struct {
		ctx  context.Context
		err  error
		want bool
	}{
		"its time is up":                     {up, timeout, true},
		"failed by itself":                   {up, errors.New("no such column"), false},
		"its time is not up":                 {running, timeout, false},
		"the deadline around it was earlier": {within, timeout, false},
		"no budget":                          {outer, timeout, false},
	} {
		if got := Stopped(c.ctx, c.err); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

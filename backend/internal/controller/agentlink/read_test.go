// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlink

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
)

func TestUntilRead(t *testing.T) {
	away := errors.New("database unavailable")
	for name, c := range map[string]struct {
		says  []error // the last one from then on
		ends  time.Duration
		want  error
		reads int
		took  time.Duration
	}{
		"at once":                   {says: []error{nil}, reads: 1},
		"once it is back":           {says: []error{away, away, away, nil}, reads: 4, took: 7 * time.Second},
		"what is gone is an answer": {says: []error{away, dataerr.ErrNotFound}, want: dataerr.ErrNotFound, reads: 2, took: time.Second},
		"not for ever":              {says: []error{away}, want: away, reads: 6, took: 20 * time.Second},
		"not for nobody":            {says: []error{away}, ends: 2 * time.Second, want: away, reads: 2, took: 2 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				if c.ends > 0 {
					var end context.CancelFunc
					ctx, end = context.WithTimeout(ctx, c.ends)
					defer end()
				}
				start, reads := time.Now(), 0
				err := UntilRead(ctx, time.Second, 20*time.Second, func() error {
					reads++
					return c.says[min(reads, len(c.says))-1]
				})
				if !errors.Is(err, c.want) || reads != c.reads || time.Since(start) != c.took {
					t.Errorf("%v after %d reads and %v; want %v after %d and %v", err, reads, time.Since(start), c.want, c.reads, c.took)
				}
			})
		})
	}
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type memorySweepResult sweepResult

func (r memorySweepResult) DeleteOrphanedMemories(context.Context) (int, error) { return r.n, r.err }

func TestSweepOrphanedMemories(t *testing.T) {
	for name, tc := range map[string]struct {
		result memorySweepResult
		want   []string
	}{
		"none":    {},
		"some":    {memorySweepResult{n: 7}, []string{`"level":"info"`, `"deleted":7`}},
		"a fault": {memorySweepResult{n: 2, err: errors.New("away")}, []string{`"level":"error"`, `"deleted":2`, "away"}},
	} {
		t.Run(name, func(t *testing.T) {
			log := captureLog(t)
			sweepOrphanedMemories(context.Background(), tc.result)
			got := log.String()
			if len(tc.want) == 0 && got != "" {
				t.Errorf("logged %s, want nothing", got)
			}
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("logged %s, want %s in it", got, want)
				}
			}
		})
	}
}

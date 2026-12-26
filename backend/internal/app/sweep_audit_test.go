// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// auditLinesIn reads the audit lines out of what zlog wrote to buf.
func auditLinesIn(buf *lockedLog) []map[string]any {
	var out []map[string]any
	sc := bufio.NewScanner(strings.NewReader(buf.String()))
	for sc.Scan() {
		var l map[string]any
		if json.Unmarshal(sc.Bytes(), &l) == nil && l["audit"] == float64(1) {
			out = append(out, l)
		}
	}
	return out
}

func expectSystemLine(t *testing.T, l map[string]any, action string, counts map[string]float64) {
	t.Helper()
	if l["action"] != action || l["outcome"] != "success" || l["actor"] != "system" || l["request_source"] != "internal" {
		t.Errorf("line %v", l)
	}
	for k, v := range counts {
		if l[k] != v {
			t.Errorf("%s = %v, want %v", k, l[k], v)
		}
	}
}

// A machine sweep that changed something writes one line with what it
// changed; a failed step counts none, and a sweep that changed nothing writes
// nothing.
func TestTheMachineSweepIsAudited(t *testing.T) {
	failed := errors.New("database unavailable")
	for _, tc := range []struct {
		name string
		f    *fakeMachineSweeper
		want map[string]float64
	}{
		{"all three", &fakeMachineSweeper{n: 2, expired: 4, finished: 3}, map[string]float64{"marked_away": 2, "expired_deleted": 4, "finished_deleted": 3}},
		{"a failed step counts none", &fakeMachineSweeper{n: 2, err: failed, expired: 5, expiredErr: failed, finished: 1, finishedErr: failed}, nil},
		{"one failed", &fakeMachineSweeper{n: 2, expired: 5, expiredErr: failed}, map[string]float64{"marked_away": 2, "expired_deleted": 0, "finished_deleted": 0}},
		{"nothing", &fakeMachineSweeper{}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf := captureLog(t)
			sweepMachines(context.Background(), tc.f)
			got := auditLinesIn(buf)
			if tc.want == nil {
				if len(got) != 0 {
					t.Errorf("lines %v", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("lines %v", got)
			}
			expectSystemLine(t, got[0], "machine.terminal.sweep", tc.want)
		})
	}
}

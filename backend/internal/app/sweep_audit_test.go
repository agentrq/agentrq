// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// auditLinesIn reads the audit lines out of what zlog wrote to buf.
func auditLinesIn(buf *bytes.Buffer) []map[string]any {
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(buf.Bytes()))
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
			expectSystemLine(t, got[0], "machine.terminal_sweep", tc.want)
		})
	}
}

// expiringCounter marks n on its first run, and on every later one waits for
// the sweep's end, so the test reads the log while nothing writes to it.
type expiringCounter struct {
	n    int
	err  error
	runs int
	held chan struct{}
}

func (c *expiringCounter) CountExpiredInvitations(ctx context.Context) (int, error) {
	c.runs++
	if c.runs == 1 {
		return c.n, c.err
	}
	if c.runs == 2 {
		close(c.held)
	}
	<-ctx.Done()
	return 0, nil
}

// A run that marked invitations expired writes one line with how many, failed
// part way or not; one that marked none writes nothing.
func TestTheInvitationExpirySweepIsAudited(t *testing.T) {
	for _, tc := range []struct {
		name string
		c    *expiringCounter
		want bool
	}{
		{"some", &expiringCounter{n: 3}, true},
		{"some, then a failure", &expiringCounter{n: 3, err: errors.New("database unavailable")}, true},
		{"none", &expiringCounter{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf := captureLog(t)
			tc.c.held = make(chan struct{})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			startInvitationExpirySweep(ctx, tc.c, time.Millisecond)
			<-tc.c.held
			got := auditLinesIn(buf)
			if !tc.want {
				if len(got) != 0 {
					t.Errorf("lines %v", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("lines %v", got)
			}
			expectSystemLine(t, got[0], "team.invitation_expire", map[string]float64{"expired": 3})
		})
	}
}

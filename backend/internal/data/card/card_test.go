// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package card

import (
	"testing"
	"time"
)

func TestWaits(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }
	question := func(expiresAt string) map[string]any {
		return map[string]any{"type": Elicitation, "status": "pending", "expiresAt": expiresAt}
	}
	for _, c := range []struct {
		name    string
		meta    map[string]any
		askedAt time.Time
		want    bool
	}{
		{"a pending approval, however old", map[string]any{"type": Permission, "status": "pending"}, now.Add(-48 * time.Hour), true},
		{"an answered approval", map[string]any{"type": Permission, "status": "allow"}, now, false},
		{"a question before its deadline", question(at(time.Second)), now.Add(-2 * MaxWait), true},
		{"a question at its deadline", question(at(0)), now, false},
		{"an answered question", map[string]any{"type": Elicitation, "status": "accept"}, now, false},
		{"a question with no deadline kept, asked lately", map[string]any{"type": Elicitation, "status": "pending"}, now.Add(-MaxWait + time.Second), true},
		{"a question with no deadline kept, asked long ago", map[string]any{"type": Elicitation, "status": "pending"}, now.Add(-MaxWait), false},
		{"a deadline that is no time, asked lately", question("soon"), now, true},
		{"a deadline that is no time, asked long ago", question("soon"), now.Add(-MaxWait), false},
		{"a deadline not as the server writes it", question(now.Add(time.Hour).In(time.FixedZone("east", 3600)).Format(time.RFC3339)), now.Add(-MaxWait), false},
		{"a deadline with a fraction of a second", question("2099-01-01T00:00:00.5Z"), now.Add(-MaxWait), false},
		{"something pending that is no card", map[string]any{"status": "pending"}, now, false},
		{"no metadata", nil, now, false},
	} {
		if got := Waits(c.meta, c.askedAt, now); got != c.want {
			t.Errorf("%s: Waits = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestOpen(t *testing.T) {
	for status, want := range map[string]bool{"notstarted": true, "ongoing": true, "blocked": true, "cron": true, "completed": false, "rejected": false} {
		if got := Open(status); got != want {
			t.Errorf("Open(%q) = %v, want %v", status, got, want)
		}
	}
}

func TestAsks(t *testing.T) {
	for text, want := range map[string]bool{"Shall I?": true, "Shall I? \n\t": true, "Done.": false, "Why? Because.": false, "": false} {
		if got := Asks(text); got != want {
			t.Errorf("Asks(%q) = %v, want %v", text, got, want)
		}
	}
}

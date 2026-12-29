// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package idgen

import (
	"strings"
	"testing"
	"time"
)

func TestIdgen(t *testing.T) {
	s, err := New(1)
	if err != nil {
		t.Fatalf("failed to create idgen: %v", err)
	}

	t.Run("NextID", func(t *testing.T) {
		id1 := s.NextID()
		id2 := s.NextID()
		if id1 == 0 {
			t.Error("expected non-zero ID")
		}
		if id1 == id2 {
			t.Error("expected different IDs")
		}
	})
}

// monoflake keeps 10 bits of the node, so 1024 and up would alias a lower
// node's ids; New refuses them instead.
func TestNewRejectsANodeOutOfRange(t *testing.T) {
	for _, node := range []uint16{MaxNodes, 1025, 65535} {
		if _, err := New(node); err == nil || !strings.Contains(err.Error(), "must be 1-1023") {
			t.Errorf("New(%d): %v, want an out-of-range error", node, err)
		}
	}
	if _, err := New(MaxNodes - 1); err != nil {
		t.Errorf("New(%d): %v, want no error", MaxNodes-1, err)
	}
}

// An id tells when it was made, to the millisecond, whatever node made it.
func TestTimeIsWhenTheIDWasMade(t *testing.T) {
	s, err := New(7)
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now().Truncate(time.Millisecond)
	id := s.NextID()
	after := time.Now()
	if got := Time(id); got.Before(before) || got.After(after) {
		t.Errorf("Time = %v, want between %v and %v", got, before, after)
	}
	if got := Time(0); !got.Equal(time.Unix(1717200000, 0)) {
		t.Errorf("Time(0) = %v, want the epoch", got)
	}
}

func TestMadeHoldsAnIDToInceptionAndUntil(t *testing.T) {
	at := func(t time.Time, seq int64) int64 { return t.Sub(epoch).Milliseconds()<<23 | seq }
	until := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name string
		id   int64
		want bool
	}{
		{"none", 0, false},
		{"negative", -1, false},
		{"before inception", at(Inception.Add(-time.Millisecond), 5), false},
		{"at inception", at(Inception, 0), true},
		{"at until", at(until, 1<<23-1), true},
		{"after until", at(until.Add(time.Millisecond), 0), false},
	} {
		if got := Made(c.id, until); got != c.want {
			t.Errorf("%s: Made(%d) = %v, want %v", c.name, c.id, got, c.want)
		}
	}
}

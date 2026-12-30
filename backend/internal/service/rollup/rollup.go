// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package rollup says which periods of a roll-up nobody rolled up: no server
// ran at their minute, or maintenance mode held them all.
package rollup

import "time"

// most is how many periods are made up, so a database brought back after
// years starts all the same.
const most = 24 * 62

// Missed are the starts of the periods of a step after the one claimed last
// under key, up to the one that starts before now's: that one the roll-up's
// own minute makes. A key that cannot be read, as before the first, misses
// none.
func Missed(key, layout string, step time.Duration, now time.Time) []time.Time {
	last, err := time.Parse(layout, key)
	if err != nil {
		return nil
	}
	var out []time.Time
	for at := last.Add(step); !at.Add(step).After(now) && len(out) < most; at = at.Add(step) {
		out = append(out, at)
	}
	return out
}

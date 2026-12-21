// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package storage

import (
	"bytes"
	"strings"
	"sync/atomic"
)

// LinkMove is one prefix links were saved under, such as a bucket's own
// <endpoint>/<bucket>/artifacts/, and the prefix that reads them now, such
// as <baseUrl>/storage/artifacts/.
type LinkMove struct{ From, To string }

var storedLinks atomic.Pointer[[]LinkMove]

// MoveStoredLinks makes StoredLink and StoredLinksIn read a link saved
// under a move's From at its To instead. A move with either side empty, or
// both the same, is left out. It is set once, at startup; none turns it off.
func MoveStoredLinks(moves ...LinkMove) {
	var kept []LinkMove
	for _, m := range moves {
		from, to := strings.TrimRight(m.From, "/"), strings.TrimRight(m.To, "/")
		if from != "" && to != "" && from != to {
			kept = append(kept, LinkMove{From: from + "/", To: to + "/"})
		}
	}
	if len(kept) == 0 {
		storedLinks.Store(nil)
		return
	}
	storedLinks.Store(&kept)
}

// StoredLink is link as it reads now: one saved under a moved prefix, such
// as a bucket that may be private now, at the server's; any other as it is.
func StoredLink(link string) string {
	moves := storedLinks.Load()
	if moves == nil {
		return link
	}
	for _, m := range *moves {
		if rest, ok := strings.CutPrefix(link, m.From); ok {
			return m.To + rest
		}
	}
	return link
}

// StoredLinksIn is raw JSON with every string that starts under a moved
// prefix, such as an A2UI card's media url, read as StoredLink reads it. It
// is raw itself when nothing moved.
func StoredLinksIn(raw []byte) []byte {
	moves := storedLinks.Load()
	if moves == nil {
		return raw
	}
	for _, m := range *moves {
		from := []byte(`"` + m.From)
		if bytes.Contains(raw, from) {
			raw = bytes.ReplaceAll(raw, from, []byte(`"`+m.To))
		}
	}
	return raw
}

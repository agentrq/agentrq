// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package storedlink reads the file links the server saved, such as an
// account's picture, as they read now. A link saved while the bucket was
// public still points at it, and nobody can open that one once the bucket is
// private: it is read at the server's own address instead.
//
// Public, not internal, so an add-on in another module that answers such a
// link reads it the same way.
package storedlink

import (
	"bytes"
	"strings"
	"sync/atomic"
)

// Move is one prefix links were saved under, such as a bucket's own
// <endpoint>/<bucket>/artifacts/, and the prefix that reads them now, such
// as <baseUrl>/storage/artifacts/.
type Move struct{ From, To string }

var moved atomic.Pointer[[]Move]

// SetMoves makes Read and ReadIn read a link saved under a move's From at its
// To instead. A move with either side empty, or both the same, is left out.
// The server sets it once, at startup; none turns it off.
func SetMoves(moves ...Move) {
	var kept []Move
	for _, m := range moves {
		from, to := strings.TrimRight(m.From, "/"), strings.TrimRight(m.To, "/")
		if from != "" && to != "" && from != to {
			kept = append(kept, Move{From: from + "/", To: to + "/"})
		}
	}
	if len(kept) == 0 {
		moved.Store(nil)
		return
	}
	moved.Store(&kept)
}

// Read is link as it reads now: one saved under a moved prefix, such as a
// bucket that may be private now, at the server's; any other as it is.
func Read(link string) string {
	moves := moved.Load()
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

// ReadIn is raw JSON with every string that starts under a moved prefix, such
// as an A2UI card's media url, read as Read reads it. It is raw itself when
// nothing moved.
func ReadIn(raw []byte) []byte {
	moves := moved.Load()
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

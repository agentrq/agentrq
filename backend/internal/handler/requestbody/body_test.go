// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package requestbody

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
)

func TestRead(t *testing.T) {
	for _, tc := range []struct {
		name   string
		size   int
		length int64
		want   int
		read   int
	}{
		{"at limit", limit, limit, http.StatusOK, limit},
		{"declared oversize", limit + 1, limit + 1, http.StatusRequestEntityTooLarge, 0},
		{"chunked", limit + 100, -1, http.StatusRequestEntityTooLarge, limit + 1},
		{"understated", limit + 100, 1, http.StatusRequestEntityTooLarge, limit + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := strings.Repeat("a", tc.size)
			src := strings.NewReader(input)
			r := httptest.NewRequest(http.MethodPost, "/", src)
			r.ContentLength = tc.length
			w := httptest.NewRecorder()
			body, ok := Read(w, r)
			if w.Code != tc.want || ok != (tc.want == http.StatusOK) || tc.size-src.Len() != tc.read {
				t.Fatalf("status %d, ok=%t, consumed %d bytes", w.Code, ok, tc.size-src.Len())
			}
			if ok && string(body) != input || !ok && body != nil {
				t.Fatalf("unexpected body of %d bytes", len(body))
			}
		})
	}
}

func TestReadDiscardsPartialBody(t *testing.T) {
	src := io.MultiReader(strings.NewReader("{}"), iotest.ErrReader(io.ErrUnexpectedEOF))
	w := httptest.NewRecorder()
	body, ok := Read(w, httptest.NewRequest(http.MethodPost, "/", src))
	if ok || body != nil || w.Code != http.StatusBadRequest {
		t.Fatalf("got %q, ok=%t, status %d", body, ok, w.Code)
	}
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package requestbody

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestRead(t *testing.T) {
	for _, tc := range []struct {
		name   string
		size   int
		length int64
		expect string
		want   int
		read   int
	}{
		{"at limit", limit, limit, "", http.StatusOK, limit},
		// Read to its end, so a client that is still sending gets the answer.
		{"declared oversize", limit + 100, limit + 100, "", http.StatusRequestEntityTooLarge, limit + 100},
		{"chunked", limit + 100, -1, "", http.StatusRequestEntityTooLarge, limit + 100},
		{"understated", limit + 100, 1, "", http.StatusRequestEntityTooLarge, limit + 100},
		{"waiting to be told to send", limit + 1, limit + 1, "100-continue", http.StatusRequestEntityTooLarge, 0},
		{"already sending", limit + 100, -1, "100-continue", http.StatusRequestEntityTooLarge, limit + 100},
		{"far too large", limit + drainLimit + 100, limit + drainLimit + 100, "", http.StatusRequestEntityTooLarge, drainLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := strings.Repeat("a", tc.size)
			src := strings.NewReader(input)
			r := httptest.NewRequest(http.MethodPost, "/", src)
			r.ContentLength = tc.length
			if tc.expect != "" {
				r.Header.Set("Expect", tc.expect)
			}
			w := httptest.NewRecorder()
			body, ok := Read(w, r)
			if w.Code != tc.want || ok != (tc.want == http.StatusOK) || tc.size-src.Len() != tc.read {
				t.Fatalf("status %d, ok=%t, consumed %d bytes", w.Code, ok, tc.size-src.Len())
			}
			if ok && string(body) != input || !ok && body != nil {
				t.Fatalf("unexpected body of %d bytes", len(body))
			}
			if !ok && !strings.Contains(w.Body.String(), "4 MiB limit") {
				t.Errorf("the refusal does not say the limit: %s", w.Body)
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

func TestStalledUploadAndDiscardEnd(t *testing.T) {
	old := bodyWait
	bodyWait = 200 * time.Millisecond
	t.Cleanup(func() { bodyWait = old })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		Read(w, r)
	}))
	defer srv.Close()
	for _, tc := range []struct {
		name, length string
		want         int
	}{
		{"upload", "5", http.StatusRequestTimeout},
		{"discard", "4194305", http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, err := net.Dial("tcp", srv.Listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err := io.WriteString(conn, "POST / HTTP/1.1\r\nHost: localhost\r\nContent-Length: "+tc.length+"\r\n\r\na"); err != nil {
				t.Fatal(err)
			}
			res, err := http.ReadResponse(bufio.NewReader(conn), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			said, _ := io.ReadAll(res.Body)
			if res.StatusCode != tc.want || !strings.Contains(string(said), "limit") {
				t.Fatalf("status %d %q, want %d naming the limit", res.StatusCode, said, tc.want)
			}
		})
	}
}

// An MCP answer may stream for hours: the wait is the upload's alone.
func TestTheWaitEndsWithTheBody(t *testing.T) {
	old := bodyWait
	bodyWait = 100 * time.Millisecond
	t.Cleanup(func() { bodyWait = old })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := Read(w, r); !ok {
			return
		}
		select {
		case <-r.Context().Done():
		case <-time.After(3 * bodyWait):
			_, _ = io.WriteString(w, "still here")
		}
	}))
	defer srv.Close()
	res, err := http.Post(srv.URL, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if said, err := io.ReadAll(res.Body); err != nil || string(said) != "still here" {
		t.Fatalf("%q, %v", said, err)
	}
}

// Only a request that may carry files is held to the larger limit, which has
// longer to arrive.
func TestReadFilesTakesMore(t *testing.T) {
	most := entity.AttachmentRequestMaxBytes()
	for size, want := range map[int]int{limit + 1: http.StatusOK, most: http.StatusOK, most + 1: http.StatusRequestEntityTooLarge} {
		w := httptest.NewRecorder()
		body, ok := ReadFiles(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("a", size))))
		if w.Code != want || ok != (want == http.StatusOK) || ok && len(body) != size {
			t.Errorf("%d bytes: %d, ok=%t, %s", size, w.Code, ok, w.Body)
		}
		if !ok && !strings.Contains(w.Body.String(), "over the 6.3 MiB limit") {
			t.Errorf("the refusal does not say the limit: %s", w.Body)
		}
	}
	if waitFor(limit) != bodyWait || waitFor(2*limit) != 2*bodyWait {
		t.Errorf("waits %v and %v", waitFor(limit), waitFor(2*limit))
	}
	if !strings.Contains(tooSlow(limit), "the 30 second limit") {
		t.Error(tooSlow(limit))
	}
}

// One request over the usual limit is worked on at a time, and a call that goes
// on for long does not keep the others waiting.
func TestLargeRequestsTakeTurns(t *testing.T) {
	oldWait, oldMost := turnWait, turnMost
	t.Cleanup(func() { turnWait, turnMost = oldWait, oldMost })
	turnWait, turnMost = 20*time.Millisecond, time.Hour
	ctx := context.Background()

	leave, err := Turn(ctx, limit+1)
	if err != nil {
		t.Fatal(err)
	}
	if small, err := Turn(ctx, limit); err != nil {
		t.Errorf("a small one waits too: %v", err)
	} else {
		small()
	}
	if _, err := Turn(ctx, limit+1); !errors.Is(err, entity.ErrLargeFilesBusy) {
		t.Errorf("two at once: %v", err)
	}
	leave()
	leave()

	turnWait, turnMost = 5*time.Second, 20*time.Millisecond
	if _, err = Turn(ctx, limit+1); err != nil {
		t.Fatalf("the turn was not given up: %v", err)
	}
	next, err := Turn(ctx, limit+1)
	if err != nil {
		t.Fatalf("a long call kept its turn: %v", err)
	}
	next()
}

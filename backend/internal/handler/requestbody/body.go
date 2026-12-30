// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package requestbody bounds reads on public routes that bypass Fiber.
package requestbody

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/bigwork"
)

// Match Fiber and the MCP transport, including reads before either sees a request.
const limit = entity.RequestMaxBytes

// drainLimit is how much of a refused body is read and thrown away.
const drainLimit = 32 << 20

// bodyWait covers the upload of limit bytes and any discard, never the MCP
// response stream. A larger limit has longer, so none needs a faster line.
var bodyWait = 30 * time.Second

func waitFor(most int) time.Duration { return bodyWait * time.Duration(most) / limit }

// tooLarge may be all an agent sees, so it names the limit and what to do.
func tooLarge(most int) string {
	return fmt.Sprintf("request body is over the %s MiB limit for one call, base64 included: send less at once, such as smaller or fewer files", mib(most))
}

// tooSlow answers a body still arriving when its wait ran out.
func tooSlow(most int) string {
	return fmt.Sprintf("request body did not arrive within the %d second limit: send less at once, such as smaller or fewer files", int(waitFor(most).Seconds()))
}

// mib is n in MiB, rounded down to a tenth.
func mib(n int) string {
	tenths := n * 10 >> 20
	if tenths%10 == 0 {
		return fmt.Sprint(tenths / 10)
	}
	return fmt.Sprintf("%d.%d", tenths/10, tenths%10)
}

// Read returns the complete body or answers the request and returns false.
// A partial body must never be verified or dispatched.
func Read(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	return read(w, r, limit)
}

// ReadFiles is Read of a request that may carry files, which may be larger: work
// on it in its Turn. Only for one whose sign-in was checked already.
func ReadFiles(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	return read(w, r, entity.AttachmentRequestMaxBytes())
}

// turns has one request over RequestMaxBytes worked on at a time: that takes
// several times its size in memory, and a small server has none for five.
var turns = bigwork.New(1)

// turnWait is how long one waits for its turn, and turnMost how long it may
// keep it: a call that goes on longer waits for a person, its files long stored.
var (
	turnWait = 30 * time.Second
	turnMost = 10 * time.Second
)

// Turn waits for the turn of a request with a body of size, and answers what
// ends it; one no larger than any request may be needs none. ErrLargeFilesBusy
// when none came.
func Turn(ctx context.Context, size int) (leave func(), err error) {
	if size <= limit {
		return func() {}, nil
	}
	free, ok := turns.Take(ctx, turnWait)
	if !ok {
		return nil, entity.ErrLargeFilesBusy
	}
	free = sync.OnceFunc(free)
	late := time.AfterFunc(turnMost, free)
	return func() {
		late.Stop()
		free()
	}, nil
}

func read(w http.ResponseWriter, r *http.Request, most int) ([]byte, bool) {
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(waitFor(most)))
	declared := r.ContentLength > int64(most)
	if !declared {
		var all bytes.Buffer
		if most > limit && r.ContentLength > 0 {
			// Room for all of it at once: a buffer that grows holds it twice. Not
			// for who is not signed in, whose stated length may never arrive.
			all.Grow(int(r.ContentLength) + bytes.MinRead)
		}
		_, err := all.ReadFrom(io.LimitReader(r.Body, int64(most)+1))
		body := all.Bytes()
		if errors.Is(err, os.ErrDeadlineExceeded) {
			http.Error(w, tooSlow(most), http.StatusRequestTimeout)
			return nil, false
		}
		if err != nil {
			http.Error(w, "failed to read body", http.StatusBadRequest)
			return nil, false
		}
		if len(body) <= most {
			_ = controller.SetReadDeadline(time.Time{})
			return body, true
		}
	}
	// Many clients read no answer until they have sent everything, and see a
	// broken pipe instead of this one, so take the rest and keep none of it. A
	// client still waiting to be told to send is answered at once.
	if !declared || r.Header.Get("Expect") == "" {
		_, _ = io.CopyN(io.Discard, r.Body, drainLimit)
	}
	http.Error(w, tooLarge(most), http.StatusRequestEntityTooLarge)
	return nil, false
}

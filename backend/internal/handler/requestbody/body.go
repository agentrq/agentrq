// Copyright 2027 Contextual, Inc. https://agentrq.com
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
	"io/fs"
	"net/http"
	"os"
	"sync"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/bigwork"
	zlog "github.com/rs/zerolog/log"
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
	held, ok := read(w, r, limit)
	if !ok {
		return nil, false
	}
	return held.small, true
}

// ReadFiles is Read of a request that may carry files, which may be larger. Only
// for one whose sign-in was checked already. The caller closes what it returns.
func ReadFiles(w http.ResponseWriter, r *http.Request) (*Held, bool) {
	return read(w, r, entity.AttachmentRequestMaxBytes())
}

// Dir is where the bodies wait that Hold keeps in a file. The server sets a
// folder of its storage: its image has no temporary one.
var Dir = os.TempDir()

// Held is a body read whole: in memory up to limit, and in a file beyond, so
// those that wait for their turn take none.
type Held struct {
	small []byte
	file  *os.File
	size  int
}

// Hold reads body whole, most bytes at most: ErrFilesTooLarge for a longer one,
// ErrAttachmentNotStored when it could not be kept.
func Hold(body io.Reader, most int) (*Held, error) {
	var start bytes.Buffer
	n, err := start.ReadFrom(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err
	}
	if n <= limit {
		return &Held{small: start.Bytes(), size: int(n)}, nil
	}
	if most <= limit {
		return nil, entity.ErrFilesTooLarge
	}
	file, err := newFile()
	if err != nil {
		zlog.Error().Err(err).Msg("a large request could not be kept while it waits")
		return nil, entity.ErrAttachmentNotStored
	}
	held := &Held{file: file}
	n, err = io.Copy(file, io.LimitReader(io.MultiReader(&start, body), int64(most)+1))
	held.size = int(n)
	var full *fs.PathError
	switch {
	case errors.As(err, &full):
		zlog.Error().Err(err).Msg("a large request could not be kept while it waits")
		err = entity.ErrAttachmentNotStored
	case err == nil && held.size > most:
		err = entity.ErrFilesTooLarge
	}
	if err != nil {
		held.Close()
		return nil, err
	}
	return held, nil
}

// newFile is a new file in Dir; a test's is broken.
var newFile = func() (*os.File, error) {
	if err := os.MkdirAll(Dir, 0o700); err != nil {
		return nil, err
	}
	file, err := os.CreateTemp(Dir, "")
	if err == nil {
		// Without a name it is gone with the server too. Windows keeps the name
		// of an open file: Close removes that.
		_ = os.Remove(file.Name())
	}
	return file, err
}

// Close lets go of the body's file. A second one does nothing.
func (h *Held) Close() {
	if h != nil && h.file != nil {
		_ = h.file.Close()
		_ = os.Remove(h.file.Name())
		h.file = nil
	}
}

// Small is the body, nil when it waits in a file.
func (h *Held) Small() []byte { return h.small }

// turns has one request over limit worked on at a time: that takes several
// times its size in memory, and a small server has none for five.
var turns = bigwork.New(1)

// turnWait is how long one waits for its turn, and turnMost how long it may
// keep it: a call that goes on longer waits for a person, its files long stored.
var (
	turnWait = 30 * time.Second
	turnMost = 10 * time.Second
)

// Turn is the body, once it is its turn to be worked on, and what ends the turn;
// a small one needs none. ErrLargeFilesBusy when none came.
func (h *Held) Turn(ctx context.Context) (body []byte, leave func(), err error) {
	if h.file == nil {
		return h.small, func() {}, nil
	}
	free, ok := turns.Take(ctx, turnWait)
	if !ok {
		return nil, nil, entity.ErrLargeFilesBusy
	}
	free = sync.OnceFunc(free)
	body = make([]byte, h.size)
	if _, err := h.file.ReadAt(body, 0); err != nil {
		free()
		zlog.Error().Err(err).Msg("a large request could not be read again")
		return nil, nil, entity.ErrAttachmentNotStored
	}
	h.Close()
	late := time.AfterFunc(turnMost, free)
	return body, func() {
		late.Stop()
		free()
	}, nil
}

// NoTurn answers a call that Turn gave err. With none come it is a 429 that says
// when to ask again: our command-line clients then send it again themselves, as
// nothing of it was run.
func NoTurn(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	if errors.Is(err, entity.ErrLargeFilesBusy) {
		w.Header().Set("Retry-After", "15")
		status = http.StatusTooManyRequests
	}
	http.Error(w, err.Error(), status)
}

func read(w http.ResponseWriter, r *http.Request, most int) (*Held, bool) {
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(waitFor(most)))
	declared := r.ContentLength > int64(most)
	if !declared {
		held, err := Hold(r.Body, most)
		switch {
		case err == nil:
			_ = controller.SetReadDeadline(time.Time{})
			return held, true
		case errors.Is(err, entity.ErrFilesTooLarge):
		case errors.Is(err, entity.ErrAttachmentNotStored):
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return nil, false
		case errors.Is(err, os.ErrDeadlineExceeded):
			http.Error(w, tooSlow(most), http.StatusRequestTimeout)
			return nil, false
		default:
			http.Error(w, "failed to read body", http.StatusBadRequest)
			return nil, false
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

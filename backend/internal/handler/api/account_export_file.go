// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"

	"github.com/agentrq/agentrq/backend/audit"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/bigwork"
)

const (
	// _exportsHeld is how many exports' files a server holds at once, being
	// written or on their way to who asked, who may be on a slow line.
	_exportsHeld = 3
	// _exportPiece is how much of a file is held in one piece.
	_exportPiece = 256 << 10
)

// _exportWait is how long an export waits for one of the places; a test's is
// shorter.
var _exportWait = 10 * time.Second

// _exportMost is how long an export may take to write, its wait for its turn
// included: all others wait for it. A test's is shorter.
var _exportMost = 3 * time.Minute

// exportFiles holds the exports' files, one of each account's.
type exportFiles struct {
	room *bigwork.Turns
	of   sync.Map // the accounts that have one
}

func newExportFiles() *exportFiles { return &exportFiles{room: bigwork.New(_exportsHeld)} }

// hold makes an empty file for account, once there is room for it. Close gives
// the room up.
func (f *exportFiles) hold(ctx context.Context, account string) (*exportFile, error) {
	if _, has := f.of.LoadOrStore(account, true); has {
		return nil, entity.ErrAccountExportRunning
	}
	leave, ok := f.room.Take(ctx, _exportWait)
	if !ok {
		f.of.Delete(account)
		return nil, entity.ErrAccountExportBusy
	}
	return &exportFile{sum: sha256.New(), leave: sync.OnceFunc(func() {
		f.of.Delete(account)
		leave()
	})}, nil
}

// exportFile is a file in memory. It is whole before the answer begins, so
// that one that fails is no download, and in pieces, so that it never takes
// twice its size as it grows, and less and less as it is read.
type exportFile struct {
	pieces [][]byte
	size   int
	leave  func()
	// taken is how much of it was read, and sum its SHA-256.
	taken int
	sum   hash.Hash
	// begun is told of its first byte, and ended of its end: nil once all of it
	// was taken.
	begun func()
	ended func(failed error)
}

// exportAudit says which export a line is of.
type exportAudit struct {
	start, end audit.Action
	kind       string
	of         int64
}

// Why an export ended with no whole file taken, in its audit line.
const (
	_exportFailed    = "failed"
	_exportBrokenOff = "broken_off"
)

// trail has file write the two audit lines of an export. They are of ctx, as the
// file is sent after its request's handler is done.
func (a exportAudit) trail(ctx context.Context, file *exportFile) {
	a.kind = strings.Clone(a.kind) // it is the request's, which is used again
	line := func(e *zerolog.Event) *zerolog.Event {
		if a.kind != "" {
			e = e.Str("kind", a.kind).Str("of", monoflake.ID(a.of).String())
		}
		return e
	}
	file.begun = func() { line(audit.SuccessFromContext(ctx, a.start)).Msg("export started") }
	file.ended = func(failed error) {
		if failed == nil {
			line(audit.SuccessFromContext(ctx, a.end)).Int("size", file.size).Str("sha256", hex.EncodeToString(file.sum.Sum(nil))).Msg("export ended")
			return
		}
		reason := _exportFailed
		if errors.Is(failed, errBrokenOff) || errors.Is(failed, context.Canceled) {
			reason = _exportBrokenOff
		}
		line(audit.EndedFromContext(ctx, a.end, reason)).Msg("export ended")
	}
}

func (f *exportFile) Write(p []byte) (int, error) {
	if f.size == 0 && len(p) > 0 {
		f.begun()
	}
	f.sum.Write(p)
	for left := p; len(left) > 0; {
		last := len(f.pieces) - 1
		if last < 0 || len(f.pieces[last]) == _exportPiece {
			f.pieces = append(f.pieces, make([]byte, 0, _exportPiece))
			last++
		}
		took := min(len(left), _exportPiece-len(f.pieces[last]))
		f.pieces[last] = append(f.pieces[last], left[:took]...)
		left = left[took:]
	}
	f.size += len(p)
	return len(p), nil
}

func (f *exportFile) Read(p []byte) (int, error) {
	if len(f.pieces) == 0 {
		return 0, io.EOF
	}
	n := copy(p, f.pieces[0])
	f.taken += n
	if f.pieces[0] = f.pieces[0][n:]; len(f.pieces[0]) == 0 {
		f.pieces[0], f.pieces = nil, f.pieces[1:]
	}
	return n, nil
}

// Close ends a file that was sent.
func (f *exportFile) Close() error {
	var failed error
	if f.taken < f.size {
		failed = errBrokenOff
	}
	f.end(failed)
	return nil
}

// end gives up the file and its room. One that never began has no audit line.
func (f *exportFile) end(failed error) {
	if f.size > 0 {
		f.ended(failed)
	}
	f.size, f.taken, f.pieces = 0, 0, nil
	f.leave()
}

// exported is an export that was written: the name of its file, before
// .json.gz, and what the person should know of it, for the header, nil for
// nothing.
type exported struct {
	name  string
	notes []byte
}

// sendExport has write write an export, once there is room for its file, and
// sends it. Whoever leaves gives up their place.
func (h *handler) sendExport(ctx context.Context, c fiber.Ctx, about exportAudit, write func(ctx context.Context, file *exportFile) (exported, error)) error {
	ctx, stop := context.WithTimeout(ctx, _exportMost)
	defer stop()
	defer context.AfterFunc(h.uploads.asker(c), stop)()
	refuse := func(err error) error {
		c.Set(_headerContentType, _mimeJSON)
		e, status := mapper.FromErrorToHTTPResponse(err)
		return c.Status(status).Send(e)
	}
	file, err := h.exports.hold(ctx, signedin.AccountID(c))
	if err != nil {
		return refuse(err)
	}
	about.trail(ctx, file)
	sent, failed := false, error(errWritingPanicked)
	defer func() {
		if !sent {
			file.end(failed)
		}
	}()
	x, err := write(ctx, file)
	if err != nil {
		failed = err
		return refuse(err)
	}
	if x.notes != nil {
		c.Set(_exportNotesHeader, string(x.notes))
	}
	c.Set(_headerContentType, "application/gzip")
	c.Set(fiber.HeaderContentDisposition, contentDisposition("attachment", x.name+".json.gz"))
	c.Set(fiber.HeaderCacheControl, "no-store")
	sent = true
	return c.SendStream(file, file.size)
}

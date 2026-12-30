// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/requestbody"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
)

const (
	_importPath = _routeBasePath + "/account/import"
	_exportPath = _routeBasePath + "/account/export"
	// _workspacesPath is where the routes are that take a message's files.
	_workspacesPath = _routeBasePath + "/workspaces/"
	// _panoPath is where the Pano's routes are, three of which take a doc's.
	_panoPath = _routeBasePath + "/pano"
	// _dataFilePath is where the add-ons' kinds of files have the same routes.
	_dataFilePath = _routeBasePath + "/data/"
	// _uploadHeader names a held upload to its handler. A client's own is
	// dropped, and it could name none: each is random.
	_uploadHeader = "X-Agentrq-Upload"
	// _uploadRate is how many bytes a second an upload and a download make at
	// least, after _uploadGrace.
	_uploadRate = 32 << 10
	// _filesRate is that of the files of a message or a doc: as slow as the web app waits for
	// (RESPOND_BYTES_PER_SECOND), a phone's weak uplink.
	_filesRate = 10000
)

// uploadWait is how long an upload is read for at most: five minutes up to
// 32 MB, and longer on a server that takes larger ones, so none needs a faster
// line there.
func uploadWait() time.Duration {
	return time.Duration(max(entity.AccountImportMaxMB, 32)) * 5 * time.Minute / 32
}

// _uploadGrace is how long one may take to begin; a test's is shorter.
var _uploadGrace = 30 * time.Second

// Uploads keeps the body of an import's request out of Fiber, which reads a
// body whole, and before anybody is asked who they are: the route reads it
// itself, once the person may import and there is room for it. So is that of a
// task, a message or a Pano doc that is larger than any other request may be,
// for its files: see withFiles.
//
// It stands in front of an export's answer too, which is to be taken steadily,
// and tells the route when who asked has gone: Fiber says neither.
type Uploads struct {
	held sync.Map // its name to an upload, or an export's request's context
}

// upload is a request's body, size long, -1 when it does not say.
type upload struct {
	ctx  context.Context // its request's, over once who sends it has gone
	body io.Reader
	size int64
}

// steady is a body that is to keep coming: its connection's reads end once it
// is slower than rate, so none holds its place for want of sending.
type steady struct {
	body     io.Reader
	rate     int64
	most     time.Duration
	deadline func(time.Time) error
	start    time.Time
	n        int64
}

func (s *steady) Read(p []byte) (int, error) {
	if s.start.IsZero() {
		s.start = time.Now()
	}
	// Fails only on a writer with no connection behind it.
	_ = s.deadline(s.start.Add(min(s.most, _uploadGrace+time.Duration(s.n/s.rate)*time.Second)))
	n, err := s.body.Read(p)
	s.n += int64(n)
	return n, err
}

// Handler is next, Fiber, with those bodies held back.
func (u *Uploads) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && isFileRoute(r.URL.Path, _exportPath, "/export") {
			u.download(next, w, r)
			return
		}
		most, rate, wait := int64(0), int64(_uploadRate), uploadWait()
		switch {
		case r.Method == http.MethodPost && isFileRoute(r.URL.Path, _importPath, "/import"):
			most = int64(entity.AccountImportMaxUpload())
		case takesFiles(r.Method, r.URL.Path) && (r.ContentLength < 0 || r.ContentLength > entity.RequestMaxBytes):
			most, rate = int64(entity.AttachmentRequestMaxBytes()), _filesRate
			wait = _uploadGrace + time.Duration(most/rate)*time.Second
		}
		if most == 0 {
			next.ServeHTTP(w, r)
			return
		}
		// Fails only on a writer with no connection behind it.
		conn := http.NewResponseController(w)
		_ = conn.SetReadDeadline(time.Now().Add(wait))
		// One byte more than is taken, for its reader to tell.
		body := &steady{body: http.MaxBytesReader(w, r.Body, most+1), rate: rate, most: wait, deadline: conn.SetReadDeadline}
		name := rand.Text()
		u.held.Store(name, upload{ctx: r.Context(), body: body, size: r.ContentLength})
		defer u.held.Delete(name)
		r = r.Clone(r.Context())
		r.Header.Set(_uploadHeader, name)
		r.Header.Del(fiber.HeaderContentLength)
		size := r.ContentLength
		r.Body, r.ContentLength = http.NoBody, 0
		next.ServeHTTP(w, r)
		// What is left is read, to nowhere: a browser still sending does not
		// read the answer, such as that its session is to be renewed.
		if size <= most {
			_, _ = io.Copy(io.Discard, body)
		}
	})
}

// isFileRoute is whether path is account, or that route of an add-on's kind of
// file, as Fiber matches it: in any case, with a slash at the end or none.
func isFileRoute(path, account, route string) bool {
	path = strings.ToLower(strings.TrimRight(path, "/"))
	rest, isDataFile := strings.CutPrefix(path, _dataFilePath)
	kind, there := strings.CutSuffix(rest, route)
	return path == account || isDataFile && there && kind != "" && !strings.Contains(kind, "/")
}

// takesFiles is whether a request is a new task, a response or a reply, or
// writes or attaches to a Pano doc, as Fiber matches it.
func takesFiles(method, path string) bool {
	path = strings.ToLower(strings.TrimRight(path, "/"))
	if rest, ok := strings.CutPrefix(path, _panoPath); ok {
		parts := strings.Split(rest, "/")
		switch len(parts) {
		case 1:
			return method == http.MethodPost && rest == ""
		case 2:
			return method == http.MethodPut && parts[0] == ""
		}
		return method == http.MethodPost && len(parts) == 3 && parts[0] == "" && parts[1] != "" && parts[2] == "attachments"
	}
	rest, ok := strings.CutPrefix(path, _workspacesPath)
	parts := strings.Split(rest, "/")
	if !ok || method != http.MethodPost || len(parts) < 2 || parts[1] != "tasks" {
		return false
	}
	return len(parts) == 2 || len(parts) == 4 && (parts[3] == "respond" || parts[3] == "reply")
}

// withFiles gives the route its body when it was held back for its size: by
// now who sends it is signed in, and may.
func (h *handler) withFiles(c fiber.Ctx) error {
	if h.uploads == nil {
		return c.Next()
	}
	held, _ := h.uploads.held.Load(c.Get(_uploadHeader))
	up, ok := held.(upload)
	if !ok {
		return c.Next()
	}
	refuse := func(err error) error {
		c.Set(_headerContentType, _mimeJSON)
		e, status := mapper.FromErrorToHTTPResponse(err)
		return c.Status(status).Send(e)
	}
	most := entity.AttachmentRequestMaxBytes()
	if up.size > int64(most) {
		return refuse(entity.ErrFilesTooLarge)
	}
	whole, err := requestbody.Hold(up.body, most)
	if errors.Is(err, entity.ErrFilesTooLarge) || errors.Is(err, entity.ErrAttachmentNotStored) {
		return refuse(err)
	}
	if err != nil {
		return refuse(entity.ErrRequestCutShort)
	}
	defer whole.Close()
	body, leave, err := whole.Turn(up.ctx)
	if err != nil {
		return refuse(err)
	}
	defer leave()
	c.Request().SetBodyRaw(body)
	return c.Next()
}

// download is next with an export for an answer.
func (u *Uploads) download(next http.Handler, w http.ResponseWriter, r *http.Request) {
	name := rand.Text()
	u.held.Store(name, r.Context())
	defer u.held.Delete(name)
	r = r.Clone(r.Context())
	r.Header.Set(_uploadHeader, name)
	conn := http.NewResponseController(w)
	next.ServeHTTP(&steadyAnswer{ResponseWriter: w, conn: conn}, r)
	// The connection's next answer has all the time it needs.
	_ = conn.SetWriteDeadline(time.Time{})
}

// asker is the context of c's request, over once who asked has gone.
func (u *Uploads) asker(c fiber.Ctx) context.Context {
	if u != nil {
		if held, ok := u.held.Load(c.Get(_uploadHeader)); ok {
			if ctx, ok := held.(context.Context); ok {
				return ctx
			}
		}
	}
	return context.Background()
}

// steadyAnswer is an answer that is to be taken steadily, as steady is a body:
// a file waits in memory for who takes it.
type steadyAnswer struct {
	http.ResponseWriter
	conn  *http.ResponseController
	start time.Time
	n     int64
}

func (s *steadyAnswer) Write(p []byte) (int, error) {
	now := time.Now()
	if s.start.IsZero() {
		s.start = now
	}
	until := s.start.Add(_uploadGrace + time.Duration(s.n/_uploadRate)*time.Second)
	if stalled := now.Add(_uploadGrace); stalled.Before(until) {
		// However much was taken before, it is to go on.
		until = stalled
	}
	_ = s.conn.SetWriteDeadline(until)
	n, err := s.ResponseWriter.Write(p)
	s.n += int64(n)
	return n, err
}

func (s *steadyAnswer) Flush() { _ = s.conn.Flush() }

// take is the upload held for c's request, or the body Fiber read.
func (u *Uploads) take(c fiber.Ctx) upload {
	if u != nil {
		if held, ok := u.held.Load(c.Get(_uploadHeader)); ok {
			if up, ok := held.(upload); ok {
				return up
			}
		}
	}
	return upload{body: bytes.NewReader(c.Body()), size: int64(len(c.Body()))}
}

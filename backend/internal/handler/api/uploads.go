// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"crypto/rand"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

const (
	_importPath = _routeBasePath + "/account/import"
	// _uploadHeader names a held upload to its handler. A client's own is
	// dropped, and it could name none: each is random.
	_uploadHeader = "X-Agentrq-Upload"
	// _uploadWait is how long an upload is read for.
	_uploadWait = 5 * time.Minute
)

// Uploads keeps the body of an import's request out of Fiber, which reads a
// body whole, and before anybody is asked who they are: the route reads it
// itself, once the person may import and there is room for it.
type Uploads struct {
	held sync.Map // its name to an upload
}

// upload is a request's body, size long, -1 when it does not say.
type upload struct {
	body io.Reader
	size int64
}

// Handler is next, Fiber, with those bodies held back.
func (u *Uploads) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.EqualFold(strings.TrimRight(r.URL.Path, "/"), _importPath) {
			next.ServeHTTP(w, r)
			return
		}
		// Fails only on a writer with no connection behind it.
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(_uploadWait))
		// One byte more than is taken, for its reader to tell.
		body := http.MaxBytesReader(w, r.Body, entity.AccountImportMaxUpload+1)
		name := rand.Text()
		u.held.Store(name, upload{body: body, size: r.ContentLength})
		defer u.held.Delete(name)
		r = r.Clone(r.Context())
		r.Header.Set(_uploadHeader, name)
		r.Header.Del(fiber.HeaderContentLength)
		size := r.ContentLength
		r.Body, r.ContentLength = http.NoBody, 0
		next.ServeHTTP(w, r)
		// What is left is read, to nowhere: a browser still sending does not
		// read the answer, such as that its session is to be renewed.
		if size <= entity.AccountImportMaxUpload {
			_, _ = io.Copy(io.Discard, body)
		}
	})
}

// take is the upload held for c's request, or the body Fiber read.
func (u *Uploads) take(c fiber.Ctx) upload {
	if u != nil {
		if held, ok := u.held.Load(c.Get(_uploadHeader)); ok {
			return held.(upload)
		}
	}
	return upload{body: bytes.NewReader(c.Body()), size: int64(len(c.Body()))}
}

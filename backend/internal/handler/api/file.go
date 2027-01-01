// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/gofiber/fiber/v3"
)

// The kinds of file the public file routes serve, as they appear in a link:
// <base URL><PublicFilesPrefix>/<kind>/<key>, the layout of the storage dir.
const (
	PublicFilesPrefix    = "/storage"
	PublicFilesArtifacts = entity.PublicFileArtifacts
	PublicFilesSkills    = entity.PublicFileSkills
	PublicFilesPano      = entity.PublicFilePano
	PublicFilesLoginIcon = entity.PublicFileLoginIcon
	PublicFilesAvatars   = entity.PublicFileAvatars
)

// _routePathPublicFile takes every path under the prefix, so that none of
// them falls through to the app shell; publicFilePath decides what is a link.
const _routePathPublicFile = PublicFilesPrefix + "/*"

// publicFilePath is every path a public link can have, character for
// character: fixed segments, fixed lengths, base62 and '-' only. It is matched
// against the path as it arrived, before any decoding, so '%', '.', '//' and
// the like never name a file. It captures the kind and the key.
var publicFilePath = regexp.MustCompile(`^` + PublicFilesPrefix + `/(?:` +
	`(artifacts)/(w-[0-9A-Za-z]{11}/[0-9A-Za-z]{11}/[0-9A-Za-z]{11})` +
	`|(skills)/(u-[0-9A-Za-z]{11}/skill-[0-9A-Za-z]{11}/[0-9A-Za-z]{11})` +
	`|(pano)/(u-[0-9A-Za-z]{11}/pano-[0-9A-Za-z]{11}/[0-9A-Za-z]{11})` +
	`|(login-icons)/([0-9a-f]{16})` +
	`|(avatars)/(u-[0-9A-Za-z]{11}/[0-9a-f]{16}\.png)` +
	`)$`)

// registerPublicFileRoutes serves attachments, skill files and Pano files by their
// public link, with no session: the link is the only credential. It goes on
// the root router, outside /api/v1 and its auth, so that a
// static file server can take the same paths over.
func (h *handler) registerPublicFileRoutes(root fiber.Router) {
	root.Get(_routePathPublicFile, h.getPublicFile())
}

func (h *handler) getPublicFile() fiber.Handler {
	return func(c fiber.Ctx) error {
		// The first of two exact checks; the controller makes the second.
		m := publicFilePath.FindSubmatch(c.Request().URI().PathOriginal())
		if m == nil {
			return c.Status(fiber.StatusNotFound).SendString("Not Found")
		}
		kind, key := string(m[1])+string(m[3])+string(m[5])+string(m[7])+string(m[9]), string(m[2])+string(m[4])+string(m[6])+string(m[8])+string(m[10])
		ctx, cancel := newContext(c)
		defer cancel()
		res, err := h.crud.GetPublicFile(ctx, entity.GetPublicFileRequest{Kind: kind, Key: key})
		if err != nil {
			// The same answer for a bad link and a missing file, so a link cannot be probed.
			return c.Status(fiber.StatusNotFound).SendString("Not Found")
		}
		if res.RedirectURL != "" {
			// The signed link is the same until its slot ends, so the redirect
			// is kept until then, and the file in the browser's cache is read.
			cache := "no-store"
			if d := storage.RedirectCacheFor(res.RedirectURL, time.Now()); d >= time.Second {
				cache = "private, max-age=" + strconv.Itoa(int(d/time.Second))
			}
			c.Set(fiber.HeaderCacheControl, cache)
			return c.Redirect().Status(fiber.StatusFound).To(res.RedirectURL)
		}
		c.Set(fiber.HeaderContentDisposition, sandboxFile(c, res.ContentType))
		// A blob is never rewritten, only replaced under a new key.
		c.Set(fiber.HeaderCacheControl, "public, max-age=86400, immutable")
		return sendRange(c, res.Data)
	}
}

// sendRange answers with data, or the one part of it a Range header asks for:
// Safari plays no audio or video without, and other browsers cannot skip ahead.
// Any other header, If-Range included as no version is ever sent, gets it whole.
func sendRange(c fiber.Ctx, data []byte) error {
	c.Set(fiber.HeaderAcceptRanges, "bytes")
	if c.Method() != fiber.MethodGet || c.Get(fiber.HeaderRange) == "" || c.Get(fiber.HeaderIfRange) != "" {
		return c.Send(data)
	}
	rng, err := c.Range(int64(len(data)))
	if errors.Is(err, fiber.ErrRequestedRangeNotSatisfiable) {
		// Range has set the status and the size.
		return c.Send(nil)
	}
	if err != nil || len(rng.Ranges) != 1 {
		return c.Status(fiber.StatusOK).Send(data)
	}
	part := rng.Ranges[0]
	c.Set(fiber.HeaderContentRange, fmt.Sprintf("bytes %d-%d/%d", part.Start, part.End, len(data)))
	return c.Status(fiber.StatusPartialContent).Send(data[part.Start : part.End+1])
}

// sandboxFile sets the headers every route serving a stored file sends, and
// returns the disposition to send it with. The file is only ever a harmless
// type (see storage.SafeContentType), never sniffed into something else, and
// in a sandbox that runs no script even so: a file is uploaded by whoever
// wrote the task, and is read on the app's origin with the reader's session.
func sandboxFile(c fiber.Ctx, contentType string) string {
	ct := storage.SafeContentType(contentType)
	c.Set(fiber.HeaderContentType, ct)
	// One person's file: the browser's own cache must not show it again after
	// they sign out. The public route, whose link is the credential, says
	// otherwise after this.
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	c.Set(fiber.HeaderXContentTypeOptions, "nosniff")
	c.Set(fiber.HeaderContentSecurityPolicy, "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; sandbox")
	if ct == "application/octet-stream" {
		return "attachment"
	}
	return "inline"
}

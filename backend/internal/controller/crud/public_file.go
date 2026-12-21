// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"net/http"
	"regexp"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// PublicFileController reads the files anyone holding a link may read.
type PublicFileController interface {
	GetPublicFile(ctx context.Context, req entity.GetPublicFileRequest) (*entity.GetPublicFileResponse, error)
}

// The keys a public link may name, exactly as the server makes them: every
// segment a base62 monoflake id of fixed length.
var publicFileKeys = map[string]*regexp.Regexp{
	entity.PublicFileArtifacts: regexp.MustCompile(`^w-[0-9A-Za-z]{11}/[0-9A-Za-z]{11}/[0-9A-Za-z]{11}$`),
	entity.PublicFileSkills:    regexp.MustCompile(`^u-[0-9A-Za-z]{11}/skill-[0-9A-Za-z]{11}/[0-9A-Za-z]{11}$`),
	entity.PublicFilePano:      regexp.MustCompile(`^u-[0-9A-Za-z]{11}/pano-[0-9A-Za-z]{11}/[0-9A-Za-z]{11}$`),
	entity.PublicFileLoginIcon: regexp.MustCompile(`^[0-9a-f]{16}$`),
	entity.PublicFileAvatars:   regexp.MustCompile(`^u-[0-9A-Za-z]{11}/[0-9a-f]{16}\.png$`),
}

// publicFileRedirectTTL is how long a link the public file route redirects
// to reads its file: signed at each request and never stored, it needs only
// to outlast the read, a video's included.
const publicFileRedirectTTL = time.Hour

// GetPublicFile reads an attachment, a skill file, a Pano file, a sign-in icon or a sign-in picture by the key in its public
// link. Anything that is not such a key is not found, whatever is on disk.
func (c *controller) GetPublicFile(_ context.Context, req entity.GetPublicFileRequest) (*entity.GetPublicFileResponse, error) {
	pattern, ok := publicFileKeys[req.Kind]
	if !ok || !pattern.MatchString(req.Key) {
		return nil, base.ErrNotFound
	}
	store := c.storage
	switch req.Kind {
	case entity.PublicFileSkills:
		store = c.skillStorage
	case entity.PublicFilePano:
		store = c.panoStorage
	case entity.PublicFileLoginIcon:
		store = c.loginIconStorage
	case entity.PublicFileAvatars:
		store = c.avatarStorage
	}
	if store == nil {
		return nil, base.ErrNotFound
	}
	if r, ok := store.(storage.Redirector); ok {
		ct := ""
		if req.Kind == entity.PublicFileSkills {
			ct = skillContentType
		}
		// A link that cannot be signed still leaves the bytes to send.
		if link, err := r.RedirectURL(req.Key, ct, publicFileRedirectTTL); err == nil && link != "" {
			return &entity.GetPublicFileResponse{RedirectURL: link}, nil
		}
	}
	data, err := store.LoadRaw(req.Key)
	if err != nil {
		return nil, base.ErrNotFound
	}
	contentType := skillContentType
	if req.Kind != entity.PublicFileSkills {
		// Nothing but the bytes is known here, so the type is sniffed, and only a harmless one is kept.
		contentType = storage.SafeContentType(http.DetectContentType(data))
	}
	return &entity.GetPublicFileResponse{Data: data, ContentType: contentType}, nil
}

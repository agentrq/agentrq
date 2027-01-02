// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package storage

import (
	"cmp"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

// Publisher is a Service whose blobs anyone can also read, at a public URL.
type Publisher interface {
	// SavePublic saves a blob served with contentType and returns its URL.
	SavePublic(id, dataBase64, contentType string) (string, error)
	// PublicURL is where the blob kept under id can be read.
	PublicURL(id string) string
}

// PublicURL is where anyone can read the blob svc keeps under id, or "" when
// svc keeps it private.
func PublicURL(svc Service, id string) string {
	p, ok := svc.(Publisher)
	if !ok {
		return ""
	}
	return p.PublicURL(id)
}

// Redirector is a store whose blobs are read from elsewhere, at a link it
// signs for a moment: the public file routes send the reader there rather
// than the bytes. RedirectURL reads the blob under id for ttl, served as
// contentType when that is set.
type Redirector interface {
	RedirectURL(id, contentType string, ttl time.Duration) (string, error)
}

// Relinker is a Publisher whose links have moved: CurrentURL is the link
// that reads the blob kept under id now, or "" when one stored before still
// does.
type Relinker interface {
	CurrentURL(id string) string
}

// ReadURL is a link to read the blob svc keeps under id: stored, the link
// saved with it, unless svc has moved its links since. It is a lasting
// link, never a signed one: an agent may paste it anywhere.
func ReadURL(svc Service, id, stored string) string {
	if r, ok := svc.(Relinker); ok {
		if link := r.CurrentURL(id); link != "" {
			return link
		}
	}
	return stored
}

// ShareURL is a lasting link anyone can read the blob svc keeps under id at, ""
// when svc keeps it private: the bucket's when it has a publicUrl, else the
// server's own. saved is the link saved with the blob, if any. One saved
// elsewhere than in the bucket, such as before the publicUrl, says nothing of
// where the blob is now, so it gets the server's too, which finds it.
func ShareURL(svc Service, id, saved string) string {
	if b, ok := svc.(interface{ bucketURL(id, saved string) string }); ok {
		if link := b.bucketURL(id, saved); link != "" {
			return link
		}
	}
	return PublicURL(svc, id)
}

// WithFallback is primary, except that a blob primary does not have is read
// or deleted from fallback: where it was kept before primary took over. New
// blobs only ever go to primary.
func WithFallback(primary, fallback Service) Service {
	return &fallbackService{primary: primary, fallback: fallback}
}

// WithFlatOwners is WithFallback for attachments, whose older files are kept
// flat, found by their id alone: owner is the account such a file is, 0 for
// nobody's, and no other reads or deletes it.
func WithFlatOwners(primary, fallback Service, owner func(id string) int64) Service {
	return &fallbackService{primary: primary, fallback: fallback, flatOwner: owner}
}

type fallbackService struct {
	primary, fallback Service
	flatOwner         func(id string) int64
	merged            func(workspaceID int64) []int64
}

// FindMerged has a file with no link looked for under the workspaces merged into
// its own too, which merged answers: theirs stay where they are. Call it before
// svc, one of WithFlatOwners, is used.
func FindMerged(svc Service, merged func(workspaceID int64) []int64) {
	svc.(*fallbackService).merged = merged
}

// Merged are the workspaces merged into workspaceID.
func (s *fallbackService) Merged(workspaceID int64) []int64 {
	if s.merged == nil {
		return nil
	}
	return s.merged(workspaceID)
}

// OwnsFlat reports whether the file kept flat under id is the account's.
func (s *fallbackService) OwnsFlat(userID int64, id string) bool {
	return userID != 0 && s.flatOwner != nil && s.flatOwner(id) == userID
}

func (s *fallbackService) Save(id, dataBase64 string) error { return s.primary.Save(id, dataBase64) }

// SavePublic keeps the primary's links, so wrapping never hides them.
func (s *fallbackService) SavePublic(id, dataBase64, contentType string) (string, error) {
	if p, ok := s.primary.(Publisher); ok {
		return p.SavePublic(id, dataBase64, contentType)
	}
	return "", s.primary.Save(id, dataBase64)
}

func (s *fallbackService) PublicURL(id string) string { return PublicURL(s.primary, id) }

// RedirectURL is the primary's, as a link reads only what the primary keeps.
func (s *fallbackService) RedirectURL(id, contentType string, ttl time.Duration) (string, error) {
	if r, ok := s.primary.(Redirector); ok {
		return r.RedirectURL(id, contentType, ttl)
	}
	return "", nil
}

func (s *fallbackService) CurrentURL(id string) string {
	if r, ok := s.primary.(Relinker); ok {
		return r.CurrentURL(id)
	}
	return ""
}

func (s *fallbackService) bucketURL(id, saved string) string { return ShareURL(s.primary, id, saved) }

// SaveBlob saves a blob served with contentType and returns its public URL,
// or "" when svc keeps blobs to be read through the server only.
func SaveBlob(svc Service, id, dataBase64, contentType string) (string, error) {
	if p, ok := svc.(Publisher); ok {
		return p.SavePublic(id, dataBase64, contentType)
	}
	return "", svc.Save(id, dataBase64)
}

// inlineTypes are the content types a public file may be shown as in a
// browser. None of them can run script on the origin serving it.
var inlineTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "image/bmp": true, "image/avif": true,
	"application/pdf": true, "text/plain": true, "text/plain; charset=utf-8": true,
}

// SafeContentType is contentType when a browser may show it, and
// application/octet-stream otherwise, so that HTML, SVG and the like
// uploaded as an attachment download rather than render.
func SafeContentType(contentType string) string {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	// A bucket takes only a short header of printable ASCII.
	media := strings.HasPrefix(ct, "video/") || strings.HasPrefix(ct, "audio/")
	plain := len(ct) <= 255 && !strings.ContainsFunc(ct, func(r rune) bool { return r < ' ' || r > '~' })
	if inlineTypes[ct] || media && plain {
		return ct
	}
	return octetStream
}

const octetStream = "application/octet-stream"

// mediaTypes are the types of the files a browser shows, by the ending of
// their name. The frontend's MEDIA_TYPES (useAttachmentDownload.js) is the same list.
var mediaTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".bmp": "image/bmp", ".avif": "image/avif",
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".aac": "audio/aac", ".wav": "audio/wav", ".flac": "audio/flac", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".opus": "audio/ogg", ".weba": "audio/webm",
	".mp4": "video/mp4", ".m4v": "video/mp4", ".mov": "video/quicktime", ".webm": "video/webm", ".ogv": "video/ogg",
	".pdf": "application/pdf",
}

// FileType is contentType, or, for a file sent without a type of its own, the
// media type its name says: Safari plays nothing served as octet-stream.
func FileType(contentType, filename string) string {
	if ct := strings.ToLower(strings.TrimSpace(contentType)); ct != "" && ct != octetStream {
		return contentType
	}
	return cmp.Or(mediaTypes[strings.ToLower(filepath.Ext(filename))], contentType)
}

// NewNestedPublic is NewNested for blobs anyone can read, at urlBase followed
// by the blob's key. Something must serve them there; see the public file
// routes of the API handler.
func NewNestedPublic(baseDir, urlBase string) (Service, error) {
	s, err := NewNested(baseDir)
	if err != nil {
		return nil, err
	}
	return &localPublic{Service: s, urlBase: strings.TrimRight(urlBase, "/")}, nil
}

type localPublic struct {
	Service
	urlBase string
}

func (s *localPublic) SavePublic(id, dataBase64, _ string) (string, error) {
	if err := s.Save(id, dataBase64); err != nil {
		return "", err
	}
	return PublicURL(s, id), nil
}

func (s *localPublic) PublicURL(id string) string { return s.urlBase + "/" + escapeKey(id) }

// escapeKey escapes each segment of a slash-separated key for a URL path.
func escapeKey(key string) string {
	segs := strings.Split(key, "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return strings.Join(segs, "/")
}

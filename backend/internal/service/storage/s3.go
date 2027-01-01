// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package storage

import (
	"cmp"
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/s3"
)

// _s3Timeout bounds each call, since the Service interface carries no context.
const _s3Timeout = 30 * time.Second

type s3Service struct {
	client    s3.Service
	namespace string
	// large is how long a blob may take to go or come, 0 for _s3Timeout.
	large time.Duration
}

func (s *s3Service) transfer() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), cmp.Or(s.large, _s3Timeout))
}

// NewS3 stores blobs as private objects under namespace in an S3 bucket.
// An id may be a slash-separated path, as with NewNested.
func NewS3(client s3.Service, namespace string) Service {
	return &s3Service{client: client, namespace: namespace}
}

// NewS3Large is NewS3 for blobs so large that each may take up to within to go
// or come.
func NewS3Large(client s3.Service, namespace string, within time.Duration) Service {
	return &s3Service{client: client, namespace: namespace, large: within}
}

// NewS3Public is NewS3 for blobs anyone holding a link may read, such as
// attachments: each one is stored with its own content type. The link is
// under the bucket's publicUrl when it has one, which must then let anyone
// read under namespace. Otherwise it is urlBase followed by the key, where
// the server's public file routes redirect to a link signed for the moment,
// and the bucket stays private. No object ACL is set, since many buckets and S3-compatible stores
// refuse them.
func NewS3Public(client s3.Service, namespace, urlBase string) Service {
	return &publicS3Service{s3Service: s3Service{client: client, namespace: namespace}, urlBase: strings.TrimRight(urlBase, "/")}
}

// NewS3PublicLarge is NewS3Public for blobs that may each take up to within to
// go or come.
func NewS3PublicLarge(client s3.Service, namespace, urlBase string, within time.Duration) Service {
	return &publicS3Service{s3Service: s3Service{client: client, namespace: namespace, large: within}, urlBase: strings.TrimRight(urlBase, "/")}
}

type publicS3Service struct {
	s3Service
	urlBase string
}

func (s *publicS3Service) SavePublic(id, dataBase64, contentType string) (string, error) {
	if err := s.put(id, dataBase64, SafeContentType(contentType)); err != nil {
		return "", err
	}
	return PublicURL(s, id), nil
}

func (s *publicS3Service) PublicURL(id string) string {
	if link := s.client.PublicURL(context.Background(), s.namespace, id); link != "" {
		return link
	}
	return s.urlBase + "/" + escapeKey(id)
}

// RedirectURL is a link signed for ttl that reads the blob from the bucket,
// served as contentType when that is set: the public file routes send the
// reader there rather than the bytes. It is "" when the bucket does not
// hold the blob.
func (s *publicS3Service) RedirectURL(id, contentType string, ttl time.Duration) (string, error) {
	if err := validKey(id); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), _s3Timeout)
	defer cancel()
	// A key the bucket does not hold, such as a file kept on disk before the
	// store moved to S3, is left to LoadRaw and its fallback.
	if ok, err := s.client.Has(ctx, s.namespace, id); err != nil || !ok {
		return "", err
	}
	return s.client.SignedURL(ctx, s.namespace, id, contentType, ttl)
}

// CurrentURL is the server's link to the blob when the bucket has no
// publicUrl: one stored before the server served the bucket's objects
// points at the bucket itself, which may be private.
func (s *publicS3Service) CurrentURL(id string) string {
	if validKey(id) != nil || s.client.PublicURL(context.Background(), s.namespace, id) != "" {
		return ""
	}
	return s.urlBase + "/" + escapeKey(id)
}

func (s *publicS3Service) bucketURL(id, saved string) string {
	link := s.client.PublicURL(context.Background(), s.namespace, id)
	if link == "" || saved == "" || saved == link {
		return link
	}
	return s.urlBase + "/" + escapeKey(id)
}

func (s *s3Service) Save(id string, dataBase64 string) error {
	return s.put(id, dataBase64, octetStream)
}

func (s *s3Service) put(id, dataBase64, contentType string) error {
	data, err := base64.StdEncoding.DecodeString(dataBase64)
	if err != nil {
		return fmt.Errorf("decode base64: %w", err)
	}
	return s.saveRaw(id, data, contentType)
}

func (s *s3Service) saveRaw(id string, data []byte, contentType string) error {
	if err := validKey(id); err != nil {
		return err
	}
	ctx, cancel := s.transfer()
	defer cancel()
	// A reader sent to the bucket gets the object as stored, without the
	// headers sandboxFile adds, so it is stored as a type no browser runs.
	_, err := s.client.PutPrivate(ctx, s.namespace, id, data, SafeContentType(contentType))
	return err
}

func (s *s3Service) Load(id string) (string, error) {
	data, err := s.LoadRaw(id)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(data), nil
}

func (s *s3Service) LoadRaw(id string) ([]byte, error) {
	if err := validKey(id); err != nil {
		return nil, err
	}
	ctx, cancel := s.transfer()
	defer cancel()
	return s.client.Get(ctx, s.namespace, id)
}

func (s *s3Service) Delete(id string) error {
	if err := validKey(id); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), _s3Timeout)
	defer cancel()
	return s.client.Delete(ctx, s.namespace, id)
}

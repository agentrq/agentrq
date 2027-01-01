// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/avatar"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/image"
	"github.com/agentrq/agentrq/backend/internal/service/s3"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/agentrq/agentrq/backend/storedlink"
)

// bucketConfig is the s3 section, and whether it names a bucket: then
// sign-in pictures and sign-in providers' icons are kept there. The endpoint
// may be left to AWS's own.
func bucketConfig(c config.Service) (s3.Params, bool, error) {
	var cfg s3.Config
	if err := c.Populate("s3", &cfg); err != nil {
		return s3.Params{}, false, err
	}
	return s3.Params{Config: c}, strings.TrimSpace(cfg.Bucket) != "", nil
}

// moveBucketLinks moves links saved at the bucket's own address, which
// earlier versions gave every file in a bucket with no publicUrl, to
// filesURL, where the server now sends a reader on to a signed link: the
// bucket may be private now. That address is <endpoint>/<bucket>, or one of
// AWS's for the bucket, as an endpoint that was AWS's may have been cleared
// for the default. Only what the bucket holds now moves: sign-in pictures
// and icons, and each store whose storage is s3. Nothing moves with a
// publicUrl, whose links still hold. An s3 section that does not read
// moves nothing: checkConfig has refused it.
func moveBucketLinks(c config.Service, filesURL string) {
	var cfg s3.Config
	if c.Populate("s3", &cfg) != nil || strings.TrimSpace(cfg.PublicURL) != "" || strings.TrimSpace(cfg.Bucket) == "" {
		storedlink.SetMoves()
		return
	}
	b, region := url.PathEscape(cfg.Bucket), strings.TrimSpace(cfg.Region)
	endpoint := strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	bases := []string{
		endpoint + "/" + b,
		"https://s3." + region + ".amazonaws.com/" + b,
		"https://s3.amazonaws.com/" + b,
		"https://" + b + ".s3." + region + ".amazonaws.com",
		"https://" + b + ".s3.amazonaws.com",
	}
	if endpoint == "" {
		bases = bases[1:]
	}
	// Each namespace is also the public file route's kind.
	namespaces := []string{avatarS3Namespace, loginIconS3Namespace}
	for section, ns := range map[string]string{"artifacts": attachmentS3Namespace, "skills": skillS3Namespace, "pano": panoS3Namespace} {
		var store BlobStorageConfig
		if c.Populate(section, &store) == nil && strings.EqualFold(strings.TrimSpace(store.Storage), blobStorageS3) {
			namespaces = append(namespaces, ns)
		}
	}
	var moves []storedlink.Move
	for _, base := range bases {
		for _, ns := range namespaces {
			moves = append(moves, storedlink.Move{From: base + "/" + ns, To: filesURL + "/" + ns})
		}
	}
	storedlink.SetMoves(moves...)
}

// avatarS3Namespace is the key prefix sign-in pictures get in the bucket.
const avatarS3Namespace = "avatars"

// newAvatarStorage keeps sign-in pictures in the bucket under avatars, linked
// at urlBase, where the public file route reads them, unless the bucket has a
// publicUrl. Without a bucket it is nil.
func newAvatarStorage(c config.Service, urlBase string) (storage.Service, error) {
	params, ok, err := bucketConfig(c)
	if err != nil || !ok {
		return nil, err
	}
	client, err := newS3(params)
	if err != nil {
		return nil, fmt.Errorf("s3: %w", err)
	}
	return storage.NewS3Public(client, avatarS3Namespace, urlBase), nil
}

// outsideClient is what push and sign-in pictures are fetched with in place of
// their own guarded clients: nil, which keeps those, except in a test, whose
// stand-ins answer on the default transport.
func outsideClient(inTest bool) *http.Client {
	if !inTest {
		return nil
	}
	return &http.Client{Timeout: outsideTimeout}
}

// outsideTimeout bounds a request to a test's stand-in.
const outsideTimeout = 10 * time.Second

// newAvatars copies sign-in pictures into store, fetched with client. Without
// a store it is nil, and a user's picture stays the provider's link.
func newAvatars(store storage.Service, img image.Service, client *http.Client) avatar.Service {
	if store == nil {
		return nil
	}
	return avatar.New(avatar.Params{Storage: store, Image: img, HTTPClient: client})
}

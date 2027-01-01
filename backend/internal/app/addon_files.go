// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"encoding/base64"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/service/s3"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// addOnFilesDir is the folder under storage.dir an add-on's own files are
// kept in on disk, one folder per add-on, apart from addOnDataDir.
const addOnFilesDir = "addon-files"

// checkFilesLike refuses an add-on whose files are to be kept like a kind
// of the server's files it does not have.
func checkFilesLike(a addon.AddOn) error {
	if a.FilesLike != "" && !slices.Contains(clusterBlobStores, a.FilesLike) {
		return fmt.Errorf("add-on %s: its files are kept like %q, which is not one of %s", a.Name, a.FilesLike, strings.Join(clusterBlobStores, ", "))
	}
	return nil
}

// files is a's own file store: on S3 under addon-<name> when the kind of
// files it names is, on disk under <storage.dir>/addon-files/<name>/
// otherwise; nil when it names none.
func (s *addOnServices) files(a addon.AddOn) (addon.Files, error) {
	if a.FilesLike == "" {
		return nil, nil
	}
	if err := checkFilesLike(a); err != nil {
		return nil, err
	}
	svc, err := newBlobStorage(s.cfg.ConfigSvc, a.FilesLike,
		func() (storage.Service, error) {
			return storage.NewNested(filepath.Join(s.storageDir, addOnFilesDir, a.Name))
		},
		func(client s3.Service) storage.Service { return storage.NewS3(client, "addon-"+a.Name) })
	if err != nil {
		return nil, fmt.Errorf("add-on %s files: %w", a.Name, err)
	}
	return addOnFiles{svc: svc, refusals: &storage.Refusals{}}, nil
}

// addOnFileKey is a key Files takes: a slash-separated path of letters,
// digits, '-', '_' and '.'.
var addOnFileKey = regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$`)

// addOnFiles is an add-on's file store over one of the server's.
type addOnFiles struct {
	svc      storage.Service
	refusals *storage.Refusals
}

func checkFileKey(key string) error {
	if !addOnFileKey.MatchString(key) {
		return fmt.Errorf("file key %q: want a slash-separated path of letters, digits, '-', '_' and '.'", key)
	}
	for _, part := range strings.Split(key, "/") {
		if part == "." || part == ".." {
			return fmt.Errorf("file key %q: a part may not be . or ..", key)
		}
	}
	return nil
}

func (f addOnFiles) Save(key string, data []byte) error {
	if err := checkFileKey(key); err != nil {
		return err
	}
	return f.svc.Save(key, base64.StdEncoding.EncodeToString(data))
}

func (f addOnFiles) Load(key string) ([]byte, error) {
	if err := checkFileKey(key); err != nil {
		return nil, err
	}
	return f.refusals.LoadRaw(f.svc, key)
}

func (f addOnFiles) Delete(key string) error {
	if err := checkFileKey(key); err != nil {
		return err
	}
	return f.svc.Delete(key)
}

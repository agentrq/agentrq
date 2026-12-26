// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/controller/rekey"
	"github.com/agentrq/agentrq/backend/internal/repository/appconfigs"
	"github.com/agentrq/agentrq/backend/internal/repository/sealed"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// DevKey is the encryption key `make dev` starts the server with: the one
// rekey.DevKey keeps in file. It answers none where the env or yaml sets a
// key. The database is opened as it is, not migrated: a build with add-ons
// moves their data as it migrates, and this command is built without them.
func DevKey(ctx context.Context, cfgSvc config.Service, file string) (string, error) {
	cfg, err := LoadConfig(cfgSvc)
	if err != nil || ownKeySet(cfg) {
		return "", err
	}
	b, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	kept := strings.TrimSpace(string(b))
	db, err := openDatabase(cfgSvc)
	if err != nil {
		return "", err
	}
	if db == nil {
		return "", errNoDatabase
	}
	defer db.Close(context.Background())
	key, err := rekey.DevKey(ctx, sealed.New(db), appconfigs.New(db).Unused, kept)
	if err != nil || key == "" || key == kept {
		return key, err
	}
	return key, os.WriteFile(file, []byte(key+"\n"), 0o600)
}

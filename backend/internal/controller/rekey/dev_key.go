// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package rekey

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"slices"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/sealed"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

// DevKey is the key a development server is to keep its database under, given
// the one kept from an earlier run: that one or a new one while the database
// is new, and after that the kept one only if it opens the settings stored
// there. It answers none otherwise, so the server runs as it did. The database
// itself is asked, as only it tells one that has run from one a refused start
// left behind. unused is the config repository's.
func DevKey(ctx context.Context, values sealed.Repository, unused func(context.Context) (bool, error), kept string) (string, error) {
	var tables []string
	var settings []sealed.Row
	err := values.Read(ctx, func(tx sealed.Tx) (err error) {
		if tables, err = tx.Tables(); err != nil {
			return err
		}
		settings, err = tx.Rows(CoreColumns()[0])
		return err
	})
	if err != nil {
		return "", err
	}
	if len(settings) > 0 {
		if _, err := (security.Keys{Current: kept}).Decrypt(settings[0].Value, settings[0].Nonce); err != nil {
			return "", nil
		}
		return kept, nil
	}
	// A database with no table at all is new. One with tables and none for the
	// config is from before it was stored, and has run or not: left alone.
	if len(tables) > 0 {
		if !slices.Contains(tables, model.AppConfiguration{}.TableName()) {
			return "", nil
		}
		if ok, err := unused(ctx); !ok {
			return "", err
		}
	}
	if kept != "" {
		return kept, nil
	}
	random := make([]byte, 16)
	rand.Read(random) // never fails
	return hex.EncodeToString(random), nil
}

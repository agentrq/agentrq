// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package addontest helps an add-on's tests run on the server's own schema.
package addontest

import (
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Migrate creates the server's own tables in db, as the server migrates
// them, so an add-on that reads or writes them is tested on what they are,
// and a change to them that it does not follow fails its tests.
func Migrate(db *gorm.DB) error { return db.AutoMigrate(model.Migrated()...) }

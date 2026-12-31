// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package maintenance

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"

	"gorm.io/gorm/schema"
)

// Release names a version and the tables of models, an add-on's too: only the
// one that switched maintenance on starts in it.
func Release(version string, models []any) string {
	sum := sha256.New()
	var parsed sync.Map
	for _, m := range models {
		// One that cannot be parsed fails the migration, which says so.
		if s, err := schema.Parse(m, &parsed, schema.NamingStrategy{}); err == nil {
			fmt.Fprintln(sum, s.Table)
			for _, f := range s.Fields {
				fmt.Fprintln(sum, f.DBName, f.DataType, f.Tag.Get("gorm"))
			}
		}
	}
	return version + " (" + hex.EncodeToString(sum.Sum(nil)[:6]) + ")"
}

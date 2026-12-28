// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"maps"
	"testing"

	"gorm.io/gorm"
)

func TestAgentTokenNumbers(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		if all, err := r.ListAgentTokenNumbers(ctx); err != nil || len(all) != 0 {
			t.Fatalf("before anybody left: %v, %v", all, err)
		}
		for i, userID := range []int64{5, 5, 7} {
			want := []int64{1, 2, 1}[i]
			if n, err := r.RaiseAgentTokenNumber(ctx, userID); err != nil || n != want {
				t.Errorf("account %d raised to %d, %v; want %d", userID, n, err, want)
			}
		}
		if all, err := r.ListAgentTokenNumbers(ctx); err != nil || !maps.Equal(all, map[int64]int64{5: 2, 7: 1}) {
			t.Errorf("listed %v, %v", all, err)
		}
		for userID, want := range map[int64]int64{5: 2, 9: 0} {
			if n, err := r.AgentTokenNumber(ctx, userID); err != nil || n != want {
				t.Errorf("account %d is at %d, %v; want %d", userID, n, err, want)
			}
		}
		raw, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		raw.Close()
		if _, err := r.ListAgentTokenNumbers(ctx); err == nil {
			t.Error("a failed read answered none")
		}
	})
}

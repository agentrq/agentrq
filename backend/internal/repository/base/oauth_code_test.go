// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm"
)

func TestRedeemOAuthCode(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.OAuthCodeRedemption{}); err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		redeem := func(id string, at time.Time) bool {
			t.Helper()
			first, err := r.RedeemOAuthCode(ctx, model.OAuthCodeRedemption{CodeID: id, RedeemedAt: at}, at.Add(-time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			return first
		}
		if !redeem("a", teamT0) || redeem("a", teamT0) || !redeem("b", teamT0.Add(time.Minute)) {
			t.Error("want a once, and b")
		}
		redeem("c", teamT0.Add(61*time.Minute))
		var left []string
		if err := db.Model(&model.OAuthCodeRedemption{}).Order("code_id").Pluck("code_id", &left).Error; err != nil {
			t.Fatal(err)
		}
		if len(left) != 2 || left[0] != "b" || left[1] != "c" {
			t.Errorf("kept %v, want b and c", left)
		}

		var won atomic.Int32
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				if first, err := r.RedeemOAuthCode(ctx, model.OAuthCodeRedemption{CodeID: "raced", RedeemedAt: teamT0}, teamT0.Add(-time.Hour)); err == nil && first {
					won.Add(1)
				}
			})
		}
		wg.Wait()
		if won.Load() != 1 {
			t.Errorf("%d of 8 redeemed one code at once, want 1", won.Load())
		}
	})
}

func TestRedeemOAuthCodeFailure(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		// No table.
		if first, err := r.RedeemOAuthCode(context.Background(), model.OAuthCodeRedemption{CodeID: "a", RedeemedAt: teamT0}, teamT0); err == nil || first {
			t.Errorf("= %v, %v, want an error", first, err)
		}
	})
}

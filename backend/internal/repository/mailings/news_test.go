// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailings

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func forNews(t *testing.T, db *gorm.DB, values map[int64]string) {
	t.Helper()
	if err := db.AutoMigrate(&model.AccountSetting{}); err != nil {
		t.Fatal(err)
	}
	for id, value := range values {
		if err := db.Create(&model.AccountSetting{UserID: id, Name: model.NewsSettings, Value: value}).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestOnlyASavedYesIsSentNews(t *testing.T) {
	forEachDB(t, []int64{10, 11, 12, 13}, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		forNews(t, db, map[int64]string{10: `{"news":"on","other":"x"}`, 11: `{"news":"off"}`, 12: `{"news":"on"}`})
		// Another group's "on" is not a yes.
		if err := db.Create(&model.AccountSetting{UserID: 13, Name: "display_settings", Value: `{"news":"on"}`}).Error; err != nil {
			t.Fatal(err)
		}
		if n, err := r.Subscribers(ctx); err != nil || n != 2 {
			t.Fatal(n, err)
		}
		for id, want := range map[int64]bool{10: true, 11: false, 12: true, 13: false, 99: false} {
			if wants, err := r.WantsNews(ctx, id); err != nil || wants != want {
				t.Errorf("%d: %v, %v", id, wants, err)
			}
		}

		if err := r.Draft(ctx, model.Mailing{ID: 1, AdminID: 7, Kind: model.MailingNews, Subject: "s", Body: "b"}); err != nil {
			t.Fatal(err)
		}
		m, err := r.Start(ctx, 1, 7)
		if err != nil || m.Recipients != 2 {
			t.Fatalf("%+v, %v", m, err)
		}
		var ids []int64
		if err := db.Model(&model.MailingDelivery{}).Order("user_id").Pluck("user_id", &ids).Error; err != nil || len(ids) != 2 || ids[0] != 10 || ids[1] != 12 {
			t.Fatal(ids, err)
		}
	})
}

func TestEndingNewsKeepsTheRestAndWritesNoRow(t *testing.T) {
	forEachDB(t, nil, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		forNews(t, db, map[int64]string{10: `{"news":"on","other":"x"}`, 11: `{"news":"off"}`})
		for id, want := range map[int64]bool{10: true, 11: false, 99: false} {
			if ended, err := r.EndNews(ctx, id); err != nil || ended != want {
				t.Errorf("%d: %v, %v", id, ended, err)
			}
		}
		if ended, err := r.EndNews(ctx, 10); err != nil || ended {
			t.Fatal("ended twice", err)
		}
		var rows []model.AccountSetting
		if err := db.Order("user_id").Find(&rows).Error; err != nil || len(rows) != 2 {
			t.Fatal(rows, err)
		}
		var saved map[string]string
		if err := json.Unmarshal([]byte(rows[0].Value), &saved); err != nil || saved["news"] != "off" || saved["other"] != "x" {
			t.Fatal(saved, err)
		}
	})
}

func TestNewsForNobodyAndABrokenRow(t *testing.T) {
	forEachDB(t, []int64{10}, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		forNews(t, db, nil)
		if err := r.Draft(ctx, model.Mailing{ID: 1, AdminID: 7, Kind: model.MailingNews, Subject: "s", Body: "b"}); err != nil {
			t.Fatal(err)
		}
		m, err := r.Start(ctx, 1, 7)
		if !errors.Is(err, ErrNobody) || m.Kind != model.MailingNews {
			t.Fatalf("%+v, %v", m, err)
		}
		// Not JSON, though it reads as a yes: an error, not a silent "done".
		if err := db.Create(&model.AccountSetting{UserID: 10, Name: model.NewsSettings, Value: `"news":"on"`}).Error; err != nil {
			t.Fatal(err)
		}
		if ended, err := r.EndNews(ctx, 10); err == nil || ended {
			t.Fatal(ended, err)
		}
	})
}

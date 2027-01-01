// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailing

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

var errAddOn = errors.New("the add-on failed")

// Where an add-on has news go to everybody, its email says so, and the link in
// one is heard by the add-on too.
func TestNewsToAll(t *testing.T) {
	forEachWorld(t, 3, func(t *testing.T, w *world) {
		var no []int64
		var fails error
		w.news = &addon.News{
			Everybody: true,
			Sender:    "Example Ltd., 1 Main St.",
			Refused:   func(*gorm.DB, []addon.User) ([]int64, error) { return no, fails },
			Chose: func(_ context.Context, p addon.User, on, byLink bool) error {
				if fails == nil && !on && byLink {
					no = append(no, p.ID)
				}
				return fails
			},
		}
		c := w.server(true)
		o, err := c.Overview(bg, adminID)
		if err != nil || o.NewsRecipients != 3 || !o.NewsToAll {
			t.Fatalf("%+v, %v", o, err)
		}
		w.newsStarted(c)
		if err := c.Unsubscribe(bg, security.NewsToken("secret", 101)); err != nil || !slices.Equal(no, []int64{101}) {
			t.Fatal(no, err)
		}
		w.sendAll(c)
		if got := w.mails.Recipients(); !slices.Equal(got, []string{address(100), address(102)}) {
			t.Fatal(got)
		}
		if _, text := parsed(t, w.mails.Messages()[0]); !strings.Contains(text, "\n-- \nExample Ltd., 1 Main St. "+_newsToAllFooter+"Unsubscribe: ") || strings.Contains(text, "asked for") {
			t.Fatal(text)
		}
		// What the add-on could not take is not said to be done.
		fails = errAddOn
		if err := c.Unsubscribe(bg, security.NewsToken("secret", 100)); !errors.Is(err, errAddOn) {
			t.Fatal(err)
		}
		var saved int64
		if err := w.db.Model(&model.AccountSetting{}).Where("user_id = 100").Count(&saved).Error; err != nil || saved != 0 {
			t.Fatal(saved, err)
		}

		fails, no = nil, []int64{100, 101, 102}
		tested, err := c.Test(bg, entity.TestMailingRequest{AdminID: adminID, Mail: news})
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Send(bg, adminID, tested.ID)
		var refused *entity.MailingError
		if !errors.As(err, &refused) || refused.Message != "Everybody has said no to news." {
			t.Fatal(err)
		}
	})
}

// News that lacks something is not started, and can be once it does not. Other
// emails go, and name no sender.
func TestNewsThatLacksSomething(t *testing.T) {
	forEachWorld(t, 1, func(t *testing.T, w *world) {
		no := func(*gorm.DB, []addon.User) ([]int64, error) { return nil, nil }
		w.news = &addon.News{Everybody: true, Sender: "Example Ltd, 1 Main St", Lacks: "Set the postal address.", Refused: no}
		c := w.server(true)
		if o, err := c.Overview(bg, adminID); err != nil || o.NewsLacks != "Set the postal address." {
			t.Fatalf("%+v, %v", o, err)
		}
		shown, err := c.Preview(bg, adminID, text)
		if err != nil || strings.Contains(shown.Text, "Example Ltd") {
			t.Fatal(shown.Text, err)
		}
		terms, err := c.Test(bg, entity.TestMailingRequest{AdminID: adminID, Mail: text})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Send(bg, adminID, terms.ID); err != nil {
			t.Fatal(err)
		}
		tested, err := c.Test(bg, entity.TestMailingRequest{AdminID: adminID, Mail: news})
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Send(bg, adminID, tested.ID)
		var refused *entity.MailingError
		if !errors.As(err, &refused) || refused.Message != "Set the postal address." {
			t.Fatal(err)
		}
		// The address is set, and the server started again.
		w.news.Lacks = ""
		if m, err := w.server(true).Send(bg, adminID, tested.ID); err != nil || m.Recipients != 1 {
			t.Fatalf("%+v, %v", m, err)
		}
	})
}

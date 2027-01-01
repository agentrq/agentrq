// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"context"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
)

// The one switch of a person's settings: off until turned on and, with an
// add-on that has news go to everybody, on until turned off, here or there.
func TestTheNewsSwitch(t *testing.T) {
	for _, toAll := range []bool{false, true} {
		var host addon.Host
		var heard []bool
		g := &signer{email: "alice@example.com"}
		g.lets(alice)
		s := Start(t, Options{AddOns: append(keeping(g.addOn()), addon.AddOn{Name: "asker", Block: "asker", Build: func(h addon.Host) (addon.Parts, error) {
			host = h
			if !toAll {
				return addon.Parts{}, nil
			}
			return addon.Parts{News: &addon.News{
				Everybody: true,
				Sender:    "Example Ltd, 1 Main St",
				Refused:   func(*gorm.DB, []addon.User) ([]int64, error) { return nil, nil },
				Chose:     func(_ context.Context, _ addon.User, on, _ bool) error { heard = append(heard, on); return nil },
			}}, nil
		}})})
		s.AddUser(alice, "Alice")
		s.AddUser(bob, "Bob")
		reads := func(person int64, want string) {
			t.Helper()
			status, body := s.Call(person, "GET", "/account/settings", "")
			if status != 200 || !strings.Contains(body, `"news":"`+want+`"`) || strings.Contains(body, `"newsToAll":true`) != toAll {
				t.Errorf("to all %v: %d %s, want %s", toAll, status, body, want)
			}
		}
		first := map[bool]string{true: "on", false: "off"}[toAll]
		reads(alice, first)
		if status, body := s.Call(alice, "PUT", "/account/settings", `{"email":{"news":"on"}}`); status != 200 {
			t.Fatalf("%d %s", status, body)
		}
		reads(alice, "on")
		s.must(host.RefuseNews(context.Background(), alice))
		reads(alice, "off")
		reads(bob, first)
		if no, err := host.NewsRefused(context.Background()); err != nil || len(no) != 1 || no[0] != alice {
			t.Errorf("%v, %v", no, err)
		}
		if toAll && (len(heard) != 1 || !heard[0]) {
			t.Errorf("the add-on heard %v", heard)
		}
	}
}

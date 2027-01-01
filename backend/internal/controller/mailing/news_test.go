// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailing

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"net/url"
	"slices"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/security"
	"github.com/agentrq/agentrq/backend/internal/service/smtp/smtptest"
)

var news = entity.MailingText{Kind: entity.MailingNews, Subject: "Something new", Body: "Read https://example.com/new."}

// yes saves that each of the accounts asked for news.
func (w *world) yes(ids ...int64) {
	w.t.Helper()
	for _, id := range ids {
		row := model.AccountSetting{UserID: id, Name: entity.SettingsEmail, Value: `{"news":"on"}`}
		if err := w.db.Create(&row).Error; err != nil {
			w.t.Fatal(err)
		}
	}
}

// newsStarted is news tested and started, its test taken out of the catcher.
func (w *world) newsStarted(c *controller) entity.Mailing {
	w.t.Helper()
	tested, err := c.Test(bg, entity.TestMailingRequest{AdminID: adminID, Mail: news})
	if err != nil {
		w.t.Fatal(err)
	}
	m, err := c.Send(bg, adminID, tested.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	w.mails.Forget()
	return m
}

// parsed is a message's headers and its plain text.
func parsed(t *testing.T, m smtptest.Message) (mail.Header, string) {
	t.Helper()
	msg, err := mail.ReadMessage(strings.NewReader(m.Data))
	if err != nil {
		t.Fatal(err)
	}
	_, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	// The reader decodes quoted-printable.
	part, err := multipart.NewReader(msg.Body, params["boundary"]).NextPart()
	if err != nil {
		t.Fatal(err)
	}
	text, err := io.ReadAll(part)
	if err != nil {
		t.Fatal(err)
	}
	return msg.Header, string(text)
}

// wayOut is the token of the address a message unsubscribes at.
func wayOut(t *testing.T, m smtptest.Message) string {
	t.Helper()
	header, text := parsed(t, m)
	link := strings.Trim(header.Get("List-Unsubscribe"), "<>")
	at, err := url.Parse(link)
	if err != nil || at.Path != "/api/v1/email/unsubscribe" || !strings.Contains(text, link) {
		t.Fatalf("List-Unsubscribe %q, text %q, %v", link, text, err)
	}
	if got := header.Get("List-Unsubscribe-Post"); got != "List-Unsubscribe=One-Click" {
		t.Fatalf("List-Unsubscribe-Post %q", got)
	}
	return at.Query().Get("token")
}

func TestNewsGoesOnlyToThoseWhoSaidYes(t *testing.T) {
	forEachWorld(t, 5, func(t *testing.T, w *world) {
		w.yes(100, 102)
		// Said no, which is as saying nothing.
		if err := w.db.Create(&model.AccountSetting{UserID: 103, Name: entity.SettingsEmail, Value: `{"news":"off"}`}).Error; err != nil {
			t.Fatal(err)
		}
		a, b := w.server(true), w.server(true)
		o, err := a.Overview(bg, adminID)
		if err != nil || o.Recipients != 5 || o.NewsRecipients != 2 {
			t.Fatalf("%+v, %v", o, err)
		}
		if m := w.newsStarted(a); m.Recipients != 2 {
			t.Fatalf("started for %d", m.Recipients)
		}
		w.sendAll(a, b)
		if got := w.mails.Recipients(); !slices.Equal(got, []string{address(100), address(102)}) {
			t.Fatal(got)
		}
		if m := w.counts(a); m.Sent != 2 || m.Open != 0 {
			t.Fatalf("%+v", m)
		}
	})
}

func TestNewsCarriesAWayOutAndItWorks(t *testing.T) {
	forEachWorld(t, 2, func(t *testing.T, w *world) {
		w.yes(100, 101)
		c := w.server(true)
		w.newsStarted(c)
		w.sendAll(c)
		sent := w.mails.Messages()
		if len(sent) != 2 {
			t.Fatal(sent)
		}
		token := wayOut(t, sent[0])
		if !c.Unsubscribable(token) {
			t.Fatal("the link is refused")
		}
		// Twice, as a mail program and then the person may.
		for range 2 {
			if err := c.Unsubscribe(bg, token); err != nil {
				t.Fatal(err)
			}
		}
		o, err := c.Overview(bg, adminID)
		if err != nil || o.NewsRecipients != 1 {
			t.Fatalf("%+v, %v", o, err)
		}
		wants, err := c.repo.WantsNews(bg, addressOwner(sent[0].To))
		if err != nil || wants {
			t.Fatal(wants, err)
		}
	})
}

func addressOwner(to string) int64 {
	if to == address(100) {
		return 100
	}
	return 101
}

func TestAServiceEmailHasNoWayOut(t *testing.T) {
	forEachWorld(t, 1, func(t *testing.T, w *world) {
		w.yes(100)
		c := w.server(true)
		w.started(c)
		w.sendAll(c)
		header, body := parsed(t, w.mails.Messages()[0])
		if header.Get("List-Unsubscribe") != "" || header.Get("List-Unsubscribe-Post") != "" || strings.Contains(body, "unsubscribe") {
			t.Fatal(header, body)
		}
	})
}

func TestSayingNoCountsAtOnce(t *testing.T) {
	forEachWorld(t, 3, func(t *testing.T, w *world) {
		w.yes(100, 101, 102)
		c := w.server(true)
		w.newsStarted(c)
		if err := c.Unsubscribe(bg, security.NewsToken("secret", 101)); err != nil {
			t.Fatal(err)
		}
		w.sendAll(c)
		if got := w.mails.Recipients(); !slices.Equal(got, []string{address(100), address(102)}) {
			t.Fatal(got)
		}
		if m := w.counts(c); m.Sent != 2 || m.Open != 0 || m.Failed != 0 {
			t.Fatalf("%+v", m)
		}
	})
}

func TestNewsSkipsWhoIsKeptOut(t *testing.T) {
	forEachWorld(t, 3, func(t *testing.T, w *world) {
		w.yes(100, 101, 102)
		c := w.server(true)
		c.keptOut = func(_ context.Context, id int64) bool { return id == 101 }
		w.newsStarted(c)
		w.sendAll(c)
		if got := w.mails.Recipients(); !slices.Equal(got, []string{address(100), address(102)}) {
			t.Fatal(got)
		}
		// A service email still reaches them: their data is here.
		w.db.Where("1 = 1").Delete(&model.Mailing{})
		w.started(c)
		w.sendAll(c)
		if got := w.mails.Recipients(); len(got) != 3 {
			t.Fatal(got)
		}
	})
}

func TestNoNewsForNobody(t *testing.T) {
	forEachWorld(t, 2, func(t *testing.T, w *world) {
		c := w.server(true)
		tested, err := c.Test(bg, entity.TestMailingRequest{AdminID: adminID, Mail: news})
		if err != nil || tested.Recipients != 0 {
			t.Fatalf("%+v, %v", tested, err)
		}
		_, err = c.Send(bg, adminID, tested.ID)
		var refused *entity.MailingError
		if !errors.As(err, &refused) || refused.Message != "Nobody has said yes to news yet." {
			t.Fatal(err)
		}
	})
}

func TestOnlyOurOwnLinkUnsubscribes(t *testing.T) {
	forEachWorld(t, 2, func(t *testing.T, w *world) {
		w.yes(100)
		c := w.server(true)
		own := security.NewsToken("secret", 100)
		_, mac, _ := strings.Cut(own, ".")
		other, _, _ := strings.Cut(security.NewsToken("secret", 101), ".")
		for _, token := range []string{"", "nonsense", ".", security.NewsToken("another", 100), other + "." + mac, own + "x"} {
			if c.Unsubscribable(token) {
				t.Errorf("%q is taken", token)
			}
			if err := c.Unsubscribe(bg, token); !errors.Is(err, entity.ErrNotFound) {
				t.Errorf("%q: %v", token, err)
			}
		}
		if wants, err := c.repo.WantsNews(bg, 100); err != nil || !wants {
			t.Fatal(wants, err)
		}
	})
}

// The test goes to an address, not to an account: its link must turn nobody's
// news off, the root's least of all, whose id an admin may share.
func TestANewsTestsLinkIsNobodys(t *testing.T) {
	forEachWorld(t, 1, func(t *testing.T, w *world) {
		w.yes(adminID)
		c := w.server(true)
		if _, err := c.Test(bg, entity.TestMailingRequest{AdminID: adminID, Mail: news}); err != nil {
			t.Fatal(err)
		}
		if token := wayOut(t, w.mails.Messages()[0]); token != TestToken || c.Unsubscribable(token) {
			t.Fatalf("the test's token is %q", token)
		}
	})
}

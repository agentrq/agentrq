// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailing

import (
	"errors"
	"fmt"
	"mime"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mailhtml"
)

// A name that is not there leaves no gap and no comma of its own.
func TestFilled(t *testing.T) {
	for written, want := range map[string][2]string{
		"Hi {{name}},":                                 {"Hi Maria,", "Hi,"},
		"Hi {{name}}":                                  {"Hi Maria", "Hi"},
		"Hi {{name}}, welcome":                         {"Hi Maria, welcome", "Hi, welcome"},
		"Hi   {{name}} , welcome":                      {"Hi   Maria , welcome", "Hi , welcome"},
		"Thanks, {{name}}!":                            {"Thanks, Maria!", "Thanks!"},
		"Thanks, {{name}}":                             {"Thanks, Maria", "Thanks"},
		"Hello, {{name}}, we moved":                    {"Hello, Maria, we moved", "Hello, we moved"},
		"Hi, {{name}} and all":                         {"Hi, Maria and all", "Hi, and all"},
		"{{name}}, your plan changes":                  {"Maria, your plan changes", "Your plan changes"},
		"{{name}}: élan":                               {"Maria: élan", "Élan"},
		"It is new. {{name}}, please read it.":         {"It is new. Maria, please read it.", "It is new. Please read it."},
		"It is new. {{name}}.":                         {"It is new. Maria.", "It is new."},
		"您好{{name}}，":                                  {"您好Maria，", "您好，"},
		"{{name}} and {{name}}, hi":                    {"Maria and Maria, hi", "And, hi"},
		"Hi **{{name}}**, welcome":                     {"Hi Maria, welcome", "Hi, welcome"},
		"**{{name}}**, your plan":                      {"Maria, your plan", "Your plan"},
		"**Thanks, **{{name}}!":                        {"**Thanks, **Maria!", "**Thanks, **!"},
		"{{name}}, https://example.com/a is new":       {"Maria, https://example.com/a is new", "https://example.com/a is new"},
		"See [your list, {{name}}](https://a.example)": {"See your list, Maria", "See your list"},
		"No name, here":                                {"No name, here", "No name, here"},
	} {
		for i, name := range []string{"Maria", ""} {
			line := inline(written, false)
			links := len(slices.DeleteFunc(slices.Clone(line), func(s mailhtml.Span) bool { return s.Href == "" }))
			got := filled(line, name)
			if spoken(got) != want[i] {
				t.Errorf("%q for %q is %q, want %q", written, name, spoken(got), want[i])
			}
			if n := len(slices.DeleteFunc(slices.Clone(got), func(s mailhtml.Span) bool { return s.Href == "" })); n != links {
				t.Errorf("%q for %q has %d links, want %d", written, name, n, links)
			}
		}
	}
}

func TestAPlaceholderThatCannotBeFilledInIsRefused(t *testing.T) {
	for written, want := range map[string]string{
		"Hi {{nmae}},": "{{nmae}} is not known. The only placeholder is {{name}}", "Hi {{Name}}": "{{Name}} is not", "Hi {{ name }}": "{{ name }} is not",
		"Hi {name}": "{name} is not", "Hi {{name}": "{{name} is not", "Hi {name}}": "{name}} is not", "Hi {{": "{{ is not", "Hi {{}}": "{{}} is not",
		"Hi {{name}} {{email}}": "{{email}} is not", "{{na{{name}}me}}": "{{na", "{{**name**}}": "{{**name**}} is not",
		"https://example.com/?n={{name}}": "web address", "[Go](https://example.com/{{name}})": "web address",
		"{{name}}": "Write more", "{{name}},": "Write more", "**{{name}}**!": "Write more", "{{name}} {{name}}": "Write more",
		"Dear {{name}}'s team": "ending", "Dear {{name}}’s team": "ending",
		"Hi {{name}},": "", "It is '{{name}}' now": "", "{{name}}, hi": "", "a {b} }} {c": "",
	} {
		for what, m := range map[string]entity.MailingText{
			"subject": {Subject: written, Body: "b"}, "text": {Subject: "s", Body: "Before\n\n" + written},
			"heading": {Subject: "s", Body: "## " + written}, "item": {Subject: "s", Body: "- a\n- " + written},
		} {
			if what == "subject" && strings.HasPrefix(written, "[") || strings.HasPrefix(written, "https") && what == "subject" || strings.Contains(written, "**") {
				continue // Marks are read in the text alone.
			}
			if got := misplaced(m); want == "" && got != "" || !strings.Contains(got, want) {
				t.Errorf("%q as %s: %q, want %q", written, what, got, want)
			}
		}
	}
	for written, want := range map[string]string{
		"[{{name}}](https://example.com)": "Write more", "See [{{name}}](https://example.com) now": "Write more", "**{{name}}**!": "Write more",
		"{{**name**}}": "is not known", "[Go, {{name}}](https://example.com)": "",
	} {
		if got := misplaced(entity.MailingText{Subject: "s", Body: written}); want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("%q: %q, want %q", written, got, want)
		}
	}
}

// Both versions say the same, and a name is text in each, even one the parser
// would never let through.
func TestRenderFillsInTheNameAsText(t *testing.T) {
	body := "Hi {{name}},\n\n## For {{name}}\n- Item, {{name}}\n\n[Open it, {{name}}](https://example.com/app)\n\nBye"
	title, text, html := render("News, {{name}}", body, "Zoë", nil)
	for _, want := range []string{"Hi Zoë,\n", "For Zoë\n", "- Item, Zoë\n", "Open it, Zoë: https://example.com/app\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	for _, want := range []string{">News, Zoë</h1>", ">Hi Zoë,</p>", ">For Zoë</h2>", ">Item, Zoë</li>", ">Open it, Zoë</a>"} {
		if !strings.Contains(html, want) {
			t.Errorf("no %q in\n%s", want, html)
		}
	}
	if title != "News, Zoë" {
		t.Error(title)
	}
	title, text, html = render("News, {{name}}", body, "", nil)
	if title != "News" || !strings.HasPrefix(text, "Hi,\n\nFor\n- Item\n\nOpen it: https://example.com/app\n\nBye\n") || !strings.Contains(html, ">Hi,</p>") {
		t.Errorf("%q\n%s\n%s", title, text, html)
	}

	tags := func(html string) int { return strings.Count(html, "<") }
	_, plainText, plainHTML := render("S {{name}}", body, "Maria", nil)
	for _, name := range []string{
		"**bold**", "## big", "- item", "[x](https://evil.example)", "https://evil.example", "<img src=x>", "</p><h1>", "{{name}}", "a](https://evil.example)", "&lt;b&gt;",
	} {
		_, text, html := render("S {{name}}", body, name, nil)
		if tags(html) != tags(plainHTML) || strings.Contains(html, `href="https://evil.example`) {
			t.Errorf("%q changes the email:\n%s", name, html)
		}
		if strings.ReplaceAll(text, name, "Maria") != plainText {
			t.Errorf("%q changes the text:\n%s", name, text)
		}
	}
}

var named = entity.MailingText{Kind: entity.MailingTerms, Subject: "New terms, {{name}}", Body: "Hi {{name}},\n\nthey start in January."}

// called gives the account id its full name.
func (w *world) called(id int64, name string) {
	w.t.Helper()
	if err := (addontest.Accounts{}).UpdateProfile(w.db, addon.Account{ID: id, Email: address(id), Name: name}); err != nil {
		w.t.Fatal(err)
	}
}

func TestEachAccountGetsItsOwnFirstName(t *testing.T) {
	forEachWorld(t, 4, func(t *testing.T, w *world) {
		w.called(100, "Maria Silva")
		w.called(101, "octocat42")
		w.called(102, "Eve\r\nBcc: eve@example.org <b>x</b>")
		if err := (addontest.Accounts{}).Create(w.db, addon.Account{ID: 50, Email: "Admin@example.com", Name: "Łukasz Zieliński"}); err != nil {
			t.Fatal(err)
		}
		c := w.server(true)

		preview, err := c.Preview(bg, adminID, named)
		if err != nil || preview.Name != "Łukasz" || preview.Subject != "New terms, Łukasz" || !strings.HasPrefix(preview.Text, "Hi Łukasz,\n") ||
			!strings.Contains(preview.HTML, "Hi Łukasz,") {
			t.Fatalf("%+v, %v", preview, err)
		}
		if without := preview.WithoutName; without == nil || without.Subject != "New terms" || !strings.HasPrefix(without.Text, "Hi,\n") || !strings.Contains(without.HTML, ">Hi,</p>") {
			t.Fatalf("%+v", preview.WithoutName)
		}
		tested, err := c.Test(bg, entity.TestMailingRequest{AdminID: adminID, Mail: named})
		if err != nil || tested.Recipients != 5 || tested.WithoutName == nil || *tested.WithoutName != 3 {
			t.Fatalf("%+v, %v", tested, err)
		}
		subject := func(raw string) string {
			t.Helper()
			said, err := new(mime.WordDecoder).DecodeHeader(raw)
			if err != nil {
				t.Fatal(err)
			}
			return said
		}
		header, body := parsed(t, w.mails.Messages()[0])
		if got := subject(header.Get("Subject")); got != "New terms, Łukasz" || !strings.HasPrefix(body, "Hi Łukasz,") {
			t.Errorf("the test: %q, %q", got, body)
		}
		w.mails.Forget()
		if _, err := c.Send(bg, adminID, tested.ID); err != nil {
			t.Fatal(err)
		}
		w.sendAll(c)
		got := map[string]string{}
		for _, m := range w.mails.Messages() {
			header, body := parsed(t, m)
			first, _, _ := strings.Cut(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
			got[strings.ToLower(m.To)] = subject(header.Get("Subject")) + "|" + first
			if header.Get("Bcc") != "" {
				t.Errorf("a name made a header: %v", header)
			}
		}
		want := map[string]string{
			address(100): "New terms, Maria|Hi Maria,", address(101): "New terms|Hi,", address(102): "New terms|Hi,", address(103): "New terms|Hi,",
			"admin@example.com": "New terms, Łukasz|Hi Łukasz,",
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("sent %v, want %v", got, want)
		}
	})
}

// An admin with no account, or none of their own address, sees the email
// without a name.
func TestAnAdminWithoutAName(t *testing.T) {
	forEachWorld(t, 0, func(t *testing.T, w *world) {
		c := w.server(true)
		for _, id := range []int64{adminID, entity.SuperAdminID} {
			preview, err := c.Preview(bg, id, named)
			if err != nil || preview.Name != "" || preview.WithoutName == nil || preview.HTML != preview.WithoutName.HTML || preview.Subject != "New terms" {
				t.Errorf("%d: %+v, %v", id, preview, err)
			}
			tested, err := c.Test(bg, entity.TestMailingRequest{AdminID: id, To: "me@example.com", Mail: named})
			if err != nil || tested.WithoutName == nil || *tested.WithoutName != 0 {
				t.Errorf("%d: %+v, %v", id, tested, err)
			}
		}
	})
}

// Refused before the test, an unknown placeholder has no draft to send.
func TestAnUnknownPlaceholderIsNeverSent(t *testing.T) {
	forEachWorld(t, 1, func(t *testing.T, w *world) {
		c := w.server(true)
		typo := entity.MailingText{Kind: entity.MailingTerms, Subject: "s", Body: "Hi {{nmae}},"}
		_, err := c.Preview(bg, adminID, typo)
		refused(t, "preview", err, "{{name}}")
		_, err = c.Test(bg, entity.TestMailingRequest{AdminID: adminID, Mail: typo})
		refused(t, "test", err, "{{nmae}} is not known. The only placeholder is {{name}}")
		_, err = c.Send(bg, adminID, w.ids.Load())
		refused(t, "send", err, "Send yourself a test")
		if got := w.mails.Recipients(); len(got) != 0 {
			t.Errorf("sent to %v", got)
		}
	})
}

// A text without the placeholder asks the database for no name, and an email
// takes as many queries with one as without.
func TestOnlyATextWithANameAsksForNames(t *testing.T) {
	forEachWorld(t, 2, func(t *testing.T, w *world) {
		var accounts, all int
		count := func(tx *gorm.DB) {
			if all++; tx.Statement.Table == addontest.AccountsTable {
				accounts++
			}
		}
		if err := errors.Join(
			w.db.Callback().Query().After("gorm:query").Register("count", count), w.db.Callback().Row().After("gorm:row").Register("count", count),
			w.db.Callback().Update().After("gorm:update").Register("count", count),
		); err != nil {
			t.Fatal(err)
		}
		asked := func(f func()) (int, int) {
			accounts, all = 0, 0
			f()
			return accounts, all
		}
		c := w.server(true)
		queries := map[bool][3]int{}
		for _, m := range []entity.MailingText{text, named} {
			var id int64
			_, preview := asked(func() {
				if _, err := c.Preview(bg, adminID, m); err != nil {
					t.Fatal(err)
				}
			})
			test, _ := asked(func() {
				tested, err := c.Test(bg, entity.TestMailingRequest{AdminID: adminID, Mail: m})
				if err != nil {
					t.Fatal(err)
				}
				id = tested.ID
				if (tested.WithoutName != nil) != usesName(m) {
					t.Errorf("%+v", tested)
				}
			})
			if _, err := c.Send(bg, adminID, id); err != nil {
				t.Fatal(err)
			}
			w.now()
			_, one := asked(func() { c.step(bg) })
			queries[usesName(m)] = [3]int{preview, test, one}
			w.sendAll(c)
		}
		plain, withName := queries[false], queries[true]
		if plain[0] != 0 || plain[1] != 1 || plain[2] == 0 || plain[2] != withName[2] {
			t.Errorf("preview, accounts read by the test, one email: %v without a name, %v with one", plain, withName)
		}
	})
}

// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailing

import (
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/mailhtml"
)

// An address ends where the sentence around it goes on.
func TestRenderEndsALinkAtItsSentence(t *testing.T) {
	for written, want := range map[string]string{
		"[https://example.com/a]":            "https://example.com/a",
		"{https://example.com/a}.":           "https://example.com/a",
		"https://example.com/a。次":            "https://example.com/a",
		"（https://example.com/a）、":           "https://example.com/a",
		"“https://example.com/a”":            "https://example.com/a",
		"https://example.com/a…":             "https://example.com/a",
		"https://example.com/a?x[0]=1":       "https://example.com/a?x[0]=1",
		"https://example.com/a?x={y} then":   "https://example.com/a?x={y}",
		"https://example.com/Grüße, and on.": "https://example.com/Grüße",
	} {
		var got []string
		for _, s := range inline(written, false) {
			if s.Href != "" {
				got = append(got, s.Href)
			}
		}
		if !slices.Equal(got, []string{want}) {
			t.Errorf("%q links %q, want %q", written, got, want)
		}
	}
}

// A text with no marks in it says what it said, line for line.
func TestRender(t *testing.T) {
	body := "One <b>line</b>\nsee (https://en.example.org/a_(b)) and https://example.com/?x=1&y=2.\n\n\n\nBye: http://example.com/bye!"
	_, plain, html := render("A <subject>", body, "", nil)
	if plain != body+"\n\n-- \n"+_footer+"\n" {
		t.Errorf("text:\n%s", plain)
	}
	for _, want := range []string{
		"<title>A &lt;subject&gt;</title>", ">A &lt;subject&gt;</h1>", "One &lt;b&gt;line&lt;/b&gt;<br>see (",
		`href="https://en.example.org/a_%28b%29" style="color:#26422C;text-decoration:underline">https://en.example.org/a_(b)</a>) and `,
		`href="https://example.com/?x=1&amp;y=2" style="color:#26422C;text-decoration:underline">https://example.com/?x=1&amp;y=2</a>.</p>`,
		`href="http://example.com/bye" style="color:#26422C;text-decoration:underline">http://example.com/bye</a>!</p>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("no %q in\n%s", want, html)
		}
	}
	if n := strings.Count(html, "<a "); n != 3 {
		t.Errorf("%d links, want only the three written", n)
	}
	if n := strings.Count(html, "<p "); n != 3 {
		t.Errorf("%d paragraphs, want two and the footer", n)
	}
}

func TestRenderReadsTheMarks(t *testing.T) {
	_, plain, html := render("News", strings.Join([]string{
		"Hello, **all** of you.",
		"## What is **new**",
		"Two things:",
		"- **Faster** lists",
		"- A [guide](https://example.com/guide_(new))",
		"",
		"- And a third",
		"That was it.",
		"",
		"[Open the **app**](https://example.com/app)",
		"",
		"Bye",
	}, "\n"), "", (&controller{}).footer("https://example.com/u?token=t"))
	want := strings.Join([]string{
		"Hello, all of you.",
		"",
		"What is new",
		"Two things:",
		"- Faster lists",
		"- A guide: https://example.com/guide_(new)",
		"",
		"- And a third",
		"That was it.",
		"",
		"Open the app: https://example.com/app",
		"",
		"Bye",
		"",
		"-- ",
		_newsFooter + "Unsubscribe: https://example.com/u?token=t",
		"",
	}, "\n")
	if plain != want {
		t.Errorf("text:\n%s\nwant:\n%s", plain, want)
	}
	for _, want := range []string{
		"Hello, <strong>all</strong> of you.</p>", "What is <strong>new</strong></h2>", "<strong>Faster</strong> lists</li>",
		">guide</a></li>", ">Open the app</a></td>", `<a href="https://example.com/u?token=t"`, ">Unsubscribe</a>",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("no %q in\n%s", want, html)
		}
	}
	for what, n := range map[string]int{"<ul ": 1, "<li ": 3, "<h1 ": 1, "<h2 ": 1, `class="button"`: 1} {
		if got := strings.Count(html, what); got != n {
			t.Errorf("%d %q, want %d", got, what, n)
		}
	}
}

// What is no mark is shown as written, in both versions.
func TestRenderShowsTheRestAsWritten(t *testing.T) {
	for _, written := range []string{
		"[click](javascript:alert(1))", "[click](JavaScript://example.com/%0aalert(1))", "[click](data:text/html,x)",
		"[click](//example.com)", "[click](/settings)", "[click](https://)", "[click](https://%zz)",
		"[click](https://example.com", "[click(https://example.com)", "click](https://example.com)", "[](https://example.com)",
		"[ ](https://example.com)", "[a [b]](https://example.com)", `[a](https://example.com "title")`, "[a](https://example.com/<b>)",
		"**open", "open**", "** spaced **", "**half **", "****", "***three***", "**a***", "********", "2 ** 3 ** 4", "a * b",
		"# One", "### Three", "##Two", "##", "-", "-no item", "* star", "1. one", "`code`", "> quote", "_it_",
		"<script>alert(1)</script>", `<img src=x onerror="alert(1)">`, "&lt;b&gt;", strings.Repeat("w", 5000),
	} {
		blocks := read(written, "", &strings.Builder{})
		if len(blocks) != 1 || blocks[0].Kind != mailhtml.Paragraph || len(blocks[0].Lines) != 1 {
			t.Errorf("%q is %+v, want a paragraph", written, blocks)
			continue
		}
		shown := ""
		for _, s := range blocks[0].Lines[0] {
			shown += s.Text
			if s.Bold || s.Href != "" && !strings.HasPrefix(s.Href, "https://example.com") {
				t.Errorf("%q has %+v", written, s)
			}
		}
		_, plain, html := render("S", written, "", nil)
		if shown != written || !strings.HasPrefix(plain, written+"\n\n-- \n") {
			t.Errorf("%q is shown as %q, in text %q", written, shown, plain)
		}
		for _, bad := range []string{"<script", "<img src=x", "javascript:alert(1)\"", "<strong>"} {
			if strings.Contains(html, bad) {
				t.Errorf("%q gives %q", written, bad)
			}
		}
	}
}

func TestRenderPutsMarksInsideOneAnother(t *testing.T) {
	bold := func(text, href string) mailhtml.Span { return mailhtml.Span{Text: text, Href: href, Bold: true} }
	for written, want := range map[string]mailhtml.Line{
		"**see https://example.com/a now**":      {bold("see ", ""), bold("https://example.com/a", "https://example.com/a"), bold(" now", "")},
		"**[a](https://example.com)**.":          {bold("a", "https://example.com"), {Text: "."}},
		"**a *** b**":                            {bold("a *** b", "")},
		"[https://a.example](https://b.example)": {{Text: "https://a.example", Href: "https://b.example"}},
		"héllo https no link":                    {{Text: "héllo https no link"}},
	} {
		if got := inline(written, false); !slices.Equal(got, want) {
			t.Errorf("%q is %+v, want %+v", written, got, want)
		}
	}
}

// In the middle of a sentence an address stands in brackets.
func TestRenderSaysALinksAddressInTheText(t *testing.T) {
	for written, want := range map[string]string{
		"The [guide](https://example.com/g) shows each step.":       "The guide (https://example.com/g) shows each step.",
		"Read the [guide](https://example.com/g).":                  "Read the guide: https://example.com/g.",
		"(Read the [guide](https://example.com/g)) ":                "(Read the guide: https://example.com/g) ",
		"[a](https://example.com/a), or [b](https://example.com/b)": "a (https://example.com/a), or b: https://example.com/b",
		"[a](https://example.com/a) **now**":                        "a (https://example.com/a) now",
		"[a](https://example.com/a) 🎉":                              "a (https://example.com/a) 🎉",
		"- [a](https://example.com/a)":                              "- a: https://example.com/a",
		"See https://example.com/a now":                             "See https://example.com/a now",
	} {
		if _, got, _ := render("S", written, "", nil); !strings.HasPrefix(got, want+"\n\n-- \n") {
			t.Errorf("%q says %q, want %q", written, got, want)
		}
	}
}

// The email shows the icon that goes inside it; the admin's page has no such
// thing, so its preview has the icon written in.
func TestTheIconInTheEmailAndInThePreview(t *testing.T) {
	const inside = `src="cid:` + mailhtml.IconID + `"`
	if _, _, html := render(text.Subject, text.Body, "", nil); !strings.Contains(html, inside) {
		t.Error("no icon in the email")
	}
	preview, err := (&controller{}).Preview(bg, adminID, text)
	if err != nil || strings.Contains(preview.HTML, "cid:") || !strings.Contains(preview.HTML, `src="data:image/png;base64,`) {
		t.Errorf("no icon in the preview, %v", err)
	}
}

// Only a paragraph that is nothing but a link is a button.
func TestRenderMakesAButtonOfALoneLink(t *testing.T) {
	const link = "[Go](https://example.com)"
	for written, buttons := range map[string]int{
		link: 1, "Hi\n\n" + link + "\n\nBye": 1, link + "\n\n" + link: 2,
		link + ".": 0, "Hi\n" + link: 0, link + "\nBye": 0, link + "\n" + link: 0, "- " + link: 0, "https://example.com": 0,
	} {
		_, _, html := render("S", written, "", nil)
		if got := strings.Count(html, `class="button"`); got != buttons {
			t.Errorf("%q has %d buttons, want %d", written, got, buttons)
		}
	}
}

// Gmail cuts an email off at 102 KB, and with it the way to unsubscribe.
func TestALongTextIsNotCutOff(t *testing.T) {
	const part = "## A heading\n\nSome words about what is new, and what it means for you, over a line or two of an email.\n\n- **One** thing\n- Another, with a [link](https://example.com/one)\n\n"
	body := strings.Repeat(part, _maxBody/len(part))
	if _, _, html := render("S", body, "", nil); len(html) > 90_000 {
		t.Errorf("%d bytes for the longest text an admin may send", len(html))
	}
}

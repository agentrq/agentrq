// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailhtml

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

func text(kind Kind, lines ...string) Block {
	b := Block{Kind: kind}
	for _, l := range lines {
		b.Lines = append(b.Lines, Line{{Text: l}})
	}
	return b
}

var sample = Email{
	Subject: "A <subject>",
	Blocks: []Block{
		text(Heading, "First"),
		text(Paragraph, "One <script>alert(1)</script>", "two"),
		text(List, "a", "b"),
		{Kind: Button, Lines: []Line{{{Text: "Go", Href: "https://example.com/go"}}}},
		{Kind: Paragraph, Lines: []Line{{{Text: "bold", Bold: true}, {Text: "link", Href: "https://example.com/"}, {Text: "bad", Href: "javascript:alert(1)"}}}},
	},
	Footer: Line{{Text: "Why. "}, {Text: "Stop", Href: "https://example.com/stop"}},
}

func TestRender(t *testing.T) {
	html := Render(sample)
	for _, want := range []string{
		`<html lang="en">`, `<meta name="color-scheme" content="light dark">`, "prefers-color-scheme:dark",
		"<title>A &lt;subject&gt;</title>", ">A &lt;subject&gt;</h1>", ">First</h2>",
		"One &lt;script&gt;alert(1)&lt;/script&gt;<br>two</p>", ">a</li>", ">b</li>",
		`<a href="https://example.com/go" style="display:inline-block;padding:14px 28px;`, "<strong>bold</strong>", ">Stop</a></p>",
		"<!--[if mso]>", "mso-padding-alt:14px 28px", "max-width:600px",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("no %q in\n%s", want, html)
		}
	}
	if strings.Contains(html, `href="javascript:`) {
		t.Error("a script behind a link")
	}
	for _, table := range regexp.MustCompile(`<table[^>]*>`).FindAllString(html, -1) {
		if !strings.Contains(table, `role="presentation"`) {
			t.Errorf("read out as a table: %s", table)
		}
	}
}

// Opening an email tells nobody: its one image is inside it.
func TestNothingIsLoaded(t *testing.T) {
	html := Render(sample)
	const icon = `<img src="cid:` + IconID + `" width="28" height="28" alt="" `
	if strings.Count(html, icon) != 1 {
		t.Errorf("no %q", icon)
	}
	for _, page := range []string{html, InPage(html)} {
		rest := strings.Replace(page, "<img src=", "", 1)
		for _, bad := range []string{"<img", "<script", "<link", "<iframe", "@import", "@font-face", "url(", "src=", "background="} {
			if strings.Contains(rest, bad) {
				t.Errorf("it has %q", bad)
			}
		}
	}
}

func TestTheIconIsSharpAndSmall(t *testing.T) {
	size, err := png.DecodeConfig(bytes.NewReader(Icon))
	if err != nil || size.Width != 3*28 || size.Height != 3*28 || len(Icon) > 4096 {
		t.Errorf("%d by %d px, %d bytes, %v", size.Width, size.Height, len(Icon), err)
	}
}

// A web page has nothing at a Content-ID.
func TestInPageHasTheIconInIt(t *testing.T) {
	page := InPage(Render(sample))
	_, after, _ := strings.Cut(page, `<img src="data:image/png;base64,`)
	data, _, _ := strings.Cut(after, `"`)
	if got, err := base64.StdEncoding.DecodeString(data); err != nil || !bytes.Equal(got, Icon) || strings.Contains(page, "cid:") {
		t.Errorf("%d bytes of an icon, %v", len(got), err)
	}
}

func TestThePreviewIsWhatTheEmailSaysFirst(t *testing.T) {
	long := strings.Repeat("é", 300)
	long40 := strings.TrimSpace(strings.Repeat("w ", 40))
	for what, tc := range map[string]struct {
		blocks []Block
		want   string
	}{
		"a paragraph after a heading": {[]Block{text(Heading, "H"), text(Paragraph, " One ", "two"), text(Paragraph, long40), text(Paragraph, "last")}, "One two " + long40},
		"no paragraph":                {[]Block{text(List, "a", "b")}, "a b"},
		"nothing":                     {nil, ""},
		"a long one":                  {[]Block{text(Paragraph, long)}, strings.Repeat("é", _maxPreview-1) + "…"},
		"a greeting":                  {[]Block{text(Paragraph, "Hello Ada,"), text(Paragraph, long40)}, long40},
		"a wide comma":                {[]Block{text(Paragraph, "您好，"), text(Paragraph, long40)}, long40},
		"only a greeting":             {[]Block{text(Paragraph, "Hi,")}, "Hi,"},
		"a greeting and a list":       {[]Block{text(Paragraph, "Hi,"), text(List, "a", "b")}, "a b"},
		"a line that goes on":         {[]Block{text(Paragraph, "Hi,", "all"), text(Paragraph, long40)}, "Hi, all " + long40},
		"a long line with a comma":    {[]Block{text(Paragraph, long40+","), text(Paragraph, "b")}, long40 + ","},
		"the subject's workspace":     {[]Block{text(Paragraph, "Workspace: Garden"), text(Paragraph, long40)}, long40},
		"what a colon announces":      {[]Block{text(Paragraph, long40+":"), text(List, "a", "b"), text(Paragraph, "c")}, long40 + ": a b"},
		"another workspace":           {[]Block{text(Paragraph, "Workspace: Gar"), text(Paragraph, long40)}, "Workspace: Gar " + long40},
	} {
		e := Email{Subject: "New Task: Dig [Garden]", Blocks: tc.blocks}
		got := preview(e)
		if got != tc.want || !utf8.ValidString(got) {
			t.Errorf("%s: %q, want %q", what, got, tc.want)
		}
		if tc.want != "" && !strings.Contains(Render(e), "opacity:0\">"+tc.want+"&#847;") {
			t.Errorf("%s: it is not the hidden first line", what)
		}
	}
}

func TestAddress(t *testing.T) {
	for written, want := range map[string]string{
		"https://example.com/a. Then": "https://example.com/a", "http://example.com/a_(b))": "http://example.com/a_(b)",
		"https://[::1]:80/": "https://[::1]:80/", "https://": "", "https://)": "", "https://%zz": "",
		"see https://example.com": "", "javascript:alert(1)": "", "ftp://example.com": "", "": "",
	} {
		if got := Address(written); got != want {
			t.Errorf("%q starts with %q, want %q", written, got, want)
		}
	}
}

// contrast is the WCAG contrast of two #RRGGBB colours.
func contrast(a, b string) float64 {
	light := func(c string) float64 {
		sum := 0.0
		for i, part := range []float64{0.2126, 0.7152, 0.0722} {
			n, _ := strconv.ParseUint(c[1+2*i:3+2*i], 16, 8)
			v := float64(n) / 255
			if v <= 0.04045 {
				v /= 12.92
			} else {
				v = math.Pow((v+0.055)/1.055, 2.4)
			}
			sum += part * v
		}
		return sum
	}
	x, y := light(a), light(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

func TestEveryColourCanBeRead(t *testing.T) {
	html := Render(sample)
	for what, pair := range map[string][2]string{
		"text": {"#18181B", "#FFFFFF"}, "a link": {"#26422C", "#FFFFFF"}, "a button": {"#FFFFFF", "#26422C"}, "the footer": {"#52525B", "#FFFFFF"},
		"dark text": {"#F4F4F5", "#18181B"}, "a dark link": {"#A7D3B0", "#18181B"}, "a dark button": {"#FFFFFF", "#428353"}, "the dark footer": {"#A1A1AA", "#18181B"},
	} {
		if got := contrast(pair[0], pair[1]); got < 4.5 {
			t.Errorf("%s has a contrast of %.1f", what, got)
		}
		for _, c := range pair {
			if !strings.Contains(html, c) {
				t.Errorf("%s: %s is not a colour of the email", what, c)
			}
		}
	}
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package msglinks

import (
	"encoding/json"
	"net/url"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The fixture is the contract: frontend/test/msgLinksFixture.test.js runs the
// same messages through the web app's own reader.
type fixture struct {
	Messages []struct {
		Name     string   `json:"name"`
		Markdown string   `json:"markdown"`
		URLs     []string `json:"urls"`
	} `json:"messages"`
}

func loadFixture(t testing.TB) fixture {
	data, err := os.ReadFile("testdata/messages.json")
	require.NoError(t, err)
	var f fixture
	require.NoError(t, json.Unmarshal(data, &f))
	require.NotEmpty(t, f.Messages)
	return f
}

func TestURLsMatchesTheSharedFixture(t *testing.T) {
	for _, m := range loadFixture(t).Messages {
		t.Run(m.Name, func(t *testing.T) {
			got := URLs(m.Markdown)
			_, l := read(m.Markdown)
			assert.LessOrEqual(t, l.work, l.budget, "a real message must never reach the work budget")
			assert.LessOrEqual(t, l.nested, l.nestBudget, "a real message must never reach the nesting budget")
			if len(m.URLs) == 0 {
				assert.Empty(t, got)
				return
			}
			assert.Equal(t, m.URLs, got)
		})
	}
}

func TestURLs(t *testing.T) {
	assert.Nil(t, URLs(""))
	assert.Equal(t, []string{"https://a.example.com/x"}, URLs("see https://a.example.com/x.\r\nthen\rmore"))
	assert.Empty(t, URLs("[a](https:///no-host) [b](http://) [c](/relative)"))
}

// A relative href resolves against the server's origin, as the Links panel
// resolves it; what still is no web URL stays out.
func TestResolved(t *testing.T) {
	base, err := url.Parse("https://app.x.io")
	require.NoError(t, err)
	assert.Nil(t, Resolved("", base))
	assert.Equal(t, []string{"https://app.x.io/pano/abc", "https://app.x.io/workspaces/w/tasks/t", "https://b.x.io/y", "https://a.example.com/x"},
		Resolved("[spec](/pano/abc) [t](workspaces/w/tasks/t) [c](//b.x.io/y) https://a.example.com/x [again](/pano/abc) "+
			"[m](mailto:a@x.io) [j](javascript:alert(1)) [h](https:///no-host) [bad](%zz)", base))
}

// testdata/markdown.json pins marked's own reading, every href before the URL
// rules, on the paths whole messages rarely take. The vitest checks it too.
func TestReadLinksMatchesMarked(t *testing.T) {
	data, err := os.ReadFile("testdata/markdown.json")
	require.NoError(t, err)
	var f struct {
		Cases []struct {
			Name     string   `json:"name"`
			Markdown string   `json:"markdown"`
			Links    []string `json:"links"`
		} `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(data, &f))
	require.NotEmpty(t, f.Cases)
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			got := readLinks(c.Markdown)
			if len(c.Links) == 0 {
				assert.Empty(t, got)
				return
			}
			assert.Equal(t, c.Links, got)
		})
	}
}

// FuzzURLs: whatever a message holds, reading it neither panics nor gives
// anything but distinct http(s) URLs within the caps.
func FuzzURLs(f *testing.F) {
	for _, m := range loadFixture(f).Messages {
		f.Add(m.Markdown)
	}
	f.Add("[a](<b>) *c* ~d~ `e` <f> ![g][h]\n\n[h]: i\n|j|\n|-|\n> k\n- l")
	f.Fuzz(func(t *testing.T, md string) {
		urls := URLs(md)
		require.LessOrEqual(t, len(urls), MaxURLs)
		seen := map[string]bool{}
		for _, u := range urls {
			require.True(t, isWebURL(u), u)
			require.LessOrEqual(t, len(u), MaxURLLength)
			require.False(t, seen[u], u)
			seen[u] = true
		}
		if utf8.ValidString(md) {
			for _, u := range urls {
				require.True(t, utf8.ValidString(u))
			}
		}
	})
}

// TestURLsStaysLinear reads inputs built to make a regular-expression reader
// go quadratic, at two sizes: eight times the input may take no more than
// about eight times as long (with room for noise).
func TestURLsStaysLinear(t *testing.T) {
	shapes := map[string]string{
		"trailing punctuation": "https://a.com/x" + strings.Repeat(".", 4096),
		"entities":             "https://a.com/x" + strings.Repeat("&a;", 2048),
		"open parens":          "https://a.com/" + strings.Repeat("(a", 4096),
		"emphasis":             strings.Repeat("*a ", 4096),
		"underscores":          strings.Repeat("_a ", 4096),
		"tildes":               strings.Repeat("~a ", 4096),
		"brackets":             strings.Repeat("[a ", 4096),
		"backticks":            strings.Repeat("`a ``", 2048),
		"links":                strings.Repeat("[a](https://a.com/x) ", 1024),
		"bare urls":            strings.Repeat("https://a.com/x ", 1024),
		"lists":                strings.Repeat("- a https://a.com\n  - b\n", 1024),
		"quotes":               strings.Repeat("> a https://a.com\n", 1024),
		"table":                "|a|b|\n|-|-|\n" + strings.Repeat("|x|https://a.com|\n", 1024),
		"addresses":            strings.Repeat("a.", 4096),
		"html":                 strings.Repeat("<a b='c' ", 2048),
		"lines":                strings.Repeat("a\n", 4096),
		"lazy quotes":          strings.Repeat("> a\nb\n", 2048),
		"one long item":        "- a\n" + strings.Repeat("  b https://a.com\n", 2048),
		"nested emphasis":      strings.Repeat("*a ", 2048) + strings.Repeat(" b*", 2048),
		"nested strong":        strings.Repeat("**a ", 2048) + strings.Repeat(" b**", 2048),
		"setext lines":         strings.Repeat("a https://a.com\n", 4096) + "===",
		"definitions":          strings.Repeat("[a]: https://a.com\n", 2048) + strings.Repeat("[a] ", 2048),
		"repeated definitions": strings.Repeat("[a]: https://a.com\n", 2048),
		"underscore words":     strings.Repeat("_a", 4096),
		"address runs":         strings.Repeat("a_", 4096),
		"address domains":      strings.Repeat("_a", 2048) + "@" + strings.Repeat("b", 4096),
		"open destinations":    strings.Repeat("[a](", 2048),
		"links in labels":      strings.Repeat("[[a](b)", 1024),
		"urls cut at a tick":   strings.Repeat("https://a`", 1024),
		"www cut at a tick":    strings.Repeat("www.a`", 1024),
		"urls cut at a paren":  strings.Repeat("https://a(", 1024),
		"deep quotes":          strings.Repeat(">", 4096),
		"deep spaced quotes":   strings.Repeat("> ", 2048),
		"deep ordered lists":   strings.Repeat("1. ", 2048),
		"deep quoted lists":    strings.Repeat("> - ", 1024),
		"lines under an item":  "- a\n" + strings.Repeat("b\n", 4096),
		"task items":           strings.Repeat("- [ ] a\n", 4096),
		"quoted task items":    strings.Repeat("> - [ ] a\n", 4096),
	}
	for name, unit := range shapes {
		t.Run(name, func(t *testing.T) {
			small, large := took(unit), took(strings.Repeat(unit, 8))
			assert.Less(t, large.time, 8*small.time*4+50*time.Millisecond, "%v for 8x after %v", large.time, small.time)
			assert.Less(t, large.bytes, 8*small.bytes*4+1<<20, "%d bytes for 8x after %d", large.bytes, small.bytes)
		})
	}
}

// Runs of backticks that grow by one never close, and there are more of them
// the longer the message: each must not search the rest of it.
func TestUnclosedTickRunsStayLinear(t *testing.T) {
	smallMD, largeMD := tickRunsUpTo(128), tickRunsUpTo(2048)
	small, large := took(smallMD), took(largeMD)
	ratio := time.Duration(len(largeMD) / len(smallMD))
	assert.Less(t, large.time, ratio*small.time*4+50*time.Millisecond, "%v after %v", large.time, small.time)
}

// tickRunsUpTo is a run of one backtick, then two, and so on: none closes.
func tickRunsUpTo(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		b.WriteString(strings.Repeat("`", i) + " a ")
	}
	return b.String()
}

type cost struct {
	time  time.Duration
	bytes uint64
}

// took is the fastest of three reads, and the bytes one allocates.
func took(md string) cost {
	best := cost{time: 1 << 62}
	for i := 0; i < 3; i++ {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		start := time.Now()
		URLs(md)
		elapsed := time.Since(start)
		runtime.ReadMemStats(&after)
		best.time = min(best.time, elapsed)
		best.bytes = after.TotalAlloc - before.TotalAlloc
	}
	return best
}

// Past the nesting budget a quote or list is read as text, so a link at the
// bottom of thousands of them, which marked itself cannot read, is still found.
func TestDeepNestingKeepsItsLink(t *testing.T) {
	for _, unit := range []string{">", "> ", "1. ", "- > "} {
		md := strings.Repeat(unit, 1<<17) + "https://a.com"
		_, l := read(md)
		assert.Equal(t, []string{"https://a.com"}, URLs(md), unit)
		assert.Greater(t, l.nested, l.nestBudget, unit)
	}
}

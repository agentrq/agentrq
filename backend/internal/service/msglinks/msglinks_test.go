// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package msglinks

import (
	"encoding/json"
	"os"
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
			assert.LessOrEqual(t, l.work, l.budget, "a real message must never reach the emphasis budget")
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
	}
	for name, unit := range shapes {
		t.Run(name, func(t *testing.T) {
			small, large := took(unit), took(strings.Repeat(unit, 8))
			assert.Less(t, large, 8*small*4+50*time.Millisecond, "%v for 8x after %v", large, small)
		})
	}
}

func took(md string) time.Duration {
	best := time.Duration(1 << 62)
	for i := 0; i < 3; i++ {
		start := time.Now()
		URLs(md)
		best = min(best, time.Since(start))
	}
	return best
}

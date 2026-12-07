// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package msglinks reads the links out of a message's markdown as the web
// app's Links panel does: with marked's lexer and markedAutolinks.js. It is a
// port of only the parts of marked 18 that decide where a link is, so the two
// agree on code spans, bare URLs and their trailing punctuation. The shared
// fixture in testdata is the contract: the frontend's vitest runs the same
// messages through marked itself.
package msglinks

import (
	"net/url"
	"strings"
)

const (
	// MaxURLs is how many links one message gives at most: it bounds what a
	// single message costs whoever copies its links.
	MaxURLs = 50
	// MaxURLLength drops a longer URL, in bytes.
	MaxURLLength = 2048

	// workPerByte and minWork bound the search for where emphasis, a link or
	// a bare URL ends: no message in the fixtures comes near, while marked
	// itself takes seconds on 100 KB of unclosed asterisks.
	workPerByte = 64
	minWork     = 1 << 16
	// nestPerByte bounds the text quotes and lists read again at each level:
	// marked itself overflows its stack on a few thousand nested quotes.
	nestPerByte = 8
)

// URLs returns the http and https URLs a reader sees in a markdown message, in
// the order they first appear, each once, at most MaxURLs of them. A URL in a
// code span or a code block is not one, nor is one in raw HTML.
func URLs(markdown string) []string {
	return Resolved(markdown, nil)
}

// Resolved is URLs with each relative href resolved against base, as the
// Links panel resolves it against the server's origin; a nil base leaves
// them out, as URLs does.
func Resolved(markdown string, base *url.URL) []string {
	if markdown == "" {
		return nil
	}
	var urls []string
	seen := map[string]bool{}
	for _, href := range readLinks(markdown) {
		if !isWebURL(href) && base != nil {
			if ref, err := url.Parse(href); err == nil {
				href = base.ResolveReference(ref).String()
			}
		}
		if !isWebURL(href) || len(href) > MaxURLLength || seen[href] {
			continue
		}
		seen[href] = true
		urls = append(urls, href)
		if len(urls) == MaxURLs {
			break
		}
	}
	return urls
}

// isWebURL reports whether href is an absolute http or https URL with a host.
func isWebURL(href string) bool {
	rest, ok := cutPrefixFold(href, "https://")
	if !ok {
		rest, ok = cutPrefixFold(href, "http://")
	}
	return ok && rest != "" && rest[0] != '/'
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return s, false
	}
	return s[len(prefix):], true
}

// readLinks lexes markdown as marked does and returns every link's href in
// the order marked's walkTokens visits them.
func readLinks(markdown string) []string {
	links, _ := read(markdown)
	return links
}

func read(markdown string) ([]string, *lexer) {
	l := &lexer{
		defs:       map[string]string{},
		top:        true,
		budget:     workPerByte*len(markdown) + minWork,
		nestBudget: nestPerByte*len(markdown) + minWork,
	}
	src := strings.ReplaceAll(strings.ReplaceAll(markdown, "\r\n", "\n"), "\r", "\n")
	tokens := l.blockTokens(src, nil, false)
	for _, item := range l.queue {
		item.links = l.inlineTokens(item.text())
	}
	var links []string
	walk(tokens, &links)
	return links, l
}

func walk(tokens []*block, links *[]string) {
	for _, t := range tokens {
		if t.item != nil {
			*links = append(*links, t.item.links...)
		}
		for _, cell := range t.cells {
			*links = append(*links, cell.links...)
		}
		walk(t.children, links)
	}
}

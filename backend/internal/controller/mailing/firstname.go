// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailing

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	// _maxFullName is in bytes, _maxFirstName in letters.
	_maxFullName  = 120
	_maxFirstName = 30
	_maxWords     = 6
)

// firstName is the first name in a full name as people write their own, "" in
// any doubt: a wrong name, or a family name, is worse than none. What it
// returns is Latin letters, with a hyphen or an apostrophe between them.
func firstName(full string) string {
	if len(full) > _maxFullName {
		return ""
	}
	full = norm.NFC.String(full)
	if strings.ContainsFunc(full, func(r rune) bool { return !inName(r) }) {
		return ""
	}
	given := nameWords(full)
	all := given
	if family, rest, found := strings.Cut(full, ","); found {
		// "Silva, Maria". More words before the comma are a name with something
		// after it: "Maria Silva, Lisbon".
		before := nameWords(family)
		given = nameWords(rest)
		if len(before) != 1 || len(given) == 0 || familyFirst.has(before[0]) {
			return ""
		}
		all = append(before, given...)
	} else if len(given) > 0 {
		// "Silva M." has its family name first.
		if last := given[len(given)-1]; isInitial(last) || hungarianGiven.has(last) {
			return ""
		}
	}
	// One word may as well be a sign-in name, a company or a family name.
	if len(all) < 2 || len(all) > _maxWords {
		return ""
	}
	for _, word := range all {
		if !wellFormed(word) || notAPerson.has(word) {
			return ""
		}
	}
	first := given[0]
	if isInitial(first) || notFirst.has(first) || familyFirst.has(first) {
		return ""
	}
	for _, part := range strings.Split(first, "-") {
		if utf8.RuneCountInString(part) < 2 || familyFirst.has(part) {
			return ""
		}
	}
	// "SILVA Maria": the one word in capitals is the family name.
	if isUpper(first) && slices.ContainsFunc(all, func(w string) bool { return !isInitial(w) && !isUpper(w) }) {
		return ""
	}
	return cased(first)
}

// inName is whether r may stand in a full name: a Latin letter, not one of the
// styled ones, or what stands between them.
func inName(r rune) bool {
	return strings.ContainsRune(" .,-'’", r) || r < 0x2000 && unicode.Is(unicode.Latin, r) && (unicode.IsUpper(r) || unicode.IsLower(r))
}

// nameWords is the words of part, without the titles before it and the degrees
// after it.
func nameWords(part string) []string {
	words := strings.Fields(part)
	for len(words) > 0 && titles.has(strings.TrimSuffix(words[0], ".")) {
		words = words[1:]
	}
	for len(words) > 0 && suffixes.has(strings.TrimSuffix(words[len(words)-1], ".")) {
		words = words[:len(words)-1]
	}
	return words
}

func isInitial(word string) bool {
	return utf8.RuneCountInString(strings.TrimSuffix(word, ".")) == 1
}

// wellFormed is whether word is an initial, or letters with single hyphens and
// apostrophes between them: a dot may be a web address's.
func wellFormed(word string) bool {
	if isInitial(word) {
		word = strings.TrimSuffix(word, ".")
	}
	between := true
	for _, r := range word {
		if !unicode.IsLetter(r) && (between || r == '.' || r == ',') {
			return false
		}
		between = !unicode.IsLetter(r)
	}
	return !between
}

func isUpper(word string) bool { return word == strings.ToUpper(word) }

// cased is word as a name is written: one all in small letters or in capitals
// gets its capitals, and McKenzie keeps its own.
func cased(word string) string {
	if utf8.RuneCountInString(word) > _maxFirstName {
		return ""
	}
	if !isUpper(word) && word != strings.ToLower(word) {
		if r, _ := utf8.DecodeRuneInString(word); !unicode.IsUpper(r) {
			return ""
		}
		return word
	}
	parts := strings.Split(strings.ToLower(word), "-")
	for i, part := range parts {
		parts[i] = capital(part)
	}
	return strings.Join(parts, "-")
}

// capital is text with its first letter a capital.
func capital(text string) string {
	r, n := utf8.DecodeRuneInString(text)
	return string(unicode.ToTitle(r)) + text[n:]
}

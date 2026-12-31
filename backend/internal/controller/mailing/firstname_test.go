// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailing

import (
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"
)

func TestFirstName(t *testing.T) {
	for want, fulls := range map[string][]string{
		"Maria": {
			"Maria Silva", "maria silva", "MARIA SILVA", "maria Silva", "Maria SILVA", "  Maria   Silva ", "Maria da Conceição Silva",
			"Silva, Maria", "SILVA, Maria", "silva, maria", "Silva, Dr. Maria", "Silva,Maria", "Silva, Maria J.",
			"Dr. Maria Silva", "Dr Maria Silva", "Prof. Dr. Maria Silva", "Mr Maria Silva", "Mr. Maria Silva", "Mrs. Maria Silva", "MS. MARIA SILVA", "Ms Maria Silva",
			"Maria J. Silva", "Maria J Silva", "Maria Silva PhD", "Maria Silva Jr.", "Maria O'Neill", "Maria Silva-Costa", "Maria Lee",
		},
		"McKenzie": {"McKenzie Lee"}, "Mckenzie": {"mckenzie smith", "MCKENZIE SMITH"},
		"Jean-Luc": {"Jean-Luc Picard", "jean-luc picard", "JEAN-LUC PICARD"},
		"Mary":     {"Mary Ann Smith", "Smith, Mary Ann"},
		"José":     {"José García", "JOSÉ GARCÍA", norm.NFD.String("José García")},
		"Zoë":      {"Zoë Smith"}, "Łukasz": {"Łukasz Zieliński", "łukasz zieliński"}, "Øyvind": {"øyvind berg"},
		"D'Angelo": {"D'Angelo Smith"}, "D’Angelo": {"D’Angelo Smith"},
		"Péter": {"Péter Nagy"}, "Bo": {"Bo Smith"},
		"": {
			"", " ", ".", ",", "-", "'",
			// One word: a sign-in name, a company or a family name as well.
			"Maria", "maria", "octocat", "octocat42", "Acme", "Dr. Silva", "Mr Smith", "Smith Jr.", "Silva PhD", "Dr.",
			"maria@example.com", "Maria Silva <maria@example.com>",
			// Initials.
			"J. Smith", "J Smith", "J.R. Smith", "J. R. Smith", "J-P Smith", "JR Smith", "Smith, J.", "Silva M.", "Smith J",
			// A comma before something else than a first name.
			"Maria Silva, PhD", "Smith, PhD", "Smith, CFA", "Maria Silva, Lisbon", "Acme, Inc.", "Silva, Maria, Costa", "Silva,", ", Maria", "Nagy, Anna", "Nguyen, Van An",
			// Companies, teams and shared accounts.
			"Acme Corp", "Acme GmbH", "The Garden Team", "Garden Support", "Test User", "Acme Labs", "Maria and Ana", "No Name",
			// The family name comes first.
			"王小明", "王 小明", "田中 太郎", "たなか たろう", "김민준", "김 민준", "Nagy Anna", "NAGY Anna", "Kovács János", "Kovacs Janos", "Tóth-Nagy Anna",
			"Dr. Szabó Éva", "Szentgyörgyi Zoltán", "Nguyễn Văn An", "Nguyen Van An", "Đặng Thị Mai", "Wang Xiaoming", "Kim Min-jun", "Tanaka Yuki", "SATŌ Yuki",
			"SILVA Maria", "MARIA Silva",
			// Letters that say nothing of the order.
			"Мария Силва", "Μαρία Παππά", "محمد علي", "דוד לוי", "Mаria Silva", // the second a is Cyrillic
			// A part of a name.
			"de Silva", "van Dijk", "Van Dijk", "Abdul Rahman", "St. John", "Captain Smith",
			// No name at all.
			"Maria 🎉 Silva", "Maria Silva 2", "M4ria Silva", "Maria_Silva Costa", "Maria (Mia) Silva", "Maria \"Mia\" Silva", "Maria/Ana Silva",
			"https://example.com Silva", "www.example.com Silva", "example.com now", "Maria.Silva Costa", "Maria Silva.",
			"Maria\nSilva", "Maria\tSilva", "Maria\r\nBcc: x", "Maria\x00 Silva", "Maria\u202e Silva", "Maria\u200b Silva", "Maria\u00a0Silva", "\xff Silva", "Maria\u0336 Silva",
			"**Maria** Silva", "<b>Maria</b> Silva", "[Maria](https://example.com) Silva", "# Maria Silva", "{{name}} Silva", "Ｍａｒｉａ Silva", "𝓜aria Silva",
			"-Maria Silva", "Maria- Silva", "Ma--ria Silva", "Maria 'Silva'", "mARIA Silva",
			// Too long.
			"One two three four five six seven", strings.Repeat("Ab", 20) + " Silva", "Maria " + strings.Repeat("Silva", 200),
		},
	} {
		for _, full := range fulls {
			if got := firstName(full); got != want {
				t.Errorf("%q is called %q, want %q", full, got, want)
			}
		}
	}
}

// Whatever is stored, what goes into an email is letters.
func FuzzFirstName(f *testing.F) {
	for _, full := range []string{"Maria Silva", "Silva, Maria", "D’Angelo Smith", "A. Silva", "İpek Yılmaz", "ǆ ǆ", "ŉab Silva"} {
		f.Add(full)
	}
	f.Fuzz(func(t *testing.T, full string) {
		got := firstName(full)
		if len(got) > 4*_maxFirstName || strings.ContainsFunc(got, func(r rune) bool { return r != '-' && (!inName(r) || strings.ContainsRune(" .,", r)) }) {
			t.Errorf("%q is called %q", full, got)
		}
	})
}

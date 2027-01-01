// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package stream

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	trustTitle = regexp.MustCompile(`^Trust this (?:folder|repository)\?$`)
	trustYes   = regexp.MustCompile(`^Yes, I trust this (?:folder|repository)$`)
	// shortened is what Claude Code puts for the middle of a path that does not
	// fit: "/home/… [+21 chars] …YwaDD".
	shortened = regexp.MustCompile(`… ?\[\+(\d+) chars\] ?…`)
)

// TrustPrompt is Claude Code's "Trust this folder?", or "Trust this
// repository?" for a folder in one.
type TrustPrompt struct {
	// Folder is the one Claude Code was started in, as the question shows it.
	Folder string
	// Yes is whether "Yes, I trust this …" is the choice selected, rather than
	// "No, exit".
	Yes bool
}

// TrustPrompt reads that question off the screen, when all of it is there.
func (s *Screen) TrustPrompt() (p TrustPrompt, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	titled, explained, no, answers := false, false, false, false
	for _, line := range s.linesLocked() {
		choice, selected := strings.CutPrefix(line, "❯")
		choice = strings.TrimSpace(choice) // a non-breaking space too
		switch {
		case !titled:
			titled = trustTitle.MatchString(line)
		case !explained:
			if explained = strings.HasPrefix(line, "Files here can run code"); !explained {
				// A path on several rows has a bar before each.
				p.Folder += strings.TrimSpace(strings.TrimPrefix(line, "│"))
			}
		case choice == "No, exit":
			no = selected
		case trustYes.MatchString(choice):
			// In a repository the first path is the repository's.
			if _, from, found := strings.Cut(p.Folder, "Opened from"); found {
				p.Folder = strings.TrimSpace(from)
			}
			p.Yes, answers = selected, no != selected
		case strings.HasPrefix(line, "enter to confirm"):
			// Not [confirming]: a short terminal shows no blank row above it.
			return p, answers
		}
	}
	return p, false
}

// Names reports whether the question is about dir.
func (p TrustPrompt) Names(dir string) bool {
	if m := shortened.FindStringSubmatchIndex(p.Folder); m != nil {
		start, end := p.Folder[:m[0]], p.Folder[m[1]:]
		hidden, err := strconv.Atoi(p.Folder[m[2]:m[3]])
		return err == nil && strings.HasPrefix(dir, start) && strings.HasSuffix(dir, end) &&
			utf8.RuneCountInString(start)+hidden+utf8.RuneCountInString(end) == utf8.RuneCountInString(dir)
	}
	// A space where the path was broken is not on the screen.
	return p.Folder != "" && withoutSpace(p.Folder) == withoutSpace(dir)
}

func withoutSpace(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

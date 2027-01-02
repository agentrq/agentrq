// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package stream

import "testing"

// The trust questions are recordings of Claude Code 2.1.358, on a 100×30
// terminal and on a 45×16 one, as a phone's.
func TestTrustPrompt(t *testing.T) {
	const (
		forks  = "/tmp/home/someone/projects/one-long-thread/h/.agentrq/forks/"
		folder = forks + "0oDUqjYwaBB"
		repo   = forks + "0oDUqjYwaDD"
		asked  = "Trust this folder?\r\n\r\n/a/b\r\n\r\nFiles here can run code without asking.\r\n\r\n"
		end    = "\r\n\r\nenter to confirm · esc to cancel"
	)
	cases := []struct {
		name    string
		cols    int
		out     []byte
		dir     string
		yes, ok bool
	}{
		{"nothing printed", 100, nil, "", false, false},
		{"a folder", 100, recording(t, "testdata/trust-folder.bin"), folder, false, true},
		{"a folder, yes selected", 100, recording(t, "testdata/trust-folder-yes.bin"), folder, true, true},
		{"a folder in a repository", 100, recording(t, "testdata/trust-repository.bin"), repo, false, true},
		{"a phone's, the path on two rows", 45, recording(t, "testdata/trust-folder-narrow.bin"), folder, false, true},
		{"a phone's, the path shortened", 45, recording(t, "testdata/trust-repository-narrow.bin"), repo, false, true},
		{"non-breaking spaces", 100, []byte(asked + "  No, exit\r\n❯\u00a0Yes, I trust this folder" + end), "/a/b", true, true},
		{"half drawn", 100, []byte(asked + "❯ No, exit"), "", false, false},
		{"no yes", 100, []byte(asked + "❯ No, exit" + end), "", false, false},
		{"nothing selected", 100, []byte(asked + "  No, exit\r\n  Yes, I trust this folder" + end), "", false, false},
		{"another question", 100, []byte("Delete this?\r\n\r\n❯ No, exit\r\n  Yes, I trust this folder" + end), "", false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rows := 30
			if c.cols == 45 {
				rows = 16
			}
			s := NewScreen(c.cols, rows)
			if _, err := s.Write(c.out); err != nil {
				t.Fatal(err)
			}
			p, ok := s.TrustPrompt()
			if ok != c.ok || ok && p.Yes != c.yes {
				t.Fatalf("TrustPrompt() = %+v, %v; want yes %v, %v", p, ok, c.yes, c.ok)
			}
			if !ok {
				return
			}
			if !p.Names(c.dir) {
				t.Errorf("%q does not name %s", p.Folder, c.dir)
			}
			for _, other := range []string{"", "/", c.dir + "x", "/x" + c.dir, c.dir[:len(c.dir)-1] + "x"} {
				if p.Names(other) {
					t.Errorf("%q names %q", p.Folder, other)
				}
			}
		})
	}
}

func TestATrustPromptNamesAPathWithSpaces(t *testing.T) {
	for folder, want := range map[string]bool{
		"/home/me/myforks/a":                        true, // broken at the space
		"/home/me/my forks/a":                       true,
		"/home/… [+8 chars] …/a":                    false,
		"/home/… [+11 chars] …/a":                   true,
		"/home/… [+99999999999999999999 chars] …/a": false,
		"": false,
	} {
		if got := (TrustPrompt{Folder: folder}).Names("/home/me/my forks/a"); got != want {
			t.Errorf("Names with %q = %v, want %v", folder, got, want)
		}
	}
}

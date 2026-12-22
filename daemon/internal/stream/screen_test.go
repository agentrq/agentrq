// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package stream

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/hinshun/vt10x"
)

// render feeds a redraw into a fresh terminal and returns what it shows, which
// is what a reattaching client would actually see.
func render(t *testing.T, redraw []byte, cols, rows int) *Screen {
	t.Helper()
	s := NewScreen(cols, rows)
	if _, err := s.Write(redraw); err != nil {
		t.Fatalf("render: %v", err)
	}
	return s
}

// text returns a row's visible characters.
func (s *Screen) text(y int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rowTextLocked(y)
}

// THE test for this milestone. A progress bar rewritten a thousand times is
// one line; a client attaching must see the bar as it looks now, not a
// thousand frames of how it got there.
func TestAttachingSeesTheProgressBarAsItIsNow(t *testing.T) {
	s := NewScreen(40, 10)

	// A thousand redraws of the same line, exactly what claude-code does.
	for i := 0; i <= 1000; i++ {
		fmt.Fprintf(newWriter(s), "\r[%-10s] %d%%", strings.Repeat("=", i/100), i/10)
	}

	redraw := s.Redraw()
	shown := render(t, redraw, 40, 10)

	if got := shown.text(0); got != "[==========] 100%" {
		t.Errorf("row 0 = %q, want the bar at its final state", got)
	}
	// And row 1 is empty: a thousand redraws produced one line, not a
	// thousand. This is the assertion a byte-history replay would fail.
	if got := shown.text(1); got != "" {
		t.Errorf("row 1 = %q, want nothing — the redraws were replayed as history", got)
	}

	// A redraw of one line must not be the size of the history that produced
	// it. Byte history here would be roughly 20 KB.
	if len(redraw) > 2048 {
		t.Errorf("redraw is %d bytes for a single line of content", len(redraw))
	}
}

func TestRedrawReproducesTheScreen(t *testing.T) {
	s := NewScreen(40, 6)
	w := newWriter(s)
	fmt.Fprint(w, "first line\r\n")
	fmt.Fprint(w, "second line\r\n")
	fmt.Fprint(w, "third")

	shown := render(t, s.Redraw(), 40, 6)
	for y, want := range []string{"first line", "second line", "third"} {
		if got := shown.text(y); got != want {
			t.Errorf("row %d = %q, want %q", y, got, want)
		}
	}
}

// A reattached terminal that loses every colour looks broken in a way that is
// hard to attribute — people reasonably assume the program changed.
func TestRedrawKeepsColour(t *testing.T) {
	s := NewScreen(20, 3)
	// Red foreground, then a reset.
	fmt.Fprint(newWriter(s), "\x1b[31mred\x1b[0m plain")

	redraw := s.Redraw()
	if !bytes.Contains(redraw, []byte("\x1b[")) {
		t.Fatal("the redraw carries no attributes at all")
	}

	shown := render(t, redraw, 20, 3)
	shown.mu.Lock()
	fg := shown.term.Cell(0, 0).FG
	plainFG := shown.term.Cell(4, 0).FG
	shown.mu.Unlock()

	if fg == plainFG {
		t.Error("the coloured and uncoloured cells came back identical")
	}
	if fg == vt10x.DefaultFG {
		t.Error("the coloured cell lost its colour")
	}
}

// Without the leading reset, whatever the viewer's terminal was last told
// about colour bleeds into the first cell of the redraw.
func TestRedrawStartsByResettingAttributes(t *testing.T) {
	s := NewScreen(20, 3)
	fmt.Fprint(newWriter(s), "hello")
	if got := s.Redraw(); !bytes.HasPrefix(got, []byte("\x1b[0m")) {
		t.Errorf("redraw does not begin with a reset: %q", got[:min(12, len(got))])
	}
}

// Anything typed after a reattach has to appear where the program thinks the
// cursor is.
func TestRedrawRestoresTheCursor(t *testing.T) {
	s := NewScreen(40, 6)
	fmt.Fprint(newWriter(s), "line one\r\nline two\r\nabc")

	redraw := s.Redraw()
	shown := render(t, redraw, 40, 6)

	shown.mu.Lock()
	cur := shown.term.Cursor()
	shown.mu.Unlock()
	if cur.Y != 2 || cur.X != 3 {
		t.Errorf("cursor at (%d,%d), want (3,2)", cur.X, cur.Y)
	}
}

// Emitting trailing blanks for every row triples the size of a redraw on a
// mostly-empty screen, which is the usual case.
func TestRedrawDoesNotPadEveryRow(t *testing.T) {
	big := NewScreen(200, 50)
	fmt.Fprint(newWriter(big), "one short line")

	if n := len(big.Redraw()); n > 400 {
		t.Errorf("redraw of a nearly empty 200x50 screen is %d bytes", n)
	}
}

func TestResize(t *testing.T) {
	s := NewScreen(80, 24)
	if c, r := s.Size(); c != 80 || r != 24 {
		t.Fatalf("size = %dx%d", c, r)
	}
	s.Resize(120, 40)
	if c, r := s.Size(); c != 120 || r != 40 {
		t.Errorf("size after resize = %dx%d, want 120x40", c, r)
	}
	// A zero dimension is not a window and must not be applied.
	s.Resize(0, 40)
	s.Resize(120, 0)
	if c, r := s.Size(); c != 120 || r != 40 {
		t.Errorf("a zero dimension changed the size to %dx%d", c, r)
	}
}

func TestNewScreenDefaultsToARealWindow(t *testing.T) {
	s := NewScreen(0, 0)
	if c, r := s.Size(); c != 80 || r != 24 {
		t.Errorf("default size = %dx%d, want 80x24", c, r)
	}
}

// The screen is fed while nobody is watching — that is the point. It has to be
// right the moment somebody attaches, and cannot be rebuilt later from bytes
// that were never kept.
func TestTheScreenIsMaintainedWithoutAViewer(t *testing.T) {
	s := NewScreen(40, 4)
	fmt.Fprint(newWriter(s), "written with nobody attached\r\n")
	if got := render(t, s.Redraw(), 40, 4).text(0); got != "written with nobody attached" {
		t.Errorf("row 0 = %q", got)
	}
}

// newWriter adapts a Screen for fmt.Fprintf.
func newWriter(s *Screen) *screenWriter { return &screenWriter{s} }

type screenWriter struct{ s *Screen }

func (w *screenWriter) Write(p []byte) (int, error) { return w.s.Write(p) }

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// The last thing a process printed is what explains why it stopped, so it is
// read back joined up, past the blank rows below it.
func TestLastLine(t *testing.T) {
	cases := []struct {
		name, out, want string
	}{
		{"nothing printed", "", ""},
		{"blank rows after it", "first\r\nlast words\r\n\r\n", "last words"},
		{"wrapped over rows", "x\r\n012345678 abc", "012345678 abc"},
		{"full but not wrapped", "0123456789\r\nabc", "abc"},
		{"spinner erased after it", "failed\r\n|\x1b[1G\x1b[0K", "failed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := NewScreen(10, 5)
			if _, err := s.Write([]byte(c.out)); err != nil {
				t.Fatal(err)
			}
			if got := s.LastLine(); got != c.want {
				t.Fatalf("LastLine() = %q, want %q", got, c.want)
			}
		})
	}
}

// vt10x ignores a CSI sequence's private marker, so each of these did what its
// unmarked twin does: move the cursor, scroll, or restyle the text.
func TestPrivateSequencesDoNotActAsTheirPublicTwins(t *testing.T) {
	cases := []struct{ name, seq string }{
		{"kitty keyboard query", "\x1b[?u"},
		{"kitty keyboard push", "\x1b[>1u"},
		{"kitty keyboard pop", "\x1b[<u"},
		{"kitty keyboard set", "\x1b[=1;1u"},
		{"save private modes", "\x1b[?1049s"},
		{"graphics query", "\x1b[?1;1S"},
		{"modify other keys", "\x1b[>4;2m"},
		{"mode query", "\x1b[?2026$p"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			want, whole, split := NewScreen(20, 5), NewScreen(20, 5), NewScreen(20, 5)
			mustWrite(t, want, "\x1b7one\r\ntwo!")
			mustWrite(t, whole, "\x1b7one\r\ntwo"+c.seq+"!")
			for _, b := range []byte("\x1b7one\r\ntwo" + c.seq + "!") {
				mustWrite(t, split, string(b))
			}
			if got := whole.Redraw(); !bytes.Equal(got, want.Redraw()) {
				t.Errorf("in one write: %q, want %q", got, want.Redraw())
			}
			if got := split.Redraw(); !bytes.Equal(got, want.Redraw()) {
				t.Errorf("byte by byte: %q, want %q", got, want.Redraw())
			}
		})
	}
}

func TestSequencesTheScreenKnowsStillReachIt(t *testing.T) {
	cases := []struct{ name, out, want string }{
		{"restore cursor", "\x1b[sab\x1b[uX", "Xb"},
		{"a private erase", "abc\x1b[1;1H\x1b[?K", ""},
		{"an escape that is not CSI", "\x1b7ab\x1b8X", "Xb"},
		{"an escape cut short by another", "ab\x1b[\x1b[1;1HX", "Xb"},
		{"a private sequence after an unfinished title", "\x1b]0;title\x1b[?uhello", "hello"},
		{"a private sequence after an unfinished CSI", "abc\r\ndef\x1b[\x1b[>0qHello", "defHello"},
		{"a private sequence past the limit", "\x1b[?" + strings.Repeat("1", maxCSI) + "Z", "1Z"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := NewScreen(20, 5)
			mustWrite(t, s, c.out)
			if got := s.LastLine(); !strings.HasSuffix(got, c.want) || (c.want == "" && got != "") {
				t.Fatalf("LastLine() = %q, want %q", got, c.want)
			}
		})
	}

	s := NewScreen(20, 5)
	mustWrite(t, s, "\x1b[?25l")
	if !bytes.HasSuffix(s.Redraw(), []byte("\x1b[?25l")) {
		t.Fatal("the hidden cursor was lost")
	}
}

func mustWrite(t *testing.T, s *Screen, out string) {
	t.Helper()
	if n, err := s.Write([]byte(out)); err != nil || n != len(out) {
		t.Fatalf("Write() = %d, %v; want %d", n, err, len(out))
	}
}

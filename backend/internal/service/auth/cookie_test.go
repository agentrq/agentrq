// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestOwnCookie(t *testing.T) {
	checked := 0
	own := func(v string) (struct{}, error) {
		checked++
		if !strings.HasPrefix(v, "own") {
			return struct{}{}, errors.New("not this server's")
		}
		return struct{}{}, nil
	}
	many := slices.Repeat([]string{"other"}, maxSameNameCookies-1)
	for _, c := range []struct {
		name    string
		values  []string
		want    string
		checked int
	}{
		{"none", nil, "", 0},
		// The caller checks it anyway, and says why it is refused.
		{"a lone one", []string{"other"}, "other", 0},
		{"this server's first", []string{"own", "other"}, "own", 1},
		{"another server's first", []string{"other", "own"}, "own", 2},
		{"two of this server's", []string{"other", "own-a", "own-b"}, "own-a", 2},
		{"none of this server's", []string{"other", "third"}, "other", 2},
		{"the last one looked at", append(slices.Clone(many), "own"), "own", maxSameNameCookies},
		{"past the bound", append(slices.Clone(many), "other", "own"), "other", maxSameNameCookies},
	} {
		checked = 0
		if got := OwnCookie(c.values, own); got != c.want || checked != c.checked {
			t.Errorf("%s: %q after %d checks, want %q after %d", c.name, got, checked, c.want, c.checked)
		}
	}
}

func TestCookieValues(t *testing.T) {
	r := &http.Request{Header: http.Header{"Cookie": {"at=a; rt=b", `at="c"`}}}
	if got := CookieValues(r, "at"); !slices.Equal(got, []string{"a", "c"}) {
		t.Errorf("at: %q", got)
	}
	if got := CookieValues(r, "none"); got != nil {
		t.Errorf("none: %q", got)
	}
}

// A cookie read by name is the first one of that name, which is another
// server's when a parent domain has one: every reader takes them all, and
// picks with OwnCookie.
func TestNoCookieIsReadByNameAlone(t *testing.T) {
	// Any argument is a name, but the forms a cookie is set with.
	call := regexp.MustCompile(`\.Cookies?\(\s*([^\n]*)`)
	sets := regexp.MustCompile(`^(\)|&|cookie\)|h\.sessionCookie\()`)
	files := 0
	err := filepath.WalkDir(filepath.Join("..", "..", ".."), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		files++
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range call.FindAllSubmatch(src, -1) {
			if !sets.Match(m[1]) {
				t.Errorf("%s: %q reads by name: read them all and pick with auth.OwnCookie", path, m[0])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 100 {
		t.Errorf("read %d files: the test looks in the wrong place", files)
	}
}

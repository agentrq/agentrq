// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package gitsync

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeGitHub is enough of GitHub's git data API for a push: commits hold a
// whole file map, a tree is named after its commit-to-be.
type fakeGitHub struct {
	mu       sync.Mutex
	branches map[string]string
	commits  map[string]map[string][]byte // commit -> files
	trees    map[string]map[string][]byte // tree -> files
	parents  map[string]string            // tree -> commit it came from
	def      string
	n        int
	calls    []string
	// before answers a request instead of the fake when it returns true.
	before func(w http.ResponseWriter, r *http.Request) bool
}

func newFakeGitHub() *fakeGitHub {
	return &fakeGitHub{
		branches: map[string]string{"main": "c0"},
		commits:  map[string]map[string][]byte{"c0": {"README.md": []byte("hi")}},
		trees:    map[string]map[string][]byte{},
		parents:  map[string]string{},
		def:      "main",
	}
}

func (f *fakeGitHub) id(p string) string { f.n++; return p + strconv.Itoa(f.n) }

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.RequestURI())
	if f.before != nil && f.before(w, r) {
		return
	}
	p, ok := strings.CutPrefix(r.URL.Path, "/repos/o/r")
	if !ok {
		http.NotFound(w, r)
		return
	}
	write := func(status int, v any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	switch {
	case len(f.branches) == 0 && strings.HasPrefix(p, "/git/"):
		// GitHub's git data API on a repository with no commit.
		write(409, map[string]any{"message": "Git Repository is empty."})
	case r.Method == http.MethodPut && strings.HasPrefix(p, "/contents/"):
		b := body["branch"].(string)
		if _, ok := f.branches[b]; ok {
			write(422, nil)
			return
		}
		c, _ := base64.StdEncoding.DecodeString(body["content"].(string))
		id := f.id("c")
		f.commits[id] = map[string][]byte{strings.TrimPrefix(p, "/contents/"): c}
		f.branches[b] = id
		write(201, map[string]any{"commit": map[string]any{"sha": id}})
	case r.Method == http.MethodGet && p == "":
		write(200, map[string]any{"default_branch": f.def})
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/git/ref/heads/"):
		sha, ok := f.branches[strings.TrimPrefix(p, "/git/ref/heads/")]
		if !ok {
			write(404, nil)
			return
		}
		write(200, map[string]any{"object": map[string]any{"sha": sha}})
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/git/commits/"):
		write(200, map[string]any{"tree": map[string]any{"sha": "t" + strings.TrimPrefix(p, "/git/commits/")}})
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/git/trees/t"):
		files := f.commits[strings.TrimPrefix(p, "/git/trees/t")]
		var es []map[string]any
		folder := false
		for path := range files {
			if strings.HasPrefix(path, Folder+"/") {
				folder = true
			} else {
				es = append(es, map[string]any{"path": path, "type": "blob", "sha": BlobSHA(files[path])})
			}
		}
		if folder {
			es = append(es, map[string]any{"path": Folder, "type": "tree", "sha": "f" + strings.TrimPrefix(p, "/git/trees/t")})
		}
		write(200, map[string]any{"tree": es})
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/git/trees/f"):
		if r.URL.Query().Get("recursive") != "1" {
			write(400, nil)
			return
		}
		files := f.commits[strings.TrimPrefix(p, "/git/trees/f")]
		es := []map[string]any{{"path": "skills", "type": "tree", "sha": "x"}}
		for path, c := range files {
			if rest, ok := strings.CutPrefix(path, Folder+"/"); ok {
				es = append(es, map[string]any{"path": rest, "type": "blob", "sha": BlobSHA(c)})
			}
		}
		write(200, map[string]any{"tree": es})
	case r.Method == http.MethodPost && p == "/git/blobs":
		c, _ := base64.StdEncoding.DecodeString(body["content"].(string))
		sha := BlobSHA(c)
		f.trees["blob:"+sha] = map[string][]byte{"": c}
		write(201, map[string]any{"sha": sha})
	case r.Method == http.MethodPost && p == "/git/trees":
		base := strings.TrimPrefix(body["base_tree"].(string), "t")
		files := map[string][]byte{}
		for k, v := range f.commits[base] {
			files[k] = v
		}
		for _, raw := range body["tree"].([]any) {
			e := raw.(map[string]any)
			path := e["path"].(string)
			switch sha, has := e["sha"]; {
			case has && sha == nil:
				delete(files, path)
			case has:
				files[path] = f.trees["blob:"+sha.(string)][""]
			default:
				files[path] = []byte(e["content"].(string))
			}
		}
		id := f.id("tree")
		f.trees[id] = files
		write(201, map[string]any{"sha": id})
	case r.Method == http.MethodPost && p == "/git/commits":
		id := f.id("c")
		f.commits[id] = f.trees[body["tree"].(string)]
		f.parents[id] = body["parents"].([]any)[0].(string)
		write(201, map[string]any{"sha": id})
	case r.Method == http.MethodPatch && strings.HasPrefix(p, "/git/refs/heads/"):
		b := strings.TrimPrefix(p, "/git/refs/heads/")
		sha := body["sha"].(string)
		if f.parents[sha] != f.branches[b] {
			write(422, nil)
			return
		}
		f.branches[b] = sha
		write(200, nil)
	case r.Method == http.MethodPost && p == "/git/refs":
		b := strings.TrimPrefix(body["ref"].(string), "refs/heads/")
		if _, ok := f.branches[b]; ok {
			write(422, nil)
			return
		}
		f.branches[b] = body["sha"].(string)
		write(201, nil)
	default:
		http.NotFound(w, r)
	}
}

func githubService(t *testing.T, f http.Handler) *service {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return &service{client: srv.Client(), githubAPI: srv.URL, githubWeb: "https://github.example", gitlabBase: func(string) string { return srv.URL }}
}

var ghTarget = Target{Provider: ProviderGitHub, Repo: "o/r", Branch: "agentrq", Token: "tok"}

func TestNew(t *testing.T) {
	s := New().(*service)
	if s.githubAPI != "https://api.github.com" || s.gitlabBase("gitlab.example") != "https://gitlab.example" {
		t.Fatalf("unexpected defaults: %+v", s)
	}
}

func TestValidRepoAndBranch(t *testing.T) {
	for repo, want := range map[string]bool{"o/r": true, "group/sub/proj": true, "o": false, "o/..": false, "o/r/": false, "o r/x": false, strings.Repeat("a", 250) + "/bcdef": false} {
		if got := ValidRepo(repo); got != want {
			t.Errorf("ValidRepo(%q) = %v", repo, got)
		}
	}
	for branch, want := range map[string]bool{"agentrq": true, "sync/agentrq": true, "-x": false, "a..b": false, "a//b": false, "a/": false, "a.lock": false, "a.": false, "": false, strings.Repeat("a", 101): false} {
		if got := ValidBranch(branch); got != want {
			t.Errorf("ValidBranch(%q) = %v", branch, got)
		}
	}
}

func TestBlobSHA(t *testing.T) {
	// git hash-object of "hello\n".
	if got := BlobSHA([]byte("hello\n")); got != "ce013625030ba8dba906f756967f9e9ca394464a" {
		t.Fatalf("BlobSHA = %s", got)
	}
}

func TestPushRefusesBadTargets(t *testing.T) {
	s := githubService(t, http.NotFoundHandler())
	ctx := context.Background()
	for _, tc := range []struct {
		t     Target
		files map[string][]byte
	}{
		{Target{Provider: ProviderGitHub, Repo: "bad", Branch: "b"}, nil},
		{Target{Provider: ProviderGitHub, Repo: "o/r", Branch: "a..b"}, nil},
		{Target{Provider: "bitbucket", Repo: "o/r", Branch: "b"}, nil},
		{Target{Provider: ProviderGitLab, Repo: "o/r", Branch: "b"}, nil},
	} {
		if _, err := s.Push(ctx, tc.t, tc.files, "m"); !errors.Is(err, ErrInvalidTarget) {
			t.Errorf("%+v: err = %v", tc.t, err)
		}
	}
	if _, err := s.Push(ctx, ghTarget, map[string][]byte{"README.md": nil}, "m"); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("a file outside the folder: err = %v", err)
	}
}

func TestGitHubPushCreatesBranchThenUpdatesAndDeletes(t *testing.T) {
	f := newFakeGitHub()
	s := githubService(t, f)
	ctx := context.Background()
	bin := []byte{0xff, 0xfe, 0x00}
	files := map[string][]byte{
		".agentrq/plugin.json":            []byte(`{}`),
		".agentrq/memory/memory.md":       []byte("one"),
		".agentrq/skills/a/SKILL.md":      []byte("skill"),
		".agentrq/skills/a/assets/x.bin":  bin,
		".agentrq/skills/a/refs/notes.md": []byte("notes"),
	}
	res, err := s.Push(ctx, ghTarget, files, "sync")
	if err != nil || !res.Changed {
		t.Fatalf("first push: %+v %v", res, err)
	}
	if res.URL != "https://github.example/o/r/commit/"+res.Commit {
		t.Fatalf("URL = %s", res.URL)
	}
	got := f.commits[f.branches["agentrq"]]
	if string(got["README.md"]) != "hi" || string(got[".agentrq/skills/a/assets/x.bin"]) != string(bin) || len(got) != 6 {
		t.Fatalf("branch holds %v", got)
	}
	if f.branches["main"] != "c0" {
		t.Fatal("the default branch moved")
	}

	// The same snapshot again changes nothing.
	if res, err := s.Push(ctx, ghTarget, files, "sync"); err != nil || res.Changed || res.Commit != "" {
		t.Fatalf("unchanged push: %+v %v", res, err)
	}

	delete(files, ".agentrq/skills/a/refs/notes.md")
	files[".agentrq/memory/memory.md"] = []byte("two")
	res, err = s.Push(ctx, ghTarget, files, "sync")
	if err != nil || !res.Changed {
		t.Fatalf("second push: %+v %v", res, err)
	}
	got = f.commits[f.branches["agentrq"]]
	if _, ok := got[".agentrq/skills/a/refs/notes.md"]; ok || string(got[".agentrq/memory/memory.md"]) != "two" {
		t.Fatalf("branch holds %v", got)
	}
}

func TestGitHubPushRetriesWhenTheBranchMoves(t *testing.T) {
	f := newFakeGitHub()
	f.branches["agentrq"] = "c0"
	s := githubService(t, f)
	moved := false
	f.before = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodPatch && !moved {
			moved = true
			f.commits["cX"] = map[string][]byte{"README.md": []byte("hi"), "other.txt": []byte("x")}
			f.branches["agentrq"] = "cX"
		}
		return false
	}
	res, err := s.Push(context.Background(), ghTarget, map[string][]byte{".agentrq/plugin.json": []byte("{}")}, "m")
	if err != nil || !res.Changed {
		t.Fatalf("push: %+v %v", res, err)
	}
	if got := f.commits[f.branches["agentrq"]]; string(got["other.txt"]) != "x" {
		t.Fatalf("the retry lost the other push's file: %v", got)
	}

	// A branch that keeps moving fails after the attempts.
	f.before = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodPatch {
			w.WriteHeader(422)
			return true
		}
		return false
	}
	if _, err := s.Push(context.Background(), ghTarget, map[string][]byte{".agentrq/plugin.json": []byte("{\"x\":1}")}, "m"); !errors.Is(err, errMoved) {
		t.Fatalf("err = %v", err)
	}
}

func TestGitHubPushErrors(t *testing.T) {
	files := map[string][]byte{".agentrq/plugin.json": []byte("{}"), ".agentrq/b.bin": {0xff}}
	fail := func(method, prefix string, status int, body string) func(w http.ResponseWriter, r *http.Request) bool {
		return func(w http.ResponseWriter, r *http.Request) bool {
			if r.Method == method && strings.HasPrefix(r.URL.RequestURI(), prefix) {
				w.WriteHeader(status)
				_, _ = w.Write([]byte(body))
				return true
			}
			return false
		}
	}
	for name, tc := range map[string]struct {
		before func(w http.ResponseWriter, r *http.Request) bool
		branch bool
		want   error
		text   string
	}{
		"ref unauthorized": {before: fail("GET", "/repos/o/r/git/ref/heads/agentrq", 401, ""), want: ErrDenied},
		"ref forbidden":    {before: fail("GET", "/repos/o/r/git/ref/heads/agentrq", 403, ""), want: ErrDenied},
		"ref other":        {before: fail("GET", "/repos/o/r/git/ref/heads/agentrq", 500, ""), text: "answered 500 to reading the branch"},
		"repo exact missing": {before: func(w http.ResponseWriter, r *http.Request) bool {
			return r.URL.Path == "/repos/o/r" && fail("GET", "/repos/o/r", 404, "")(w, r)
		}, want: ErrNotFound},
		"default other":       {before: fail("GET", "/repos/o/r/git/ref/heads/main", 500, ""), text: "reading the default branch"},
		"commit refused":      {branch: true, before: fail("GET", "/repos/o/r/git/commits/", 500, ""), text: "reading the branch's commit"},
		"root tree refused":   {branch: true, before: fail("GET", "/repos/o/r/git/trees/t", 500, ""), text: "reading the branch's files"},
		"blob refused":        {branch: true, before: fail("POST", "/repos/o/r/git/blobs", 403, ""), want: ErrDenied},
		"tree refused":        {branch: true, before: fail("POST", "/repos/o/r/git/trees", 500, ""), text: "storing the folder"},
		"commit make refused": {branch: true, before: fail("POST", "/repos/o/r/git/commits", 500, ""), text: "making the commit"},
		"patch refused":       {branch: true, before: fail("PATCH", "/repos/o/r/git/refs/", 403, ""), want: ErrDenied},
		"create ref refused":  {before: fail("POST", "/repos/o/r/git/refs", 500, ""), text: "moving the branch"},
		"bad json":            {before: fail("GET", "/repos/o/r/git/ref/heads/agentrq", 200, "{"), text: "could not be read"},
		"bad repo json": {before: func(w http.ResponseWriter, r *http.Request) bool {
			return r.URL.Path == "/repos/o/r" && fail("GET", "/repos/o/r", 200, "{")(w, r)
		}, text: "could not be read"},
		"bad default json":      {before: fail("GET", "/repos/o/r/git/ref/heads/main", 200, "{"), text: "could not be read"},
		"bad commit json":       {branch: true, before: fail("GET", "/repos/o/r/git/commits/", 200, "{"), text: "could not be read"},
		"bad root json":         {branch: true, before: fail("GET", "/repos/o/r/git/trees/t", 200, "{"), text: "could not be read"},
		"bad blob json":         {branch: true, before: fail("POST", "/repos/o/r/git/blobs", 201, "{"), text: "could not be read"},
		"bad tree json":         {branch: true, before: fail("POST", "/repos/o/r/git/trees", 201, "{"), text: "could not be read"},
		"bad commit make json":  {branch: true, before: fail("POST", "/repos/o/r/git/commits", 201, "{"), text: "could not be read"},
		"folder refused":        {branch: true, before: fail("GET", "/repos/o/r/git/trees/f", 500, ""), text: "reading the branch's files"},
		"bad folder json":       {branch: true, before: fail("GET", "/repos/o/r/git/trees/f", 200, "{"), text: "could not be read"},
		"folder truncated":      {branch: true, before: fail("GET", "/repos/o/r/git/trees/f", 200, `{"tree":[],"truncated":true}`), text: "more files than GitHub lists"},
		"unreachable on patch":  {branch: true, before: hangUp("PATCH")},
		"unreachable on create": {before: hangUp("POST /repos/o/r/git/refs")},
		"unreachable on ref":    {before: hangUp("GET /repos/o/r/git/ref/heads/agentrq")},
		"unreachable on repo": {before: func(w http.ResponseWriter, r *http.Request) bool {
			return r.URL.Path == "/repos/o/r" && hangUp("GET")(w, r)
		}},
		"unreachable on default": {before: hangUp("GET /repos/o/r/git/ref/heads/main")},
		"unreachable on commit":  {branch: true, before: hangUp("GET /repos/o/r/git/commits/")},
		"unreachable on root":    {branch: true, before: hangUp("GET /repos/o/r/git/trees/t")},
		"unreachable on folder":  {branch: true, before: hangUp("GET /repos/o/r/git/trees/f")},
		"unreachable on blob":    {branch: true, before: hangUp("POST /repos/o/r/git/blobs")},
		"unreachable on tree":    {branch: true, before: hangUp("POST /repos/o/r/git/trees")},
		"unreachable on make":    {branch: true, before: hangUp("POST /repos/o/r/git/commits")},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeGitHub()
			f.commits["c0"][".agentrq/old.md"] = []byte("old")
			if tc.branch {
				f.branches["agentrq"] = "c0"
			}
			f.before = tc.before
			_, err := githubService(t, f).Push(context.Background(), ghTarget, files, "m")
			switch {
			case tc.want != nil && !errors.Is(err, tc.want):
				t.Fatalf("err = %v, want %v", err, tc.want)
			case tc.text != "" && (err == nil || !strings.Contains(err.Error(), tc.text)):
				t.Fatalf("err = %v, want %q", err, tc.text)
			case err == nil:
				t.Fatal("no error")
			}
		})
	}
}

// hangUp drops the connection of a request whose "METHOD URI" starts with
// prefix.
func hangUp(prefix string) func(w http.ResponseWriter, r *http.Request) bool {
	return func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.Method+" "+r.URL.RequestURI(), prefix) {
			return false
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
		return true
	}
}

func TestCallRefusesBadInput(t *testing.T) {
	s := githubService(t, http.NotFoundHandler())
	if _, _, err := s.call(context.Background(), http.MethodGet, "http://x", nil, map[string]any{"c": make(chan int)}, nil); err == nil {
		t.Fatal("an unencodable body was sent")
	}
	if _, _, err := s.call(context.Background(), "BAD METHOD", "http://x", nil, nil, nil); err == nil {
		t.Fatal("a bad method was sent")
	}
}

// fakeGitLab is enough of GitLab's API for a push.
type fakeGitLab struct {
	mu       sync.Mutex
	branches map[string]map[string][]byte
	def      string
	empty    bool
	pageSize int
	commits  int
	last     map[string]any
	before   func(w http.ResponseWriter, r *http.Request) bool
}

func newFakeGitLab() *fakeGitLab {
	return &fakeGitLab{branches: map[string]map[string][]byte{"main": {"README.md": []byte("hi")}}, def: "main", pageSize: 100}
}

func (f *fakeGitLab) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.before != nil && f.before(w, r) {
		return
	}
	const prefix = "/api/v4/projects/group%2Fproj"
	p, ok := strings.CutPrefix(r.URL.EscapedPath(), prefix)
	if !ok || r.Header.Get("Authorization") != "Bearer tok" {
		w.WriteHeader(404)
		return
	}
	write := func(status int, v any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	switch {
	case r.Method == http.MethodGet && p == "":
		write(200, map[string]any{"default_branch": f.def, "empty_repo": f.empty})
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/repository/branches/"):
		name := strings.ReplaceAll(strings.TrimPrefix(p, "/repository/branches/"), "%2F", "/")
		if _, ok := f.branches[name]; !ok {
			write(404, nil)
			return
		}
		write(200, map[string]any{"commit": map[string]any{"id": "x"}})
	case r.Method == http.MethodGet && p == "/repository/tree":
		q := r.URL.Query()
		files := f.branches[q.Get("ref")]
		var es []map[string]any
		for path, c := range files {
			if strings.HasPrefix(path, q.Get("path")+"/") {
				es = append(es, map[string]any{"id": BlobSHA(c), "path": path, "type": "blob"})
			}
		}
		if len(es) == 0 {
			write(404, nil)
			return
		}
		es = append(es, map[string]any{"id": "t", "path": Folder + "/skills", "type": "tree"})
		// Stable pages.
		sortByPath(es)
		page, _ := strconv.Atoi(q.Get("page"))
		from := (page - 1) * f.pageSize
		to := min(from+f.pageSize, len(es))
		if to < len(es) {
			w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
		}
		write(200, es[from:to])
	case r.Method == http.MethodPost && p == "/repository/commits":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.last = body
		branch := body["branch"].(string)
		files, ok := f.branches[branch]
		if !ok {
			start, _ := body["start_branch"].(string)
			files = map[string][]byte{}
			for k, v := range f.branches[start] {
				files[k] = v
			}
		}
		next := map[string][]byte{}
		for k, v := range files {
			next[k] = v
		}
		for _, raw := range body["actions"].([]any) {
			a := raw.(map[string]any)
			path := a["file_path"].(string)
			_, exists := next[path]
			switch a["action"] {
			case "create", "update":
				if (a["action"] == "create") == exists {
					write(400, map[string]any{"message": "conflict"})
					return
				}
				c, _ := base64.StdEncoding.DecodeString(a["content"].(string))
				next[path] = c
			case "delete":
				if !exists {
					write(400, nil)
					return
				}
				delete(next, path)
			}
		}
		f.branches[branch] = next
		f.commits++
		id := fmt.Sprintf("g%d", f.commits)
		write(201, map[string]any{"id": id, "web_url": "https://gitlab.example/group/proj/-/commit/" + id})
	default:
		w.WriteHeader(404)
	}
}

func sortByPath(es []map[string]any) {
	for i := 1; i < len(es); i++ {
		for j := i; j > 0 && es[j]["path"].(string) < es[j-1]["path"].(string); j-- {
			es[j], es[j-1] = es[j-1], es[j]
		}
	}
}

var glTarget = Target{Provider: ProviderGitLab, Host: "gitlab.example", Repo: "group/proj", Branch: "agentrq", Token: "tok"}

func TestGitLabPushCreatesBranchThenUpdatesAndDeletes(t *testing.T) {
	f := newFakeGitLab()
	f.pageSize = 2
	s := githubService(t, f)
	ctx := context.Background()
	files := map[string][]byte{
		".agentrq/plugin.json":       []byte("{}"),
		".agentrq/memory/memory.md":  []byte("one"),
		".agentrq/skills/a/SKILL.md": []byte("skill"),
		".agentrq/skills/a/x.md":     []byte("x"),
	}
	res, err := s.Push(ctx, glTarget, files, "sync")
	if err != nil || !res.Changed || res.URL != "https://gitlab.example/group/proj/-/commit/g1" {
		t.Fatalf("first push: %+v %v", res, err)
	}
	if f.last["start_branch"] != "main" || len(f.branches["agentrq"]) != 5 {
		t.Fatalf("first push sent %v; branch holds %v", f.last, f.branches["agentrq"])
	}
	if res, err := s.Push(ctx, glTarget, files, "sync"); err != nil || res.Changed {
		t.Fatalf("unchanged push: %+v %v", res, err)
	}
	delete(files, ".agentrq/skills/a/x.md")
	files[".agentrq/memory/memory.md"] = []byte("two")
	if res, err := s.Push(ctx, glTarget, files, "sync"); err != nil || !res.Changed {
		t.Fatalf("second push: %+v %v", res, err)
	}
	if _, has := f.last["start_branch"]; has {
		t.Fatal("an existing branch was started again")
	}
	got := f.branches["agentrq"]
	if _, ok := got[".agentrq/skills/a/x.md"]; ok || string(got[".agentrq/memory/memory.md"]) != "two" || string(got["README.md"]) != "hi" {
		t.Fatalf("branch holds %v", got)
	}
}

func TestGitLabPushErrors(t *testing.T) {
	files := map[string][]byte{".agentrq/plugin.json": []byte("{}")}
	fail := func(method, path string, status int, body string) func(w http.ResponseWriter, r *http.Request) bool {
		return func(w http.ResponseWriter, r *http.Request) bool {
			if r.Method == method && r.URL.EscapedPath() == "/api/v4/projects/group%2Fproj"+path {
				w.WriteHeader(status)
				_, _ = w.Write([]byte(body))
				return true
			}
			return false
		}
	}
	for name, tc := range map[string]struct {
		before func(w http.ResponseWriter, r *http.Request) bool
		branch bool
		target *Target
		want   error
		text   string
	}{
		"bad token":            {target: &Target{Provider: ProviderGitLab, Host: "h", Repo: "group/proj", Branch: "agentrq", Token: "x"}, want: ErrNotFound},
		"branch denied":        {before: fail("GET", "/repository/branches/agentrq", 403, ""), want: ErrDenied},
		"project refused":      {before: fail("GET", "", 500, ""), text: "reading the project"},
		"tree refused":         {branch: true, before: fail("GET", "/repository/tree", 500, ""), text: "reading the branch's files"},
		"commit denied":        {before: fail("POST", "/repository/commits", 403, ""), want: ErrDenied},
		"commit keeps failing": {before: fail("POST", "/repository/commits", 400, ""), want: errMoved},
		"bad branch json":      {before: fail("GET", "/repository/branches/agentrq", 200, "{"), text: "could not be read"},
		"bad project json":     {before: fail("GET", "", 200, "{"), text: "could not be read"},
		"bad tree json":        {branch: true, before: fail("GET", "/repository/tree", 200, "{"), text: "could not be read"},
		"bad commit json":      {before: fail("POST", "/repository/commits", 201, "{"), text: "could not be read"},
		"unreachable branch":   {before: hangUp("GET /api/v4/projects/group%2Fproj/repository/branches/")},
		"unreachable project": {before: func(w http.ResponseWriter, r *http.Request) bool {
			return r.URL.RawQuery == "" && strings.HasSuffix(r.URL.EscapedPath(), "group%2Fproj") && hangUp("GET")(w, r)
		}},
		"unreachable tree":   {branch: true, before: hangUp("GET /api/v4/projects/group%2Fproj/repository/tree")},
		"unreachable commit": {before: hangUp("POST")},
		"too many pages": {branch: true, before: func(w http.ResponseWriter, r *http.Request) bool {
			if !strings.HasSuffix(r.URL.Path, "/repository/tree") {
				return false
			}
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
			_, _ = w.Write([]byte("[]"))
			return true
		}, text: "more files than a push reads"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeGitLab()
			f.branches["main"][".agentrq/old.md"] = []byte("old")
			if tc.branch {
				f.branches["agentrq"] = f.branches["main"]
			}
			f.before = tc.before
			target := glTarget
			if tc.target != nil {
				target = *tc.target
			}
			_, err := githubService(t, f).Push(context.Background(), target, files, "m")
			switch {
			case tc.want != nil && !errors.Is(err, tc.want):
				t.Fatalf("err = %v, want %v", err, tc.want)
			case tc.text != "" && (err == nil || !strings.Contains(err.Error(), tc.text)):
				t.Fatalf("err = %v, want %q", err, tc.text)
			case err == nil:
				t.Fatal("no error")
			}
		})
	}
}

// A rate limit is its own error, with how long the host asked to wait.
func TestPushRateLimited(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name   string
		status int
		header map[string]string
		want   time.Duration
	}{
		{"a 429 with Retry-After", http.StatusTooManyRequests, map[string]string{"Retry-After": "90"}, 90 * time.Second},
		{"a 429 saying nothing", http.StatusTooManyRequests, nil, 0},
		{"GitHub's secondary limit", http.StatusForbidden, map[string]string{"Retry-After": "60"}, time.Minute},
		{"GitHub with no requests left", http.StatusForbidden, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": strconv.FormatInt(now.Add(time.Hour).Unix(), 10)}, time.Hour},
		{"GitLab's reset", http.StatusTooManyRequests, map[string]string{"RateLimit-Reset": strconv.FormatInt(now.Add(10*time.Minute).Unix(), 10)}, 10 * time.Minute},
		{"a reset already past", http.StatusTooManyRequests, map[string]string{"RateLimit-Reset": "1"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := githubService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for k, v := range tc.header {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tc.status)
			}))
			_, err := s.Push(context.Background(), ghTarget, map[string][]byte{Folder + "/plugin.json": []byte("{}")}, "m")
			var rl *RateLimitedError
			if !errors.As(err, &rl) {
				t.Fatalf("error %v", err)
			}
			if d := rl.RetryAfter - tc.want; d < -2*time.Second || d > 2*time.Second {
				t.Fatalf("wait %s, want %s", rl.RetryAfter, tc.want)
			}
			if (tc.want > 0) != strings.Contains(rl.Error(), "asked to wait") {
				t.Fatalf("message %q", rl.Error())
			}
		})
	}
	// A plain 403 is a refusal, not a limit.
	s := githubService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	if _, err := s.Push(context.Background(), ghTarget, map[string][]byte{Folder + "/plugin.json": []byte("{}")}, "m"); !errors.Is(err, ErrDenied) {
		t.Fatalf("a plain 403: %v", err)
	}
}

func newEmptyGitHub() *fakeGitHub {
	f := newFakeGitHub()
	f.branches, f.commits = map[string]string{}, map[string]map[string][]byte{}
	return f
}

// An empty repository's first commit holds one file, through the contents
// API; the rest of the snapshot follows in a commit on top of it.
func TestGitHubPushMakesTheFirstCommitOfAnEmptyRepository(t *testing.T) {
	f := newEmptyGitHub()
	s := githubService(t, f)
	ctx := context.Background()
	bin := []byte{0xff, 0xfe, 0x00}
	files := map[string][]byte{
		".agentrq/plugin.json":         []byte(`{}`),
		".agentrq/memory/memory.md":    []byte("one"),
		".agentrq/skills/a/assets/x.b": bin,
	}
	res, err := s.Push(ctx, ghTarget, files, "sync")
	if err != nil || !res.Changed || res.URL != "https://github.example/o/r/commit/"+res.Commit {
		t.Fatalf("push: %+v %v", res, err)
	}
	head := f.branches["agentrq"]
	if res.Commit != head || len(f.branches) != 1 {
		t.Fatalf("result %s, branches %v", res.Commit, f.branches)
	}
	seed := f.parents[head]
	if got := f.commits[seed]; len(got) != 1 || string(got[".agentrq/memory/memory.md"]) != "one" {
		t.Fatalf("the first commit holds %v", got)
	}
	got := f.commits[head]
	if len(got) != 3 || string(got[".agentrq/skills/a/assets/x.b"]) != string(bin) || string(got[".agentrq/plugin.json"]) != "{}" {
		t.Fatalf("branch holds %v", got)
	}
	if res, err := s.Push(ctx, ghTarget, files, "sync"); err != nil || res.Changed {
		t.Fatalf("unchanged push: %+v %v", res, err)
	}
}

// A snapshot of one file is the first commit itself.
func TestGitHubPushOfOneFileToAnEmptyRepository(t *testing.T) {
	f := newEmptyGitHub()
	res, err := githubService(t, f).Push(context.Background(), ghTarget, map[string][]byte{".agentrq/plugin.json": []byte("{}")}, "sync")
	if err != nil || !res.Changed || res.Commit == "" || res.Commit != f.branches["agentrq"] || res.URL != "https://github.example/o/r/commit/"+res.Commit {
		t.Fatalf("push: %+v %v; branches %v", res, err, f.branches)
	}
}

// Nothing to write leaves an empty repository as it is.
func TestGitHubPushOfNothingToAnEmptyRepository(t *testing.T) {
	f := newEmptyGitHub()
	res, err := githubService(t, f).Push(context.Background(), ghTarget, map[string][]byte{}, "sync")
	if err != nil || res.Changed || len(f.branches) != 0 {
		t.Fatalf("push: %+v %v; branches %v", res, err, f.branches)
	}
}

// Another push making the first commit meanwhile sends this one on to the
// branch it made.
func TestGitHubPushToAnEmptyRepositoryAnotherPushFilled(t *testing.T) {
	f := newEmptyGitHub()
	f.before = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodPut {
			f.commits["cX"] = map[string][]byte{".agentrq/other.md": []byte("x")}
			f.branches["agentrq"] = "cX"
			f.before = nil
			w.WriteHeader(409)
			return true
		}
		return false
	}
	res, err := githubService(t, f).Push(context.Background(), ghTarget, map[string][]byte{".agentrq/plugin.json": []byte("{}")}, "sync")
	if err != nil || !res.Changed || f.parents[res.Commit] != "cX" {
		t.Fatalf("push: %+v %v", res, err)
	}
}

func TestGitHubPushToAnEmptyRepositoryErrors(t *testing.T) {
	files := map[string][]byte{".agentrq/plugin.json": []byte("{}"), ".agentrq/b.md": []byte("b")}
	answer := func(status int, body string) func(w http.ResponseWriter, r *http.Request) bool {
		return func(w http.ResponseWriter, r *http.Request) bool {
			if r.Method != http.MethodPut {
				return false
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
			return true
		}
	}
	for name, tc := range map[string]struct {
		before func(w http.ResponseWriter, r *http.Request) bool
		want   error
		text   string
	}{
		"denied":         {before: answer(403, ""), want: ErrDenied},
		"refused":        {before: answer(500, ""), text: "answered 500 to making the first commit"},
		"keeps moving":   {before: answer(422, ""), want: errMoved},
		"bad json":       {before: answer(201, "{"), text: "could not be read"},
		"unreachable":    {before: hangUp("PUT")},
		"after the seed": {before: hangUp("POST /repos/o/r/git/trees")},
	} {
		t.Run(name, func(t *testing.T) {
			f := newEmptyGitHub()
			f.before = tc.before
			_, err := githubService(t, f).Push(context.Background(), ghTarget, files, "m")
			switch {
			case tc.want != nil && !errors.Is(err, tc.want):
				t.Fatalf("err = %v, want %v", err, tc.want)
			case tc.text != "" && (err == nil || !strings.Contains(err.Error(), tc.text)):
				t.Fatalf("err = %v, want %q", err, tc.text)
			case err == nil:
				t.Fatal("no error")
			}
		})
	}
}

// An empty project's first commit makes the branch, from no other.
func TestGitLabPushToAnEmptyProject(t *testing.T) {
	for name, setup := range map[string]func(f *fakeGitLab){
		"marked empty":      func(f *fakeGitLab) { f.empty = true },
		"no default branch": func(f *fakeGitLab) { f.def = "" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeGitLab()
			f.branches = map[string]map[string][]byte{}
			setup(f)
			files := map[string][]byte{".agentrq/plugin.json": []byte("{}"), ".agentrq/b.md": []byte("b")}
			res, err := githubService(t, f).Push(context.Background(), glTarget, files, "sync")
			if err != nil || !res.Changed {
				t.Fatalf("push: %+v %v", res, err)
			}
			if _, has := f.last["start_branch"]; has || len(f.branches["agentrq"]) != 2 {
				t.Fatalf("sent %v; branch holds %v", f.last, f.branches["agentrq"])
			}
		})
	}
}

// A branch GitHub calls missing, on a repository whose default branch it
// calls empty, is an empty repository too.
func TestGitHubPushToAnEmptyRepositoryFoundByItsDefaultBranch(t *testing.T) {
	f := newEmptyGitHub()
	f.before = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/repos/o/r/git/ref/heads/agentrq" {
			w.WriteHeader(404)
			return true
		}
		return false
	}
	res, err := githubService(t, f).Push(context.Background(), ghTarget, map[string][]byte{".agentrq/plugin.json": []byte("{}")}, "sync")
	if err != nil || !res.Changed || res.Commit != f.branches["agentrq"] {
		t.Fatalf("push: %+v %v; branches %v", res, err, f.branches)
	}
}

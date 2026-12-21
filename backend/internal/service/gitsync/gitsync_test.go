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
	"slices"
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
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/git/blobs/"):
		for _, files := range f.commits {
			for _, c := range files {
				if BlobSHA(c) == strings.TrimPrefix(p, "/git/blobs/") {
					// GitHub breaks its base64 into lines.
					b := base64.StdEncoding.EncodeToString(c)
					write(200, map[string]any{"content": b[:len(b)/2] + "\n" + b[len(b)/2:], "encoding": "base64"})
					return
				}
			}
		}
		write(404, nil)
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

// snapOf is sync w1's snapshot of files, each one a memory of its claim.
func snapOf(files map[string][]byte) Snapshot {
	snap := Snapshot{ID: "w1", Files: files}
	for p := range files {
		snap.Memory = append(snap.Memory, Entry{ID: p, Path: p})
	}
	return snap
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
		if _, err := s.Push(ctx, tc.t, snapOf(tc.files), "m"); !errors.Is(err, ErrInvalidTarget) {
			t.Errorf("%+v: err = %v", tc.t, err)
		}
	}
	if _, err := s.Push(ctx, ghTarget, Snapshot{ID: "../w1"}, "m"); !errors.Is(err, ErrInvalidTarget) {
		t.Fatalf("a claim name with a slash: err = %v", err)
	}
	if _, err := s.Push(ctx, ghTarget, snapOf(map[string][]byte{"README.md": nil}), "m"); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("a file outside the folder: err = %v", err)
	}
	for _, p := range []string{ManifestPath, claimDir + "w2.json"} {
		if _, err := s.Push(ctx, ghTarget, snapOf(map[string][]byte{p: nil}), "m"); err == nil || !strings.Contains(err.Error(), "is a manifest") {
			t.Fatalf("%s: err = %v", p, err)
		}
	}
}

func TestGitHubPushCreatesBranchThenUpdatesAndDeletes(t *testing.T) {
	f := newFakeGitHub()
	s := githubService(t, f)
	ctx := context.Background()
	bin := []byte{0xff, 0xfe, 0x00}
	files := map[string][]byte{
		".agentrq/memory/memory.md":       []byte("one"),
		".agentrq/skills/a/SKILL.md":      []byte("skill"),
		".agentrq/skills/a/assets/x.bin":  bin,
		".agentrq/skills/a/refs/notes.md": []byte("notes"),
	}
	res, err := s.Push(ctx, ghTarget, snapOf(files), "sync")
	if err != nil || !res.Changed {
		t.Fatalf("first push: %+v %v", res, err)
	}
	if res.URL != "https://github.example/o/r/commit/"+res.Commit {
		t.Fatalf("URL = %s", res.URL)
	}
	got := f.commits[f.branches["agentrq"]]
	if string(got["README.md"]) != "hi" || string(got[".agentrq/skills/a/assets/x.bin"]) != string(bin) || got[ManifestPath] == nil || got[claimDir+"w1.json"] == nil || len(got) != 7 {
		t.Fatalf("branch holds %v", got)
	}
	if f.branches["main"] != "c0" {
		t.Fatal("the default branch moved")
	}

	// The same snapshot again changes nothing.
	if res, err := s.Push(ctx, ghTarget, snapOf(files), "sync"); err != nil || res.Changed || res.Commit != "" {
		t.Fatalf("unchanged push: %+v %v", res, err)
	}

	delete(files, ".agentrq/skills/a/refs/notes.md")
	files[".agentrq/memory/memory.md"] = []byte("two")
	res, err = s.Push(ctx, ghTarget, snapOf(files), "sync")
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
	res, err := s.Push(context.Background(), ghTarget, snapOf(map[string][]byte{".agentrq/a.md": []byte("a")}), "m")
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
	if _, err := s.Push(context.Background(), ghTarget, snapOf(map[string][]byte{".agentrq/a.md": []byte("b")}), "m"); !errors.Is(err, errMoved) {
		t.Fatalf("err = %v", err)
	}
}

func TestGitHubPushErrors(t *testing.T) {
	files := map[string][]byte{".agentrq/a.md": []byte("a"), ".agentrq/b.bin": {0xff}}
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
		"claim refused":          {branch: true, before: fail("GET", "/repos/o/r/git/blobs/", 500, ""), text: "reading a sync's manifest"},
		"bad claim json":         {branch: true, before: fail("GET", "/repos/o/r/git/blobs/", 200, "{"), text: "could not be read"},
		"unreachable on claim":   {branch: true, before: hangUp("GET /repos/o/r/git/blobs/")},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeGitHub()
			f.commits["c0"][".agentrq/old.md"] = []byte("old")
			f.commits["c0"][claimDir+"w2.json"] = []byte(`{"name":"w2"}`)
			if tc.branch {
				f.branches["agentrq"] = "c0"
			}
			f.before = tc.before
			_, err := githubService(t, f).Push(context.Background(), ghTarget, snapOf(files), "m")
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
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/repository/blobs/"):
		sha := strings.TrimSuffix(strings.TrimPrefix(p, "/repository/blobs/"), "/raw")
		for _, files := range f.branches {
			for _, c := range files {
				if BlobSHA(c) == sha {
					_, _ = w.Write(c)
					return
				}
			}
		}
		w.WriteHeader(404)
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
		".agentrq/memory/memory.md":  []byte("one"),
		".agentrq/skills/a/SKILL.md": []byte("skill"),
		".agentrq/skills/a/x.md":     []byte("x"),
	}
	res, err := s.Push(ctx, glTarget, snapOf(files), "sync")
	if err != nil || !res.Changed || res.URL != "https://gitlab.example/group/proj/-/commit/g1" {
		t.Fatalf("first push: %+v %v", res, err)
	}
	if f.last["start_branch"] != "main" || len(f.branches["agentrq"]) != 6 {
		t.Fatalf("first push sent %v; branch holds %v", f.last, f.branches["agentrq"])
	}
	if res, err := s.Push(ctx, glTarget, snapOf(files), "sync"); err != nil || res.Changed {
		t.Fatalf("unchanged push: %+v %v", res, err)
	}
	delete(files, ".agentrq/skills/a/x.md")
	files[".agentrq/memory/memory.md"] = []byte("two")
	if res, err := s.Push(ctx, glTarget, snapOf(files), "sync"); err != nil || !res.Changed {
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
	files := map[string][]byte{".agentrq/a.md": []byte("a")}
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
		"claim refused":      {before: fail("GET", "/repository/blobs/"+BlobSHA([]byte(`{"name":"w2"}`))+"/raw", 500, ""), text: "reading a sync's manifest"},
		"unreachable claim":  {before: hangUp("GET /api/v4/projects/group%2Fproj/repository/blobs/")},
		"claim cut short": {before: func(w http.ResponseWriter, r *http.Request) bool {
			if !strings.Contains(r.URL.Path, "/repository/blobs/") {
				return false
			}
			w.Header().Set("Content-Length", "100")
			w.WriteHeader(200)
			_, _ = w.Write([]byte("{"))
			return true
		}, text: "could not be read"},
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
			f.branches["main"][claimDir+"w2.json"] = []byte(`{"name":"w2"}`)
			if tc.branch {
				f.branches["agentrq"] = f.branches["main"]
			}
			f.before = tc.before
			target := glTarget
			if tc.target != nil {
				target = *tc.target
			}
			_, err := githubService(t, f).Push(context.Background(), target, snapOf(files), "m")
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
			_, err := s.Push(context.Background(), ghTarget, snapOf(map[string][]byte{Folder + "/a.md": []byte("a")}), "m")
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
	if _, err := s.Push(context.Background(), ghTarget, snapOf(map[string][]byte{Folder + "/a.md": []byte("a")}), "m"); !errors.Is(err, ErrDenied) {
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
		".agentrq/memory/memory.md":    []byte("one"),
		".agentrq/skills/a/assets/x.b": bin,
	}
	res, err := s.Push(ctx, ghTarget, snapOf(files), "sync")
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
	var man Manifest
	if err := json.Unmarshal(got[ManifestPath], &man); err != nil || len(man.Capabilities.Memory) != 2 {
		t.Fatalf("manifest %s: %v", got[ManifestPath], err)
	}
	if len(got) != 4 || string(got[".agentrq/skills/a/assets/x.b"]) != string(bin) || got[claimDir+"w1.json"] == nil {
		t.Fatalf("branch holds %v", got)
	}
	if res, err := s.Push(ctx, ghTarget, snapOf(files), "sync"); err != nil || res.Changed {
		t.Fatalf("unchanged push: %+v %v", res, err)
	}
}

// Nothing to write leaves an empty repository as it is.
func TestGitHubPushOfNothingToAnEmptyRepository(t *testing.T) {
	f := newEmptyGitHub()
	res, err := githubService(t, f).Push(context.Background(), ghTarget, snapOf(map[string][]byte{}), "sync")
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
	res, err := githubService(t, f).Push(context.Background(), ghTarget, snapOf(map[string][]byte{".agentrq/a.md": []byte("a")}), "sync")
	if err != nil || !res.Changed || f.parents[res.Commit] != "cX" {
		t.Fatalf("push: %+v %v", res, err)
	}
}

func TestGitHubPushToAnEmptyRepositoryErrors(t *testing.T) {
	files := map[string][]byte{".agentrq/a.md": []byte("a"), ".agentrq/b.md": []byte("b")}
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
			_, err := githubService(t, f).Push(context.Background(), ghTarget, snapOf(files), "m")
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
			files := map[string][]byte{".agentrq/a.md": []byte("a"), ".agentrq/b.md": []byte("b")}
			res, err := githubService(t, f).Push(context.Background(), glTarget, snapOf(files), "sync")
			if err != nil || !res.Changed {
				t.Fatalf("push: %+v %v", res, err)
			}
			if _, has := f.last["start_branch"]; has || len(f.branches["agentrq"]) != 4 {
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
	res, err := githubService(t, f).Push(context.Background(), ghTarget, snapOf(map[string][]byte{".agentrq/a.md": []byte("a")}), "sync")
	if err != nil || !res.Changed || res.Commit != f.branches["agentrq"] {
		t.Fatalf("push: %+v %v; branches %v", res, err, f.branches)
	}
}

// sharedSnap is sync id's snapshot: each skill a SKILL.md in its folder
// under the account's, each memory a file in the sync's own folder.
func sharedSnap(id string, skills []string, mems ...string) Snapshot {
	snap := Snapshot{ID: id, Files: map[string][]byte{}}
	for _, name := range skills {
		dir := Folder + "/skills/u/" + name
		snap.Files[dir+"/SKILL.md"] = []byte(name)
		snap.Skills = append(snap.Skills, Entry{ID: name, Path: dir})
	}
	for _, m := range mems {
		p := Folder + "/memories/u/" + id + "/" + m
		snap.Files[p] = []byte(m)
		snap.Memory = append(snap.Memory, Entry{ID: "u/" + id + "/" + m, Path: p})
	}
	return snap
}

// Syncs sharing a branch each delete only what they pushed and no other
// claims; the manifest lists them all, and a file none claims stays.
func TestPushesShareABranch(t *testing.T) {
	gh, gl := newFakeGitHub(), newFakeGitLab()
	gh.commits["c0"][Folder+"/hand.md"] = []byte("mine")
	gl.branches["main"][Folder+"/hand.md"] = []byte("mine")
	for name, tc := range map[string]struct {
		target Target
		h      http.Handler
		branch func() map[string][]byte
	}{
		"github": {ghTarget, gh, func() map[string][]byte { return gh.commits[gh.branches["agentrq"]] }},
		"gitlab": {glTarget, gl, func() map[string][]byte { return gl.branches["agentrq"] }},
	} {
		t.Run(name, func(t *testing.T) {
			s := githubService(t, tc.h)
			push := func(snap Snapshot) {
				t.Helper()
				if _, err := s.Push(context.Background(), tc.target, snap, "m"); err != nil {
					t.Fatal(err)
				}
			}
			has := func(want bool, paths ...string) {
				t.Helper()
				got := tc.branch()
				for _, p := range paths {
					if _, ok := got[Folder+"/"+p]; ok != want {
						t.Fatalf("%s on the branch: %v; branch holds %v", p, ok, got)
					}
				}
			}
			push(sharedSnap("w1", []string{"s1"}, "a.md"))
			push(sharedSnap("w2", []string{"s1", "s2"}, "b.md"))
			has(true, "skills/u/s1/SKILL.md", "skills/u/s2/SKILL.md", "memories/u/w1/a.md", "memories/u/w2/b.md")

			// w1 drops s1, which w2 still pushes, and a memory of its own.
			push(sharedSnap("w1", nil))
			has(true, "skills/u/s1/SKILL.md", "skills/u/s2/SKILL.md", "memories/u/w2/b.md", "hand.md")
			has(false, "memories/u/w1/a.md")
			var man Manifest
			if err := json.Unmarshal(tc.branch()[ManifestPath], &man); err != nil {
				t.Fatal(err)
			}
			if man.Name != "w1" || len(man.Capabilities.Skills) != 2 || man.Capabilities.Skills[0].Path != Folder+"/skills/u/s1" || len(man.Capabilities.Memory) != 1 {
				t.Fatalf("manifest %+v", man)
			}

			// Now no claim holds s1.
			push(sharedSnap("w2", []string{"s2"}, "b.md"))
			has(false, "skills/u/s1/SKILL.md")
			has(true, "skills/u/s2/SKILL.md", "hand.md", "syncs/w1.json", "syncs/w2.json")
		})
	}
}

// Before claims the manifest was the last push's own: the sync it names
// deletes what it listed, and no other sync does.
func TestPushAfterAPushWithoutClaims(t *testing.T) {
	legacy := []byte(`{"name":"w1","capabilities":{"skills":[{"id":"old","path":".agentrq/skills/u/old"}],"memory":[]}}`)
	for id, kept := range map[string]bool{"w1": false, "w2": true} {
		f := newFakeGitHub()
		f.commits["c0"][ManifestPath] = legacy
		f.commits["c0"][Folder+"/skills/u/old/SKILL.md"] = []byte("old")
		if _, err := githubService(t, f).Push(context.Background(), ghTarget, sharedSnap(id, []string{"new"}), "m"); err != nil {
			t.Fatal(err)
		}
		if _, ok := f.commits[f.branches["agentrq"]][Folder+"/skills/u/old/SKILL.md"]; ok != kept {
			t.Fatalf("%s: the old skill kept: %v", id, ok)
		}
	}
}

// A claim that is no manifest could cover anything, so a push deletes
// nothing; the manifest lists only what is on the branch.
func TestPushBesideAnUnreadableClaim(t *testing.T) {
	f := newFakeGitHub()
	s := githubService(t, f)
	ctx := context.Background()
	if _, err := s.Push(ctx, ghTarget, sharedSnap("w1", []string{"s1"}), "m"); err != nil {
		t.Fatal(err)
	}
	head := f.commits[f.branches["agentrq"]]
	head[claimDir+"w2.json"] = []byte("not json")
	head[claimDir+"w3.json"] = []byte(`{"name":"w3","capabilities":{"skills":[{"id":"gone","path":".agentrq/skills/u/gone"}]}}`)
	if _, err := s.Push(ctx, ghTarget, sharedSnap("w1", nil), "m"); err != nil {
		t.Fatal(err)
	}
	got := f.commits[f.branches["agentrq"]]
	if got[Folder+"/skills/u/s1/SKILL.md"] == nil {
		t.Fatal("a push beside an unreadable claim deleted a file")
	}
	var man Manifest
	if err := json.Unmarshal(got[ManifestPath], &man); err != nil || len(man.Capabilities.Skills) != 0 {
		t.Fatalf("manifest %+v: %v", man, err)
	}
	// A legacy manifest that is no manifest names no sync.
	got[claimDir+"w2.json"] = []byte(`{}`)
	delete(got, claimDir+"w1.json")
	got[ManifestPath] = []byte("not json")
	if _, err := s.Push(ctx, ghTarget, sharedSnap("w1", nil), "m"); err != nil || f.commits[f.branches["agentrq"]][Folder+"/skills/u/s1/SKILL.md"] == nil {
		t.Fatalf("push: %v", err)
	}
}

// A sync's own last claim the host will not serve fails the push.
func TestPushWhenItsClaimCannotBeRead(t *testing.T) {
	f := newFakeGitHub()
	f.commits["c0"][claimDir+"w1.json"] = []byte(`{"name":"w1"}`)
	f.branches["agentrq"] = "c0"
	f.before = func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasPrefix(r.URL.Path, "/repos/o/r/git/blobs/") {
			w.WriteHeader(500)
			return true
		}
		return false
	}
	if _, err := githubService(t, f).Push(context.Background(), ghTarget, sharedSnap("w1", nil), "m"); err == nil || !strings.Contains(err.Error(), "reading a sync's manifest") {
		t.Fatalf("err = %v", err)
	}
}

// An add-on's entries name it in the sync's claim, never in the branch's
// whole list. While it is off, the sync's pushes carry its last entries
// over, files and all; once it is on again, what it no longer lists goes.
func TestPushCarriesOverAnAddOnThatIsOff(t *testing.T) {
	f := newFakeGitHub()
	s := githubService(t, f)
	ctx := context.Background()
	branch := func() map[string][]byte { return f.commits[f.branches["agentrq"]] }
	push := func(snap Snapshot) {
		t.Helper()
		if _, err := s.Push(ctx, ghTarget, snap, "m"); err != nil {
			t.Fatal(err)
		}
	}
	snap := func(on bool, team ...string) Snapshot {
		sn := sharedSnap("w1", []string{"own"})
		for _, name := range team {
			p := Folder + "/skills/t/" + name
			sn.Files[p+"/SKILL.md"] = []byte(name)
			sn.Skills = append(sn.Skills, Entry{ID: name, Path: p, By: "teams"})
		}
		if on {
			sn.Contributors = []string{"teams"}
			// A teammate's memory, which the add-on gives while on.
			p := Folder + "/memories/p/w/memory.md"
			sn.Files[p] = []byte("theirs")
			sn.Memory = append(sn.Memory, Entry{ID: "p/w/memory.md", Path: p, By: "teams"})
		}
		return sn
	}
	push(snap(true, "deploy", "lint"))
	var claim, all Manifest
	if err := json.Unmarshal(branch()[claimDir+"w1.json"], &claim); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(branch()[ManifestPath], &all); err != nil {
		t.Fatal(err)
	}
	if len(claim.Capabilities.Skills) != 3 || claim.Capabilities.Skills[1].By != "teams" || strings.Contains(string(branch()[ManifestPath]), `"by"`) {
		t.Fatalf("claim %+v; whole list %s", claim, branch()[ManifestPath])
	}

	// Teams is off: its skills and the teammate's memory stay, and stay
	// listed.
	push(snap(false))
	for _, p := range []string{"skills/t/deploy/SKILL.md", "skills/t/lint/SKILL.md", "skills/u/own/SKILL.md", "memories/p/w/memory.md"} {
		if branch()[Folder+"/"+p] == nil {
			t.Fatalf("%s gone while its add-on is off", p)
		}
	}
	if err := json.Unmarshal(branch()[ManifestPath], &all); err != nil || len(all.Capabilities.Skills) != 3 || len(all.Capabilities.Memory) != 1 {
		t.Fatalf("whole list %+v: %v", all, err)
	}

	// On again, with lint deleted: it goes, deploy stays.
	push(snap(true, "deploy"))
	if branch()[Folder+"/skills/t/lint/SKILL.md"] != nil || branch()[Folder+"/skills/t/deploy/SKILL.md"] == nil {
		t.Fatalf("branch %v", branch())
	}
	// On, contributing nothing: its last entries go.
	push(snap(true))
	if branch()[Folder+"/skills/t/deploy/SKILL.md"] != nil {
		t.Fatal("an add-on that is on and lists nothing kept its skill")
	}
}

// A claim pushed before add-ons named theirs lists their content with no
// By. With the sync's own folders named, such an entry outside them is
// Legacy's: while that add-on is off it is carried over, files and all, and
// named from then on; once it is on, what it no longer lists goes. An entry
// in the own folders the snapshot no longer lists goes as before, and with
// no Legacy named, an entry outside them is kept as it is.
func TestPushCarriesOverLegacyEntriesOfAnAddOnThatIsOff(t *testing.T) {
	const legacyClaim = `{"name":"w1","capabilities":{"skills":[` +
		`{"id":"own","path":".agentrq/skills/u/own"},{"id":"gone","path":".agentrq/skills/u/gone"},` +
		`{"id":"deploy","path":".agentrq/skills/t/deploy"}],` +
		`"memory":[{"id":"u/w1/memory.md","path":".agentrq/memories/u/w1/memory.md"},` +
		`{"id":"p/w/memory.md","path":".agentrq/memories/p/w/memory.md"}]}}`
	branchOf := func(f *fakeGitHub) map[string][]byte { return f.commits[f.branches["agentrq"]] }
	seed := func(at string) *fakeGitHub {
		f := newFakeGitHub()
		f.commits["c0"][at] = []byte(legacyClaim)
		for _, p := range []string{"skills/u/own/SKILL.md", "skills/u/gone/SKILL.md", "skills/t/deploy/SKILL.md", "memories/u/w1/memory.md", "memories/p/w/memory.md"} {
			f.commits["c0"][Folder+"/"+p] = []byte(p)
		}
		return f
	}
	snap := func(legacy string, on bool, mems ...string) Snapshot {
		sn := sharedSnap("w1", []string{"own"}, mems...)
		sn.Own = []string{Folder + "/skills/u", Folder + "/memories/u/w1"}
		sn.Legacy = legacy
		if on {
			sn.Contributors = []string{legacy}
		}
		return sn
	}
	has := func(t *testing.T, f *fakeGitHub, want map[string]bool) {
		t.Helper()
		for p, kept := range want {
			if (branchOf(f)[Folder+"/"+p] != nil) != kept {
				t.Errorf("%s on the branch: %v, want %v", p, !kept, kept)
			}
		}
	}

	// From a claim, and from the manifest a push wrote before claims, alike:
	// Teams is off, so its team skill and teammate's memory stay, named as
	// its own from then on; the owner's deleted skill and memory go.
	for _, at := range []string{claimDir + "w1.json", ManifestPath} {
		f := seed(at)
		s := githubService(t, f)
		if _, err := s.Push(context.Background(), ghTarget, snap("teams", false), "m"); err != nil {
			t.Fatal(err)
		}
		has(t, f, map[string]bool{
			"skills/u/own/SKILL.md": true, "skills/u/gone/SKILL.md": false, "skills/t/deploy/SKILL.md": true,
			"memories/u/w1/memory.md": false, "memories/p/w/memory.md": true,
		})
		var claim Manifest
		if err := json.Unmarshal(branchOf(f)[claimDir+"w1.json"], &claim); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(claim.Capabilities.Skills, Entry{ID: "deploy", Path: Folder + "/skills/t/deploy", By: "teams"}) ||
			!slices.Equal(claim.Capabilities.Memory, []Entry{{ID: "p/w/memory.md", Path: Folder + "/memories/p/w/memory.md", By: "teams"}}) {
			t.Fatalf("%s: the claim lists %+v", at, claim.Capabilities)
		}
		var all Manifest
		if err := json.Unmarshal(branchOf(f)[ManifestPath], &all); err != nil || len(all.Capabilities.Skills) != 2 || len(all.Capabilities.Memory) != 1 {
			t.Fatalf("%s: the whole list %+v: %v", at, all, err)
		}

		// On again, listing none of it: it goes.
		if _, err := s.Push(context.Background(), ghTarget, snap("teams", true), "m"); err != nil {
			t.Fatal(err)
		}
		has(t, f, map[string]bool{"skills/u/own/SKILL.md": true, "skills/t/deploy/SKILL.md": false, "memories/p/w/memory.md": false})
	}

	// On at the first push since, listing none of it, the legacy entries
	// outside the own folders go too: they are its.
	f := seed(claimDir + "w1.json")
	if _, err := githubService(t, f).Push(context.Background(), ghTarget, snap("teams", true, "memory.md"), "m"); err != nil {
		t.Fatal(err)
	}
	has(t, f, map[string]bool{"skills/t/deploy/SKILL.md": false, "memories/p/w/memory.md": false, "memories/u/w1/memory.md": true, "skills/u/gone/SKILL.md": false})

	// No add-on named: an entry outside the own folders is kept, unnamed.
	f = seed(claimDir + "w1.json")
	if _, err := githubService(t, f).Push(context.Background(), ghTarget, snap("", false), "m"); err != nil {
		t.Fatal(err)
	}
	has(t, f, map[string]bool{"skills/t/deploy/SKILL.md": true, "memories/p/w/memory.md": true, "skills/u/gone/SKILL.md": false})
	if c := string(branchOf(f)[claimDir+"w1.json"]); !strings.Contains(c, Folder+"/skills/t/deploy") || strings.Contains(c, `"by"`) {
		t.Fatalf("the claim %s", c)
	}
}

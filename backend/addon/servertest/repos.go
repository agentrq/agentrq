// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
)

// Repos is a pretend GitHub or GitLab: repositories in memory, which the
// server imports skills from and Git Sync pushes to. Every repository is
// public to read; a push needs the token of an account connected with
// ConnectGitHub or ConnectGitLab.
type Repos struct {
	mu      sync.Mutex
	repos   map[string]*repo
	commits map[string]commit // by id; a commit's id names its files too
	n       int
	down    bool
	// grants are the tokens given out, by token.
	grants map[string]grant
	// accounts are the accounts connected, an installation's id its place
	// from 1.
	accounts []string
}

type repo struct {
	main     string            // the default branch, its first
	branches map[string]string // the commit each is at
}

type commit struct {
	files  map[string]string
	parent string
}

// grant is what a token may do: write to the repository, when it names one,
// or to any of account's.
type grant struct {
	account, repo string
	write         bool
}

func newRepos() *Repos {
	return &Repos{repos: map[string]*repo{}, commits: map[string]commit{}, grants: map[string]grant{}}
}

// Commit writes files on a branch of the repository name, "owner/repository",
// making whichever is not there yet. Its first branch is its default.
func (r *Repos) Commit(name, branch string, files map[string]string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	at := r.repos[name]
	if at == nil {
		at = &repo{main: branch, branches: map[string]string{}}
		r.repos[name] = at
	}
	parent := at.branches[branch]
	all := maps.Clone(files)
	for path, content := range r.commits[parent].files {
		if _, ok := all[path]; !ok {
			all[path] = content
		}
	}
	at.branches[branch] = r.add(all, parent)
}

// Files is what a branch holds, each path with its content: nil when there is
// no such branch.
func (r *Repos) Files(name, branch string) map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	at := r.repos[name]
	if at == nil {
		return nil
	}
	return maps.Clone(r.commits[at.branches[branch]].files)
}

// Commits is how many commits a branch has, those it started from included.
func (r *Repos) Commits(name, branch string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	if at := r.repos[name]; at != nil {
		for id := at.branches[branch]; id != ""; id = r.commits[id].parent {
			n++
		}
	}
	return n
}

// Down makes the host answer every request 503, or stops it.
func (r *Repos) Down(down bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.down = down
}

// add keeps files as a commit on parent, and answers its id.
func (r *Repos) add(files map[string]string, parent string) string {
	r.n++
	id := fmt.Sprintf("%040x", r.n)
	r.commits[id] = commit{files, parent}
	return id
}

// token gives out a token for g.
func (r *Repos) token(g grant) string {
	r.n++
	t := fmt.Sprintf("token-%d", r.n)
	r.grants[t] = g
	return t
}

// granted is what req's token may do.
func (r *Repos) granted(req *http.Request) (grant, bool) {
	g, ok := r.grants[strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")]
	return g, ok
}

// owned are the repositories of an account, or all of them for none.
func (r *Repos) owned(account string) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(r.repos)) {
		if owner, _, _ := strings.Cut(name, "/"); account == "" || strings.EqualFold(owner, account) {
			out = append(out, name)
		}
	}
	return out
}

// at is the files of a repository at ref, a branch or a commit's id.
func (r *Repos) at(name, ref string) (id string, files map[string]string, ok bool) {
	repo := r.repos[name]
	if repo == nil {
		return "", nil, false
	}
	if branch, ok := repo.branches[ref]; ok {
		ref = branch
	}
	c, ok := r.commits[ref]
	return ref, c.files, ok
}

// archive sends files as a host's archive of them: a gzipped tar, all under
// one folder.
func archive(w io.Writer, files map[string]string) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, path := range slices.Sorted(maps.Keys(files)) {
		_ = tw.WriteHeader(&tar.Header{Name: "archive/" + path, Mode: 0o644, Size: int64(len(files[path])), Typeflag: tar.TypeReg})
		_, _ = io.WriteString(tw, files[path])
	}
	_ = tw.Close()
	_ = gz.Close()
	_, _ = w.Write(buf.Bytes())
}

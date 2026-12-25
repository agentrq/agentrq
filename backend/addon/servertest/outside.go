// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/agentrq/agentrq/backend/internal/service/gitsync"
)

// What the server reaches outside, stood in for: every client of its own is on
// http.DefaultTransport, which transport answers for the test.

// githubKey is the pretend GitHub App's private key, one for the whole run.
var githubKey = sync.OnceValue(func() string {
	key, _ := rsa.GenerateKey(rand.Reader, 2048) // rand.Reader never fails
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
})

const githubAppID = 1

// githubApp and gitlabApp are the config blocks of the apps an account
// connects through.
func githubApp() map[string]any {
	return map[string]any{"enabled": true, "appId": strconv.Itoa(githubAppID), "slug": "servertest",
		"clientId": "Iv1.servertest", "clientSecret": "servertest", "privateKey": githubKey()}
}

func gitlabApp() map[string]any {
	return map[string]any{"enabled": true, "host": "gitlab.com", "clientId": "servertest", "clientSecret": "servertest"}
}

// ConnectGitHub installs the server's GitHub App on account, a pretend
// GitHub's repositories' owner, for the account userID, as its Connect GitHub
// button does.
func (s *Server) ConnectGitHub(userID int64, account string) {
	s.t.Helper()
	s.connect(userID, "/github", "/github/installations", "installUrl", account)
}

// ConnectGitLab connects the account userID to GitLab, where it may push to
// every project, as its Connect GitLab button does.
func (s *Server) ConnectGitLab(userID int64) {
	s.t.Helper()
	s.connect(userID, "/gitlab", "/gitlab/connection", "writeAuthorizeUrl", "code")
}

// connect follows the link the host would send the person back from: with the
// link's state, and a code.
func (s *Server) connect(userID int64, from, to, field, code string) {
	s.t.Helper()
	_, body := s.Call(userID, http.MethodGet, from, "")
	var connection map[string]any
	s.must(json.Unmarshal([]byte(body), &connection))
	link, err := url.Parse(fmt.Sprint(connection[field]))
	s.must(err)
	sent, _ := json.Marshal(map[string]string{"code": code, "state": link.Query().Get("state")})
	if status, body := s.Call(userID, http.MethodPost, to, string(sent)); status != http.StatusOK {
		s.t.Fatalf("connecting %d: %d %s", userID, status, body)
	}
}

// world is the pretend hosts, by name.
func (s *Server) world() map[string]http.Handler {
	github, gitlab := s.pretend(s.GitHub, s.GitHub.github), s.pretend(s.GitLab, s.GitLab.gitlab)
	return map[string]http.Handler{
		"github.com": github, "api.github.com": github, "codeload.github.com": github, "raw.githubusercontent.com": github,
		"gitlab.com": gitlab,
	}
}

// transport reaches the running server's pretend hosts, or the real ones when
// none runs.
type transport struct{ before http.RoundTripper }

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) {
	s := running.Load()
	if s == nil {
		return t.before.RoundTrip(r)
	}
	h, ok := s.outside[r.URL.Host]
	if !ok {
		s.t.Errorf("the server called %s %s, which no test may", r.Method, r.URL)
		return nil, fmt.Errorf("servertest: no pretend %s", r.URL.Host)
	}
	r = r.Clone(r.Context())
	if r.Body == nil {
		r.Body = http.NoBody // as a server reads it
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Result(), nil
}

// pretend is a host over r with the routes add names. A request it has no
// route for fails the test: the server asks something new of the host.
func (s *Server) pretend(r *Repos, add func(route func(pattern string, h http.HandlerFunc))) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		s.t.Errorf("servertest has no answer for %s %s", req.Method, req.URL)
		w.WriteHeader(http.StatusNotImplemented)
	})
	add(func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, h) })
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.down {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		mux.ServeHTTP(w, req)
	})
}

// send answers status with v as JSON.
func send(w http.ResponseWriter, status int, v any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func notFound(w http.ResponseWriter) {
	send(w, http.StatusNotFound, map[string]any{"message": "Not Found"})
}

type object = map[string]any

// read decodes a request's JSON.
func read[T any](r *http.Request) T {
	var v T
	_ = json.NewDecoder(r.Body).Decode(&v)
	return v
}

// github adds what the server asks of GitHub.
func (r *Repos) github(route func(string, http.HandlerFunc)) {
	const api, one = "api.github.com", "api.github.com/repos/{owner}/{repo}"
	name := func(req *http.Request) string { return req.PathValue("owner") + "/" + req.PathValue("repo") }
	// write answers whether the token may write to the repository.
	write := func(w http.ResponseWriter, req *http.Request) bool {
		g, ok := r.granted(req)
		if !ok || !g.write || !strings.EqualFold(g.account, req.PathValue("owner")) || g.repo != req.PathValue("repo") {
			send(w, http.StatusForbidden, object{"message": "Resource not accessible by integration"})
			return false
		}
		return true
	}

	// An account's connection: the code is the account it installs on.
	route("POST github.com/login/oauth/access_token", func(w http.ResponseWriter, req *http.Request) {
		send(w, http.StatusOK, object{"access_token": r.token(grant{account: req.FormValue("code")})})
	})
	route("GET "+api+"/user/installations", func(w http.ResponseWriter, req *http.Request) {
		g, _ := r.granted(req)
		if !slices.Contains(r.accounts, g.account) {
			r.accounts = append(r.accounts, g.account)
		}
		send(w, http.StatusOK, object{"installations": []object{{"id": slices.Index(r.accounts, g.account) + 1, "app_id": githubAppID,
			"account": object{"login": g.account, "type": "Organization"}}}})
	})
	route("POST "+api+"/app/installations/{id}/access_tokens", func(w http.ResponseWriter, req *http.Request) {
		id, _ := strconv.Atoi(req.PathValue("id"))
		if id < 1 || id > len(r.accounts) {
			notFound(w)
			return
		}
		asked := read[struct {
			Repositories []string
			Permissions  map[string]string
		}](req)
		g := grant{account: r.accounts[id-1], write: asked.Permissions["contents"] == "write"}
		for _, repo := range asked.Repositories {
			if g.repo = repo; !slices.Contains(r.owned(g.account), g.account+"/"+repo) {
				send(w, http.StatusUnprocessableEntity, nil)
				return
			}
		}
		send(w, http.StatusCreated, object{"token": r.token(g)})
	})
	route("GET "+api+"/installation/repositories", func(w http.ResponseWriter, req *http.Request) {
		g, _ := r.granted(req)
		list := []object{}
		for _, name := range r.owned(g.account) {
			list = append(list, object{"full_name": name})
		}
		send(w, http.StatusOK, object{"repositories": list})
	})

	// Reading a repository.
	route("GET "+one, func(w http.ResponseWriter, req *http.Request) {
		repo := r.repos[name(req)]
		if repo == nil {
			notFound(w)
			return
		}
		send(w, http.StatusOK, object{"default_branch": repo.main})
	})
	route("GET "+one+"/commits/{ref...}", func(w http.ResponseWriter, req *http.Request) {
		id, _, ok := r.at(name(req), req.PathValue("ref"))
		if !ok {
			notFound(w)
			return
		}
		_, _ = w.Write([]byte(id))
	})
	tarball := func(w http.ResponseWriter, req *http.Request) {
		_, files, ok := r.at(name(req), req.PathValue("ref"))
		if !ok {
			notFound(w)
			return
		}
		archive(w, files)
	}
	route("GET "+one+"/tarball/{ref...}", tarball)
	route("GET codeload.github.com/{owner}/{repo}/tar.gz/{ref...}", tarball)
	route("GET "+one+"/git/ref/heads/{branch...}", func(w http.ResponseWriter, req *http.Request) {
		id := ""
		if repo := r.repos[name(req)]; repo != nil {
			id = repo.branches[req.PathValue("branch")]
		}
		if id == "" {
			notFound(w)
			return
		}
		send(w, http.StatusOK, object{"object": object{"sha": id}})
	})
	// A commit's id names its files too, as a tree's does.
	route("GET "+one+"/git/commits/{id}", func(w http.ResponseWriter, req *http.Request) {
		send(w, http.StatusOK, object{"tree": object{"sha": req.PathValue("id")}})
	})
	route("GET "+one+"/git/trees/{ref...}", func(w http.ResponseWriter, req *http.Request) {
		_, files, ok := r.at(name(req), req.PathValue("ref"))
		if !ok {
			notFound(w)
			return
		}
		send(w, http.StatusOK, object{"tree": r.tree(files, req.URL.Query().Get("recursive") != "")})
	})
	route("GET "+one+"/git/blobs/{sha}", func(w http.ResponseWriter, req *http.Request) {
		content, ok := r.blob(req.PathValue("sha"))
		if !ok {
			notFound(w)
			return
		}
		send(w, http.StatusOK, object{"content": base64.StdEncoding.EncodeToString([]byte(content))})
	})

	// A push: a tree over the branch's, a commit of it, then the branch
	// moved to it, or made at it.
	route("POST "+one+"/git/trees", func(w http.ResponseWriter, req *http.Request) {
		if !write(w, req) {
			return
		}
		asked := read[struct {
			Base string `json:"base_tree"`
			Tree []struct {
				Path    string
				Content *string
			}
		}](req)
		files := maps.Clone(r.commits[asked.Base].files)
		for _, e := range asked.Tree {
			if e.Content == nil {
				delete(files, e.Path)
				continue
			}
			files[e.Path] = *e.Content
		}
		send(w, http.StatusCreated, object{"sha": r.add(files, asked.Base)})
	})
	route("POST "+one+"/git/commits", func(w http.ResponseWriter, req *http.Request) {
		if !write(w, req) {
			return
		}
		asked := read[struct {
			Tree    string
			Parents []string
		}](req)
		send(w, http.StatusCreated, object{"sha": r.add(r.commits[asked.Tree].files, asked.Parents[0])})
	})
	// move puts the branch at a commit made on where it is, from.
	move := func(w http.ResponseWriter, req *http.Request, branch, to string, from func(at string) bool) {
		if !write(w, req) {
			return
		}
		repo := r.repos[name(req)]
		if !from(repo.branches[branch]) {
			send(w, http.StatusUnprocessableEntity, nil)
			return
		}
		repo.branches[branch] = to
		send(w, http.StatusCreated, nil)
	}
	type ref struct{ Ref, SHA string }
	route("POST "+one+"/git/refs", func(w http.ResponseWriter, req *http.Request) {
		asked := read[ref](req)
		move(w, req, strings.TrimPrefix(asked.Ref, "refs/heads/"), asked.SHA, func(at string) bool { return at == "" })
	})
	route("PATCH "+one+"/git/refs/heads/{branch...}", func(w http.ResponseWriter, req *http.Request) {
		asked := read[ref](req)
		move(w, req, req.PathValue("branch"), asked.SHA, func(at string) bool { return at == r.commits[asked.SHA].parent })
	})
}

// tree lists files as GitHub does: all of them, or what is at the top, its
// folders as trees of their own.
func (r *Repos) tree(files map[string]string, all bool) []object {
	list, folders := []object{}, map[string]map[string]string{}
	for _, path := range slices.Sorted(maps.Keys(files)) {
		folder, rest, nested := strings.Cut(path, "/")
		if all || !nested {
			list = append(list, object{"path": path, "type": "blob", "sha": gitsync.BlobSHA([]byte(files[path])), "size": len(files[path])})
			continue
		}
		if folders[folder] == nil {
			folders[folder] = map[string]string{}
		}
		folders[folder][rest] = files[path]
	}
	for _, folder := range slices.Sorted(maps.Keys(folders)) {
		list = append(list, object{"path": folder, "type": "tree", "sha": r.add(folders[folder], "")})
	}
	return list
}

// blob is the content of the file whose git id is sha.
func (r *Repos) blob(sha string) (string, bool) {
	for _, c := range r.commits {
		for _, content := range c.files {
			if gitsync.BlobSHA([]byte(content)) == sha {
				return content, true
			}
		}
	}
	return "", false
}

// gitlab adds what the server asks of GitLab.
func (r *Repos) gitlab(route func(string, http.HandlerFunc)) {
	const one = "gitlab.com/api/v4/projects/{project}"

	// An account's connection, which may push everywhere.
	route("POST gitlab.com/oauth/token", func(w http.ResponseWriter, _ *http.Request) {
		token := r.token(grant{write: true})
		send(w, http.StatusOK, object{"access_token": token, "refresh_token": token, "expires_in": 7200, "scope": "api"})
	})
	route("GET gitlab.com/api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		send(w, http.StatusOK, object{"username": "servertest"})
	})
	route("GET gitlab.com/api/v4/projects", func(w http.ResponseWriter, _ *http.Request) {
		list := []object{}
		for _, name := range r.owned("") {
			list = append(list, object{"path_with_namespace": name})
		}
		send(w, http.StatusOK, list)
	})

	// Reading a project.
	route("GET "+one, func(w http.ResponseWriter, req *http.Request) {
		repo := r.repos[req.PathValue("project")]
		if repo == nil {
			notFound(w)
			return
		}
		send(w, http.StatusOK, object{"default_branch": repo.main})
	})
	// at answers with the files at the ref a request names, or that there is
	// no such project or ref.
	at := func(ref func(*http.Request) string, answer func(w http.ResponseWriter, req *http.Request, id string, files map[string]string)) http.HandlerFunc {
		return func(w http.ResponseWriter, req *http.Request) {
			id, files, ok := r.at(req.PathValue("project"), ref(req))
			if !ok {
				notFound(w)
				return
			}
			answer(w, req, id, files)
		}
	}
	inPath := func(req *http.Request) string { return req.PathValue("ref") }
	inQuery := func(field string) func(*http.Request) string {
		return func(req *http.Request) string { return req.URL.Query().Get(field) }
	}
	route("GET "+one+"/repository/branches/{ref}", at(inPath, func(w http.ResponseWriter, _ *http.Request, id string, _ map[string]string) {
		send(w, http.StatusOK, object{"commit": object{"id": id}})
	}))
	route("GET "+one+"/repository/commits/{ref}", at(inPath, func(w http.ResponseWriter, _ *http.Request, id string, _ map[string]string) {
		send(w, http.StatusOK, object{"id": id})
	}))
	route("GET "+one+"/repository/archive.tar.gz", at(inQuery("sha"), func(w http.ResponseWriter, _ *http.Request, _ string, files map[string]string) {
		archive(w, files)
	}))
	route("GET "+one+"/repository/tree", at(inQuery("ref"), func(w http.ResponseWriter, req *http.Request, _ string, files map[string]string) {
		list := []object{}
		for _, path := range slices.Sorted(maps.Keys(files)) {
			if folder := req.URL.Query().Get("path"); folder == "" || strings.HasPrefix(path, folder+"/") {
				list = append(list, object{"id": gitsync.BlobSHA([]byte(files[path])), "path": path, "type": "blob"})
			}
		}
		send(w, http.StatusOK, list)
	}))
	route("GET "+one+"/repository/blobs/{sha}/raw", func(w http.ResponseWriter, req *http.Request) {
		content, ok := r.blob(req.PathValue("sha"))
		if !ok {
			notFound(w)
			return
		}
		_, _ = w.Write([]byte(content))
	})

	// A push is one commit, of changes to the branch it makes or moves.
	route("POST "+one+"/repository/commits", func(w http.ResponseWriter, req *http.Request) {
		asked := read[struct {
			Branch  string
			Start   string `json:"start_branch"`
			Actions []struct {
				Action, Content string
				Path            string `json:"file_path"`
			}
		}](req)
		repo := r.repos[req.PathValue("project")]
		if g, _ := r.granted(req); !g.write || repo == nil {
			send(w, http.StatusForbidden, object{"message": "403 Forbidden"})
			return
		}
		// Another push got there first: the branch to make is there by then,
		// or a file to create is, or one to change is not.
		moved := func() { send(w, http.StatusBadRequest, object{"message": "400 Bad Request"}) }
		from := repo.branches[asked.Branch]
		if from != "" && asked.Start != "" {
			moved()
			return
		}
		if from == "" {
			from = repo.branches[asked.Start]
		}
		files := maps.Clone(r.commits[from].files)
		for _, a := range asked.Actions {
			if _, there := files[a.Path]; there == (a.Action == "create") {
				moved()
				return
			}
			if a.Action == "delete" {
				delete(files, a.Path)
				continue
			}
			content, _ := base64.StdEncoding.DecodeString(a.Content)
			files[a.Path] = string(content)
		}
		id := r.add(files, from)
		repo.branches[asked.Branch] = id
		send(w, http.StatusCreated, object{"id": id, "web_url": "https://gitlab.com/" + req.PathValue("project") + "/-/commit/" + id})
	})
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// MCPConfigName is the file claude-code reads from its working directory.
const MCPConfigName = ".mcp.json"

// workspaceID is how the server spells a workspace's id: 11 base62 characters.
var workspaceID = regexp.MustCompile(`^[0-9A-Za-z]{11}$`)

// MCPServer is one entry in that file.
type MCPServer struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

// MCPEntry is a server to write, named.
//
// A slice of these rather than one name and one URL because the "supervisor"
// workspace gets a second entry — the account-wide server — alongside its own,
// and the two have to land in one file: writing them in two passes would mean
// a folder that briefly has only half of what the agent is about to read.
type MCPEntry struct {
	Name string
	URL  string
}

// MCPConfig is the file's shape.
type MCPConfig struct {
	Servers map[string]MCPServer `json:"mcpServers"`
}

// Errors from writing the agent's MCP configuration.
var (
	ErrNoMCPURL      = errors.New("supervisor: no MCP URL given")
	ErrInsecureMCP   = errors.New("supervisor: refusing to write a plaintext MCP URL")
	ErrForeignConfig = errors.New("supervisor: .mcp.json already exists and is not ours to replace")
)

// WriteMCPConfig puts the MCP endpoints the agent is to have where it will
// find them. It returns the path and the names it replaced: entries that
// pointed at another workspace or server, so the daemon can say so.
//
// Usually one entry, the workspace's own. A "supervisor" workspace also gets
// the account-wide server, and the backend decides that by sending its URL.
//
// The whole credential lives inside the workspace URL as a query parameter,
// which shapes everything here:
//
//   - The file is 0600. On a machine with other users, a default-permission
//     file hands the workspace token to all of them.
//   - The URL is never logged, never put in an argv, and never returned in an
//     error. A token in a command line is visible in `ps` to every user on the
//     box, which would undo the file permission entirely.
//   - **Every entry given is written over whatever is under its name.** The
//     launch decides which workspace this folder's agent is. Kept, an entry
//     goes on with a token that expires or is revoked, or with a workspace id
//     or server that has since changed, and no agent asks to sign in to it.
//     A fork's folder would connect as the workspace it was forked from.
//
// Everything else in the file is written back as it was read: the other
// servers with all their fields, and any other key at the top.
func WriteMCPConfig(dir string, entries ...MCPEntry) (path string, replaced []string, err error) {
	folderMu.Lock()
	defer folderMu.Unlock()
	if len(entries) == 0 {
		return "", nil, ErrNoMCPURL
	}
	if err := refuseDotDot(dir); err != nil {
		return "", nil, err
	}

	path = filepath.Join(dir, MCPConfigName)
	cfg, raw, _, err := loadMCPConfig(path)
	if err != nil {
		return "", nil, err
	}

	var added int
	for _, e := range entries {
		if strings.TrimSpace(e.URL) == "" {
			return "", nil, ErrNoMCPURL
		}
		u, parseErr := url.Parse(e.URL)
		if parseErr != nil {
			// Deliberately not including the URL: it holds the token.
			return "", nil, fmt.Errorf("supervisor: MCP URL is not usable")
		}
		if u.Scheme != "https" && !isLoopbackHost(u.Hostname()) {
			// The token is in the query string, so plain HTTP puts it on the
			// wire in clear. Loopback has no wire to be on.
			return "", nil, fmt.Errorf("%w: %s is not https", ErrInsecureMCP, u.Hostname())
		}
		if checkErr := checkParam("serverName", e.Name); checkErr != nil {
			return "", nil, checkErr
		}
		if existing, ok := cfg.Servers[e.Name]; ok && existing.URL != "" {
			if existing.URL == e.URL {
				continue
			}
			// Only the token differs on an earlier launch's entry, and that
			// is not worth saying.
			if targetDiffers(existing.URL, e.URL) {
				replaced = append(replaced, e.Name)
			}
		}
		if _, ok := raw.servers[e.Name]; !ok {
			raw.order = append(raw.order, e.Name)
		}
		raw.servers[e.Name], _ = json.Marshal(MCPServer{Type: "http", URL: e.URL}) // two strings: cannot fail
		added++
	}

	// Nothing to add means nothing to write: rewriting a file to the bytes it
	// already holds still changes its timestamp, and on a folder somebody is
	// watching with a file watcher that is a change they have to explain.
	if added == 0 {
		return path, nil, nil
	}

	// Neither can fail: every value is JSON that was just read or encoded.
	raw.top["mcpServers"] = raw.marshalServers()
	body, _ := json.MarshalIndent(raw.top, "", "  ")
	if err := writePrivate(dir, path, ".mcp-*.json", append(body, '\n')); err != nil {
		return "", nil, err
	}
	return path, replaced, nil
}

// rawMCPConfig is the file as it was read, every field of it, so writing our
// entries back does not drop what this daemon has no struct for: a stdio
// server's command and args, a server's headers, a key besides mcpServers.
//
// order keeps the servers in the file's order, with new ones after it in the
// order they were given: a Go map would sort them, putting the supervisor's
// "agentrq" ahead of the workspace's own "agentrq-workspace".
type rawMCPConfig struct {
	top     map[string]json.RawMessage
	servers map[string]json.RawMessage
	order   []string
}

// marshalServers writes the servers as one JSON object, in raw.order.
func (raw rawMCPConfig) marshalServers() json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, name := range raw.order {
		if i > 0 {
			b.WriteByte(',')
		}
		key, _ := json.Marshal(name) // a string: cannot fail
		b.Write(key)
		b.WriteByte(':')
		b.Write(raw.servers[name])
	}
	b.WriteByte('}')
	return b.Bytes()
}

// objectKeys lists a JSON object's keys in the order they are written, each
// once. Anything that is not an object has none.
func objectKeys(obj json.RawMessage) []string {
	dec := json.NewDecoder(bytes.NewReader(obj))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var keys []string
	seen := map[string]bool{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return keys
		}
		key, _ := t.(string)
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return keys
		}
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	return keys
}

// targetDiffers reports whether two MCP URLs reach different endpoints, or
// different workspaces at one endpoint: every workspace may share one URL, and
// then only the token names it. A newer token for the same workspace is no
// difference, and neither is a token that names none.
func targetDiffers(got, want string) bool {
	g, gotErr := url.Parse(got)
	w, wantErr := url.Parse(want)
	if gotErr != nil || wantErr != nil ||
		g.Scheme != w.Scheme || g.Host != w.Host || g.Path != w.Path {
		return true
	}
	from, to := tokenWorkspace(g), tokenWorkspace(w)
	return from != "" && to != "" && from != to
}

// tokenWorkspace is the id of the workspace an MCP URL's token names, "" when
// it names none. The token is not verified, so the answer is only good for
// telling the person about a switch, never for deciding access.
func tokenWorkspace(u *url.URL) string {
	parts := strings.Split(u.Query().Get("token"), ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Workspace string   `json:"wid"`
		Audience  []string `json:"aud"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	if claims.Workspace != "" {
		return claims.Workspace
	}
	// A token from before the wid claim names it in the audience, next to
	// markers such as "access". The supervisor's carries a prefix.
	for _, aud := range claims.Audience {
		if id := strings.TrimPrefix(aud, "workspace:"); workspaceID.MatchString(id) {
			return id
		}
	}
	return ""
}

// writePrivate replaces a file with content only its owner can read.
//
// Written through a temp file in the same directory and renamed, so an
// interrupted write leaves the previous file intact rather than a truncated
// one the agent cannot parse. Created 0600 before anything is written to it,
// because both files this is used for are read by an agent on a machine that
// may have other people on it.
func writePrivate(dir, path, pattern string, body []byte) error {
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return fmt.Errorf("supervisor: create temp config: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("supervisor: chmod temp config: %w", err)
	}
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("supervisor: write temp config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("supervisor: close temp config: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("supervisor: replace %s: %w", path, err)
	}
	// Rename preserves the temp file's mode, but an existing file replaced by
	// rename keeps the new inode — so this is belt and braces for the case
	// where the umask or the platform surprises us.
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("supervisor: chmod %s: %w", path, err)
	}
	return nil
}

// HasMCPConfig reports whether a folder already has a usable entry for a
// server.
//
// Asked when a session is being restored after an update. The note that
// survives a restart deliberately carries no MCP URL — the credential is
// inside it, and writing that to disk to survive a restart would turn a
// short-lived token into a file — so a restored agent reads the config that
// was already in its folder before the update, written when it was first
// launched.
func HasMCPConfig(dir, serverName string) bool {
	if refuseDotDot(dir) != nil {
		return false
	}
	cfg, existed, err := readMCPConfig(filepath.Join(dir, MCPConfigName))
	if err != nil || !existed {
		return false
	}
	entry, ok := cfg.Servers[serverName]
	return ok && entry.URL != ""
}

// readMCPConfig loads an existing config, or an empty one.
//
// A file that exists but cannot be parsed is an error rather than something to
// overwrite: it is somebody's configuration and it is not ours to discard
// because we could not read it.
func readMCPConfig(path string) (MCPConfig, bool, error) {
	cfg, _, existed, err := loadMCPConfig(path)
	return cfg, existed, err
}

// loadMCPConfig is [readMCPConfig], with the file as it was read besides.
func loadMCPConfig(path string) (MCPConfig, rawMCPConfig, bool, error) {
	cfg := MCPConfig{Servers: map[string]MCPServer{}}
	raw := rawMCPConfig{top: map[string]json.RawMessage{}, servers: map[string]json.RawMessage{}}

	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, raw, false, nil
	}
	if err != nil {
		return cfg, raw, false, fmt.Errorf("supervisor: read %s: %w", path, err)
	}
	if json.Unmarshal(b, &cfg) != nil || json.Unmarshal(b, &raw.top) != nil {
		return cfg, raw, true, fmt.Errorf("%w: %s is not valid JSON", ErrForeignConfig, path)
	}
	// Accepted already, as the typed read's servers.
	_ = json.Unmarshal(raw.top["mcpServers"], &raw.servers)
	if cfg.Servers == nil {
		cfg.Servers = map[string]MCPServer{}
	}
	if raw.top == nil { // the file said null
		raw.top = map[string]json.RawMessage{}
	}
	if raw.servers == nil {
		raw.servers = map[string]json.RawMessage{}
	}
	raw.order = objectKeys(raw.top["mcpServers"])
	return cfg, raw, true, nil
}

func isLoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return strings.HasPrefix(host, "127.")
}

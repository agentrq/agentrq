// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"testing/cryptotest"
	"testing/synctest"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/mustafaturan/monoflake"
)

// The golden account-extraction vectors of docs/CLUSTER.md. A cluster proxy
// copies the file and runs every vector through its own extractor, so a change
// to how a credential names its account fails here first.

var updateClusterVectors = flag.Bool("update", false, "rewrite testdata/cluster_vectors.json")

const (
	clusterVectorsPath   = "testdata/cluster_vectors.json"
	clusterProtocol      = 1
	clusterDomain        = "example.test"
	vectorAccount        = int64(7301234567890123456)
	vectorOtherAccount   = int64(7301234567899876543)
	vectorWorkspace      = int64(7301234567890000001)
	vectorTerminalSessID = int64(7301234567890000002)
)

type clusterVectorFile struct {
	Protocol    int               `json:"protocol"`
	Description string            `json:"description"`
	Spec        string            `json:"spec"`
	Regenerate  string            `json:"regenerate"`
	Clock       string            `json:"clock"`
	Domain      string            `json:"domain"`
	Accounts    map[string]string `json:"accounts"`
	Vectors     []clusterVector   `json:"vectors"`
}

type clusterVector struct {
	Name    string         `json:"name"`
	Note    string         `json:"note"`
	Entry   clusterEntry   `json:"entry"`
	Request clusterRequest `json:"request"`
	Expect  clusterExpect  `json:"expect"`
}

type clusterEntry struct {
	Kind   string `json:"kind"`
	Method string `json:"method"`
	Host   string `json:"host"`
	Path   string `json:"path"`
}

// clusterRequest is a request's credentials. Query is encoded as one pair per
// name; RawQuery, when set, is the query exactly as sent instead. A Cookie
// header is sent as written, before the cookies of Cookies.
type clusterRequest struct {
	Headers  map[string]string `json:"headers,omitempty"`
	Cookies  map[string]string `json:"cookies,omitempty"`
	Query    map[string]string `json:"query,omitempty"`
	RawQuery string            `json:"rawQuery,omitempty"`
}

// clusterExpect is the account key, or null when the request names none, and
// the source it was read from.
type clusterExpect struct {
	Account *string `json:"account"`
	Source  string  `json:"source,omitempty"`
}

func accountKey(id int64) *string {
	s := strconv.FormatInt(id, 10)
	return &s
}

func TestClusterVectors(t *testing.T) {
	// A fixed random source makes the session id's jti repeat; the bubble's
	// clock makes every exp and iat repeat.
	cryptotest.SetGlobalRandom(t, 1)
	var file clusterVectorFile
	synctest.Test(t, func(t *testing.T) {
		file = buildClusterVectors(t)
	})

	for _, v := range file.Vectors {
		kind := clusterEntryKind(v.Entry.Host, v.Entry.Path)
		if kind != v.Entry.Kind {
			t.Errorf("%s: entry kind %q, want %q", v.Name, kind, v.Entry.Kind)
		}
		got, source := extractClusterAccount(kind, v.Request)
		if !sameAccount(got, v.Expect.Account) || source != v.Expect.Source {
			t.Errorf("%s: account %v from %q, want %v from %q", v.Name, deref(got), source, deref(v.Expect.Account), v.Expect.Source)
		}
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(file); err != nil {
		t.Fatal(err)
	}
	out := buf.Bytes()
	if *updateClusterVectors {
		if err := os.WriteFile(clusterVectorsPath, out, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(clusterVectorsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, want) {
		t.Fatalf("%s drifted from what the token service mints now. If the change is meant, regenerate it (%s), bump the cluster protocol in docs/CLUSTER.md if a proxy reads the account differently, and tell the proxy's maintainers", clusterVectorsPath, file.Regenerate)
	}
}

func deref(s *string) string {
	if s == nil {
		return "null"
	}
	return *s
}

func sameAccount(a, b *string) bool {
	return deref(a) == deref(b)
}

// buildClusterVectors mints every credential with the real token service, in
// a synctest bubble: its clock starts at 2000-01-01T00:00:00Z.
func buildClusterVectors(t *testing.T) clusterVectorFile {
	svc := NewTokenService(TokenConfig{
		APISecret: "cluster-vectors-api-secret-for-tests-only",
		MCPSecret: "cluster-vectors-mcp-secret-for-tests-only",
	})
	must := func(s string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	user := monoflake.ID(vectorAccount).String()
	other := monoflake.ID(vectorOtherAccount).String()
	workspace := monoflake.ID(vectorWorkspace).String()

	// Minted at the start, then two days pass: a day past its expiry.
	expiredAt := must(svc.CreateToken(user, "a@example.test", "A", ""))
	time.Sleep(48 * time.Hour)
	now := time.Now().UTC()
	if _, err := svc.ValidateSessionToken(expiredAt); err == nil {
		t.Fatal("the expired access token still validates")
	}

	at := must(svc.CreateToken(user, "a@example.test", "A", ""))
	otherAt := must(svc.CreateToken(other, "b@example.test", "B", ""))
	rt := must(svc.CreateRefreshToken(user))
	terminalTicket := must(svc.CreateTerminalTicket(user, strconv.FormatInt(vectorTerminalSessID, 10)))
	browserTicket := must(svc.CreateBrowserTicket(user))
	wsToken := must(svc.CreateMCPToken(user, workspace, "access"))
	otherWSToken := must(svc.CreateMCPToken(other, workspace, "access"))
	supervisor := must(svc.CreateSupervisorToken(user, SupervisorResource, "access"))
	otherSupervisor := must(svc.CreateSupervisorToken(other, SupervisorResource, "access"))
	supervisorRead := must(svc.CreateSupervisorToken(user, SupervisorResource+":read", "access"))
	launch := must(svc.CreateSupervisorLaunchToken(user, workspace))
	sessionID := must(svc.CreateMCPSessionToken(context.Background(), user, workspace, MCPSession{ProtocolVersion: "2025-06-18", ClientName: "vectors", ClientVersion: "1"}))
	dynamicClient := must(svc.CreateClientRegistrationToken([]string{"https://client.example.test/cb"}, "vectors"))
	forged := must(NewTokenService(TokenConfig{APISecret: "some-other-key", MCPSecret: "some-other-key"}).CreateToken(user, "", "", ""))

	// Every positive credential is one the instance accepts at this clock.
	for name, err := range map[string]error{
		"at":              second(svc.ValidateSessionToken(at)),
		"terminal ticket": second(svc.ValidateTerminalTicket(terminalTicket, strconv.FormatInt(vectorTerminalSessID, 10))),
		"browser ticket":  second(svc.ValidateBrowserTicket(browserTicket)),
		"workspace token": second(svc.ValidateToken(wsToken)),
		"supervisor":      second(svc.ValidateToken(supervisor)),
		"supervisor read": second(svc.ValidateToken(supervisorRead)),
		"launch":          second(svc.ValidateToken(launch)),
	} {
		if err != nil {
			t.Fatalf("%s does not validate: %v", name, err)
		}
	}

	app := "app." + clusterDomain
	mcpHost := "mcp." + clusterDomain
	wsHost := strconv.FormatInt(vectorWorkspace, 36) + ".mcp." + clusterDomain
	terminalPath := "/api/v1/sessions/" + monoflake.ID(vectorTerminalSessID).String() + "/terminal"
	bearer := func(tok string) map[string]string { return map[string]string{"Authorization": "Bearer " + tok} }
	account, none := accountKey(vectorAccount), (*string)(nil)
	otherKey := accountKey(vectorOtherAccount)
	e := func(kind, method, host, path string) clusterEntry {
		return clusterEntry{Kind: kind, Method: method, Host: host, Path: path}
	}

	vectors := []clusterVector{
		// agentrqd
		{Name: "daemon-user-header", Note: "agentrqd names its account in X-AgentRQ-User-Id, base62. Its bearer is an opaque machine token: never read",
			Entry:   e("daemon", "GET", app, "/api/v1/daemon/connect"),
			Request: clusterRequest{Headers: map[string]string{"Authorization": "Bearer opaque-machine-token", "X-AgentRQ-Machine-Id": workspace, "X-AgentRQ-User-Id": user}},
			Expect:  clusterExpect{Account: account, Source: "header:X-AgentRQ-User-Id"}},
		{Name: "daemon-no-user-header", Note: "without the header the connect names no account, and the proxy answers 401 itself: a daemon is never routed to an instance that may not own it",
			Entry:   e("daemon", "GET", app, "/api/v1/daemon/connect"),
			Request: clusterRequest{Headers: map[string]string{"Authorization": "Bearer opaque-machine-token"}},
			Expect:  clusterExpect{Account: none}},
		{Name: "daemon-user-header-not-base62", Note: "names no account, so the proxy answers 401 itself",
			Entry:   e("daemon", "GET", app, "/api/v1/daemon/connect"),
			Request: clusterRequest{Headers: map[string]string{"Authorization": "Bearer opaque-machine-token", "X-AgentRQ-User-Id": "-" + user}},
			Expect:  clusterExpect{Account: none, Source: "header:X-AgentRQ-User-Id"}},
		// terminal
		{Name: "terminal-ticket", Entry: e("terminal", "GET", app, terminalPath),
			Request: clusterRequest{Query: map[string]string{"ticket": terminalTicket}},
			Expect:  clusterExpect{Account: account, Source: "query:ticket"}},
		{Name: "terminal-cookie", Note: "a page loaded before tickets still opens the socket with its cookie",
			Entry:   e("terminal", "GET", app, terminalPath),
			Request: clusterRequest{Cookies: map[string]string{"at": at}},
			Expect:  clusterExpect{Account: account, Source: "cookie:at"}},
		{Name: "terminal-ticket-before-cookie", Note: "order: the ticket wins over the cookie",
			Entry:   e("terminal", "GET", app, terminalPath),
			Request: clusterRequest{Query: map[string]string{"ticket": terminalTicket}, Cookies: map[string]string{"at": otherAt}},
			Expect:  clusterExpect{Account: account, Source: "query:ticket"}},
		// Chrome extension
		{Name: "browser-ticket", Entry: e("browser", "GET", app, "/api/v1/browser/connect"),
			Request: clusterRequest{Query: map[string]string{"ticket": browserTicket, "browser": "b1"}},
			Expect:  clusterExpect{Account: account, Source: "query:ticket"}},
		// native ACP
		{Name: "acp-bearer", Entry: e("acp", "GET", app, "/api/acp/v1"),
			Request: clusterRequest{Headers: bearer(wsToken)},
			Expect:  clusterExpect{Account: account, Source: "header:Authorization"}},
		{Name: "acp-on-workspace-host", Note: "acp-gateway reaches native ACP on the workspace's MCP host too",
			Entry:   e("acp", "GET", wsHost, "/api/acp/v1"),
			Request: clusterRequest{Headers: bearer(wsToken)},
			Expect:  clusterExpect{Account: account, Source: "header:Authorization"}},
		// workspace MCP
		{Name: "workspace-mcp-path-bearer", Entry: e("workspace-mcp", "POST", app, "/mcp/"+workspace),
			Request: clusterRequest{Headers: bearer(wsToken)},
			Expect:  clusterExpect{Account: account, Source: "header:Authorization"}},
		{Name: "workspace-mcp-path-query-token", Entry: e("workspace-mcp", "POST", app, "/mcp/"+workspace),
			Request: clusterRequest{Query: map[string]string{"token": wsToken}},
			Expect:  clusterExpect{Account: account, Source: "query:token"}},
		{Name: "workspace-mcp-host-bearer", Note: "the host's first label is the workspace id in base36",
			Entry:   e("workspace-mcp", "GET", wsHost, "/"),
			Request: clusterRequest{Headers: bearer(wsToken)},
			Expect:  clusterExpect{Account: account, Source: "header:Authorization"}},
		{Name: "workspace-mcp-query-token-before-bearer", Note: "order: ?token= wins over the bearer",
			Entry:   e("workspace-mcp", "POST", app, "/mcp/"+workspace),
			Request: clusterRequest{Query: map[string]string{"token": wsToken}, Headers: bearer(otherWSToken)},
			Expect:  clusterExpect{Account: account, Source: "query:token"}},
		{Name: "workspace-mcp-session-id-only", Note: "the Mcp-Session-Id is never a source: with no token the instance refuses the request",
			Entry:   e("workspace-mcp", "POST", app, "/mcp/"+workspace),
			Request: clusterRequest{Headers: map[string]string{"Mcp-Session-Id": sessionID}},
			Expect:  clusterExpect{Account: none}},
		{Name: "workspace-mcp-cookie-ignored", Note: "the workspace MCP reads no cookie",
			Entry:   e("workspace-mcp", "POST", app, "/mcp/"+workspace),
			Request: clusterRequest{Cookies: map[string]string{"at": at}},
			Expect:  clusterExpect{Account: none}},
		// supervisor MCP
		{Name: "supervisor-mcp-path-bearer", Entry: e("supervisor-mcp", "POST", app, "/mcp"),
			Request: clusterRequest{Headers: bearer(supervisor)},
			Expect:  clusterExpect{Account: account, Source: "header:Authorization"}},
		{Name: "supervisor-mcp-host-read-only", Entry: e("supervisor-mcp", "POST", mcpHost, "/"),
			Request: clusterRequest{Headers: bearer(supervisorRead)},
			Expect:  clusterExpect{Account: account, Source: "header:Authorization"}},
		{Name: "supervisor-mcp-launch-token", Entry: e("supervisor-mcp", "POST", mcpHost, "/"),
			Request: clusterRequest{Headers: bearer(launch)},
			Expect:  clusterExpect{Account: account, Source: "header:Authorization"}},
		{Name: "supervisor-mcp-query-token", Entry: e("supervisor-mcp", "GET", app, "/mcp"),
			Request: clusterRequest{Query: map[string]string{"token": supervisor}},
			Expect:  clusterExpect{Account: account, Source: "query:token"}},
		{Name: "supervisor-mcp-cookie", Entry: e("supervisor-mcp", "POST", app, "/mcp"),
			Request: clusterRequest{Cookies: map[string]string{"at": at}},
			Expect:  clusterExpect{Account: account, Source: "cookie:at"}},
		{Name: "supervisor-mcp-bearer-before-cookie", Note: "order: on the supervisor the bearer wins over the cookie",
			Entry:   e("supervisor-mcp", "POST", app, "/mcp"),
			Request: clusterRequest{Headers: bearer(otherSupervisor), Cookies: map[string]string{"at": at}},
			Expect:  clusterExpect{Account: otherKey, Source: "header:Authorization"}},
		{Name: "workspace-path-on-mcp-host", Note: "the instance serves the supervisor MCP at every path of mcp.<domain>, /mcp/{id} included, so it reads the cookie there",
			Entry:   e("supervisor-mcp", "POST", mcpHost, "/mcp/"+workspace),
			Request: clusterRequest{Cookies: map[string]string{"at": at}},
			Expect:  clusterExpect{Account: account, Source: "cookie:at"}},
		{Name: "acp-path-on-mcp-host", Note: "on mcp.<domain> even /api/acp/v1 is the supervisor MCP",
			Entry:   e("supervisor-mcp", "GET", mcpHost, "/api/acp/v1"),
			Request: clusterRequest{Headers: bearer(supervisor)},
			Expect:  clusterExpect{Account: account, Source: "header:Authorization"}},
		// REST, event streams, the app
		{Name: "rest-cookie", Entry: e("app", "GET", app, "/api/v1/workspaces"),
			Request: clusterRequest{Cookies: map[string]string{"at": at}},
			Expect:  clusterExpect{Account: account, Source: "cookie:at"}},
		{Name: "account-event-stream", Entry: e("app", "GET", app, "/api/v1/events/stream"),
			Request: clusterRequest{Cookies: map[string]string{"at": at}},
			Expect:  clusterExpect{Account: account, Source: "cookie:at"}},
		{Name: "workspace-event-stream", Entry: e("app", "GET", app, "/api/v1/workspaces/"+workspace+"/events"),
			Request: clusterRequest{Cookies: map[string]string{"at": at}},
			Expect:  clusterExpect{Account: account, Source: "cookie:at"}},
		{Name: "app-shell", Entry: e("app", "GET", app, "/"),
			Request: clusterRequest{Cookies: map[string]string{"at": at}},
			Expect:  clusterExpect{Account: account, Source: "cookie:at"}},
		{Name: "rest-cookie-before-bearer", Note: "order: REST reads only the cookie, so a bearer naming another account changes nothing",
			Entry:   e("app", "GET", app, "/api/v1/workspaces"),
			Request: clusterRequest{Cookies: map[string]string{"at": at}, Headers: bearer(otherWSToken)},
			Expect:  clusterExpect{Account: account, Source: "cookie:at"}},
		{Name: "rest-bearer-only", Note: "REST reads no bearer",
			Entry:   e("app", "GET", app, "/api/v1/workspaces"),
			Request: clusterRequest{Headers: bearer(wsToken)},
			Expect:  clusterExpect{Account: none}},
		// expired, forged, malformed
		{Name: "expired-cookie", Note: "an expired token still names its account; the instance answers 401",
			Entry:   e("app", "GET", app, "/api/v1/workspaces"),
			Request: clusterRequest{Cookies: map[string]string{"at": expiredAt}},
			Expect:  clusterExpect{Account: account, Source: "cookie:at"}},
		{Name: "forged-signature", Note: "read, not verified: a token signed with another key still routes, and the instance refuses it",
			Entry:   e("app", "GET", app, "/api/v1/workspaces"),
			Request: clusterRequest{Cookies: map[string]string{"at": forged}},
			Expect:  clusterExpect{Account: account, Source: "cookie:at"}},
		{Name: "malformed-cookie", Entry: e("app", "GET", app, "/api/v1/workspaces"),
			Request: clusterRequest{Cookies: map[string]string{"at": "not-a-jwt"}},
			Expect:  clusterExpect{Account: none, Source: "cookie:at"}},
		{Name: "malformed-payload", Entry: e("app", "GET", app, "/api/v1/workspaces"),
			Request: clusterRequest{Cookies: map[string]string{"at": "eyJhbGciOiJIUzI1NiJ9.!!!.c2ln"}},
			Expect:  clusterExpect{Account: none, Source: "cookie:at"}},
		{Name: "sub-not-an-account", Note: "a dynamic client id is a JWT whose sub is not base62",
			Entry:   e("workspace-mcp", "POST", app, "/mcp/"+workspace),
			Request: clusterRequest{Headers: bearer(dynamicClient)},
			Expect:  clusterExpect{Account: none, Source: "header:Authorization"}},
		{Name: "malformed-first-source-no-fallthrough", Note: "the first source present decides, even when it names no account",
			Entry:   e("workspace-mcp", "POST", app, "/mcp/"+workspace),
			Request: clusterRequest{Query: map[string]string{"token": "not-a-jwt"}, Headers: bearer(wsToken)},
			Expect:  clusterExpect{Account: none, Source: "query:token"}},
		{Name: "malformed-query-pair-skipped", Note: "a pair with an invalid escape is skipped, as the instance skips it: the next token is the first value",
			Entry:   e("workspace-mcp", "POST", app, "/mcp/"+workspace),
			Request: clusterRequest{RawQuery: "token=%zz&token=" + wsToken},
			Expect:  clusterExpect{Account: account, Source: "query:token"}},
		{Name: "invalid-cookie-skipped", Note: "a cookie whose value holds a backslash is skipped, as the instance skips it: the next at is the first",
			Entry:   e("app", "GET", app, "/api/v1/events/stream"),
			Request: clusterRequest{Headers: map[string]string{"Cookie": `at=a\b; at=` + at}},
			Expect:  clusterExpect{Account: account, Source: "cookie:at"}},
		// no credential, unauthenticated routes
		{Name: "rest-no-credential", Entry: e("app", "GET", app, "/api/v1/workspaces"),
			Expect: clusterExpect{Account: none}},
		{Name: "refresh-cookie-only", Note: "the rt cookie is never read; a refresh may go to any instance",
			Entry:   e("app", "POST", app, "/api/v1/auth/refresh"),
			Request: clusterRequest{Cookies: map[string]string{"rt": rt}},
			Expect:  clusterExpect{Account: none}},
		{Name: "pub-stats", Entry: e("app", "GET", app, "/pub/stats"), Expect: clusterExpect{Account: none}},
		{Name: "storage", Entry: e("app", "GET", app, "/storage/attachments/x.png"), Expect: clusterExpect{Account: none}},
		{Name: "hook", Entry: e("app", "POST", app, "/api/v1/hooks/in/abc"), Expect: clusterExpect{Account: none}},
		{Name: "slack", Entry: e("app", "POST", app, "/slack/interactions"), Expect: clusterExpect{Account: none}},
		{Name: "workspace-oauth-token", Entry: e("app", "POST", app, "/mcp/"+workspace+"/oauth2/token"), Expect: clusterExpect{Account: none}},
		{Name: "supervisor-oauth-token", Note: "every path of mcp.<domain> is classified supervisor-mcp; its OAuth paths are stateless",
			Entry: e("supervisor-mcp", "POST", mcpHost, "/oauth2/token"), Expect: clusterExpect{Account: none}},
	}

	return clusterVectorFile{
		Protocol:    clusterProtocol,
		Description: "Golden account-extraction vectors for the agentrq cluster protocol. Each vector is a request at an entry; expect.account is the account key (the int64 id in decimal) a proxy must read from it, or null when it names none, and expect.source is where it was read. Tokens are real, minted by agentrq's token service with fixed test keys at the clock below, and are read, never verified.",
		Spec:        "docs/CLUSTER.md",
		Regenerate:  "cd backend && go test ./internal/service/auth -run ClusterVectors -update",
		Clock:       now.Format(time.RFC3339),
		Domain:      clusterDomain,
		Accounts: map[string]string{
			*accountKey(vectorAccount):      user,
			*accountKey(vectorOtherAccount): other,
		},
		Vectors: vectors,
	}
}

func second[T any](_ T, err error) error { return err }

// clusterEntryKind classifies a request as docs/CLUSTER.md does.
func clusterEntryKind(host, path string) string {
	host = strings.ToLower(host)
	if i := strings.IndexByte(host, ':'); i >= 0 {
		host = host[:i]
	}
	segs := strings.Split(strings.TrimPrefix(path, "/"), "/")
	switch {
	case host == "mcp."+clusterDomain:
		return "supervisor-mcp"
	case path == "/api/v1/daemon/connect":
		return "daemon"
	case len(segs) == 5 && segs[0] == "api" && segs[1] == "v1" && segs[2] == "sessions" && segs[3] != "" && segs[4] == "terminal":
		return "terminal"
	case path == "/api/v1/browser/connect":
		return "browser"
	case path == "/api/acp/v1":
		return "acp"
	case strings.HasSuffix(host, ".mcp."+clusterDomain) && path == "/":
		return "workspace-mcp"
	case len(segs) == 2 && segs[0] == "mcp" && segs[1] != "":
		return "workspace-mcp"
	case path == "/mcp":
		return "supervisor-mcp"
	}
	return "app"
}

// clusterSources is where each entry kind names its account, in order.
var clusterSources = map[string][]string{
	"daemon":         {"header:X-AgentRQ-User-Id"},
	"terminal":       {"query:ticket", "cookie:at"},
	"browser":        {"query:ticket"},
	"acp":            {"header:Authorization"},
	"workspace-mcp":  {"query:token", "header:Authorization"},
	"supervisor-mcp": {"query:token", "header:Authorization", "cookie:at"},
	"app":            {"cookie:at"},
}

// clusterHTTPRequest builds the request a vector describes, so the reference
// extractor parses its query and cookies with net/http, as the instance does.
func clusterHTTPRequest(rq clusterRequest) *http.Request {
	r := &http.Request{Header: http.Header{}, URL: &url.URL{RawQuery: rq.RawQuery}}
	if rq.RawQuery == "" {
		q := url.Values{}
		for k, v := range rq.Query {
			q.Set(k, v)
		}
		r.URL.RawQuery = q.Encode()
	}
	for k, v := range rq.Headers {
		r.Header.Set(k, v)
	}
	for k, v := range rq.Cookies {
		r.Header.Add("Cookie", k+"="+v)
	}
	return r
}

// extractClusterAccount is docs/CLUSTER.md's extraction: the first source
// present decides, and a credential that names no account names none.
func extractClusterAccount(kind string, rq clusterRequest) (*string, string) {
	r := clusterHTTPRequest(rq)
	for _, source := range clusterSources[kind] {
		where, name, _ := strings.Cut(source, ":")
		var value string
		switch where {
		case "header":
			value = r.Header.Get(name)
			if name == "Authorization" {
				tok, ok := strings.CutPrefix(value, "Bearer ")
				if !ok {
					continue
				}
				value = tok
			}
		case "query":
			value = r.URL.Query().Get(name)
		case "cookie":
			if c, err := r.Cookie(name); err == nil {
				value = c.Value
			}
		}
		if value == "" {
			continue
		}
		if name == "X-AgentRQ-User-Id" {
			return base62Account(value), source
		}
		return jwtSubjectAccount(value), source
	}
	return nil, ""
}

// jwtSubjectAccount reads a JWT's sub without verifying it.
func jwtSubjectAccount(tok string) *string {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var claims struct {
		Sub string `json:"sub"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return nil
	}
	return base62Account(claims.Sub)
}

// base62Account decodes monoflake's base62 (0-9, A-Z, a-z; 1 to 11 digits) to
// a positive int64 and writes it in decimal.
func base62Account(s string) *string {
	const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	if len(s) == 0 || len(s) > 11 {
		return nil
	}
	var id uint64
	for _, r := range s {
		d := strings.IndexRune(alphabet, r)
		if d < 0 {
			return nil
		}
		if id > (math.MaxInt64-uint64(d))/62 {
			return nil
		}
		id = id*62 + uint64(d)
	}
	if id == 0 {
		return nil
	}
	return accountKey(int64(id))
}

// The reference decoder agrees with monoflake, and refuses what it should.
func TestClusterBase62Account(t *testing.T) {
	for _, id := range []int64{1, 61, 62, vectorAccount, math.MaxInt64} {
		if got := deref(base62Account(monoflake.ID(id).String())); got != strconv.FormatInt(id, 10) {
			t.Errorf("%d: got %s", id, got)
		}
	}
	for _, s := range []string{"", "00000000000", "dynamic_client", "zzzzzzzzzzzz", "zzzzzzzzzzz", "-1"} {
		if got := base62Account(s); got != nil {
			t.Errorf("%q: got %s, want null", s, *got)
		}
	}
	if got := jwtSubjectAccount("a.e30.c"); got != nil {
		t.Errorf("a token with no sub named %s", *got)
	}
	tok, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{Subject: "1"}).SignedString([]byte("k"))
	if got := deref(jwtSubjectAccount(tok)); got != "1" {
		t.Errorf("sub 1: got %s", got)
	}
}

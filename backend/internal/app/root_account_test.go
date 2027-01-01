// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/gorilla/websocket"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

const (
	formerRoot = int64(482467435371298817)
	rootWS     = int64(482467435371298818)
	rootOther  = int64(482467435371298819)
	adaUser    = int64(482467435371398817)
	adaWS      = int64(482467435371398818)
	rootMach   = int64(482467435371298820)
	rootSess   = int64(482467435371298821)
)

// memoryBucket is an S3 bucket in memory.
type memoryBucket struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func (b *memoryBucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch data, ok := b.objects[r.URL.Path]; {
	case r.Method == http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		// The SDK may send it in one signed chunk.
		if strings.HasPrefix(r.Header.Get("X-Amz-Content-Sha256"), "STREAMING") {
			_, rest, _ := bytes.Cut(body, []byte("\r\n"))
			body, _, _ = bytes.Cut(rest, []byte("\r\n0"))
		}
		b.objects[r.URL.Path] = body
		w.Header().Set("ETag", `"e"`)
	case r.Method == http.MethodDelete:
		delete(b.objects, r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	case !ok:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `<Error><Code>NoSuchKey</Code></Error>`)
	default:
		_, _ = w.Write(data)
	}
}

// asRequest is one request to a's server.
func asRequest(a *App, method, url, body string, set func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://localhost"+url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if set != nil {
		set(req)
	}
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, req)
	return rec
}

func cookie(name, value string) func(*http.Request) {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: name, Value: value}) }
}

// fixtureHook is the hook runner's test hook, as an account uploads it.
var fixtureHook = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "hook")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "fixture.wasm")
	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", out, "github.com/agentrq/agentrq/backend/internal/service/hookrunner/testdata/fixture")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if b, err := cmd.CombinedOutput(); err != nil {
		return nil, errors.New(err.Error() + ": " + string(b))
	}
	return os.ReadFile(out)
})

// A server whose root has another id, with all it made while it had: after
// the upgrade root is account 1, every credential of the former id works
// unchanged, every file is readable, and another account is as it was.
func TestAnUpgradeMakesRootAccountOne(t *testing.T) {
	for name, configure := range map[string]func(*testing.T) func(*Config){
		"sqlite and disk": func(*testing.T) func(*Config) { return func(*Config) {} },
		"sqlite and S3": func(t *testing.T) func(*Config) {
			bucket := httptest.NewServer(&memoryBucket{objects: map[string][]byte{}})
			t.Cleanup(bucket.Close)
			for k, v := range map[string]string{
				"AGENTRQ_S3_ENDPOINT": bucket.URL, "AGENTRQ_S3_ACCESS_KEY": "ak", "AGENTRQ_S3_SECRET_ACCESS_KEY": "sk", "AGENTRQ_S3_BUCKET": "b",
				"AGENTRQ_SKILLS_STORAGE": "s3", "AGENTRQ_PANO_STORAGE": "s3", "AGENTRQ_HOOKS_STORAGE": "s3", "AGENTRQ_ARTIFACTS_STORAGE": "s3",
			} {
				t.Setenv(k, v)
			}
			return func(*Config) {}
		},
		"postgres and disk": func(t *testing.T) func(*Config) {
			dsn := freshPostgres(t)
			return func(cfg *Config) {
				svc, err := config.Overlay(cfg.ConfigSvc, map[string][]byte{"postgres": []byte(`{"enabled":true,"dsn":"` + dsn + `"}`)})
				if err != nil {
					t.Fatal(err)
				}
				cfg.ConfigSvc = svc
			}
		},
	} {
		t.Run(name, func(t *testing.T) { upgradeRoot(t, configure(t)) })
	}
}

func upgradeRoot(t *testing.T, configure func(*Config)) {
	t.Setenv("AGENTRQ_AUTH_ROOT_LOGIN_ENABLED", "true")
	t.Setenv("AGENTRQ_AUTH_ROOT_ACCESS_TOKEN", "let-root-in")
	t.Setenv("AGENTRQ_HOOKS_ALLOW_USER_HOOKS", "true")
	cfg := testConfig(t, configure, signingIn(t))
	if err := cfg.ConfigSvc.Populate("hooks", &cfg.Hooks); err != nil {
		t.Fatal(err)
	}
	start := func() *App {
		t.Helper()
		a, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	stop := func(a *App) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := a.Shutdown(ctx); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	b62 := func(id int64) string { return monoflake.ID(id).String() }
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"})
	must := func(token string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return token
	}

	// The server before: root under another address, so nothing moves it yet.
	a := start()
	repo := base.New(a.db)
	machineToken, machineHash, err := machine.NewMachineToken()
	if err != nil {
		t.Fatal(err)
	}
	conn := a.db.Conn(ctx)
	seedOldUsers(t, conn, model.User{ID: formerRoot, Email: "later-root@example.com", Name: "Root Administrator"},
		model.User{ID: adaUser, Email: "ada@example.com", Name: "Ada"})
	for _, row := range []any{
		&model.Workspace{ID: rootWS, UserID: formerRoot, Name: model.SupervisorWorkspaceName},
		&model.Workspace{ID: rootOther, UserID: formerRoot, Name: "Second"},
		&model.Workspace{ID: adaWS, UserID: adaUser, Name: "Hers"},
		&model.Machine{ID: rootMach, UserID: formerRoot, Name: "box", TokenHash: machineHash, Enabled: true},
		&model.Session{ID: rootSess, UserID: formerRoot, MachineID: rootMach, WorkspaceID: rootWS},
	} {
		if err := conn.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	agent := connectPinAgent(t, a, formerRoot, rootWS, "claude-code")
	ada := connectPinAgent(t, a, adaUser, adaWS, "claude-code")
	run := func(ag *pinAgent, tool, action string, payload map[string]any) string {
		ag.t.Helper()
		text, refused := ag.tool(tool, action, payload)
		if refused {
			ag.t.Fatalf("%s %s: %s", tool, action, text)
		}
		return text
	}
	taskID := strings.TrimPrefix(run(agent, "task", "create", map[string]any{"title": "Kept", "body": "b", "assignee": "human"}), "task created with id=")
	run(agent, "task", "reply", map[string]any{"taskId": taskID, "text": "a kept message"})
	run(agent, "memory", "save", map[string]any{"content": "a kept memory"})
	run(agent, "skills", "save", map[string]any{"uri": "skill://kept/SKILL.md", "content": "---\nname: kept\ndescription: A kept skill.\n---\nkept steps"})
	kept := base64.StdEncoding.EncodeToString([]byte("a kept file"))
	pano := func(ag *pinAgent) string {
		t.Helper()
		return run(ag, "pano", "save", map[string]any{"title": "Kept doc", "markdown": "[notes](notes.txt)", "files": []map[string]any{{"filename": "notes.txt", "mimeType": "text/plain", "data": kept}}})
	}
	links := regexp.MustCompile(`/storage/[^"\s)]+`)
	link := links.FindString(pano(agent))
	adaLink := links.FindString(pano(ada))
	if !strings.Contains(link, "u-"+b62(formerRoot)+"/") || !strings.Contains(adaLink, "u-"+b62(adaUser)+"/") {
		t.Fatalf("the docs' files are at %q and %q", link, adaLink)
	}
	session := must(tokens.CreateToken(b62(formerRoot), b62(formerRoot), "x@example.com", "Root", ""))
	api := func(a *App, token, method, path, body string) (int, string) {
		rec := asRequest(a, method, "/api/v1"+path, body, func(r *http.Request) {
			cookie("at", token)(r)
			if path == "/hooks" {
				r.Header.Set("Content-Type", "application/wasm")
				r.Header.Set("Content-Encoding", "gzip")
			}
		})
		return rec.Code, rec.Body.String()
	}
	// A hook of its own, which a request from outside runs.
	wasm, err := fixtureHook()
	if err != nil {
		t.Fatal(err)
	}
	made := map[string]any{}
	created := func(path, body string) string {
		t.Helper()
		clear(made)
		code, res := api(a, session, http.MethodPost, path, body)
		if err := json.Unmarshal([]byte(res), &made); code >= 300 || err != nil {
			t.Fatalf("POST %s = %d %s", path, code, res)
		}
		if event, ok := made["event"].(map[string]any); ok {
			made = event
		}
		return made["id"].(string)
	}
	eventID := created("/events", `{"name":"ci_failed"}`)
	var zipped bytes.Buffer
	z := gzip.NewWriter(&zipped)
	if _, err := z.Write(wasm); err != nil || z.Close() != nil {
		t.Fatal("zip the hook", err)
	}
	hookID := created("/hooks", zipped.String())
	registration := created("/hooks/registrations", `{"name":"ci","enabled":true,"hookId":"`+hookID+`","inputs":{"secret":"s","mode":"echo"},"routes":{"ci.failed":"`+eventID+`"}}`)
	_, hookPath, _ := strings.Cut(made["urlWithToken"].(string), "/api/v1")
	delivered := func(a *App, want int) {
		t.Helper()
		if rec := asRequest(a, http.MethodPost, "/api/v1"+hookPath, `{}`, nil); rec.Code >= 300 {
			t.Fatalf("POST the hook = %d %s", rec.Code, rec.Body)
		}
		var res string
		for range 200 {
			if _, res = api(a, session, http.MethodGet, "/hooks/registrations/"+registration+"/deliveries", ""); strings.Count(res, `"status":"published"`) == want {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("deliveries: %s, want %d published", res, want)
	}
	delivered(a, 1)
	stop(a)
	db, err := openDatabase(cfg.ConfigSvc)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Conn(ctx).Model(&model.User{}).Where("id = ?", formerRoot).UpdateColumn("email", rootaccount.Email).Error; err != nil {
		t.Fatal(err)
	}
	db.Close(ctx)

	// The upgrade.
	a = start()
	defer func() { stop(a) }()
	repo = base.New(a.db)
	resets, err := repo.ListAccountIDResets(ctx, time.Time{})
	if err != nil || len(resets) != 1 || resets[0].OldID != formerRoot || resets[0].NewID != 1 {
		t.Fatalf("on record: %+v, %v", resets, err)
	}
	if _, err := repo.SystemGetUser(ctx, formerRoot); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("the former id is still an account's: %v", err)
	}

	srv := httptest.NewServer(a.server.(http.Handler))
	defer srv.Close()
	// As a client does after any restart: it reopens its push stream, which
	// brings its session back.
	reopen := func(t *testing.T, ag *pinAgent) {
		t.Helper()
		ag.t, ag.handler = t, a.server.(http.Handler)
		ctx, cancel := context.WithCancel(ctx)
		t.Cleanup(cancel)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+ag.path, nil)
		req.Header = http.Header{"Accept": {"text/event-stream"}, "Authorization": {"Bearer " + ag.token}, "Mcp-Session-Id": {ag.session}, "Mcp-Protocol-Version": {"2025-06-18"}}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		if res.StatusCode != http.StatusOK {
			t.Fatalf("reopening the session answered %d", res.StatusCode)
		}
	}
	t.Run("the agent's token and its open session", func(t *testing.T) {
		reopen(t, agent)
		if text := run(agent, "task", "get", map[string]any{"taskId": taskID, "includeConversation": true}); !strings.Contains(text, "a kept message") {
			t.Errorf("the task: %s", text)
		}
		if text := run(agent, "memory", "load", nil); !strings.Contains(text, "a kept memory") {
			t.Errorf("the memory: %s", text)
		}
		if text := run(agent, "skills", "load", map[string]any{"uri": "skill://kept/SKILL.md"}); !strings.Contains(text, "kept steps") {
			t.Errorf("the skill: %s", text)
		}
		if text := pano(agent); !strings.Contains(text, "/u-"+b62(1)+"/") {
			t.Errorf("a new doc's file is not under the new id: %s", text)
		}
	})
	t.Run("files at their public links", func(t *testing.T) {
		for _, l := range []string{link, adaLink} {
			rec := asRequest(a, http.MethodGet, l, "", nil)
			body := rec.Body.String()
			if to := rec.Header().Get("Location"); rec.Code == http.StatusFound {
				res, err := http.Get(to)
				if err != nil {
					t.Fatal(err)
				}
				b, _ := io.ReadAll(res.Body)
				res.Body.Close()
				rec.Code, body = res.StatusCode, string(b)
			}
			if rec.Code != http.StatusOK || body != "a kept file" {
				t.Errorf("GET %s = %d %q", l, rec.Code, body)
			}
		}
	})
	t.Run("its hook", func(t *testing.T) { delivered(a, 2) })
	t.Run("a session and its refresh", func(t *testing.T) {
		if code, body := api(a, session, http.MethodGet, "/auth/user", ""); code != http.StatusOK || !strings.Contains(body, `"`+b62(1)+`"`) {
			t.Errorf("GET /auth/user = %d %s", code, body)
		}
		rec := asRequest(a, http.MethodPost, "/api/v1/auth/refresh", "", cookie("rt", must(tokens.CreateRefreshToken(b62(formerRoot)))))
		if rec.Code != http.StatusOK || len(rec.Result().Cookies()) < 2 {
			t.Fatalf("refresh = %d %s", rec.Code, rec.Body)
		}
		for _, c := range rec.Result().Cookies() {
			if c.Name != "at" || c.Value == "" {
				continue
			}
			if claims, err := tokens.ValidateSessionToken(c.Value); err != nil || claims.Subject != b62(1) {
				t.Errorf("the refreshed session is %+v's, %v", claims, err)
			}
		}
	})
	t.Run("the supervisor's tokens", func(t *testing.T) {
		for kind, token := range map[string]string{
			"access": must(tokens.CreateSupervisorToken(b62(formerRoot), "", auth.SupervisorResource, "access")),
			"launch": must(tokens.CreateSupervisorLaunchToken(b62(formerRoot), "", b62(rootWS), 0)),
		} {
			sup := &pinAgent{t: t, handler: a.server.(http.Handler), path: "/mcp", token: token}
			sup.call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": kind, "version": "1"}})
			if text := run(sup, "workspace", "list", nil); !strings.Contains(text, b62(rootOther)) || strings.Contains(text, b62(adaWS)) {
				t.Errorf("%s lists %s", kind, text)
			}
		}
	})
	t.Run("an MCP client's refresh token", func(t *testing.T) {
		for path, token := range map[string]string{
			"/mcp/workspace": must(tokens.CreateMCPToken(b62(formerRoot), "", b62(rootWS), "refresh")),
			"/mcp":           must(tokens.CreateSupervisorToken(b62(formerRoot), "", auth.SupervisorResource, "refresh")),
		} {
			rec := asRequest(a, http.MethodPost, path+"/oauth2/token", "grant_type=refresh_token&refresh_token="+token, func(r *http.Request) {
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			})
			var res struct {
				AccessToken string `json:"access_token"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || rec.Code != http.StatusOK {
				t.Errorf("%s refresh = %d %s", path, rec.Code, rec.Body)
				continue
			}
			if claims, err := tokens.ValidateToken(res.AccessToken); err != nil || claims.Subject != b62(1) {
				t.Errorf("%s refreshed to %+v, %v", path, claims, err)
			}
		}
	})
	t.Run("the machine, and its terminal", func(t *testing.T) {
		dial := func(path string, header http.Header) int {
			ws, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+path, header)
			if err == nil {
				// Open until the end: a terminal needs its machine there.
				t.Cleanup(func() { ws.Close() })
				if strings.HasSuffix(path, "/daemon/connect") {
					registered(t, ws)
				}
			}
			if res == nil {
				t.Fatal(err)
			}
			return res.StatusCode
		}
		as := func(user int64) http.Header {
			return http.Header{"Authorization": {"Bearer " + machineToken}, "X-Agentrq-Machine-Id": {b62(rootMach)}, "X-Agentrq-User-Id": {b62(user)}}
		}
		for user, want := range map[int64]int{formerRoot: http.StatusSwitchingProtocols, 1: http.StatusSwitchingProtocols, adaUser: http.StatusForbidden} {
			if got := dial("/api/v1/daemon/connect", as(user)); got != want {
				t.Errorf("agentrqd enrolled by %d is answered %d, want %d", user, got, want)
			}
		}
		for user, opens := range map[int64]bool{formerRoot: true, adaUser: false} {
			ticket := must(tokens.CreateTerminalTicket(b62(user), b62(user), strconv.FormatInt(rootSess, 10)))
			if got := dial("/api/v1/sessions/"+b62(rootSess)+"/terminal?ticket="+ticket, nil); (got == http.StatusSwitchingProtocols) != opens {
				t.Errorf("a terminal ticket of %d is answered %d", user, got)
			}
		}
		if got := dial("/api/v1/browser/connect?browser=b1&ticket="+must(tokens.CreateBrowserTicket(b62(formerRoot), b62(formerRoot))), nil); got != http.StatusSwitchingProtocols {
			t.Errorf("the browser's ticket is answered %d", got)
		}
	})
	// agentrqd deletes a profile's custom agents and agent keys when it is
	// told another account id than the one it saved: root's machines are told
	// the former one, before the move and after it, and connect with it.
	t.Run("a machine enrolled again is told the same account", func(t *testing.T) {
		for user, want := range map[int64]string{formerRoot: b62(formerRoot), adaUser: b62(adaUser)} {
			_, body := api(a, must(tokens.CreateToken(b62(user), b62(user), "x@example.com", "X", "")), http.MethodPost, "/machines/codes", "{}")
			var code struct{ Code string }
			if err := json.Unmarshal([]byte(body), &code); err != nil || code.Code == "" {
				t.Fatalf("no code: %s", body)
			}
			rec := asRequest(a, http.MethodPost, "/api/v1/machines/enroll", `{"code":"`+code.Code+`","name":"box"}`, nil)
			var enrolled struct{ MachineID, UserID, MachineToken string }
			if err := json.Unmarshal(rec.Body.Bytes(), &enrolled); err != nil || enrolled.UserID != want {
				t.Fatalf("enrol = %d %s, want account %s", rec.Code, rec.Body, want)
			}
			ws, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/daemon/connect", http.Header{
				"Authorization": {"Bearer " + enrolled.MachineToken}, "X-Agentrq-Machine-Id": {enrolled.MachineID}, "X-Agentrq-User-Id": {enrolled.UserID}})
			if err != nil {
				t.Fatalf("it does not connect: %v, %+v", err, res)
			}
			ws.Close()
		}
	})
	t.Run("root signs in, and exports it all", func(t *testing.T) {
		rec := asRequest(a, http.MethodPost, "/api/v1/auth/root/login", `{"rootToken":"let-root-in"}`, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("root sign-in = %d %s", rec.Code, rec.Body)
		}
		var at string
		for _, c := range rec.Result().Cookies() {
			if c.Name == "at" && c.Value != "" {
				at = c.Value
			}
		}
		if claims, err := tokens.ValidateSessionToken(at); err != nil || claims.Subject != b62(1) {
			t.Fatalf("root's session is %+v's, %v", claims, err)
		}
		if _, body := api(a, at, http.MethodGet, "/workspaces", ""); !strings.Contains(body, b62(rootWS)) || !strings.Contains(body, b62(rootOther)) || strings.Contains(body, b62(adaWS)) {
			t.Errorf("root's workspaces: %s", body)
		}
		code, body := api(a, at, http.MethodGet, "/account/export", "")
		z, err := gzip.NewReader(strings.NewReader(body))
		if code != http.StatusOK || err != nil {
			t.Fatalf("export = %d, %v", code, err)
		}
		out, _ := io.ReadAll(z)
		for _, want := range []string{"a kept message", "a kept memory", "Kept doc", "Second", rootaccount.Email} {
			if !bytes.Contains(out, []byte(want)) {
				t.Errorf("the export has no %q", want)
			}
		}
	})
	t.Run("nobody else becomes root", func(t *testing.T) {
		if code, body := api(a, must(tokens.CreateToken(b62(formerRoot+1), b62(formerRoot+1), "x@example.com", "X", "")), http.MethodGet, "/workspaces", ""); strings.Contains(body, b62(rootWS)) {
			t.Errorf("an id near root's former one reads %d %s", code, body)
		}
		forged := auth.NewTokenService(auth.TokenConfig{APISecret: "another", MCPSecret: "another"})
		if code, body := api(a, must(forged.CreateToken(b62(formerRoot), b62(formerRoot), "x@example.com", "X", "")), http.MethodGet, "/workspaces", ""); code != http.StatusUnauthorized {
			t.Errorf("a forged token reads %d %s", code, body)
		}
		reopen(t, ada)
		if text, refused := ada.tool("task", "get", map[string]any{"taskId": taskID}); !refused {
			t.Errorf("another account reads root's task: %s", text)
		}
		if _, body := api(a, must(tokens.CreateToken(b62(adaUser), b62(adaUser), "ada@example.com", "Ada", "")), http.MethodGet, "/pano", ""); strings.Count(body, "Kept doc") != 1 {
			t.Errorf("another account's docs: %s", body)
		}
	})
	if t.Failed() {
		return
	}
	stop(a)
	a = start()
	if again, err := base.New(a.db).ListAccountIDResets(ctx, time.Time{}); err != nil || !slices.EqualFunc(again, resets, func(x, y model.AccountIDReset) bool { return x.OldID == y.OldID && x.ResetAt.Equal(y.ResetAt) }) {
		t.Errorf("after another start: %+v, %v", again, err)
	}
}

// Root signs in to a new server as account 1, with its supervisor workspace;
// the next person's id is generated.
func TestANewServersRootIsAccountOne(t *testing.T) {
	t.Setenv("AGENTRQ_AUTH_ROOT_LOGIN_ENABLED", "true")
	t.Setenv("AGENTRQ_AUTH_ROOT_ACCESS_TOKEN", "let-root-in")
	a := newTestApp(t, keepingAccounts(t))
	for range 2 {
		if rec := asRequest(a, http.MethodPost, "/api/v1/auth/root/login", `{"rootToken":"let-root-in"}`, nil); rec.Code != http.StatusOK {
			t.Fatalf("root sign-in = %d %s", rec.Code, rec.Body)
		}
	}
	conn := a.db.Conn(context.Background())
	var roots []model.RootAccount
	var workspaces []model.Workspace
	others, err := testAccounts().Count(conn)
	if err = errors.Join(err, conn.Find(&roots).Error, conn.Find(&workspaces).Error); err != nil {
		t.Fatal(err)
	}
	if len(roots) != 1 || roots[0].ID != rootaccount.ID || others != 0 {
		t.Errorf("accounts: root %+v and %d others", roots, others)
	}
	if len(workspaces) != 1 || workspaces[0].Name != model.SupervisorWorkspaceName || workspaces[0].UserID != rootaccount.ID {
		t.Errorf("workspaces: %+v", workspaces)
	}
	if code, body := signedIn(t, a, rootaccount.ID, http.MethodDelete, "/api/v1/account", map[string]any{"confirmation": "delete my account"}); code < 400 || !strings.Contains(body, "root account") {
		t.Errorf("root deleted its account: %d %s", code, body)
	}

	// It has no former id, so nothing names a cache for it, and its machine
	// is told account 1.
	if resets, err := base.New(a.db).ListAccountIDResets(context.Background(), time.Time{}); err != nil || len(resets) != 0 {
		t.Errorf("on record: %+v, %v", resets, err)
	}
	if _, body := signedIn(t, a, rootaccount.ID, http.MethodGet, "/api/v1/auth/user", nil); !strings.Contains(body, `"cacheKey":""`) {
		t.Errorf("root is %s", body)
	}
	_, body := signedIn(t, a, rootaccount.ID, http.MethodPost, "/api/v1/machines/codes", map[string]any{})
	var code struct{ Code string }
	if err := json.Unmarshal([]byte(body), &code); err != nil || code.Code == "" {
		t.Fatalf("no code: %s", body)
	}
	rec := asRequest(a, http.MethodPost, "/api/v1/machines/enroll", `{"code":"`+code.Code+`","name":"box"}`, nil)
	if want := `"userId":"` + monoflake.ID(rootaccount.ID).String() + `"`; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("enrol = %d %s, want %s", rec.Code, rec.Body, want)
	}
}

// Two instances starting together on a database whose root has another id
// move it once, its hooks run once, and a start refused by a taken id says
// why.
func TestInstancesStartingTogetherMoveRootOnce(t *testing.T) {
	var ran atomic.Int32
	withAddOns(t, addon.AddOn{Name: "probe", Block: "probe", Defaults: []byte("enabled: false\n"), License: "L", LicenseURL: "https://example.com", LicenseEmail: "l@example.com", LicenseSubject: "L", Build: (&probe{}).addOn().Build, Hooks: addon.Hooks{AccountIDReset: func(_ *gorm.DB, oldID, newID int64) error {
		if oldID == formerRoot && newID == rootaccount.ID {
			ran.Add(1)
		}
		return nil
	}}})
	dsn := freshPostgres(t)
	cfg := testConfig(t)
	svc, err := config.Overlay(cfg.ConfigSvc, map[string][]byte{"postgres": []byte(`{"enabled":true,"dsn":"` + dsn + `"}`)})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	db, err := openMigratedDatabase(svc)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	seedOldUsers(t, db.Conn(ctx), model.User{ID: formerRoot, Email: rootaccount.Email})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			db, err := openMigratedDatabase(svc)
			if err != nil {
				t.Error(err)
				return
			}
			db.Close(ctx)
		})
	}
	wg.Wait()
	resets, err := base.New(db).ListAccountIDResets(ctx, time.Time{})
	if err != nil || len(resets) != 1 || ran.Load() != 1 {
		t.Errorf("%d hook runs, on record %+v, %v", ran.Load(), resets, err)
	}

	if err := db.Conn(ctx).Model(&model.User{}).Where("id = 1").UpdateColumn("email", "ada@example.com").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := openMigratedDatabase(svc); !errors.Is(err, base.ErrRootIDTaken) || !strings.Contains(err.Error(), "account id 1 is the root account's") {
		t.Errorf("a taken id: %v", err)
	}
}

// A start that cannot read which ids were reset stops: it would refuse
// root's tokens. So does one that cannot drop the plain hook token, before
// it moves root.
func TestAStartThatCannotReadTheResetsStops(t *testing.T) {
	cfg := testConfig(t)
	db, err := openMigratedDatabase(cfg.ConfigSvc)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(context.Background())
	if err := db.Conn(context.Background()).Migrator().DropTable(&model.AccountIDReset{}); err != nil {
		t.Fatal(err)
	}
	cfg.DB = db
	if _, err := New(cfg); err == nil || !strings.HasPrefix(err.Error(), "account ids: ") {
		t.Errorf("err = %v", err)
	}
}

func TestAHookTokenThatCannotBeDroppedStopsTheMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "a.db")), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(migratedModels()...); err != nil {
		t.Fatal(err)
	}
	seedOldUsers(t, db, model.User{ID: formerRoot, Email: rootaccount.Email})
	if err := db.Exec("ALTER TABLE hook_registrations ADD COLUMN token char(8)").Error; err != nil {
		t.Fatal(err)
	}
	stuck := errors.New("the disk is full")
	if err := db.Callback().Raw().Before("gorm:raw").Register("test:stuck", func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), "hook_registrations__temp") {
			_ = tx.AddError(stuck)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := migrateSchema(db); !errors.Is(err, stuck) {
		t.Errorf("err = %v", err)
	}
	var n int64
	if db.Model(&model.User{}).Where("id = ?", formerRoot).Count(&n); n != 1 {
		t.Error("root was moved by a migration that failed")
	}
}

type ownedItem struct {
	ID         int64 `gorm:"primaryKey"`
	LeadUserID int64
}

func (ownedItem) TableName() string { return "addon_owned_items" }

// An add-on whose tables name accounts and that has no hook is named in the
// log; one whose tables name none, or that has the hook, is not.
func TestAnAddOnThatWouldMissARootMoveIsLogged(t *testing.T) {
	out := captureLog(t)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "a.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	ran := false
	for _, h := range migrationHooks([]addon.AddOn{
		{Name: "missing", Models: []any{&probeItem{}, &ownedItem{}}},
		{Name: "plain", Models: []any{&probeItem{}}},
		{Name: "ready", Models: []any{&ownedItem{}}, Hooks: addon.Hooks{AccountIDReset: func(*gorm.DB, int64, int64) error { ran = true; return nil }}},
	}) {
		if err := h.AccountIDReset(db, formerRoot, rootaccount.ID); err != nil {
			t.Fatal(err)
		}
	}
	// Jobs that earlier tests left running write to the same log.
	var named []string
	for line := range strings.Lines(out.String()) {
		if strings.Contains(line, "has no AccountIDReset hook") {
			named = append(named, line)
		}
	}
	if !ran || len(named) != 1 || !strings.Contains(named[0], `"addon":"missing"`) {
		t.Errorf("hook ran %v, named %q in %s", ran, named, out)
	}
}

// registered waits for the server to have registered an agentrqd's socket,
// which the dial returns before: a pong comes only afterwards.
func registered(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	pong := make(chan struct{}, 1)
	ws.SetPongHandler(func(string) error { pong <- struct{}{}; return nil })
	go func() {
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	}()
	if err := ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-pong:
	case <-time.After(30 * time.Second):
		t.Fatal("the server never registered the machine")
	}
}

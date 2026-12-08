// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hookcatalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/hookrunner"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

var errBoom = errors.New("boom")

// The module the fake runner reads is its manifest, as JSON, so a test
// writes the release it wants as the manifest it should declare.
type runner struct{}

func (runner) Inspect(_ context.Context, wasm []byte) (hookrunner.Manifest, [32]byte, error) {
	switch string(wasm) {
	case "invalid":
		return hookrunner.Manifest{}, [32]byte{}, &hookrunner.InvalidModuleError{}
	case "boom":
		return hookrunner.Manifest{}, [32]byte{}, errBoom
	}
	var m hookrunner.Manifest
	err := json.Unmarshal(wasm, &m)
	return m, sha256.Sum256(wasm), err
}

// hooks records what the catalog asked of the hook controller.
type hooks struct {
	userHooks       bool
	available, ours []entity.Hook
	listErr, putErr error
	calls           []string
}

func (h *hooks) AllowsUserHooks() bool { return h.userHooks }
func (h *hooks) ListAvailable(context.Context, int64) ([]entity.Hook, error) {
	return h.available, h.listErr
}
func (h *hooks) ListBuiltIns(context.Context) ([]entity.Hook, error) { return h.ours, h.listErr }
func (h *hooks) put(call string, id int64) (entity.Hook, error) {
	h.calls = append(h.calls, call)
	return entity.Hook{ID: id, Name: "pagerduty"}, h.putErr
}
func (h *hooks) CreateOwn(_ context.Context, userID int64, _ []byte) (entity.Hook, error) {
	return h.put(fmt.Sprintf("CreateOwn %d", userID), 50)
}
func (h *hooks) UpgradeOwn(_ context.Context, userID, id int64, _ []byte) (entity.Hook, error) {
	return h.put(fmt.Sprintf("UpgradeOwn %d %d", userID, id), id)
}
func (h *hooks) CreateBuiltIn(context.Context, []byte) (entity.Hook, error) {
	return h.put("CreateBuiltIn", 60)
}
func (h *hooks) UpgradeBuiltIn(_ context.Context, id int64, _ []byte) (entity.Hook, error) {
	return h.put(fmt.Sprintf("UpgradeBuiltIn %d", id), id)
}

type publisher struct{ events []entity.CRUDEvent }

func (p *publisher) Publish(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
	p.events = append(p.events, req.Event.(entity.CRUDEvent))
	return &pubsub.PublishResponse{}, nil
}

const pagerduty = `{
  "abiVersion": 1, "name": "pagerduty", "version": "1.0.0", "description": "Incidents.",
  "group": "software", "category": "developer-tools", "icon": "icon.svg",
  "inputs": [
    {"name": "secret", "label": "Secret", "type": "string", "secret": true, "fromProvider": true, "required": true},
    {"name": "services", "label": "Services", "placeholder": "PF9KMXH", "type": "array", "items": "string"}
  ],
  "events": [{"name": "incident.triggered", "description": "Triggered"}, {"name": "incident.resolved"}],
  "setup": {"vendor": "PagerDuty", "docs": "https://support.example.com/webhooks", "steps": [
    {"text": "Paste the URL.", "copy": "{{url}}"},
    {"text": "Tick these.", "events": ["incident.triggered"]},
    {"text": "Paste the secret.", "input": "secret"},
    {"text": "Body.", "template": "{}", "language": "json"}
  ]}
}`

// catalog is a catalog served over HTTP: files by path, each changeable.
type catalog struct {
	mu    sync.Mutex
	files map[string]string
	reads map[string]int
	srv   *httptest.Server
}

func newCatalog(t *testing.T) *catalog {
	c := &catalog{reads: map[string]int{}, files: map[string]string{
		"/o/r/main/mesher-hooks.json": `{"manifestVersion": 1, "hooks": [
			{"manifest": "hooks/pagerduty/hook.json"}, {"manifest": "hooks/gone/hook.json"},
			{"manifest": "hooks/pagerduty/hook.json"}, {"manifest": "hooks/plain/hook.json"}]}`,
		"/o/r/main/hooks/pagerduty/hook.json": pagerduty,
		"/o/r/main/hooks/pagerduty/icon.svg":  "<svg/>",
		"/o/r/main/hooks/plain/hook.json":     `{"name": "plain", "version": "2.0.0", "icon": "icon.gif", "inputs": [], "events": []}`,
	}}
	c.setRelease("pagerduty", "1.0.0", manifestOf(t, pagerduty))
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.reads[r.URL.Path]++
		body, ok := c.files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(c.srv.Close)
	return c
}

// manifestOf is the module a hook.json's release would be: its manifest.
func manifestOf(t *testing.T, hookJSON string) string {
	t.Helper()
	var m hookrunner.Manifest
	if err := json.Unmarshal([]byte(hookJSON), &m); err != nil {
		t.Fatal(err)
	}
	m.Icon = "data:image/svg+xml;base64,AA=="
	b, _ := json.Marshal(m)
	return string(b)
}

func (c *catalog) set(path, body string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if body == "" {
		delete(c.files, path)
		return
	}
	c.files[path] = body
}

func (c *catalog) setRelease(name, version, module string) {
	sum := sha256.Sum256([]byte(module))
	base := "/releases/" + name + "-v" + version + "/" + name + ".wasm"
	c.set(base, module)
	c.set(base+".sha256", hex.EncodeToString(sum[:])+"  "+name+".wasm\n")
}

func (c *catalog) read(path string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads[path]
}

type fixture struct {
	cat   *catalog
	hooks *hooks
	pub   *publisher
	c     *controller
	now   *time.Time
}

func setup(t *testing.T) fixture {
	t.Helper()
	cat := newCatalog(t)
	h := &hooks{userHooks: true}
	pub := &publisher{}
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	c := New(Params{URL: cat.srv.URL + "/o/r/main/mesher-hooks.json", ReleaseURL: cat.srv.URL + "/releases/",
		Hooks: h, Runner: runner{}, PubSub: pub, Now: func() time.Time { return now }})
	return fixture{cat: cat, hooks: h, pub: pub, c: c.(*controller), now: &now}
}

func TestNewReadsTheSettings(t *testing.T) {
	cc := New(Params{URL: "https://raw.githubusercontent.com/agentrq/mesher-hooks/main/mesher-hooks.json"}).(*controller)
	if cc.index == nil || cc.releases != "https://github.com/agentrq/mesher-hooks/releases/download" || *cc.repo != (githubRepo{"agentrq", "mesher-hooks", "main"}) {
		t.Errorf("index %v, releases %q, repo %+v", cc.index, cc.releases, cc.repo)
	}
	if cc.client == nil || cc.now == nil {
		t.Error("no client or clock")
	}
	cc = New(Params{URL: "https://hooks.example.com/index.json", ReleaseURL: "https://dl.example.com/r/"}).(*controller)
	if cc.index == nil || cc.releases != "https://dl.example.com/r" || cc.repo != nil {
		t.Fatalf("own host = %+v", cc)
	}
	// Settings refuses these; New leaves the catalog off all the same.
	for _, p := range []Params{
		{},
		{URL: "ftp://hooks.example.com/index.json"},
		{URL: "/index.json"},
		{URL: "https://hooks.example.com/index.json", ReleaseURL: "dl.example.com"},
		{URL: "https://raw.githubusercontent.com/short.json"},
		{URL: "%zz"},
	} {
		if New(p).(*controller).index != nil {
			t.Errorf("New(%+v) turned the catalog on", p)
		}
	}
}

func TestTheCatalogListsEachHookOnce(t *testing.T) {
	f := setup(t)
	f.hooks.available = []entity.Hook{{ID: 7, Name: "pagerduty", Version: "0.9.0", BuiltIn: true}, {ID: 8, Name: "pagerduty", Version: "0.9.1"}}
	got, err := f.c.List(context.Background(), 42)
	if err != nil || !got.Enabled || !got.Reachable || len(got.Entries) != 2 {
		t.Fatalf("List = %+v, %v", got, err)
	}
	pd := got.Entries[0]
	base := f.cat.srv.URL
	if pd.Name != "pagerduty" || pd.Version != "1.0.0" || pd.Description != "Incidents." || pd.Group != "software" ||
		pd.Category != "developer-tools" || pd.Icon != "data:image/svg+xml;base64,PHN2Zy8+" || pd.ReleaseTag != "pagerduty-v1.0.0" ||
		pd.ReleaseURL != base+"/releases/pagerduty-v1.0.0/pagerduty.wasm" || pd.DocsURL != "" {
		t.Errorf("entry = %+v", pd)
	}
	if len(pd.Inputs) != 2 || pd.Inputs[0] != (entity.HookInput{Name: "secret", Label: "Secret", Type: "string", Secret: true, FromProvider: true, Required: true}) ||
		pd.Inputs[1].Placeholder != "PF9KMXH" || pd.Inputs[1].Items != "string" {
		t.Errorf("inputs = %+v", pd.Inputs)
	}
	if len(pd.Events) != 2 || pd.Events[0] != (entity.HookEvent{Name: "incident.triggered", Description: "Triggered"}) {
		t.Errorf("events = %+v", pd.Events)
	}
	if pd.Setup == nil || pd.Setup.Vendor != "PagerDuty" || pd.Setup.Docs != "https://support.example.com/webhooks" || len(pd.Setup.Steps) != 4 ||
		pd.Setup.Steps[0].Copy != "{{url}}" || pd.Setup.Steps[1].Events[0] != "incident.triggered" || pd.Setup.Steps[2].Input != "secret" ||
		pd.Setup.Steps[3].Template != "{}" || pd.Setup.Steps[3].Language != "json" {
		t.Errorf("setup = %+v", pd.Setup)
	}
	// The account's own hook of the name, not the built-in.
	if pd.Installed == nil || *pd.Installed != (entity.HookInstalled{HookID: 8, Version: "0.9.1"}) {
		t.Errorf("installed = %+v", pd.Installed)
	}
	if plain := got.Entries[1]; plain.Name != "plain" || plain.Icon != "" || plain.Setup != nil || plain.Installed != nil {
		t.Errorf("plain = %+v", plain)
	}

	f.hooks.ours = []entity.Hook{{ID: 7, Name: "pagerduty", Version: "0.9.0", BuiltIn: true}}
	got, err = f.c.ListBuiltIns(context.Background())
	if err != nil || *got.Entries[0].Installed != (entity.HookInstalled{HookID: 7, Version: "0.9.0", BuiltIn: true}) {
		t.Fatalf("ListBuiltIns = %+v, %v", got, err)
	}
}

func TestTheCatalogIsReadOnceAnHour(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	index := "/o/r/main/mesher-hooks.json"
	for range 3 {
		if _, err := f.c.List(ctx, 42); err != nil {
			t.Fatal(err)
		}
	}
	if n := f.cat.read(index); n != 1 {
		t.Fatalf("index read %d times in the hour, want 1", n)
	}
	*f.now = f.now.Add(time.Hour)
	f.cat.set(index, "")
	got, err := f.c.List(ctx, 42)
	if err != nil || !got.Enabled || got.Reachable || len(got.Entries) != 0 {
		t.Fatalf("an unreachable catalog = %+v, %v", got, err)
	}
	f.cat.set(index, `{"manifestVersion": 1, "hooks": [{"manifest": "hooks/plain/hook.json"}]}`)
	if got, _ := f.c.List(ctx, 42); !got.Reachable || len(got.Entries) != 1 {
		t.Fatalf("the read after a failed one = %+v", got)
	}
}

func TestACatalogTurnedOffListsNothing(t *testing.T) {
	c := New(Params{Hooks: &hooks{}})
	got, err := c.List(context.Background(), 42)
	if err != nil || got.Enabled || got.Reachable || got.Entries == nil || len(got.Entries) != 0 {
		t.Fatalf("List = %+v, %v", got, err)
	}
	if _, err := c.InstallBuiltIn(context.Background(), "pagerduty"); !errors.Is(err, entity.ErrNotFound) {
		t.Fatalf("InstallBuiltIn = %v", err)
	}
}

func TestListFailsWhenTheHooksCannotBeRead(t *testing.T) {
	f := setup(t)
	f.hooks.listErr = errBoom
	if _, err := f.c.List(context.Background(), 42); err != errBoom {
		t.Fatalf("List = %v", err)
	}
}

func TestAnIndexThatCannotBeRead(t *testing.T) {
	for name, body := range map[string]string{
		"not JSON":      `{`,
		"other version": `{"manifestVersion": 2, "hooks": []}`,
		"missing":       "",
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.cat.set("/o/r/main/mesher-hooks.json", body)
			if _, err := f.c.load(context.Background()); err == nil {
				t.Fatal("read")
			}
		})
	}
}

func TestTheIndexIsCut(t *testing.T) {
	f := setup(t)
	var b strings.Builder
	b.WriteString(`{"manifestVersion": 1, "hooks": [`)
	for i := range maxEntries + 5 {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"manifest": "hooks/h%d/hook.json"}`, i)
		f.cat.set(fmt.Sprintf("/o/r/main/hooks/h%d/hook.json", i), fmt.Sprintf(`{"name": "h%d", "version": "1"}`, i))
	}
	b.WriteString("]}")
	f.cat.set("/o/r/main/mesher-hooks.json", b.String())
	got, err := f.c.load(context.Background())
	if err != nil || len(got) != maxEntries {
		t.Fatalf("read %d, %v; want %d", len(got), err, maxEntries)
	}
}

func TestAHookThatCannotBeReadIsLeftOut(t *testing.T) {
	for name, set := range map[string]func(*catalog){
		"outside the catalog": func(c *catalog) {
			c.set("/o/r/main/mesher-hooks.json", `{"manifestVersion": 1, "hooks": [{"manifest": "../other/hook.json"}]}`)
		},
		"another site": func(c *catalog) {
			c.set("/o/r/main/mesher-hooks.json", `{"manifestVersion": 1, "hooks": [{"manifest": "https://example.com/hook.json"}]}`)
		},
		"not JSON": func(c *catalog) { c.set("/o/r/main/hooks/pagerduty/hook.json", "{") },
		"no release name": func(c *catalog) {
			c.set("/o/r/main/hooks/pagerduty/hook.json", `{"name": "Pager Duty", "version": "1"}`)
		},
		"no release number": func(c *catalog) { c.set("/o/r/main/hooks/pagerduty/hook.json", `{"name": "pd", "version": "1/2"}`) },
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			set(f.cat)
			got, err := f.c.load(context.Background())
			if err != nil || len(got) > 1 || (len(got) == 1 && got[0].Name != "plain") {
				t.Fatalf("read %+v, %v", got, err)
			}
		})
	}
}

func TestDocsLinkToTheHooksFolder(t *testing.T) {
	f := setup(t)
	f.c.repo = &githubRepo{owner: "agentrq", name: "mesher-hooks", ref: "main"}
	e, err := f.c.entry(context.Background(), "hooks/pagerduty/hook.json")
	if err != nil || e.DocsURL != "https://github.com/agentrq/mesher-hooks/tree/main/hooks/pagerduty" {
		t.Fatalf("entry = %+v, %v", e, err)
	}
	f.cat.set("/o/r/main/top.json", `{"name": "top", "version": "1"}`)
	if e, err := f.c.entry(context.Background(), "top.json"); err != nil || e.DocsURL != "" {
		t.Fatalf("a hook.json too high to have a folder = %+v, %v", e, err)
	}
}

func TestIcons(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	manifest, _ := f.c.inside(f.c.index, "hooks/pagerduty/hook.json")
	f.cat.set("/o/r/main/hooks/pagerduty/icon.png", "png")
	for ref, want := range map[string]string{
		"icon.png":             "data:image/png;base64,cG5n",
		"ICON.SVG":             "",
		"icon.webp":            "",
		"../../../../evil.svg": "",
		"missing.svg":          "",
	} {
		if got := f.c.icon(ctx, manifest, ref); got != want {
			t.Errorf("icon(%q) = %q, want %q", ref, got, want)
		}
	}
}

func TestInsideRefusesPathsOutOfTheCatalog(t *testing.T) {
	f := setup(t)
	for _, ref := range []string{"%zz", "/o/r/main/x.json", "//other.example.com/x", "https://example.com/x", "../x.json"} {
		if _, err := f.c.inside(f.c.index, ref); err == nil {
			t.Errorf("inside(%q) accepted", ref)
		}
	}
	c := New(Params{URL: "https://hooks.example.com/index.json", ReleaseURL: "https://dl.example.com"})
	cc := c.(*controller)
	if u, err := cc.inside(cc.index, "hooks/a/hook.json"); err != nil || u.String() != "https://hooks.example.com/hooks/a/hook.json" {
		t.Fatalf("an index at the root = %v, %v", u, err)
	}
}

func TestSetupOf(t *testing.T) {
	if setupOf(nil) != nil || setupOf(&setupJSON{Vendor: "X"}) != nil {
		t.Fatal("no steps should be no setup")
	}
	s := &setupJSON{Docs: "http://example.com"}
	s.Steps = make([]struct {
		Text     string   `json:"text"`
		Copy     string   `json:"copy"`
		Events   []string `json:"events"`
		Input    string   `json:"input"`
		Template string   `json:"template"`
		Language string   `json:"language"`
	}, maxSteps+3)
	got := setupOf(s)
	if len(got.Steps) != maxSteps || got.Docs != "" {
		t.Fatalf("setup = %d steps, docs %q", len(got.Steps), got.Docs)
	}
}

func TestInstallingAnAccountsOwnHook(t *testing.T) {
	ctx := entity.WithOrigin(context.Background(), entity.OriginMCP)
	f := setup(t)
	h, err := f.c.Install(ctx, 42, "pagerduty")
	if err != nil || h.ID != 50 || len(f.hooks.calls) != 1 || f.hooks.calls[0] != "CreateOwn 42" {
		t.Fatalf("Install = %+v, %v, calls %v", h, err, f.hooks.calls)
	}
	if len(f.pub.events) != 1 || f.pub.events[0] != (entity.CRUDEvent{Action: entity.ActionHookInstall, UserID: 42,
		ResourceType: entity.ResourceHook, ResourceID: 50, Actor: entity.ActorHuman, Origin: entity.OriginMCP}) {
		t.Errorf("telemetry = %+v", f.pub.events)
	}
	f.hooks.available = []entity.Hook{{ID: 8, Name: "pagerduty"}}
	if _, err := f.c.Install(context.Background(), 42, "pagerduty"); err != nil || f.hooks.calls[1] != "UpgradeOwn 42 8" {
		t.Fatalf("upgrade = %v, calls %v", err, f.hooks.calls)
	}
	if f.pub.events[1].Origin != entity.OriginAPI {
		t.Errorf("origin = %v", f.pub.events[1].Origin)
	}
}

func TestInstallingABuiltIn(t *testing.T) {
	f := setup(t)
	f.c.pubsub = nil
	if h, err := f.c.InstallBuiltIn(context.Background(), "pagerduty"); err != nil || h.ID != 60 {
		t.Fatalf("InstallBuiltIn = %+v, %v", h, err)
	}
	f.hooks.ours = []entity.Hook{{ID: 7, Name: "pagerduty", BuiltIn: true}}
	if _, err := f.c.InstallBuiltIn(context.Background(), "pagerduty"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(f.hooks.calls, ",") != "CreateBuiltIn,UpgradeBuiltIn 7" {
		t.Fatalf("calls %v", f.hooks.calls)
	}
	f.hooks.listErr = errBoom
	if _, err := f.c.InstallBuiltIn(context.Background(), "pagerduty"); err != errBoom {
		t.Fatalf("a failed list = %v", err)
	}
}

func wantHookError(t *testing.T, err error, kind entity.HookErrorKind, text string) {
	t.Helper()
	var he *entity.HookError
	if !errors.As(err, &he) || he.Kind != kind || !strings.Contains(he.Message, text) {
		t.Fatalf("error = %v, want kind %d with %q", err, kind, text)
	}
}

func TestInstallRefusals(t *testing.T) {
	ctx := context.Background()
	f := setup(t)
	f.hooks.userHooks = false
	_, err := f.c.Install(ctx, 42, "pagerduty")
	wantHookError(t, err, entity.HookForbidden, "an admin can add it as a built-in")

	f.hooks.userHooks = true
	f.hooks.listErr = errBoom
	if _, err := f.c.Install(ctx, 42, "pagerduty"); err != errBoom {
		t.Fatalf("a failed list = %v", err)
	}
	f.hooks.listErr = nil
	f.hooks.available = []entity.Hook{{ID: 7, Name: "pagerduty", BuiltIn: true}}
	_, err = f.c.Install(ctx, 42, "pagerduty")
	wantHookError(t, err, entity.HookConflict, "pagerduty is built in on this server")

	f.hooks.available = nil
	if _, err := f.c.Install(ctx, 42, "nope"); !errors.Is(err, entity.ErrNotFound) {
		t.Fatalf("a hook not in the catalog = %v", err)
	}
	f.hooks.putErr = errBoom
	if _, err := f.c.Install(ctx, 42, "pagerduty"); err != errBoom || len(f.pub.events) != 0 {
		t.Fatalf("a failed save = %v, telemetry %v", err, f.pub.events)
	}
	if len(f.hooks.calls) != 1 {
		t.Fatalf("calls %v: a refused install reached the hooks", f.hooks.calls)
	}
}

func TestAnInstallChecksTheRelease(t *testing.T) {
	release := "/releases/pagerduty-v1.0.0/pagerduty.wasm"
	cases := map[string]struct {
		set  func(*catalog)
		kind entity.HookErrorKind
		text string
	}{
		"no catalog": {func(c *catalog) { c.set("/o/r/main/mesher-hooks.json", "") }, entity.HookUnavailable, "the hooks catalog could not be read"},
		"no sum":     {func(c *catalog) { c.set(release+".sha256", "") }, entity.HookUnavailable, "SHA-256 could not be read"},
		"empty sum":  {func(c *catalog) { c.set(release+".sha256", " \n") }, entity.HookInvalid, "holds no SHA-256"},
		"bad sum":    {func(c *catalog) { c.set(release+".sha256", "abc pagerduty.wasm") }, entity.HookInvalid, "holds no SHA-256"},
		"no module":  {func(c *catalog) { c.set(release, "") }, entity.HookUnavailable, "module could not be read"},
		"another module": {func(c *catalog) { c.set(release, `{"name": "pagerduty"}`) }, entity.HookInvalid,
			"does not match its published SHA-256"},
		"not a hook": {func(c *catalog) { c.setRelease("pagerduty", "1.0.0", "invalid") }, entity.HookInvalid,
			"the release is not a hook this server can run: invalid hook"},
		"another manifest": {func(c *catalog) {
			c.setRelease("pagerduty", "1.0.0", `{"name": "pagerduty", "version": "1.0.0", "events": [{"name": "incident.merged"}]}`)
		}, entity.HookInvalid, "The release does not match the catalog: it writes incident.merged, which hook.json does not list. Nothing was installed."},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			tc.set(f.cat)
			_, err := f.c.InstallBuiltIn(context.Background(), "pagerduty")
			wantHookError(t, err, tc.kind, tc.text)
			if len(f.hooks.calls) != 0 {
				t.Fatalf("installed: %v", f.hooks.calls)
			}
		})
	}
	f := setup(t)
	f.cat.setRelease("pagerduty", "1.0.0", "boom")
	if _, err := f.c.InstallBuiltIn(context.Background(), "pagerduty"); err != errBoom {
		t.Fatalf("a failed inspection = %v", err)
	}
}

func TestMismatch(t *testing.T) {
	var e entity.HookCatalogEntry
	var h hookJSON
	_ = json.Unmarshal([]byte(pagerduty), &h)
	e.Name, e.Version = h.Name, h.Version
	for _, in := range h.Inputs {
		e.Inputs = append(e.Inputs, entity.HookInput{Name: in.Name, Type: in.Type, Items: in.Items, Secret: in.Secret, FromProvider: in.FromProvider, Required: in.Required})
	}
	for _, ev := range h.Events {
		e.Events = append(e.Events, entity.HookEvent{Name: ev.Name})
	}
	if why := mismatch(h.Manifest, e); why != "" {
		t.Fatalf("the same manifest = %q", why)
	}
	for want, edit := range map[string]func(m *hookrunner.Manifest){
		"it is the hook pd, not pagerduty":                           func(m *hookrunner.Manifest) { m.Name = "pd" },
		"it is version 2.0.0, not 1.0.0":                             func(m *hookrunner.Manifest) { m.Version = "2.0.0" },
		"hook.json lists incident.resolved, which it does not write": func(m *hookrunner.Manifest) { m.Events = m.Events[:1] },
		"it takes the input token, which hook.json does not list":    func(m *hookrunner.Manifest) { m.Inputs = append(m.Inputs, hookrunner.Input{Name: "token"}) },
		"its input services is not the one hook.json describes":      func(m *hookrunner.Manifest) { m.Inputs[1].Required = true },
		"hook.json lists the input services, which it does not take": func(m *hookrunner.Manifest) { m.Inputs = m.Inputs[:1] },
		"it writes incident.merged, which hook.json does not list":   func(m *hookrunner.Manifest) { m.Events = append(m.Events, hookrunner.Event{Name: "incident.merged"}) },
		"its input secret is not the one hook.json describes":        func(m *hookrunner.Manifest) { m.Inputs[0].Secret = false },
	} {
		m := h.Manifest
		m.Inputs = append([]hookrunner.Input(nil), h.Inputs...)
		m.Events = append([]hookrunner.Event(nil), h.Events...)
		edit(&m)
		if why := mismatch(m, e); why != want {
			t.Errorf("mismatch = %q, want %q", why, want)
		}
	}
	// The same count of inputs, one renamed: told as the one it takes.
	m := h.Manifest
	m.Inputs = []hookrunner.Input{h.Inputs[0], {Name: "other", Type: "array", Items: "string"}}
	if why := mismatch(m, e); why != "it takes the input other, which hook.json does not list" {
		t.Errorf("mismatch = %q", why)
	}
}

func TestGet(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if _, err := f.c.get(ctx, "http://a b/", 10); err == nil {
		t.Error("a bad URL was read")
	}
	if _, err := f.c.get(ctx, f.cat.srv.URL+"/o/r/main/hooks/pagerduty/icon.svg", 3); err == nil || !strings.Contains(err.Error(), "over 3 bytes") {
		t.Errorf("an oversized body = %v", err)
	}
	cut := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("short"))
	}))
	defer cut.Close()
	if _, err := f.c.get(ctx, cut.URL, 1000); err == nil {
		t.Error("a cut body was read")
	}
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	if _, err := f.c.get(ctx, closed.URL, 10); err == nil {
		t.Error("a closed server was read")
	}
}

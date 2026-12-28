// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"github.com/agentrq/agentrq/backend/internal/service/license"
)

// probeItem is the probe add-on's table.
type probeItem struct {
	ID int64 `gorm:"primaryKey"`
}

func (probeItem) TableName() string { return "addon_probe_items" }

// probe is an add-on that serves one route and counts its starts and stops.
type probe struct {
	started, stopped atomic.Int32
	host             addon.Host
}

func (p *probe) addOn() addon.AddOn {
	return addon.AddOn{
		Name: "probe", Block: "probe", Defaults: []byte("enabled: false\ngreeting: hello\n"),
		License: "Probe License", LicenseURL: "https://example.com/license",
		LicenseEmail: "license@example.com", LicenseSubject: "Commercial License for Probe Add-on",
		Models: []any{&probeItem{}},
		Build: func(h addon.Host) (addon.Parts, error) {
			p.host = h
			return addon.Parts{
				Routes: func(r fiber.Router) {
					r.Get("/probe/ping", func(c fiber.Ctx) error { return c.SendString("pong") }).Name("probe:read")
					r.Get("/probe/workspaces/:id", func(c fiber.Ctx) error {
						id := monoflake.IDFromBase62(c.Params("id")).Int64()
						if err := h.CanOpenWorkspace(c.Context(), h.AccountID(c), id); err != nil {
							return c.Status(fiber.StatusNotFound).SendString(h.AccountID(c))
						}
						return c.SendString(h.AccountID(c))
					}).Name("probe_workspace:read")
					// A core path and middleware, which must take nothing over.
					r.Use(func(c fiber.Ctx) error { return c.SendString("taken") })
					r.Get("/workflows", func(c fiber.Ctx) error { return c.SendString("taken") }).Name("probe:list")
				},
				Start: func(context.Context) error { p.started.Add(1); return nil },
				Stop:  func(context.Context) error { p.stopped.Add(1); return nil },
			}, nil
		},
	}
}

// withAddOns registers each add-on alone for the test; the registry is as
// it was again after, the Teams add-on this package's tests link in it.
func withAddOns(t *testing.T, all ...addon.AddOn) {
	t.Helper()
	before := addon.Registered()
	addon.Reset()
	t.Cleanup(func() {
		addon.Reset()
		for _, a := range before {
			addon.Register(a)
		}
	})
	for _, a := range all {
		addon.Register(a)
	}
}

// probeOn turns the probe add-on on in the app's config.
func probeOn(t *testing.T) func(*Config) {
	return func(cfg *Config) {
		svc, err := config.Overlay(cfg.ConfigSvc, map[string][]byte{"probe": []byte("enabled: true\n")})
		if err != nil {
			t.Fatal(err)
		}
		cfg.ConfigSvc = svc
	}
}

// An add-on that is on is built on the server's services: its routes are
// served on the signed-in router, the user names it, and its work starts
// with the server and stops with it.
func TestAnAddOnThatIsOnIsServed(t *testing.T) {
	p := &probe{}
	withAddOns(t, p.addOn())
	a := newTestApp(t, probeOn(t), signingIn(t))
	if code, body := signedInGet(t, a, "/api/v1/probe/ping"); code != 200 || body != "pong" {
		t.Errorf("GET /probe/ping = %d %q", code, body)
	}
	if code, body := signedInGet(t, a, "/api/v1/auth/user"); code != 200 || !strings.Contains(body, `"addons":["probe","addontestsignin"]`) {
		t.Errorf("GET /auth/user = %d %s", code, body)
	}
	// Another account's workspace, or none: not found, for the signed-in user.
	if code, body := signedInGet(t, a, "/api/v1/probe/workspaces/"+monoflake.ID(99).String()); code != 404 || body != monoflake.ID(482467435371298817).String() {
		t.Errorf("GET /probe/workspaces/<not theirs> = %d %q", code, body)
	}
	if code, body := signedInGet(t, a, "/api/v1/workflows"); code != 200 || body == "taken" {
		t.Errorf("an add-on took over GET /workflows: %d %q", code, body)
	}
	if p.started.Load() != 1 || p.host.DB == nil || p.host.NextID == nil || p.host.NextID() == 0 || p.host.Config == nil {
		t.Errorf("started %d times on %+v", p.started.Load(), p.host)
	}
	if !p.host.DB(context.Background()).Migrator().HasTable("addon_probe_items") {
		t.Error("the add-on's table was not migrated")
	}
	// The rest of the host is the server's own services.
	if fi, err := os.Stat(p.host.DataDir); err != nil || !fi.IsDir() {
		t.Errorf("data dir %q: %v", p.host.DataDir, err)
	}
	if _, err := p.host.Workspace(context.Background(), 99); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("a workspace that is not there: %v", err)
	}
	evCtx, evCancel := context.WithCancel(context.Background())
	events, err := p.host.Events(evCtx)
	if err != nil {
		t.Fatal(err)
	}
	evCancel()
	closed(t, events)
	if err := a.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p.stopped.Load() != 1 {
		t.Errorf("stopped %d times", p.stopped.Load())
	}
}

// An add-on that is off is migrated, so turning it on needs nothing else,
// but nothing of it is served.
func TestAnAddOnThatIsOffIsNotBuilt(t *testing.T) {
	p := &probe{}
	withAddOns(t, p.addOn())
	if !slices.ContainsFunc(migratedModels(), func(m any) bool { _, ok := m.(*probeItem); return ok }) {
		t.Error("the add-on's table is not migrated")
	}
	a := newTestApp(t, signingIn(t))
	if code, _ := signedInGet(t, a, "/api/v1/probe/ping"); code != 404 {
		t.Errorf("GET /probe/ping = %d, want 404", code)
	}
	if code, body := signedInGet(t, a, "/api/v1/auth/user"); code != 200 || !strings.Contains(body, `"addons":["addontestsignin"]`) {
		t.Errorf("GET /auth/user = %d %s", code, body)
	}
	if p.started.Load() != 0 || p.host.DB != nil {
		t.Errorf("an add-on that is off was built")
	}
}

// A config an add-on's check refuses stops the start, even one stored before
// the add-on was linked, which no save ever checked.
func TestAnAddOnThatRefusesTheConfigStopsTheStart(t *testing.T) {
	failing := errors.New("refused")
	withAddOns(t, addon.AddOn{Name: "picky", Block: "picky", Build: probeBuild, Check: func(addon.Config) error { return failing }})
	if a, err := New(testConfig(t)); !errors.Is(err, failing) {
		t.Errorf("New = %v, %v", a, err)
	}
}

// The admin page lists an add-on's block, seeded from its defaults, and the
// server does not report it as a block nothing reads.
func TestTheAdminConfigListsAnAddOnsBlock(t *testing.T) {
	withAddOns(t, (&probe{}).addOn())
	setConfigEnv(t)
	t.Setenv("AGENTRQ_SQLITE_DSN", filepath.Join(t.TempDir(), "agentrq.db"))
	cfg, err := Load(bundledConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	defer cfg.DB.Close(context.Background())
	blocks, err := cfg.AppConfig.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, b := range blocks {
		keys = append(keys, b.Key)
	}
	if !slices.Contains(keys, "probe") {
		t.Errorf("the admin page lists %v", keys)
	}
	for _, b := range blocks {
		if (b.Key == "probe") != (b.AddOn != nil) || b.AddOn != nil && (b.AddOn.Name != "probe" || b.AddOn.License != "Probe License" || b.AddOn.LicenseEmail != "license@example.com" || b.AddOn.LicenseSubject != "Commercial License for Probe Add-on") {
			t.Errorf("%s names the add-on %+v", b.Key, b.AddOn)
		}
	}
	var probe struct {
		Enabled  bool   `yaml:"enabled"`
		Greeting string `yaml:"greeting"`
	}
	if err := cfg.ConfigSvc.Populate("probe", &probe); err != nil || probe.Enabled || probe.Greeting != "hello" {
		t.Errorf("probe = %+v, %v", probe, err)
	}
}

// licenseState is a license in the state given, whatever its key.
type licenseState struct {
	license.Service
	st license.State
}

func (l licenseState) State(context.Context) license.State { return l.st }

// An add-on is asked whether the server's license covers it with what that
// license is now; a locked server, one with no key and an add-on that panics
// or does not say are not covered.
func TestServerLicensed(t *testing.T) {
	type asked struct {
		edition, key string
		names        []string
	}
	var got []asked
	covers := func(edition, key string, names []string) bool {
		got = append(got, asked{edition, key, names})
		if key == "panics" {
			panic("no")
		}
		return key == "covers"
	}
	named := (&probe{}).addOn()
	named.Defaults = []byte("enabled: false\nlicenseKey: \"\"\n")
	named.LicenseField, named.LicensedBy = "licenseKey", covers
	silent := addon.AddOn{Name: "silent", Block: "silent", Build: named.Build}
	withAddOns(t, named, silent)
	with := func(edition license.Edition, status license.Status, locked bool, key string) license.Service {
		return licenseState{license.New(license.Config{Edition: edition, Key: key}, []string{"a.example"}, nil), license.State{Edition: edition, Status: status, Locked: locked}}
	}
	for name, tc := range map[string]struct {
		l     license.Service
		block string
		asked int
		want  bool
	}{
		"covered":               {with(license.Commercial, license.StatusOK, false, "covers"), "probe", 1, true},
		"noncommercial":         {with(license.NonCommercial, license.StatusOK, false, "covers"), "probe", 1, true},
		"in an expired grace":   {with(license.Commercial, license.StatusExpired, false, "covers"), "probe", 1, true},
		"not in the key":        {with(license.Commercial, license.StatusOK, false, "another"), "probe", 1, false},
		"locked":                {with(license.Commercial, license.StatusExpired, true, "covers"), "probe", 0, false},
		"no key":                {with(license.AGPL, license.StatusNotNeeded, false, " "), "probe", 0, false},
		"a panic":               {with(license.Commercial, license.StatusOK, false, "panics"), "probe", 1, false},
		"one that says nothing": {with(license.Commercial, license.StatusOK, false, "covers"), "silent", 0, false},
		"no add-on's block":     {with(license.Commercial, license.StatusOK, false, "covers"), "smtp", 0, false},
		"no license yet":        {nil, "probe", 0, false},
	} {
		got = nil
		if licensed := serverLicensed(tc.l, tc.block); licensed != tc.want || len(got) != tc.asked {
			t.Errorf("%s: %t, asked %+v", name, licensed, got)
		}
		if name == "covered" && (got[0].edition != "commercial" || got[0].key != "covers" || !slices.Equal(got[0].names, []string{"a.example"})) {
			t.Errorf("asked with %+v", got[0])
		}
	}
}

// The admin's page is sent it by the license saved last, with no restart.
func TestThePageIsToldOfTheLicenseSaved(t *testing.T) {
	covered := (&probe{}).addOn()
	covered.Defaults = []byte("enabled: false\nlicenseKey: \"\"\n")
	covered.LicenseField, covered.LicensedBy = "licenseKey", func(_, key string, _ []string) bool { return key == "covers" }
	withAddOns(t, covered)
	setConfigEnv(t)
	t.Setenv("AGENTRQ_SQLITE_DSN", filepath.Join(t.TempDir(), "agentrq.db"))
	cfg, err := Load(bundledConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	defer cfg.DB.Close(context.Background())
	for _, key := range []string{"", "covers", "another"} {
		cfg.LicenseSvc.Set(context.Background(), license.Config{Key: key})
		for _, b := range mustList(t, cfg.AppConfig) {
			if b.Key == "probe" && (b.AddOn.LicenseField != "licenseKey" || b.AddOn.ServerLicensed != (key == "covers")) {
				t.Errorf("with the key %q the page is sent %+v", key, b.AddOn)
			}
		}
	}
}

func TestWithAddOnDefaults(t *testing.T) {
	base := bundledConfig(t)
	withAddOns(t)
	if got, err := withAddOnDefaults(base); err != nil || got != base {
		t.Errorf("with none: %v, %v", got, err)
	}
	withAddOns(t, addon.AddOn{Name: "bare", Block: "bare", Build: probeBuild})
	svc, err := withAddOnDefaults(base)
	if err != nil {
		t.Fatal(err)
	}
	if on, err := addon.Enabled(svc, addon.Registered()[0]); err != nil || on || !slices.Contains(svc.Keys(), "bare") {
		t.Errorf("an add-on with no defaults is seeded off: %v, %v, %v", on, err, svc.Keys())
	}
	// One that reads a core block is refused before its defaults are
	// merged into that block.
	withAddOns(t, addon.AddOn{Name: "ssl", Block: "ssl", Defaults: []byte("hijacked: true\n"), Build: probeBuild})
	if _, err := withAddOnDefaults(base); err == nil || !strings.Contains(err.Error(), "one of the server's own blocks") {
		t.Errorf("a core block: %v", err)
	}
}

func probeBuild(addon.Host) (addon.Parts, error) { return addon.Parts{}, nil }

func TestCheckAddOns(t *testing.T) {
	failing := errors.New("refused")
	good := addon.AddOn{Name: "good", Block: "good", Build: probeBuild, Check: func(addon.Config) error { return nil }}
	svc, err := config.Overlay(bundledConfig(t), map[string][]byte{"listy": []byte("enabled: [1]\n")})
	if err != nil {
		t.Fatal(err)
	}
	withAddOns(t, good, addon.AddOn{Name: "nocheck", Block: "nocheck", Build: probeBuild})
	if err := checkAddOns(svc); err != nil {
		t.Errorf("valid add-ons: %v", err)
	}
	for name, a := range map[string]addon.AddOn{
		"one of core's blocks":    {Name: "machines", Block: "machines", Build: probeBuild},
		"a service's block":       {Name: "postgres", Block: "postgres", Build: probeBuild},
		"an enabled not a bool":   {Name: "listy", Block: "listy", Build: probeBuild},
		"a check that refuses it": {Name: "picky", Block: "picky", Build: probeBuild, Check: func(addon.Config) error { return failing }},
	} {
		withAddOns(t, a)
		if err := checkAddOns(svc); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	withAddOns(t, addon.AddOn{Name: "machines", Block: "machines", Build: probeBuild})
	if err := checkAddOns(svc); err == nil || !strings.Contains(err.Error(), "add-on machines reads machines, one of the server's own blocks") {
		t.Errorf("core's block: %v", err)
	}
	withAddOns(t, addon.AddOn{Name: "picky", Block: "picky", Build: probeBuild, Check: func(addon.Config) error { return failing }})
	setConfigEnv(t)
	if err := checkConfig(bundledConfig(t)); !errors.Is(err, failing) {
		t.Errorf("checkConfig does not run the add-ons' checks: %v", err)
	}
}

// noHost is an empty host, for an add-on that reads none of it.
func noHost(addon.AddOn) (addon.Host, error) { return addon.Host{}, nil }

func TestBuildAddOns(t *testing.T) {
	failing := errors.New("cannot build")
	svc, err := config.Overlay(bundledConfig(t), map[string][]byte{
		"on": []byte("enabled: true\n"), "broken": []byte("enabled: true\n"), "listy": []byte("enabled: [1]\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	withAddOns(t, addon.AddOn{Name: "on", Block: "on", Build: probeBuild}, addon.AddOn{Name: "off", Block: "off", Build: probeBuild})
	built, _, err := buildAddOns(svc, noHost)
	if err != nil || len(built) != 1 || built[0].name != "on" {
		t.Fatalf("built %v, %v", built, err)
	}
	withAddOns(t, addon.AddOn{Name: "broken", Block: "broken", Build: func(addon.Host) (addon.Parts, error) { return addon.Parts{}, failing }})
	if _, _, err := buildAddOns(svc, noHost); !errors.Is(err, failing) || !strings.HasPrefix(err.Error(), "add-on broken: ") {
		t.Errorf("a build that fails: %v", err)
	}
	// One the license does not cover stays off, and the server starts.
	unlicensed := func(addon.Host) (addon.Parts, error) {
		return addon.Parts{}, fmt.Errorf("the server runs as agplv3: %w", addon.ErrNotLicensed)
	}
	withAddOns(t, addon.AddOn{Name: "broken", Block: "broken", Build: unlicensed}, addon.AddOn{Name: "on", Block: "on", Build: probeBuild})
	if built, _, err := buildAddOns(svc, noHost); err != nil || len(built) != 1 || built[0].name != "on" {
		t.Errorf("an unlicensed add-on: built %v, %v", built, err)
	}
	// So does one that needs another add-on which is off.
	needsOther := func(addon.Host) (addon.Parts, error) {
		return addon.Parts{}, fmt.Errorf("it needs teams on: %w", addon.ErrDependencyOff)
	}
	withAddOns(t, addon.AddOn{Name: "broken", Block: "broken", Build: needsOther}, addon.AddOn{Name: "on", Block: "on", Build: probeBuild})
	if built, _, err := buildAddOns(svc, noHost); err != nil || len(built) != 1 || built[0].name != "on" {
		t.Errorf("an add-on whose dependency is off: built %v, %v", built, err)
	}
	withAddOns(t, addon.AddOn{Name: "listy", Block: "listy", Build: probeBuild})
	if _, _, err := buildAddOns(svc, noHost); err == nil {
		t.Error("an enabled that is not a bool was built")
	}
	// The add-ons' checks run at start too, not only when a block is saved:
	// a stored config was never checked for an add-on linked after it.
	withAddOns(t, addon.AddOn{Name: "picky", Block: "on", Build: probeBuild, Check: func(addon.Config) error { return failing }})
	if _, _, err := buildAddOns(svc, noHost); !errors.Is(err, failing) {
		t.Errorf("a check that refuses: %v", err)
	}
	withAddOns(t, addon.AddOn{Name: "machines", Block: "machines", Build: probeBuild})
	if _, _, err := buildAddOns(svc, noHost); err == nil {
		t.Error("an add-on reading a core block was built")
	}
	// A host that cannot be made stops the start.
	withAddOns(t, addon.AddOn{Name: "on", Block: "on", Build: probeBuild})
	if _, _, err := buildAddOns(svc, func(addon.AddOn) (addon.Host, error) { return addon.Host{}, failing }); !errors.Is(err, failing) || !strings.HasPrefix(err.Error(), "add-on on: ") {
		t.Errorf("a host that cannot be made: %v", err)
	}
	if names := addOnNames(nil); names == nil || len(names) != 0 {
		t.Errorf("no add-on is named %v", names)
	}
	if names := linkedAddOnNames(nil); names == nil || len(names) != 0 {
		t.Errorf("no linked add-on is named %v", names)
	}
	if names := linkedAddOnNames([]addon.AddOn{{Name: "teams"}, {Name: "webhook"}}); strings.Join(names, " ") != "teams webhook" {
		t.Errorf("the linked add-ons are named %v", names)
	}
}

func TestAddOnRoutes(t *testing.T) {
	if got := addOnRoutes([]builtAddOn{{name: "quiet"}}); got != nil {
		t.Error("no routes made some")
	}
	var order []string
	got := addOnRoutes([]builtAddOn{
		{name: "a", parts: addon.Parts{Routes: func(fiber.Router) { order = append(order, "a") }}},
		{name: "quiet"},
		{name: "b", parts: addon.Parts{Routes: func(fiber.Router) { order = append(order, "b") }}},
	})
	var names []string
	for _, r := range got {
		names = append(names, r.AddOn)
		r.Add(fiber.New())
	}
	if !slices.Equal(order, []string{"a", "b"}) || !slices.Equal(names, order) {
		t.Errorf("routes added in order %v", order)
	}
}

func TestStartAndStopAddOns(t *testing.T) {
	failing := errors.New("broken")
	ok := func(context.Context) error { return nil }
	bad := func(context.Context) error { return failing }
	ctx := context.Background()
	never := func() { t.Error("cancelled after every add-on started") }
	if err := startAddOns(ctx, never, []builtAddOn{{name: "quiet"}, {name: "a", parts: addon.Parts{Start: ok, Stop: ok}}}); err != nil {
		t.Errorf("start: %v", err)
	}
	// One fails to start: the work is cancelled, and those started before it
	// are waited for, with any error they stop with.
	var cancelled atomic.Bool
	var stopped []string
	stop := func(name string, err error) func(context.Context) error {
		return func(context.Context) error {
			if !cancelled.Load() {
				t.Errorf("%s stopped before its work was cancelled", name)
			}
			stopped = append(stopped, name)
			return err
		}
	}
	err := startAddOns(ctx, func() { cancelled.Store(true) }, []builtAddOn{
		{name: "a", parts: addon.Parts{Start: ok, Stop: stop("a", nil)}},
		{name: "b", parts: addon.Parts{Start: ok, Stop: stop("b", errors.New("stuck"))}},
		{name: "c", parts: addon.Parts{Start: bad, Stop: stop("c", nil)}},
		{name: "d", parts: addon.Parts{Start: ok, Stop: stop("d", nil)}},
	})
	if !errors.Is(err, failing) || !strings.HasPrefix(err.Error(), "add-on c: ") || !strings.Contains(err.Error(), "add-on b: stuck") {
		t.Errorf("a start that fails: %v", err)
	}
	if !slices.Equal(stopped, []string{"a", "b"}) {
		t.Errorf("stopped %v, want those started before the failure", stopped)
	}
	if err := stopAddOns(ctx, []builtAddOn{{name: "quiet"}, {name: "a", parts: addon.Parts{Stop: ok}}}); err != nil {
		t.Errorf("stop: %v", err)
	}
	err = stopAddOns(ctx, []builtAddOn{{name: "a", parts: addon.Parts{Stop: bad}}, {name: "b", parts: addon.Parts{Stop: bad}}})
	if !errors.Is(err, failing) || !strings.Contains(err.Error(), "add-on a: ") || !strings.Contains(err.Error(), "add-on b: ") {
		t.Errorf("stops that fail: %v", err)
	}
}

// workspaces answers GetWorkspace, as the server's own routes ask it.
type workspaces struct {
	crud.Controller
	err error
	got entity.GetWorkspaceRequest
}

func (w *workspaces) GetWorkspace(_ context.Context, rq entity.GetWorkspaceRequest) (*entity.GetWorkspaceResponse, error) {
	w.got = rq
	return &entity.GetWorkspaceResponse{}, w.err
}

func TestAddOnHost(t *testing.T) {
	w := &workspaces{}
	cfg := Config{ConfigSvc: bundledConfig(t)}
	d := hosts.Deployment{Domain: "Example.com", BaseURL: "https://us.app.example.com", Region: "us", Home: true}
	h, err := (&addOnServices{cfg: cfg, deployment: d, workspaces: w, storageDir: t.TempDir()}).host(addon.AddOn{Name: "probe"})
	if err != nil || h.Config == nil {
		t.Errorf("host %+v, %v", h, err)
	}
	if want := []string{"https://us.app.example.com", "https://app.example.com"}; h.Origin != want[0] || !slices.Equal(h.Origins, want) || h.Domain != "example.com" {
		t.Errorf("origin %q, origins %q, domain %q", h.Origin, h.Origins, h.Domain)
	}
	if err := h.CanOpenWorkspace(context.Background(), "u1", 7); err != nil || w.got.ID != 7 || w.got.UserID != "u1" {
		t.Errorf("an open workspace: %v, asked %+v", err, w.got)
	}
	w.err = entity.ErrNotFound
	if err := h.CanOpenWorkspace(context.Background(), "u1", 8); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("another's workspace: %v", err)
	}
	app := fiber.New()
	app.Get("/", func(c fiber.Ctx) error { return c.SendString("[" + h.AccountID(c) + "]") })
	res, err := app.Test(httptest.NewRequest(http.MethodGet, "/", nil))
	if err != nil {
		t.Fatal(err)
	}
	if body, _ := io.ReadAll(res.Body); string(body) != "[]" {
		t.Errorf("no one signed in: %s", body)
	}
}

// signedInGet is a signed-in GET of path on a's server.
func signedInGet(t *testing.T, a *App, path string) (int, string) {
	t.Helper()
	token, err := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"}).
		CreateToken(monoflake.ID(482467435371298817).String(), monoflake.ID(482467435371298817).String(), "oss@example.com", "OSS", "")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil)
	req.AddCookie(&http.Cookie{Name: "at", Value: token})
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, req)
	body, _ := io.ReadAll(rec.Body)
	return rec.Code, string(body)
}

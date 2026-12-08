// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package hookcatalog reads the hooks catalog, a repository of released
// hooks, and installs one: as an account's own hook, or an admin's built-in.
// See docs/agents/hooks.md.
package hookcatalog

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/hookrunner"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	zlog "github.com/rs/zerolog/log"
)

const (
	// cacheFor is how long a catalog read is used before it is read again.
	cacheFor = time.Hour

	maxIndex    = 256 << 10
	maxManifest = 64 << 10
	maxIcon     = 64 << 10
	maxSum      = 1 << 10
	maxEntries  = 200
	maxSteps    = 30
	// fetchers is how many of the hooks' files are read at once.
	fetchers = 8
)

var (
	namePattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	versionPattern = regexp.MustCompile(`^[0-9A-Za-z.+-]{1,32}$`)
	sumPattern     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Hooks is the hook controller, which keeps the hooks the catalog installs.
type Hooks interface {
	AllowsUserHooks() bool
	ListAvailable(ctx context.Context, userID int64) ([]entity.Hook, error)
	ListBuiltIns(ctx context.Context) ([]entity.Hook, error)
	CreateOwn(ctx context.Context, userID int64, wasm []byte) (entity.Hook, error)
	UpgradeOwn(ctx context.Context, userID, id int64, wasm []byte) (entity.Hook, error)
	CreateBuiltIn(ctx context.Context, wasm []byte) (entity.Hook, error)
	UpgradeBuiltIn(ctx context.Context, id int64, wasm []byte) (entity.Hook, error)
}

// Inspector reads a module's manifest, as the hook runner does.
type Inspector interface {
	Inspect(ctx context.Context, wasm []byte) (hookrunner.Manifest, [32]byte, error)
}

// Publisher carries the telemetry an install emits.
type Publisher interface {
	Publish(ctx context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error)
}

// Params configure the catalog. An empty URL turns it off.
type Params struct {
	// URL is the catalog's index, mesher-hooks.json.
	URL string
	// ReleaseURL is where releases are downloaded from: a module is at
	// <ReleaseURL>/<name>-v<version>/<name>.wasm. Empty, it is the GitHub
	// releases of the repository a raw.githubusercontent.com URL names.
	ReleaseURL string
	Hooks      Hooks
	Runner     Inspector
	PubSub     Publisher
	Client     *http.Client
	Now        func() time.Time
}

// Controller is the hooks catalog.
type Controller interface {
	// List is the catalog for an account, each hook marked with the one of
	// its name the account already has, own or built in.
	List(ctx context.Context, userID int64) (entity.HookCatalog, error)
	// ListBuiltIns is the catalog for an admin, marked with the built-ins.
	ListBuiltIns(ctx context.Context) (entity.HookCatalog, error)
	// Install adds the hook's release as the account's own, or upgrades the
	// account's own of its name.
	Install(ctx context.Context, userID int64, name string) (entity.Hook, error)
	// InstallBuiltIn adds the hook's release as a built-in, or upgrades the
	// built-in of its name.
	InstallBuiltIn(ctx context.Context, name string) (entity.Hook, error)
}

type controller struct {
	index    *url.URL
	releases string
	repo     *githubRepo
	hooks    Hooks
	runner   Inspector
	pubsub   Publisher
	client   *http.Client
	now      func() time.Time

	mu       sync.Mutex
	cached   []entity.HookCatalogEntry
	cachedAt time.Time
}

// githubRepo is the repository a raw.githubusercontent.com URL reads from.
type githubRepo struct{ owner, name, ref string }

// New makes the catalog. Its URLs are the ones hook.Config.Settings
// checked; one that is not usable all the same leaves the catalog off.
func New(p Params) Controller {
	c := &controller{hooks: p.Hooks, runner: p.Runner, pubsub: p.PubSub, client: p.Client, now: p.Now}
	if c.client == nil {
		c.client = &http.Client{Timeout: 30 * time.Second}
	}
	if c.now == nil {
		c.now = time.Now
	}
	u, err := absolute(p.URL)
	if err != nil {
		return c
	}
	if u.Host == "raw.githubusercontent.com" {
		if parts := strings.SplitN(strings.TrimPrefix(u.Path, "/"), "/", 4); len(parts) == 4 {
			c.repo = &githubRepo{owner: parts[0], name: parts[1], ref: parts[2]}
		}
	}
	if r, err := absolute(p.ReleaseURL); err == nil {
		c.releases = strings.TrimSuffix(r.String(), "/")
	} else if c.repo != nil {
		c.releases = "https://github.com/" + c.repo.owner + "/" + c.repo.name + "/releases/download"
	} else {
		return c
	}
	c.index = u
	return c
}

func absolute(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("%q is not an http(s) URL", raw)
	}
	return u, nil
}

func (c *controller) List(ctx context.Context, userID int64) (entity.HookCatalog, error) {
	return c.list(ctx, func() ([]entity.Hook, error) { return c.hooks.ListAvailable(ctx, userID) })
}

func (c *controller) ListBuiltIns(ctx context.Context) (entity.HookCatalog, error) {
	return c.list(ctx, func() ([]entity.Hook, error) { return c.hooks.ListBuiltIns(ctx) })
}

// list marks each entry with the hook of its name on the server: an
// account's own before a built-in, since the own one is what it registers.
func (c *controller) list(ctx context.Context, installed func() ([]entity.Hook, error)) (entity.HookCatalog, error) {
	if c.index == nil {
		return entity.HookCatalog{Entries: []entity.HookCatalogEntry{}}, nil
	}
	hooks, err := installed()
	if err != nil {
		return entity.HookCatalog{}, err
	}
	entries, err := c.load(ctx)
	if err != nil {
		zlog.Warn().Err(err).Msg("hookcatalog: could not read the catalog")
		return entity.HookCatalog{Enabled: true, Entries: []entity.HookCatalogEntry{}}, nil
	}
	out := entity.HookCatalog{Enabled: true, Reachable: true, Entries: make([]entity.HookCatalogEntry, len(entries))}
	for i, e := range entries {
		if h, ok := named(hooks, e.Name); ok {
			e.Installed = &entity.HookInstalled{HookID: h.ID, Version: h.Version, BuiltIn: h.BuiltIn}
		}
		out.Entries[i] = e
	}
	return out, nil
}

// named is the hook of a name, an account's own before a built-in.
func named(hooks []entity.Hook, name string) (entity.Hook, bool) {
	var found entity.Hook
	ok := false
	for _, h := range hooks {
		if h.Name == name && (!ok || found.BuiltIn) {
			found, ok = h, true
		}
	}
	return found, ok
}

func (c *controller) Install(ctx context.Context, userID int64, name string) (entity.Hook, error) {
	if !c.hooks.AllowsUserHooks() {
		return entity.Hook{}, &entity.HookError{Kind: entity.HookForbidden,
			Message: "this server does not allow accounts to add their own hooks; an admin can add it as a built-in"}
	}
	hooks, err := c.hooks.ListAvailable(ctx, userID)
	if err != nil {
		return entity.Hook{}, err
	}
	existing, ok := named(hooks, name)
	if ok && existing.BuiltIn {
		return entity.Hook{}, &entity.HookError{Kind: entity.HookConflict,
			Message: fmt.Sprintf("%s is built in on this server; register it instead", name)}
	}
	return c.install(ctx, userID, name, func(wasm []byte) (entity.Hook, error) {
		if ok {
			return c.hooks.UpgradeOwn(ctx, userID, existing.ID, wasm)
		}
		return c.hooks.CreateOwn(ctx, userID, wasm)
	})
}

func (c *controller) InstallBuiltIn(ctx context.Context, name string) (entity.Hook, error) {
	hooks, err := c.hooks.ListBuiltIns(ctx)
	if err != nil {
		return entity.Hook{}, err
	}
	existing, ok := named(hooks, name)
	return c.install(ctx, 0, name, func(wasm []byte) (entity.Hook, error) {
		if ok {
			return c.hooks.UpgradeBuiltIn(ctx, existing.ID, wasm)
		}
		return c.hooks.CreateBuiltIn(ctx, wasm)
	})
}

// install downloads the release of a catalog hook, checks it, and hands it
// to put. Nothing is stored unless every check passes.
func (c *controller) install(ctx context.Context, userID int64, name string, put func([]byte) (entity.Hook, error)) (entity.Hook, error) {
	if c.index == nil {
		return entity.Hook{}, entity.ErrNotFound
	}
	entries, err := c.load(ctx)
	if err != nil {
		return entity.Hook{}, unavailable("the hooks catalog could not be read; try again shortly", err)
	}
	i := slices.IndexFunc(entries, func(e entity.HookCatalogEntry) bool { return e.Name == name })
	if i < 0 {
		return entity.Hook{}, entity.ErrNotFound
	}
	e := entries[i]
	wasm, err := c.download(ctx, e)
	if err != nil {
		return entity.Hook{}, err
	}
	m, _, err := c.runner.Inspect(ctx, wasm)
	if err != nil {
		var invalid *hookrunner.InvalidModuleError
		if errors.As(err, &invalid) {
			return entity.Hook{}, &entity.HookError{Kind: entity.HookInvalid,
				Message: "the release is not a hook this server can run: " + invalid.Error() + ". Nothing was installed."}
		}
		return entity.Hook{}, err
	}
	if why := mismatch(m, e); why != "" {
		return entity.Hook{}, &entity.HookError{Kind: entity.HookInvalid,
			Message: "The release does not match the catalog: " + why + ". Nothing was installed."}
	}
	h, err := put(wasm)
	if err != nil {
		return entity.Hook{}, err
	}
	c.emit(ctx, userID, h.ID)
	return h, nil
}

// download reads a release's module and checks it against the SHA-256
// published beside it.
func (c *controller) download(ctx context.Context, e entity.HookCatalogEntry) ([]byte, error) {
	sum, err := c.get(ctx, e.ReleaseURL+".sha256", maxSum)
	if err != nil {
		return nil, unavailable("the release's SHA-256 could not be read", err)
	}
	want := ""
	if f := strings.Fields(string(sum)); len(f) > 0 {
		want = strings.ToLower(f[0])
	}
	if !sumPattern.MatchString(want) {
		return nil, &entity.HookError{Kind: entity.HookInvalid, Message: "the release's .sha256 file holds no SHA-256. Nothing was installed."}
	}
	wasm, err := c.get(ctx, e.ReleaseURL, hookrunner.MaxModuleSize)
	if err != nil {
		return nil, unavailable("the release's module could not be read", err)
	}
	got := sha256.Sum256(wasm)
	if hex.EncodeToString(got[:]) != want {
		return nil, &entity.HookError{Kind: entity.HookInvalid,
			Message: "the release's module does not match its published SHA-256. Nothing was installed."}
	}
	return wasm, nil
}

func unavailable(msg string, err error) error {
	zlog.Warn().Err(err).Msg("hookcatalog: " + msg)
	return &entity.HookError{Kind: entity.HookUnavailable, Message: msg}
}

// mismatch says how a module's own manifest differs from its catalog entry,
// or "" when it does not. The catalog's description and icon are display
// only, and not compared.
func mismatch(m hookrunner.Manifest, e entity.HookCatalogEntry) string {
	if m.Name != e.Name {
		return fmt.Sprintf("it is the hook %s, not %s", m.Name, e.Name)
	}
	if m.Version != e.Version {
		return fmt.Sprintf("it is version %s, not %s", m.Version, e.Version)
	}
	for _, ev := range m.Events {
		if !slices.ContainsFunc(e.Events, func(x entity.HookEvent) bool { return x.Name == ev.Name }) {
			return fmt.Sprintf("it writes %s, which hook.json does not list", ev.Name)
		}
	}
	for _, ev := range e.Events {
		if !m.Declares(ev.Name) {
			return fmt.Sprintf("hook.json lists %s, which it does not write", ev.Name)
		}
	}
	for _, in := range m.Inputs {
		i := slices.IndexFunc(e.Inputs, func(x entity.HookInput) bool { return x.Name == in.Name })
		if i < 0 {
			return fmt.Sprintf("it takes the input %s, which hook.json does not list", in.Name)
		}
		x := e.Inputs[i]
		if x.Type != in.Type || x.Items != in.Items || x.Secret != in.Secret || x.Required != in.Required || x.FromProvider != in.FromProvider {
			return fmt.Sprintf("its input %s is not the one hook.json describes", in.Name)
		}
	}
	if len(m.Inputs) != len(e.Inputs) {
		for _, x := range e.Inputs {
			if !slices.ContainsFunc(m.Inputs, func(in hookrunner.Input) bool { return in.Name == x.Name }) {
				return fmt.Sprintf("hook.json lists the input %s, which it does not take", x.Name)
			}
		}
	}
	return ""
}

func (c *controller) emit(ctx context.Context, userID, hookID int64) {
	if c.pubsub == nil {
		return
	}
	origin := entity.GetOrigin(ctx)
	if origin == entity.OriginInvalid {
		origin = entity.OriginAPI
	}
	_, _ = c.pubsub.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
		Action: entity.ActionHookInstall, UserID: userID, ResourceType: entity.ResourceHook,
		ResourceID: hookID, Actor: entity.ActorHuman, Origin: origin,
	}})
}

// load is the catalog, read again once the cached read is an hour old. A
// failed read is not cached, so the next request tries again.
func (c *controller) load(ctx context.Context) ([]entity.HookCatalogEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cached != nil && c.now().Sub(c.cachedAt) < cacheFor {
		return c.cached, nil
	}
	entries, err := c.read(ctx)
	if err != nil {
		return nil, err
	}
	c.cached, c.cachedAt = entries, c.now()
	return entries, nil
}

// index is mesher-hooks.json.
type index struct {
	ManifestVersion int `json:"manifestVersion"`
	Hooks           []struct {
		Manifest string `json:"manifest"`
	} `json:"hooks"`
}

// hookJSON is a hook's hook.json: its manifest, with what a catalog adds.
type hookJSON struct {
	hookrunner.Manifest
	Group    string     `json:"group"`
	Category string     `json:"category"`
	Setup    *setupJSON `json:"setup"`
}

type setupJSON struct {
	Vendor string `json:"vendor"`
	Docs   string `json:"docs"`
	Steps  []struct {
		Text     string   `json:"text"`
		Copy     string   `json:"copy"`
		Events   []string `json:"events"`
		Input    string   `json:"input"`
		Template string   `json:"template"`
		Language string   `json:"language"`
	} `json:"steps"`
}

// read reads the index and every hook it lists. A hook that cannot be read
// is left out; only an unreadable index fails the read.
func (c *controller) read(ctx context.Context) ([]entity.HookCatalogEntry, error) {
	b, err := c.get(ctx, c.index.String(), maxIndex)
	if err != nil {
		return nil, err
	}
	var idx index
	if err := json.Unmarshal(b, &idx); err != nil {
		return nil, fmt.Errorf("the index is not JSON: %w", err)
	}
	if idx.ManifestVersion != 1 {
		return nil, fmt.Errorf("the index is manifestVersion %d, not 1", idx.ManifestVersion)
	}
	if len(idx.Hooks) > maxEntries {
		idx.Hooks = idx.Hooks[:maxEntries]
	}
	entries := make([]*entity.HookCatalogEntry, len(idx.Hooks))
	sem := make(chan struct{}, fetchers)
	var wg sync.WaitGroup
	for i, h := range idx.Hooks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			e, err := c.entry(ctx, h.Manifest)
			if err != nil {
				zlog.Warn().Err(err).Str("manifest", h.Manifest).Msg("hookcatalog: left a hook out")
				return
			}
			entries[i] = e
		}()
	}
	wg.Wait()
	out := []entity.HookCatalogEntry{}
	for _, e := range entries {
		if e != nil && !slices.ContainsFunc(out, func(x entity.HookCatalogEntry) bool { return x.Name == e.Name }) {
			out = append(out, *e)
		}
	}
	return out, nil
}

// entry reads one hook.json, and its icon.
func (c *controller) entry(ctx context.Context, manifest string) (*entity.HookCatalogEntry, error) {
	u, err := c.inside(c.index, manifest)
	if err != nil {
		return nil, err
	}
	b, err := c.get(ctx, u.String(), maxManifest)
	if err != nil {
		return nil, err
	}
	var h hookJSON
	if err := json.Unmarshal(b, &h); err != nil {
		return nil, fmt.Errorf("not JSON: %w", err)
	}
	if !namePattern.MatchString(h.Name) || !versionPattern.MatchString(h.Version) {
		return nil, fmt.Errorf("the name %q or version %q cannot name a release", h.Name, h.Version)
	}
	tag := h.Name + "-v" + h.Version
	e := &entity.HookCatalogEntry{
		Name: h.Name, Version: h.Version, Description: h.Description, Group: h.Group, Category: h.Category,
		Inputs: make([]entity.HookInput, len(h.Inputs)), Events: make([]entity.HookEvent, len(h.Events)),
		ReleaseTag: tag, ReleaseURL: c.releases + "/" + tag + "/" + h.Name + ".wasm",
		Setup: setupOf(h.Setup),
	}
	for i, in := range h.Inputs {
		e.Inputs[i] = entity.HookInput{Name: in.Name, Label: in.Label, Placeholder: in.Placeholder, Type: in.Type,
			Items: in.Items, Secret: in.Secret, FromProvider: in.FromProvider, Required: in.Required}
	}
	for i, ev := range h.Events {
		e.Events[i] = entity.HookEvent{Name: ev.Name, Description: ev.Description}
	}
	if c.repo != nil {
		dir := strings.SplitN(strings.TrimPrefix(path.Dir(u.Path), "/"), "/", 4)
		if len(dir) == 4 {
			e.DocsURL = "https://github.com/" + c.repo.owner + "/" + c.repo.name + "/tree/" + c.repo.ref + "/" + dir[3]
		}
	}
	if h.Icon != "" {
		e.Icon = c.icon(ctx, u, h.Icon)
	}
	return e, nil
}

// icon is a hook's icon as a data: URI, or "" when it cannot be read. It is
// shown only in an <img>: an SVG there cannot run script.
func (c *controller) icon(ctx context.Context, manifest *url.URL, ref string) string {
	kind := map[string]string{".svg": "image/svg+xml", ".png": "image/png"}[strings.ToLower(path.Ext(ref))]
	if kind == "" {
		return ""
	}
	u, err := c.inside(manifest, ref)
	if err != nil {
		return ""
	}
	b, err := c.get(ctx, u.String(), maxIcon)
	if err != nil {
		return ""
	}
	return "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(b)
}

// inside resolves ref against base, refusing anything outside the index's
// folder: a catalog names its own files, never another site's.
func (c *controller) inside(base *url.URL, ref string) (*url.URL, error) {
	r, err := url.Parse(ref)
	if err != nil || r.IsAbs() || r.Host != "" || strings.HasPrefix(ref, "/") {
		return nil, fmt.Errorf("%q is not a path inside the catalog", ref)
	}
	u := base.ResolveReference(r)
	root := path.Dir(c.index.Path) + "/"
	if root == "//" {
		root = "/"
	}
	if u.Host != c.index.Host || u.Scheme != c.index.Scheme || !strings.HasPrefix(u.Path, root) {
		return nil, fmt.Errorf("%q is not a path inside the catalog", ref)
	}
	return u, nil
}

// setupOf keeps a hook's setup steps, or nil when it has none.
func setupOf(s *setupJSON) *entity.HookSetup {
	if s == nil || len(s.Steps) == 0 {
		return nil
	}
	steps := s.Steps
	if len(steps) > maxSteps {
		steps = steps[:maxSteps]
	}
	out := &entity.HookSetup{Vendor: s.Vendor, Steps: make([]entity.HookSetupStep, len(steps))}
	if u, err := absolute(s.Docs); err == nil && u.Scheme == "https" {
		out.Docs = u.String()
	}
	for i, st := range steps {
		out.Steps[i] = entity.HookSetupStep{Text: st.Text, Copy: st.Copy, Events: st.Events, Input: st.Input,
			Template: st.Template, Language: st.Language}
	}
	return out
}

// get reads a URL, failing on any answer but 200 or a body over max.
func (c *controller) get(ctx context.Context, u string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	res, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %d", u, res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("%s is over %d bytes", u, max)
	}
	return b, nil
}

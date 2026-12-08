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
	"unicode"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/hookrunner"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	zlog "github.com/rs/zerolog/log"
)

const (
	// cacheFor is how long a catalog read is used before it is read again.
	cacheFor = time.Hour
	// retryAfter is how long a failed read, or one that left a hook out
	// because its file could not be fetched, is kept before reading again.
	retryAfter = time.Minute
	// readTimeout bounds one whole read of the catalog.
	readTimeout = time.Minute
	// maxRedirects is how many redirects one fetch follows.
	maxRedirects = 5

	maxIndex    = 256 << 10
	maxManifest = 64 << 10
	maxSum      = 1 << 10
	maxEntries  = 200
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
	InstallRelease(ctx context.Context, userID, id int64, wasm []byte, source string) (entity.Hook, error)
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

	mu sync.Mutex
	// cached is the last good read, used until freshUntil, and after it
	// while a new read fails or is under way.
	cached     []entity.HookCatalogEntry
	freshUntil time.Time
	// failed is the last read's error, kept until retryAt.
	failed  error
	retryAt time.Time
	// reading is closed when the read under way ends.
	reading chan struct{}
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
		return entity.HookCatalog{Enabled: true, Entries: []entity.HookCatalogEntry{}}, nil
	}
	out := entity.HookCatalog{Enabled: true, Reachable: true, Entries: make([]entity.HookCatalogEntry, len(entries))}
	for i, e := range entries {
		if h, ok := named(hooks, e.Name); ok {
			e.Installed = &entity.HookInstalled{HookID: h.ID, Version: h.Version, BuiltIn: h.BuiltIn,
				FromCatalog: h.Source == c.releases}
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
	return c.install(ctx, userID, name, existing, ok)
}

func (c *controller) InstallBuiltIn(ctx context.Context, name string) (entity.Hook, error) {
	hooks, err := c.hooks.ListBuiltIns(ctx)
	if err != nil {
		return entity.Hook{}, err
	}
	existing, ok := named(hooks, name)
	return c.install(ctx, 0, name, existing, ok)
}

// install downloads the release of a catalog hook, checks it, and adds it
// for userID (0, a built-in), or upgrades the hook of its name, existing,
// when there is one. Nothing is stored unless every check passes.
func (c *controller) install(ctx context.Context, userID int64, name string, existing entity.Hook, upgrade bool) (entity.Hook, error) {
	if c.index == nil {
		return entity.Hook{}, entity.ErrNotFound
	}
	// A hook of the name the catalog did not install is someone else's:
	// an upload, or one shipped with the server. The catalog never takes it.
	if upgrade && existing.Source != c.releases {
		return entity.Hook{}, &entity.HookError{Kind: entity.HookConflict,
			Message: fmt.Sprintf("there is already a hook %q that was not installed from the hooks catalog; delete it first to install the catalog's. Nothing was installed.", name)}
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
	h, err := c.hooks.InstallRelease(ctx, userID, existing.ID, wasm, c.releases)
	if err != nil {
		return entity.Hook{}, err
	}
	if !upgrade || h.SHA256 != existing.SHA256 {
		c.emit(ctx, userID, h.ID)
	}
	return h, nil
}

// download reads a release's module and checks it against the SHA-256
// published beside it.
func (c *controller) download(ctx context.Context, e entity.HookCatalogEntry) ([]byte, error) {
	sum, err := c.get(ctx, e.ReleaseURL+".sha256", maxSum, false)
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
	wasm, err := c.get(ctx, e.ReleaseURL, hookrunner.MaxModuleSize, false)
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

// load is the catalog, read again once the cached read is an hour old. One
// read runs at a time, the others waiting for it, or using the earlier read
// meanwhile. A failed read is kept for a minute, so a catalog that is down
// is not asked again by every request; the earlier read, if any, is used.
func (c *controller) load(ctx context.Context) ([]entity.HookCatalogEntry, error) {
	for {
		c.mu.Lock()
		now := c.now()
		if c.cached != nil && now.Before(c.freshUntil) {
			defer c.mu.Unlock()
			return c.cached, nil
		}
		if c.failed != nil && now.Before(c.retryAt) {
			defer c.mu.Unlock()
			return c.lastGood(c.failed)
		}
		if c.reading != nil {
			wait, stale := c.reading, c.cached
			c.mu.Unlock()
			if stale != nil {
				return stale, nil
			}
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		done := make(chan struct{})
		c.reading = done
		c.mu.Unlock()

		// The read is shared: one caller leaving must not end it.
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readTimeout)
		entries, partial, err := c.read(rctx)
		cancel()

		c.mu.Lock()
		defer c.mu.Unlock()
		c.reading = nil
		close(done)
		now = c.now()
		if err != nil {
			zlog.Warn().Err(err).Msg("hookcatalog: could not read the catalog")
			c.failed, c.retryAt = err, now.Add(retryAfter)
			return c.lastGood(err)
		}
		c.failed = nil
		c.cached, c.freshUntil = entries, now.Add(cacheFor)
		if partial {
			c.freshUntil = now.Add(retryAfter)
		}
		return entries, nil
	}
}

// lastGood is the earlier read, when a read failed with err; c.mu is held.
func (c *controller) lastGood(err error) ([]entity.HookCatalogEntry, error) {
	if c.cached != nil {
		return c.cached, nil
	}
	return nil, err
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
	Group    string `json:"group"`
	Category string `json:"category"`
	// Setup is checked on its own: a setup breaking its rules is dropped,
	// not the hook.
	Setup json.RawMessage `json:"setup"`
}

// fetchError is a file of the catalog that could not be fetched, as opposed
// to one fetched and refused: the next read may well get it.
type fetchError struct{ error }

// read reads the index and every hook it lists. A hook that cannot be read
// is left out; only an unreadable index fails the read. partial says a hook
// was left out because its file could not be fetched.
func (c *controller) read(ctx context.Context) (_ []entity.HookCatalogEntry, partial bool, _ error) {
	b, err := c.get(ctx, c.index.String(), maxIndex, true)
	if err != nil {
		return nil, false, err
	}
	var idx index
	if err := json.Unmarshal(b, &idx); err != nil {
		return nil, false, fmt.Errorf("the index is not JSON: %w", err)
	}
	if idx.ManifestVersion != 1 {
		return nil, false, fmt.Errorf("the index is manifestVersion %d, not 1", idx.ManifestVersion)
	}
	if len(idx.Hooks) > maxEntries {
		idx.Hooks = idx.Hooks[:maxEntries]
	}
	entries := make([]*entity.HookCatalogEntry, len(idx.Hooks))
	unfetched := make([]bool, len(idx.Hooks))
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
				unfetched[i] = errors.As(err, new(fetchError))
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
	return out, slices.Contains(unfetched, true), nil
}

// entry reads one hook.json, and its icon.
func (c *controller) entry(ctx context.Context, manifest string) (*entity.HookCatalogEntry, error) {
	u, err := c.inside(c.index, manifest)
	if err != nil {
		return nil, err
	}
	b, err := c.get(ctx, u.String(), maxManifest, true)
	if err != nil {
		return nil, fetchError{err}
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
	}
	if len(h.Setup) > 0 && string(h.Setup) != "null" {
		setup, err := setupOf(h.Setup, h.Inputs)
		if err != nil {
			zlog.Warn().Err(err).Str("manifest", manifest).Msg("hookcatalog: left a hook's setup out")
		}
		e.Setup = setup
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

// icon is a hook's icon as a data: URI, or "" when it cannot be read or is
// over hookrunner.MaxIconSize, as an installed hook's is: it is sent with
// every hook listed. It is shown only in an <img>, where an SVG cannot run
// script.
func (c *controller) icon(ctx context.Context, manifest *url.URL, ref string) string {
	kind := map[string]string{".svg": "image/svg+xml", ".png": "image/png"}[strings.ToLower(path.Ext(ref))]
	if kind == "" {
		return ""
	}
	u, err := c.inside(manifest, ref)
	if err != nil {
		return ""
	}
	b, err := c.get(ctx, u.String(), hookrunner.MaxIconSize, true)
	if err != nil {
		return ""
	}
	uri := "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(b)
	if len(uri) > hookrunner.MaxIconSize {
		return ""
	}
	return uri
}

// inside resolves ref against base, refusing anything outside the index's
// folder: a catalog names its own files, never another site's.
func (c *controller) inside(base *url.URL, ref string) (*url.URL, error) {
	r, err := url.Parse(ref)
	if err != nil || r.IsAbs() || r.Host != "" || strings.HasPrefix(ref, "/") {
		return nil, fmt.Errorf("%q is not a path inside the catalog", ref)
	}
	u := base.ResolveReference(r)
	if !c.within(u) {
		return nil, fmt.Errorf("%q is not a path inside the catalog", ref)
	}
	return u, nil
}

// within says u is in the index's folder, on its host. A path that is not
// already clean, such as an escaped "%2e%2e" that the server would resolve,
// is refused.
func (c *controller) within(u *url.URL) bool {
	root := path.Dir(c.index.Path) + "/"
	if root == "//" {
		root = "/"
	}
	return u.Host == c.index.Host && u.Scheme == c.index.Scheme && path.Clean(u.Path) == u.Path &&
		strings.HasPrefix(u.Path, root)
}

// The limits of a hook's setup, as the hooks catalog's own check sets them.
const (
	maxVendor   = 64
	maxSteps    = 12
	maxText     = 512
	maxTemplate = 4096
	maxVendorEv = 64
)

type setupJSON struct {
	Vendor string     `json:"vendor"`
	Docs   string     `json:"docs"`
	Steps  []stepJSON `json:"steps"`
}

type stepJSON struct {
	Text     string    `json:"text"`
	Copy     *string   `json:"copy"`
	Events   *[]string `json:"events"`
	Input    *string   `json:"input"`
	Template *string   `json:"template"`
	Language *string   `json:"language"`
}

// setupOf is a hook's setup, checked by the rules the hooks catalog checks it
// by; a setup breaking any of them is refused whole, and the hook's page
// links its folder instead.
func setupOf(raw json.RawMessage, inputs []hookrunner.Input) (*entity.HookSetup, error) {
	var s setupJSON
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("setup: %w", err)
	}
	if s.Vendor == "" || len(s.Vendor) > maxVendor {
		return nil, fmt.Errorf("setup: vendor is 1 to %d bytes", maxVendor)
	}
	if !strings.HasPrefix(s.Docs, "https://") || len(s.Docs) > maxText || strings.ContainsFunc(s.Docs, unicode.IsSpace) {
		return nil, errors.New("setup: docs is the https URL of the vendor's documentation")
	}
	if _, err := absolute(s.Docs); err != nil {
		return nil, errors.New("setup: docs is the https URL of the vendor's documentation")
	}
	if len(s.Steps) == 0 || len(s.Steps) > maxSteps {
		return nil, fmt.Errorf("setup: steps lists 1 to %d steps", maxSteps)
	}
	out := &entity.HookSetup{Vendor: s.Vendor, Docs: s.Docs, Steps: make([]entity.HookSetupStep, len(s.Steps))}
	for i, st := range s.Steps {
		step, err := stepOf(st, inputs)
		if err != nil {
			return nil, fmt.Errorf("setup: step %d: %w", i+1, err)
		}
		out.Steps[i] = step
	}
	return out, nil
}

func stepOf(st stepJSON, inputs []hookrunner.Input) (entity.HookSetupStep, error) {
	out := entity.HookSetupStep{Text: st.Text}
	if strings.TrimSpace(st.Text) == "" || len(st.Text) > maxText {
		return out, fmt.Errorf("text is 1 to %d bytes", maxText)
	}
	if strings.ContainsAny(st.Text, "<[") {
		return out, errors.New(`text is markdown with bold and code only: no "<" or "["`)
	}
	if st.Copy != nil {
		if *st.Copy == "" || len(*st.Copy) > maxText {
			return out, fmt.Errorf("copy is 1 to %d bytes", maxText)
		}
		if err := fills(*st.Copy, inputs); err != nil {
			return out, fmt.Errorf("copy %w", err)
		}
		out.Copy = *st.Copy
	}
	if st.Events != nil {
		ev := *st.Events
		if len(ev) == 0 || len(ev) > maxVendorEv || slices.ContainsFunc(ev, func(n string) bool { return n == "" || len(n) > maxText }) {
			return out, fmt.Errorf("events lists 1 to %d of the vendor's event names", maxVendorEv)
		}
		out.Events = ev
	}
	if st.Input != nil {
		if !slices.ContainsFunc(inputs, func(in hookrunner.Input) bool { return in.Name == *st.Input }) {
			return out, fmt.Errorf("input %q is not an input the hook declares", *st.Input)
		}
		out.Input = *st.Input
	}
	switch {
	case st.Template == nil && st.Language == nil:
	case st.Template == nil || st.Language == nil:
		return out, errors.New("template and language go together")
	case *st.Template == "" || len(*st.Template) > maxTemplate:
		return out, fmt.Errorf("template is 1 to %d bytes", maxTemplate)
	case *st.Language == "" || strings.ContainsFunc(*st.Language, func(r rune) bool { return r < 'a' || r > 'z' }):
		return out, errors.New(`language names the template's language, such as "json"`)
	default:
		if err := fills(*st.Template, inputs); err != nil {
			return out, fmt.Errorf("template %w", err)
		}
		out.Template, out.Language = *st.Template, *st.Language
	}
	return out, nil
}

// fills checks the {{input.NAME}} a value has the page fill in: each names
// an input the hook declares, and never a secret, which no step shows.
func fills(v string, inputs []hookrunner.Input) error {
	const open = "{{input."
	for {
		at := strings.Index(v, open)
		if at < 0 {
			return nil
		}
		v = v[at+len(open):]
		end := strings.Index(v, "}}")
		if end < 0 {
			return errors.New("opens {{input. and never closes it")
		}
		name := v[:end]
		i := slices.IndexFunc(inputs, func(in hookrunner.Input) bool { return in.Name == name })
		switch {
		case i < 0:
			return fmt.Errorf("fills in {{input.%s}}, not an input the hook declares", name)
		case inputs[i].Secret:
			return fmt.Errorf("fills in {{input.%s}}, a secret, which no step shows", name)
		}
		v = v[end:]
	}
}

// get reads a URL, failing on any answer but 200 or a body over max. A
// catalog file is followed only by redirects staying inside the catalog; a
// release, by those staying on https, as GitHub's go to its file host.
func (c *controller) get(ctx context.Context, u string, max int64, catalogFile bool) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	client := *c.client
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		switch {
		case len(via) >= maxRedirects:
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		case catalogFile && !c.within(req.URL):
			return fmt.Errorf("refused a redirect out of the catalog, to %s", req.URL.Redacted())
		case via[0].URL.Scheme == "https" && req.URL.Scheme != "https":
			return fmt.Errorf("refused a redirect from https to %s", req.URL.Redacted())
		}
		return nil
	}
	res, err := client.Do(req)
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

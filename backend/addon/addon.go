// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package addon is how a feature adds itself to the server as an add-on.
//
// An add-on registers itself from an init function. A server links the
// add-ons it imports, and nothing else: one in this repository lives in
// backend/addons/<name>, and one from another repository is built into a
// server that imports it. The registry starts empty, so a server with no
// add-on behaves exactly as one without this package.
//
// An add-on's config block is seeded, and so listed on the admin's config
// page, like core's. Its enabled field is what turns it on: Build runs only
// then, at start. Its tables are migrated whether it is on or not, so turning
// it on needs nothing else.
package addon

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/gofiber/fiber/v3"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// AddOn is what an add-on gives the server.
type AddOn struct {
	// Name is the add-on's name: lower case letters and digits, starting
	// with a letter. Its tables are addon_<Name>_<table, plural>.
	Name string
	// Block is the config block the add-on reads, at the top level like
	// core's; its enabled field turns the add-on on.
	Block string
	// Defaults is the block's yaml, seeded where the server's config has no
	// such block. enabled is false in it, or left out: Register refuses an
	// add-on that would turn itself on, since an admin turns it on. A
	// ${VAR:default} placeholder is filled in from the environment, as in the
	// server's own yaml. The admin page shows every field in clear but those
	// whose name holds secret, password, token, privateKey or apiKey: name a
	// secret so.
	Defaults []byte
	// Models are the add-on's tables, migrated with core's.
	Models []any
	// Check refuses a config the add-on would not start with; nil accepts
	// any. It runs whether the add-on is on or not, so an admin cannot save
	// a block that would stop the next start.
	Check func(c Config) error
	// Build makes the add-on's parts on the server's services; it runs only
	// when the add-on is on.
	Build func(h Host) (Parts, error)
}

// Config reads the server's config.
type Config interface {
	// Populate reads a block into v, as yaml.
	Populate(block string, v any) error
}

// Host is what the server builds an add-on's parts from.
type Host struct {
	Config Config
	// DB is the server's database, in the transaction ctx carries if any.
	DB func(ctx context.Context) *gorm.DB
	// NextID is a new id, unique across the server's instances.
	NextID func() int64
	// Origin is the web app's, which the add-on's links start with.
	Origin string
	// UserID is the signed-in user's id, in a request to one of the add-on's
	// routes.
	UserID func(c fiber.Ctx) string
	// CanOpenWorkspace is nil when the user may open the workspace, by the
	// check the server's own routes make, and an error when not, which a
	// route answers as not found. A route that takes a workspace id makes it
	// before it reads or writes anything of that workspace's.
	CanOpenWorkspace func(ctx context.Context, userID string, workspaceID int64) error
}

// Parts are what an add-on adds to the server. Their zero value adds
// nothing.
type Parts struct {
	// Routes registers routes on the signed-in /api/v1 router.
	Routes func(r fiber.Router)
	// Start begins the add-on's background work, until ctx ends.
	Start func(ctx context.Context) error
	// Stop waits for that work to finish, within ctx.
	Stop func(ctx context.Context) error
}

var (
	mu       sync.Mutex
	registry []AddOn
)

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9]{0,30}$`)

// Register adds an add-on to the server. It panics on an add-on that is not
// valid, or whose name or block another has: like a package that registers
// a database driver twice, that is a mistake in the build, not at run time.
func Register(a AddOn) {
	mu.Lock()
	defer mu.Unlock()
	if err := check(a, registry); err != nil {
		panic("addon: " + err.Error())
	}
	registry = append(registry, a)
}

// Registered lists the add-ons, in the order they registered.
func Registered() []AddOn {
	mu.Lock()
	defer mu.Unlock()
	return slices.Clone(registry)
}

// Reset empties the registry, for a test.
func Reset() {
	mu.Lock()
	defer mu.Unlock()
	registry = nil
}

// Enabled is whether an add-on is on: its block's enabled field.
func Enabled(c Config, a AddOn) (bool, error) {
	var b struct {
		Enabled bool `yaml:"enabled"`
	}
	if err := c.Populate(a.Block, &b); err != nil {
		return false, fmt.Errorf("%s: %w", a.Block, err)
	}
	return b.Enabled, nil
}

// TablePrefix is the prefix every table of the add-on's carries.
func TablePrefix(name string) string { return "addon_" + name + "_" }

// check refuses an add-on that is not valid, or that clashes with one of
// those registered before it.
func check(a AddOn, before []AddOn) error {
	if !namePattern.MatchString(a.Name) {
		return fmt.Errorf("%q is not an add-on name: lower case letters and digits, starting with a letter", a.Name)
	}
	if a.Block == "" {
		return fmt.Errorf("%s names no config block", a.Name)
	}
	if a.Build == nil {
		return fmt.Errorf("%s has no Build", a.Name)
	}
	for _, b := range before {
		if b.Name == a.Name {
			return fmt.Errorf("%s is registered twice", a.Name)
		}
		if b.Block == a.Block {
			return fmt.Errorf("%s and %s both read the %s block", b.Name, a.Name, a.Block)
		}
	}
	if a.Defaults != nil {
		// A map, not a bool: enabled may be a placeholder, which the
		// environment fills in; the server checks it at start.
		def := map[string]any{}
		if err := yaml.Unmarshal(a.Defaults, &def); err != nil {
			return fmt.Errorf("%s's defaults: %w", a.Name, err)
		}
		if def["enabled"] == true {
			return fmt.Errorf("%s's defaults turn it on: an admin does that", a.Name)
		}
	}
	prefix := TablePrefix(a.Name)
	cache := &sync.Map{}
	for _, m := range a.Models {
		s, err := schema.Parse(m, cache, schema.NamingStrategy{})
		if err != nil {
			return fmt.Errorf("%s: %w", a.Name, err)
		}
		if !strings.HasPrefix(s.Table, prefix) || len(s.Table) == len(prefix) {
			return fmt.Errorf("%s's table %s does not start with %s", a.Name, s.Table, prefix)
		}
	}
	return nil
}

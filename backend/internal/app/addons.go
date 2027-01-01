// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/appconfig"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	handlerapi "github.com/agentrq/agentrq/backend/internal/handler/api"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// offByDefault is the block an add-on without defaults is seeded with.
var offByDefault = []byte("enabled: false\n")

// withAddOnDefaults lays each add-on's defaults under the config, so its
// block is seeded, and listed on the admin's config page, like core's.
func withAddOnDefaults(c config.Service) (config.Service, error) {
	all := addon.Registered()
	if len(all) == 0 {
		return c, nil
	}
	// Before seeding: an add-on's defaults would be merged into the block.
	if err := checkAddOnBlocks(); err != nil {
		return nil, err
	}
	blocks := make(map[string][]byte, len(all))
	for _, a := range all {
		blocks[a.Block] = offByDefault
		if a.Defaults != nil {
			blocks[a.Block] = a.Defaults
		}
	}
	return config.Defaults(c, blocks)
}

// addOnBlocks are the add-ons' blocks, by key, for the admin's config page:
// which add-on reads each, its license, and the env var that turns it on in
// this start, which is read here alone.
func addOnBlocks() map[string]entity.AppConfigurationAddOn {
	out := map[string]entity.AppConfigurationAddOn{}
	for _, a := range addon.Registered() {
		out[a.Block] = entity.AppConfigurationAddOn{
			Name: a.Name, License: a.License, LicenseURL: a.LicenseURL,
			LicenseEmail: a.LicenseEmail, LicenseSubject: a.LicenseSubject,
			LicenseField: a.LicenseField,
			EnabledEnv:   enabledByEnv(a),
		}
	}
	return out
}

// serverLicensed is whether l, the server's license as it is now, covers the
// add-on that reads block, by that add-on's own word. A server that is locked
// or has no key covers none, nor does one whose add-on panics.
func serverLicensed(l license.Service, block string) (covered bool) {
	if l == nil {
		return false
	}
	key := licenseKey(l)
	if key == "" || l.State(context.Background()).Locked {
		return false
	}
	for _, a := range addon.Registered() {
		if a.Block == block && a.LicensedBy != nil {
			defer recovery.Log("LicensedBy of the add-on " + a.Name)
			return a.LicensedBy(licenseEdition(l), key, licenseNamesOf(l))
		}
	}
	return false
}

// enabledByEnv is the add-on's EnabledEnv when it turns the add-on on, and
// empty otherwise. One that can't be read turns nothing on: a typo there must
// not stop the server.
func enabledByEnv(a addon.AddOn) string {
	if a.EnabledEnv == "" {
		return ""
	}
	on, err := config.EnvSwitch(a.EnabledEnv)
	if err != nil {
		zlog.Warn().Err(err).Str("addon", a.Name).Str("env", a.EnabledEnv).Msg("[app] ignored the env var that turns the add-on on")
	}
	if !on {
		return ""
	}
	return a.EnabledEnv
}

// addOnAdoptions are the settings the add-ons take over from other blocks.
func addOnAdoptions() []appconfig.Adoption {
	var out []appconfig.Adoption
	for _, a := range addon.Registered() {
		for _, d := range a.Adopts {
			out = append(out, appconfig.Adoption{FromBlock: d.Block, From: strings.Split(d.Path, "."), Block: a.Block, To: strings.Split(d.To, ".")})
		}
	}
	return out
}

// recordAddOnsOn is what records, once the server listens, that it runs with
// the built add-ons on; nil with no stored config.
func recordAddOnsOn(ctx context.Context, stored appconfig.Controller, built []builtAddOn) func() error {
	if stored == nil {
		return nil
	}
	var blocks []string
	for _, a := range addon.Registered() {
		if slices.Contains(addOnNames(built), a.Name) {
			blocks = append(blocks, a.Block)
		}
	}
	return func() error {
		appconfig.RecordAddOnsOn(ctx, stored, blocks)
		return nil
	}
}

// addOnsBuilt tells the admin's config page why each add-on that is turned on
// is off in this start, by name in off.
func addOnsBuilt(stored appconfig.Controller, off map[string]string) {
	if stored == nil {
		return
	}
	reasons := map[string]string{}
	for _, a := range addon.Registered() {
		reasons[a.Block] = off[a.Name]
	}
	stored.AddOnsBuilt(reasons)
}

// addOnModels are the add-ons' tables, migrated whether an add-on is on or
// not, so turning it on needs no migration.
func addOnModels() []any {
	var models []any
	for _, a := range addon.Registered() {
		models = append(models, a.Models...)
	}
	return models
}

// serviceBlocks are the blocks the services they configure read themselves.
var serviceBlocks = []string{"artifacts", "postgres", "pubsub", "s3", "sqlite"}

// checkAddOnBlocks refuses an add-on that reads a block core or a service
// reads.
func checkAddOnBlocks() error {
	core := coreBlocks(&Config{})
	for _, a := range addon.Registered() {
		if _, ok := core[a.Block]; ok || slices.Contains(serviceBlocks, a.Block) {
			return fmt.Errorf("add-on %s reads %s, one of the server's own blocks", a.Name, a.Block)
		}
	}
	return nil
}

// checkAddOns refuses a config an add-on would not start with, or one that
// reads a block core or a service reads. It runs on every save and at start.
func checkAddOns(c config.Service) error {
	if err := checkAddOnBlocks(); err != nil {
		return err
	}
	for _, a := range addon.Registered() {
		if _, err := addon.Enabled(c, a); err != nil {
			return err
		}
		if err := checkFilesLike(a); err != nil {
			return err
		}
		if err := checkAddOnBlock(a.Block, c); err != nil {
			return err
		}
	}
	if err := checkOneSignsIn(c); err != nil {
		return err
	}
	return checkOneAuthorizes(c)
}

// checkAddOnBlock is the own check of the add-on that reads block.
func checkAddOnBlock(block string, c config.Service) error {
	for _, a := range addon.Registered() {
		if a.Block == block && a.Check != nil {
			return a.Check(c)
		}
	}
	return nil
}

// builtAddOn is an add-on that is on, and its parts.
type builtAddOn struct {
	name  string
	parts addon.Parts
}

// buildAddOns builds the add-ons that are on, once the config passes their
// checks: one stored before an add-on was linked was never checked for it. off
// is why each one that is turned on and the server starts without is off.
func buildAddOns(c config.Service, host func(addon.AddOn) (addon.Host, error)) (built []builtAddOn, off map[string]string, err error) {
	if err := checkAddOns(c); err != nil {
		return nil, nil, err
	}
	off = map[string]string{}
	for _, a := range addon.Registered() {
		// checkAddOns read it already.
		if on, _ := addon.Enabled(c, a); !on {
			continue
		}
		h, err := host(a)
		if err != nil {
			return nil, nil, fmt.Errorf("add-on %s: %w", a.Name, err)
		}
		parts, err := a.Build(h)
		if errors.Is(err, addon.ErrNotLicensed) {
			zlog.Warn().Err(err).Str("addon", a.Name).Msg("[app] add-on off: the server's license does not cover it")
			off[a.Name] = offReason(a.Name, err, addon.ErrNotLicensed)
			continue
		}
		if errors.Is(err, addon.ErrDependencyOff) {
			zlog.Warn().Err(err).Str("addon", a.Name).Msg("[app] add-on off: an add-on it needs is off")
			off[a.Name] = offReason(a.Name, err, addon.ErrDependencyOff)
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("add-on %s: %w", a.Name, err)
		}
		if err := checkAddOnParts(a.Name, parts, built); err != nil {
			return nil, nil, err
		}
		if err := checkAddOnAuthn(a, parts.Authn); err != nil {
			return nil, nil, err
		}
		if err := checkAddOnAuthz(a, parts.Authz); err != nil {
			return nil, nil, err
		}
		built = append(built, builtAddOn{name: a.Name, parts: parts})
		zlog.Info().Str("addon", a.Name).Msg("[app] add-on on")
	}
	return built, off, nil
}

// offReason is err, why the server starts without the add-on name, as the admin
// page says it in a sentence of its own: less the add-on's name in front, and
// kind, which only sorts the error. The log has all of it.
func offReason(name string, err, kind error) string {
	return strings.Replace(strings.TrimPrefix(err.Error(), name+": "), ": "+kind.Error(), "", 1)
}

// addOnNames are the names of the add-ons that are on, which the web app
// shows.
func addOnNames(built []builtAddOn) []string {
	names := make([]string, 0, len(built))
	for _, b := range built {
		names = append(names, b.name)
	}
	return names
}

// linkedAddOnNames are the names of every add-on linked into the server,
// on or off, in the order they registered.
func linkedAddOnNames(all []addon.AddOn) []string {
	names := make([]string, 0, len(all))
	for _, a := range all {
		names = append(names, a.Name)
	}
	return names
}

// addOnRoutes are the add-ons' routes, which the API adds after all of its
// own: a path or middleware of an add-on's never takes over a core route.
func addOnRoutes(built []builtAddOn) []handlerapi.AddOnRoutes {
	var routes []handlerapi.AddOnRoutes
	for _, b := range built {
		if b.parts.Routes != nil {
			routes = append(routes, handlerapi.AddOnRoutes{AddOn: b.name, Add: b.parts.Routes})
		}
	}
	return routes
}

// addOnPublicRoutes are the add-ons' routes that need no sign-in.
func addOnPublicRoutes(built []builtAddOn) []handlerapi.AddOnRoutes {
	var routes []handlerapi.AddOnRoutes
	for _, b := range built {
		if b.parts.PublicRoutes != nil {
			routes = append(routes, handlerapi.AddOnRoutes{AddOn: b.name, Add: b.parts.PublicRoutes})
		}
	}
	return routes
}

// addOnAdminRoutes are the add-ons' routes for the admin pages.
func addOnAdminRoutes(built []builtAddOn) []handlerapi.AddOnRoutes {
	var routes []handlerapi.AddOnRoutes
	for _, b := range built {
		if b.parts.AdminRoutes != nil {
			routes = append(routes, handlerapi.AddOnRoutes{AddOn: b.name, Add: b.parts.AdminRoutes})
		}
	}
	return routes
}

// addOnStopTimeout bounds the wait for the add-ons that started when a later
// one fails to.
const addOnStopTimeout = 10 * time.Second

// startAddOns starts the add-ons' background work, until ctx ends. When one
// fails to start, it cancels ctx and waits for those started before it, so
// none is left running behind a server that did not start.
func startAddOns(ctx context.Context, cancel context.CancelFunc, built []builtAddOn) error {
	for i, b := range built {
		if b.parts.Start == nil {
			continue
		}
		if err := b.parts.Start(ctx); err != nil {
			err = fmt.Errorf("add-on %s: %w", b.name, err)
			cancel()
			stopCtx, stopCancel := context.WithTimeout(context.Background(), addOnStopTimeout)
			defer stopCancel()
			return errors.Join(err, stopAddOns(stopCtx, built[:i]))
		}
	}
	return nil
}

// stopAddOns waits for the add-ons' background work, within ctx.
func stopAddOns(ctx context.Context, built []builtAddOn) error {
	var errs []error
	for _, b := range built {
		if b.parts.Stop == nil {
			continue
		}
		if err := b.parts.Stop(ctx); err != nil {
			errs = append(errs, fmt.Errorf("add-on %s: %w", b.name, err))
		}
	}
	return errors.Join(errs...)
}

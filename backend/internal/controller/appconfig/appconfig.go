// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package appconfig keeps the server's config in the database, where the
// operator changes it from the admin pages. Each block of the yaml config is
// one row, seeded from yaml and env vars the first time the server starts
// without it; after that the row wins over both. A change takes effect when
// the server next starts.
package appconfig

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/appconfigs"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/region"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

const (
	errNotJSONObject err = "not a JSON object"
)

var (
	// envOnlyBlocks never go in the database: it takes the database's own
	// settings to read it, and idgen's node and cluster's instance id and
	// address must differ on every instance while the database is shared.
	envOnlyBlocks = []string{"cluster", "idgen", "postgres", "sqlite"}
	// envOnlyFields stay in env vars too: the key the rows are encrypted
	// with, the root token the admin pages are signed in with, which of the
	// regions this server is in, which differs where the list is the same,
	// and the MCP servers' host, which the proxy in front is set up with too
	// and hands every instance in env vars. secretsEncryptionOtherKey is no
	// setting any more, and is kept out all the same.
	envOnlyFields = map[string][]string{"auth": {"rootAccessToken", "secretsEncryptionKey", "secretsEncryptionOtherKey"}, "mcp": {"host"}, "regions": {"current", "home"}}
)

// SecretMask stands in for a secret that is set: a secret is never sent out,
// and a save that sends the mask back, or leaves the field out, keeps it.
const SecretMask = "••••••••"

type (
	// Controller reads and writes the stored config.
	Controller interface {
		// Load seeds every block the database lacks from the yaml config,
		// brings the others and the settings add-ons adopt up to date, and
		// returns that config with the stored blocks laid over it. It refuses
		// a new server whose secrets are blank or an example from a guide, and
		// gives one that has run before new ones.
		Load(ctx context.Context) (config.Service, error)
		// Stored is the yaml config with the stored blocks laid over it, as
		// they are: nothing is seeded or brought up to date.
		Stored(ctx context.Context) (config.Service, error)
		// Follow puts in use what is stored for the block key, when another
		// server saved it.
		Follow(ctx context.Context, key string) error
		// AddOnsOn records that the server runs with the add-ons reading
		// blocks on: from here on Load leaves what they adopted as it is.
		AddOnsOn(ctx context.Context, blocks []string) error
		// AddOnsBuilt tells List why each add-on that is turned on is off in
		// this start, by block.
		AddOnsBuilt(off map[string]string)
		// AccountsUnused tells List how many accounts are kept and cannot
		// sign in, on the auth block.
		AccountsUnused(n int64)
		List(ctx context.Context) ([]entity.AppConfiguration, error)
		// Update replaces a block, once the config it makes passes Check. The
		// config it replaces is kept in the history.
		Update(ctx context.Context, rq entity.UpdateAppConfigurationRequest) (*entity.AppConfiguration, error)
		// Histories lists the replaced versions still kept, newest first.
		Histories(ctx context.Context) (*entity.AppConfigurationHistories, error)
		// Rollback puts a replaced version back, as a new version, once it
		// passes Check.
		Rollback(ctx context.Context, rq entity.RollbackAppConfigurationRequest) (*entity.RollbackAppConfigurationResponse, error)
	}

	Params struct {
		DB dbconn.DBConn
		// Base is the config read from yaml and env vars.
		Base config.Service
		// Key encrypts the rows: auth.secretsEncryptionKey, 32 bytes.
		Key string
		// OtherKey, when set, opens the rows Key does not, while the key
		// changes.
		OtherKey string
		// Check refuses a config the server could not start with.
		Check func(config.Service) error
		// Starts, when set, refuses what the server would not start on. Load
		// asks it before it writes, inside its transaction: it reads no
		// database.
		Starts func(config.Service) error
		// AddOns are the add-ons' blocks, by key. One with an EnabledEnv is
		// on in every config the controller makes, whatever is stored.
		AddOns map[string]entity.AppConfigurationAddOn
		// ServerLicensed, if set, is whether the server's license, as it is
		// now, covers the add-on reading block. It is asked at each List and
		// Update, for the add-ons with a LicenseField.
		ServerLicensed func(block string) bool
		// Adopts are the settings the add-ons take over, in or out of use.
		Adopts []Adoption
		// CheckAddOn, if set, refuses a config the add-on reading block would
		// not start with. Unlike Check it runs in a transaction, so it never
		// reads the database.
		CheckAddOn func(block string, next config.Service) error
		// AppURL, if set, is the web app's address under a config.
		AppURL func(config.Service) string
		// SignInURLs, if set, are the web app's addresses a sign-in finishes
		// at under a config.
		SignInURLs func(config.Service) []string
		// DefaultBaseURL, if set, is the address app.baseUrl left at its
		// default takes under a config, none where that is the default
		// itself, and whether app.baseUrl is left so.
		DefaultBaseURL func(config.Service) (url string, inUse bool)
		// Saved, if set, is told of each block saved, with the config it
		// makes, and is true where all of the server uses it from then on.
		// Any other block waits for a restart.
		Saved func(key string, next config.Service) bool
	}

	controller struct {
		db     dbconn.DBConn
		repo   appconfigs.Repository
		base   config.Service
		key    string
		other  string
		check  func(config.Service) error
		starts func(config.Service) error
		addOns map[string]entity.AppConfigurationAddOn
		// built guards what AddOnsBuilt writes in addOns.
		built sync.RWMutex
		// held are the add-ons settled holds back, by block, and why. Load
		// alone writes it, before anything else reads it.
		held   map[string]string
		adopts []Adoption
		// checkAddOn is Params.CheckAddOn.
		checkAddOn func(string, config.Service) error
		// licensed is Params.ServerLicensed.
		licensed func(block string) bool

		appURL func(config.Service) string
		signIn func(config.Service) []string
		defURL func(config.Service) (string, bool)
		saved  func(key string, next config.Service) bool
		// running is what this process runs with.
		running inUse
		// telling holds one block at a time put in use, and told counts them:
		// see Follow.
		telling sync.Mutex
		told    int
		// handed is each block as Params.Saved last got it, taken or not.
		handed map[string]map[string]any
		// renewed are the secrets this process made at its start, as
		// block.setting. Load alone writes it, before anything else reads it.
		renewed []string
		// unused is what AccountsUnused was told.
		unused atomic.Int64
	}
)

// New returns the controller, refusing a key AES-256 cannot use.
func New(p Params) (Controller, error) {
	if len(p.Key) != 32 {
		return nil, fmt.Errorf("auth.secretsEncryptionKey: the config is encrypted with it, so it must be 32 bytes, not %d", len(p.Key))
	}
	if p.OtherKey != "" && len(p.OtherKey) != 32 {
		return nil, fmt.Errorf("the other encryption key: what it opens was encrypted with a key of 32 bytes, not %d", len(p.OtherKey))
	}
	return &controller{other: p.OtherKey, db: p.DB, repo: appconfigs.New(p.DB), base: p.Base, key: p.Key, check: p.Check, starts: p.Starts, addOns: maps.Clone(p.AddOns), adopts: p.Adopts, checkAddOn: p.CheckAddOn, licensed: p.ServerLicensed, appURL: p.AppURL, signIn: p.SignInURLs, defURL: p.DefaultBaseURL, saved: p.Saved}, nil
}

// Keys lists the blocks kept in the database.
func (c *controller) keys() []string {
	return slices.DeleteFunc(c.base.Keys(), func(k string) bool { return slices.Contains(envOnlyBlocks, k) })
}

// yamlBlock is a block as yaml and env vars have it, without the fields kept
// in env vars.
func (c *controller) yamlBlock(key string) (map[string]any, error) {
	block := map[string]any{}
	if err := c.base.Populate(key, &block); err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	return strip(key, block), nil
}

func (c *controller) Load(ctx context.Context) (config.Service, error) {
	if err := c.checkNewServer(ctx); err != nil {
		return nil, err
	}
	var logs []func()
	err := c.repo.Change(ctx, func(rows []model.AppConfiguration) ([]model.AppConfiguration, error) {
		up, err := c.settled(ctx, rows)
		if err == nil && len(up.changed) > 0 {
			// Refused, nothing is written.
			err = c.startsOn(append(slices.Clone(rows), up.changed...))
		}
		logs, c.renewed = up.logs, up.renewed
		return up.changed, err
	})
	if err != nil {
		return nil, err
	}
	for _, log := range logs {
		log()
	}
	if security.IsPublishedKey(c.key) {
		zlog.Warn().Msg("config: the server has no encryption key of its own: set one, " +
			"see https://github.com/agentrq/agentrq/blob/main/docs/ENCRYPTION_KEY.md")
	}
	for block, reason := range c.held {
		zlog.Warn().Str("block", block).Str("env", c.enabledEnv(block)).Str("reason", reason).
			Msg("config: the add-on the env var turns on refuses its settings: the server starts without it")
	}
	cfg, err := c.Stored(ctx)
	if err == nil {
		c.running.started(c.keys(), cfg)
	}
	return cfg, err
}

func (c *controller) Stored(ctx context.Context) (config.Service, error) {
	_, stored, err := c.stored(ctx)
	if err != nil {
		return nil, err
	}
	return c.overlay(stored)
}

// settled is upToDate with the add-ons held back that would stop the start: the
// server starts without them, on the settings it has used so far, and the
// admin's page, where they are mended, says why. Each is let on that makes
// none refuse the config that did not without it.
func (c *controller) settled(ctx context.Context, rows []model.AppConfiguration) (update, error) {
	c.held = map[string]string{}
	up, err := c.upToDate(ctx, rows)
	if err != nil || len(up.refused) == 0 {
		return up, err
	}
	off := up.mayHold
	for _, block := range off {
		c.held[block] = ""
	}
	up, _ = c.upToDate(ctx, rows) // read above
	for i := 0; i < len(off); {
		block := off[i]
		delete(c.held, block)
		next, _ := c.upToDate(ctx, rows)
		if reason := newlyRefused(block, up.refused, next.refused); reason != "" {
			c.held[block] = reason
			i++
			continue
		}
		// Another may only need this one on.
		up, off, i = next, slices.Delete(off, i, i+1), 0
	}
	return up, nil
}

// newlyRefused is why the add-on reading block can't be let on: it, or else
// another, refuses the config now that did not before.
func newlyRefused(block string, before, now map[string]string) string {
	added := maps.Clone(now)
	maps.DeleteFunc(added, func(other, _ string) bool { _, ok := before[other]; return ok })
	if reason, ok := added[block]; ok {
		return reason
	}
	for _, other := range slices.Sorted(maps.Keys(added)) {
		return fmt.Sprintf("with it on, %s refuses its settings: %s", other, added[other])
	}
	return ""
}

// overlay is the config with blocks laid over yaml's, and each add-on an env
// var turned on, on, but for those held back.
func (c *controller) overlay(blocks map[string][]byte) (config.Service, error) {
	on := map[string][]byte{}
	maps.Copy(on, blocks)
	for _, key := range c.keys() {
		if !c.turnedOn(key) {
			continue
		}
		block, err := decodeObject(blocks[key])
		if err != nil {
			block = map[string]any{}
		}
		block["enabled"] = true
		on[key], _ = json.Marshal(block)
	}
	return config.Overlay(c.base, on)
}

// enabledEnv is the env var that turned the add-on reading the block key on.
func (c *controller) enabledEnv(key string) string {
	if a := c.addOn(key); a != nil {
		return a.EnabledEnv
	}
	return ""
}

// update is what brings the stored config up to date: the rows that change,
// the log lines to write once they are stored, and what judge says of it.
type update struct {
	changed []model.AppConfiguration
	logs    []func()
	refused map[string]string
	mayHold []string
	renewed []string
}

// upToDate brings the stored config up to date with yaml. A block not stored
// yet is yaml's. A stored one takes the settings added to yaml since. Those removed
// are set aside, for an add-on that adopts them, and stay in the row, unread,
// for an older release run again: one missing there it takes from env vars.
func (c *controller) upToDate(ctx context.Context, rows []model.AppConfiguration) (update, error) {
	stored, err := c.decrypt(rows)
	if err != nil {
		return update{}, err
	}
	state, err := adoptions(stored)
	if err != nil {
		return update{}, err
	}
	aside := map[string]map[string]any{}
	if raw, ok := stored[setAsideKey]; ok {
		all, _ := decodeObject(raw)
		for key, block := range all {
			aside[key], _ = block.(map[string]any)
		}
	}

	keys := c.keys()
	was, yaml, blocks := map[string]map[string]any{}, map[string]map[string]any{}, map[string]map[string]any{}
	for key, val := range stored {
		if key != setAsideKey && key != adoptedKey {
			was[key], _ = decodeObject(val)
			blocks[key] = was[key]
		}
	}
	for _, key := range keys {
		if yaml[key], err = c.yamlBlock(key); err != nil {
			return update{}, err
		}
		if _, ok := was[key]; !ok {
			blocks[key] = yaml[key]
			continue
		}
		if kept := setAside(aside[key], was[key], yaml[key]); len(kept) > 0 {
			aside[key] = kept
		}
		blocks[key] = reconcile(was[key], yaml[key])
		fillUnsetSecrets(key, blocks[key], yaml[key])
	}
	moved, skipped := c.adoptAll(blocks, aside, was, yaml, state)
	renewed := renewSecrets(blocks)
	refused, mayHold := c.judge(blocks, state)

	var changed []model.AppConfiguration
	var logs []func()
	for _, key := range keys {
		before := len(changed)
		if changed = c.changedRow(changed, stored, key, withDropped(blocks[key], aside[key], yaml[key])); len(changed) == before {
			continue
		}
		msg := "config: stored the block from yaml and env vars"
		if _, ok := was[key]; ok {
			msg = "config: brought the stored block up to date with yaml"
		}
		logs = append(logs, func() { zlog.Info().Str("block", key).Msg(msg) })
	}
	if len(renewed) > 0 {
		logs = append(logs, func() { logRenewed(ctx, renewed) })
	}
	for _, a := range moved {
		logs = append(logs, func() {
			audit.SuccessFromContext(ctx, audit.AdminConfigAdopt).Str("block", a.Block).Str("setting", strings.Join(a.To, ".")).
				Str("from", a.FromBlock+"."+strings.Join(a.From, ".")).Msg("config: the add-on's block took a setting over")
		})
	}
	for setting, err := range skipped {
		logs = append(logs, func() {
			zlog.Warn().Err(err).Str("setting", setting).Msg("config: the add-on did not take the setting over: it keeps the one it has")
		})
	}
	if len(aside) > 0 {
		changed = c.changedRow(changed, stored, setAsideKey, aside)
	}
	if len(state) > 0 {
		changed = c.changedRow(changed, stored, adoptedKey, state)
	}
	return update{changed, logs, refused, mayHold, renewed}, nil
}

// changedRow is changed and, when block differs from the one stored under
// key, its row.
func (c *controller) changedRow(changed []model.AppConfiguration, stored map[string][]byte, key string, block any) []model.AppConfiguration {
	if next, _ := json.Marshal(block); bytes.Equal(next, stored[key]) {
		return changed
	}
	return append(changed, c.row(key, block))
}

func (c *controller) List(ctx context.Context) ([]entity.AppConfiguration, error) {
	rows, stored, err := c.stored(ctx)
	if err != nil {
		return nil, err
	}
	cfg, err := c.overlay(stored)
	if err != nil {
		return nil, err
	}
	out := make([]entity.AppConfiguration, 0, len(stored))
	for _, key := range c.keys() {
		if val, ok := stored[key]; ok {
			block := c.shown(key, val, cfg)
			block.Revision = revision(rows, key)
			out = append(out, block)
		}
	}
	return out, nil
}

func (c *controller) Update(ctx context.Context, rq entity.UpdateAppConfigurationRequest) (*entity.AppConfiguration, error) {
	if !slices.Contains(c.keys(), rq.Key) {
		return nil, base.ErrNotFound
	}
	block, err := decodeObject(rq.Value)
	if err != nil {
		return nil, &entity.AppConfigurationError{Message: rq.Key + ": the value must be a JSON object"}
	}
	reason, err := reasonFor("", rq.Reason)
	if err != nil {
		return nil, err
	}
	rows, stored, err := c.stored(ctx)
	if err != nil {
		return nil, err
	}
	// A start may have moved settings into the block since the page was
	// opened: its masked secrets would then stand for others.
	rev := revision(rows, rq.Key)
	if rq.Revision != "" && rq.Revision != rev {
		return nil, &entity.AppConfigurationError{Message: errChangedSince.Error()}
	}
	old := map[string]any{}
	if prev, ok := stored[rq.Key]; ok {
		old, _ = decodeObject(prev)
	}
	if err := checkSentSecrets(rq.Key, block); err != nil {
		return nil, err
	}
	if err := c.checkEnabled(rq.Key, block, old); err != nil {
		return nil, err
	}
	// A page opened before an upgrade still sends what yaml has dropped since:
	// as it was, it stays in the row, and an edit to it would be lost.
	raw, _ := c.decrypt(rows) // stored did already
	row, _ := decodeObject(raw[rq.Key])
	yaml, _ := c.yamlBlock(rq.Key) // a bad one stops config.Overlay
	if takeDropped(strip(rq.Key, block), row, yaml) {
		return nil, &entity.AppConfigurationError{Message: errDropped.Error()}
	}
	// One neither has is not stored: it would look like a dropped one, which
	// no page shows and no save removes.
	block = known(block, yaml)
	// A page of a release that sent no revision may be as old.
	for _, a := range c.adopts {
		group := unit(yaml)(a)
		sent, _ := at(block, group)
		if has, _ := at(old, group); a.Block == rq.Key && rq.Revision == "" && mispaired(sent, has) {
			return nil, &entity.AppConfigurationError{Message: errChangedSince.Error()}
		}
	}
	keepSecrets(block, old)
	val, _ := json.Marshal(block)
	same := bytes.Equal(val, stored[rq.Key])
	stored[rq.Key] = val
	next, err := c.overlay(stored)
	if err == nil {
		err = c.check(next)
	}
	// One held off is off in that check: while it, or another beside it,
	// refuses the config with it on, it would stay so.
	if _, held := c.held[rq.Key]; held && err == nil {
		on := maps.Clone(stored)
		on[rq.Key], _ = json.Marshal(put(block, []string{"enabled"}, true))
		with, _ := c.overlay(on) // next was made alike
		err = c.check(with)
	}
	if err != nil {
		return nil, &entity.AppConfigurationError{Message: err.Error()}
	}

	// A save that changes nothing makes no version.
	if !same {
		row := c.blockRow(rows, rq.Key, block)
		if err := c.replace(ctx, rows, []model.AppConfiguration{row}, rq.AdminID, reason); err != nil {
			return nil, err
		}
		rev = row.Nonce
	}
	c.tellSaved(rq.Key, next)
	shown := c.shown(rq.Key, val, next)
	shown.Changes, shown.Revision = changes(old, block), rev
	return &shown, nil
}

// turnedOn is whether an env var has the add-on reading the block key on.
func (c *controller) turnedOn(key string) bool {
	_, held := c.held[key]
	return c.enabledEnv(key) != "" && !held
}

// checkEnabled refuses a save that changes the enabled of an add-on an env var
// turned on: it would do nothing, and look as if it had. One that leaves it out
// keeps it.
func (c *controller) checkEnabled(key string, block, old map[string]any) error {
	env := c.enabledEnv(key)
	next, sent := block["enabled"]
	was, stored := old["enabled"]
	if !stored {
		was = false
	}
	if env == "" || sent && same(next, was) {
		return nil
	}
	if !sent {
		block["enabled"] = was // as it is, for when the variable is gone
		return nil
	}
	return &entity.AppConfigurationError{Message: fmt.Sprintf("%s.enabled: %s turns it on in the server's environment, so it can't be changed here. Remove the variable and restart the server first.", key, env)}
}

// shown is the block key, stored as val, as the admin page is sent it under
// cfg: its secrets masked, with the addresses it decides. In a region, an
// app.baseUrl left at its default is sent empty beside the region's address
// it stands for, so the page shows the address in effect, and a save of the
// empty field keeps the default.
func (c *controller) shown(key string, val []byte, cfg config.Service) entity.AppConfiguration {
	out := entity.AppConfiguration{Key: key, Value: masked(val), Env: c.env(key), AppURL: c.appURLFor(key, cfg), SignInURLs: c.signInURLsFor(key, cfg), AddOn: c.addOn(key), WaitsForRestart: c.waiting(key, cfg)}
	if a := out.AddOn; a != nil && a.LicenseField != "" && c.licensed != nil {
		a.ServerLicensed = c.licensed(key)
	}
	if key == "auth" {
		out.UnusedAccounts = c.unused.Load()
	}
	for _, field := range ownSecrets[key] {
		if slices.Contains(c.renewed, key+"."+field) {
			out.SecretsRenewed = append(out.SecretsRenewed, field)
		}
	}
	out.PublishedEncryptionKey = key == "auth" && security.IsPublishedKey(c.key)
	if key != "app" || c.defURL == nil {
		return out
	}
	url, inUse := c.defURL(cfg)
	if url == "" {
		return out
	}
	out.DefaultBaseURL = url
	if inUse {
		block, _ := decodeObject(out.Value)
		block["baseUrl"] = ""
		out.Value, _ = json.Marshal(block)
	}
	return out
}

// keepSecrets gives each secret in old that block sends back as the mask, or
// leaves out, its stored value; nested blocks alike, and each block in a list
// alike the stored one it is (storedItems). A mask with nothing stored behind
// it is unset. An empty string clears a secret.
func keepSecrets(block, old map[string]any) {
	for k, ov := range old {
		if oldGroup, ok := ov.(map[string]any); ok {
			group, ok := block[k].(map[string]any)
			if _, present := block[k]; !present {
				group, ok = map[string]any{}, true
			}
			if ok {
				keepSecrets(group, oldGroup)
				if len(group) > 0 {
					block[k] = group
				}
			}
		}
	}
	for k, v := range block {
		ov, had := old[k]
		_, wasGroup := ov.(map[string]any)
		switch v := v.(type) {
		case map[string]any:
			if !wasGroup {
				keepSecrets(v, nil)
			}
			continue
		case []any:
			oldList, _ := ov.([]any)
			keepListSecrets(v, oldList)
		}
		switch {
		case v == SecretMask && (!had || wasGroup || !addon.IsSecret(k)):
			block[k] = ""
		case v == SecretMask:
			block[k] = ov
		case addon.IsSecret(k):
			block[k] = typedLike(v, ov)
		}
	}
	for k, ov := range old {
		_, isGroup := ov.(map[string]any)
		if _, present := block[k]; !present && !isGroup && addon.IsSecret(k) {
			block[k] = ov
		}
	}
}

// keepListSecrets is keepSecrets for the blocks in a list, and in the lists
// in it, each paired with the one in its place.
func keepListSecrets(list, old []any) {
	was := storedItems(old, list)
	for i, item := range list {
		switch item := item.(type) {
		case map[string]any:
			keepSecrets(item, was[i])
		case []any:
			var oldItem []any
			if i < len(old) {
				oldItem, _ = old[i].([]any)
			}
			keepListSecrets(item, oldItem)
		}
	}
}

// typedLike is v, sent for a secret stored as was, as the type was has: the
// page, which can't tell a masked number, switch or list, sends a text. A
// number not written as one, such as 0012345, stays the text it is.
func typedLike(v, was any) any {
	if _, ok := v.([]any); ok && was == nil {
		return sentList(v, nil)
	}
	text, isText := v.(string)
	switch was := was.(type) {
	case []any:
		return sentList(v, was)
	case json.Number:
		if n, err := strconv.ParseInt(text, 10, 64); isText && err == nil && strconv.FormatInt(n, 10) == text {
			return json.Number(text)
		}
	case bool:
		if isText && (text == "true" || text == "false") {
			return text == "true"
		}
	}
	return v
}

// sentList is what is sent for a secret list, was: as text, comma separated,
// from the page, which can't tell a masked list from a text. A mask among its
// items stands for those it had.
func sentList(v any, was []any) any {
	list, isList := v.([]any)
	if text, ok := v.(string); ok {
		isList = true
		for _, item := range strings.Split(text, ",") {
			if item = strings.TrimSpace(item); item != "" {
				list = append(list, item)
			}
		}
	}
	if !isList {
		return v
	}
	out := []any{}
	for _, item := range list {
		if item == SecretMask {
			out = append(out, was...)
		} else {
			out = append(out, item)
		}
	}
	return out
}

// storedItems is, for each block in sent, the one in old it is: the one shown
// to the page as it is, as ids may be missing or alike, else the one with its
// id, else an empty one. Several shown alike are paired in order while all are
// still sent; once one is not, nothing tells whose secret another has, and it
// is none's.
func storedItems(old, sent []any) []map[string]any {
	shown := map[string][]map[string]any{}
	for _, item := range old {
		if block, ok := item.(map[string]any); ok {
			val, _ := json.Marshal(block)
			key := string(masked(val))
			shown[key] = append(shown[key], block)
		}
	}
	keys, left := make([]string, len(sent)), map[string]int{}
	for i, item := range sent {
		key, _ := json.Marshal(item)
		keys[i] = string(key)
		left[keys[i]]++
	}
	out := make([]map[string]any, len(sent))
	for i, item := range sent {
		block, _ := item.(map[string]any)
		switch alike := shown[keys[i]]; {
		case len(alike) == 0:
			out[i] = byID(old, block["id"])
		case len(alike) == 1:
			out[i] = alike[0]
		case len(alike) == left[keys[i]]:
			out[i], shown[keys[i]] = alike[0], alike[1:]
			left[keys[i]]--
		}
	}
	return out
}

// byID is the block in list whose id is id, or an empty one when none is, or
// more than one: the secret may be another's.
func byID(list []any, id any) map[string]any {
	var found []map[string]any
	for _, item := range list {
		if item, ok := item.(map[string]any); ok && id != nil && item["id"] == id {
			found = append(found, item)
		}
	}
	if len(found) != 1 {
		return map[string]any{}
	}
	return found[0]
}

// masked is a block with each secret that is set replaced by the mask,
// whatever its type: an env var of digits is read as a number.
func masked(val []byte) json.RawMessage {
	block, _ := decodeObject(val)
	mask(block)
	out, _ := json.Marshal(block)
	return out
}

// mask masks a block's secrets in place. A group is none itself: its settings
// go by their own names.
func mask(block map[string]any) {
	for k, v := range block {
		if group, ok := v.(map[string]any); ok {
			mask(group)
			continue
		}
		if addon.IsSecret(k) {
			if !unset(v) {
				block[k] = SecretMask
			}
			continue
		}
		if list, ok := v.([]any); ok {
			maskList(list)
		}
	}
}

// maskList masks the secrets of the blocks in a list, and in the lists in it.
func maskList(list []any) {
	for _, item := range list {
		switch item := item.(type) {
		case map[string]any:
			mask(item)
		case []any:
			maskList(item)
		}
	}
}

// stored reads every row, and each block in them as decrypt gives it, with
// the settings the server reads. The others, and the rows that are no block,
// are among the rows alone.
func (c *controller) stored(ctx context.Context) ([]model.AppConfiguration, map[string][]byte, error) {
	rows, err := c.repo.List(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("read config: %w", err)
	}
	blocks, err := c.decrypt(rows)
	if err != nil {
		return nil, nil, err
	}
	c.read(blocks)
	return rows, blocks, nil
}

// read leaves of blocks what the server reads: no row that is no block, and no
// setting yaml has dropped.
func (c *controller) read(blocks map[string][]byte) {
	delete(blocks, setAsideKey)
	delete(blocks, adoptedKey)
	for _, key := range c.keys() {
		if val, ok := blocks[key]; ok {
			// A yaml block that can't be read stops config.Overlay, which
			// every caller goes on to.
			yaml, _ := c.yamlBlock(key)
			block, _ := decodeObject(val)
			blocks[key], _ = json.Marshal(known(block, yaml))
		}
	}
}

// startsOn refuses rows, a later one of a key taking the earlier's place, that
// the server would not start on.
func (c *controller) startsOn(rows []model.AppConfiguration) error {
	if c.starts == nil {
		return nil
	}
	blocks, err := c.decrypt(rows)
	if err != nil {
		return err
	}
	c.read(blocks)
	next, err := c.overlay(blocks)
	if err != nil {
		return err
	}
	return c.starts(next)
}

// revision names the block key as it is stored now: its row's nonce, which is
// new at every write and no secret.
func revision(rows []model.AppConfiguration, key string) string {
	for _, r := range rows {
		if r.ConfigKey == key {
			return r.Nonce
		}
	}
	return ""
}

// blockRow is the row a block an admin changed is stored as, with the
// settings its row in rows, read by stored, has and yaml no longer does.
func (c *controller) blockRow(rows []model.AppConfiguration, key string, block map[string]any) model.AppConfiguration {
	was, _ := c.decrypt(slices.DeleteFunc(slices.Clone(rows), func(r model.AppConfiguration) bool { return r.ConfigKey != key }))
	old, _ := decodeObject(was[key])
	yaml, _ := c.yamlBlock(key)
	return c.row(key, withDropped(block, old, yaml))
}

// sealKeys are the keys the rows are encrypted with.
func (c *controller) sealKeys() security.Keys {
	return security.Keys{Current: c.key, Other: c.other}
}

// decrypt is each row's block, by key, without the fields kept in env vars.
func (c *controller) decrypt(rows []model.AppConfiguration) (map[string][]byte, error) {
	out := make(map[string][]byte, len(rows))
	for _, r := range rows {
		plain, err := c.sealKeys().Decrypt(r.Val, r.Nonce)
		if err != nil {
			tried := "auth.secretsEncryptionKey"
			if c.other != "" {
				tried += " or the second key"
			}
			return nil, fmt.Errorf("config %s: cannot decrypt it with %s: %w: it was encrypted with another key. If AGENTRQ_SECRETS_ENCRYPTION_KEY was changed by mistake, put the earlier value back, or empty it if there was none. If the key is being changed, or a backup from before a change was restored, keep the new key, put a comma and the old or the backup's key after it, start the server and run agentrq rekey", r.ConfigKey, tried, err)
		}
		block, err := decodeObject([]byte(plain))
		if err != nil {
			return nil, fmt.Errorf("config %s: %w", r.ConfigKey, err)
		}
		out[r.ConfigKey], _ = json.Marshal(strip(r.ConfigKey, block))
	}
	return out, nil
}

// row encrypts a block for the table. A block read from yaml or JSON always
// encodes, and with the key's length checked in New, Encrypt fails only when
// crypto/rand does, which since Go 1.24 crashes the process instead.
func (c *controller) row(key string, block any) model.AppConfiguration {
	val, _ := json.Marshal(block)
	cipher, nonce, _ := security.Encrypt(string(val), c.key)
	return model.AppConfiguration{ConfigKey: key, Val: cipher, Nonce: nonce}
}

// decodeObject reads a JSON object, keeping its numbers exact.
func decodeObject(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var block map[string]any
	if err := dec.Decode(&block); err != nil {
		return nil, err
	}
	if block == nil {
		return nil, errNotJSONObject
	}
	return block, nil
}

// reconcile is the stored block with yaml's settings: one only yaml has is
// added with yaml's value, one yaml no longer has is left out, and a group is
// reconciled alike. Every other stored value is kept.
func reconcile(stored, yaml map[string]any) map[string]any {
	return fill(known(stored, yaml), yaml).(map[string]any)
}

// known is the stored block without the settings yaml no longer has.
func known(stored, yaml map[string]any) map[string]any {
	out := make(map[string]any, len(stored))
	for k, sv := range stored {
		yv, ok := yaml[k]
		if !ok {
			continue
		}
		sg, sIsGroup := sv.(map[string]any)
		yg, yIsGroup := yv.(map[string]any)
		if sIsGroup && yIsGroup {
			sv = known(sg, yg)
		}
		out[k] = sv
	}
	return out
}

// strip drops the block's fields kept in env vars.
func strip(key string, block map[string]any) map[string]any {
	for _, f := range envOnlyFields[key] {
		delete(block, f)
	}
	return block
}

// env is the block's settings the admin pages show but can't change, as set in
// env vars; nil for a block with none.
func (c *controller) env(key string) map[string]any {
	switch key {
	case "mcp":
		// Lowercase, as the server reads it. Load has read every block from
		// base already.
		var m struct {
			Host string `yaml:"host"`
		}
		_ = c.base.Populate(key, &m)
		return map[string]any{"host": strings.ToLower(m.Host)}
	case "regions":
		// Typed, so home: no reads as the server reads it.
		var r region.Config
		_ = c.base.Populate(key, &r)
		return map[string]any{"current": r.Current, "home": r.Home}
	}
	return nil
}

// appURLFor is the web app's address under cfg, for the blocks that decide it;
// empty for the others.
func (c *controller) appURLFor(key string, cfg config.Service) string {
	if c.appURL == nil || key != "app" && key != "regions" {
		return ""
	}
	return c.appURL(cfg)
}

// signInURLsFor are the web app's addresses a sign-in finishes at under cfg,
// for the blocks that carry appURLFor; none for the others.
func (c *controller) signInURLsFor(key string, cfg config.Service) []string {
	if c.signIn == nil || key != "app" && key != "regions" {
		return nil
	}
	return c.signIn(cfg)
}

// addOn is the add-on that reads a block; nil for the server's own.
func (c *controller) addOn(key string) *entity.AppConfigurationAddOn {
	c.built.RLock()
	defer c.built.RUnlock()
	a, ok := c.addOns[key]
	if !ok {
		return nil
	}
	return &a
}

func (c *controller) AccountsUnused(n int64) { c.unused.Store(n) }

func (c *controller) AddOnsBuilt(off map[string]string) {
	c.built.Lock()
	defer c.built.Unlock()
	for key, a := range c.addOns {
		a.OffReason = off[key]
		if reason, ok := c.held[key]; ok {
			a.OffReason = reason
		}
		c.addOns[key] = a
	}
}

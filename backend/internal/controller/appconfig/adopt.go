// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	zlog "github.com/rs/zerolog/log"
)

// Two rows beside the blocks, encrypted like them, which are no block: they
// are never laid over the config nor listed.
const (
	// setAsideKey holds the settings yaml no longer has, by block, as they
	// were last stored.
	setAsideKey = "_setAside"
	// adoptedKey holds, by add-on's block and the setting's path in it, how
	// far each adoption is.
	adoptedKey = "_adopted"
	// ranKey is, beside the settings of a block there, Own once a server has
	// run with its add-on on, whatever became of its adoptions, and Off when
	// the last to run had it off again. No setting's path is empty.
	ranKey = ""

	errLacksOwn      err = "only yaml's defaults are set there, and the add-on has more"
	errNotInDefaults err = "the add-on's defaults do not name it, or a setting in it"
	errOwnValue      err = "it has a value of its own, saved by an admin or from an older env var"
)

// Adoption is a setting an add-on's block takes over from another block.
type Adoption struct {
	// From is the setting's path in FromBlock, To its path in Block.
	FromBlock string
	From      []string
	Block     string
	To        []string
}

// adopted is how far an adoption is: Copied is the value last taken over,
// which tells an admin's edit from it; with Own, the add-on has been on, and
// its block is never written again. With Refused, the add-on refused the
// source's value and Copied is the one it kept: where that is nothing, it is
// tried again even once the add-on has been on. Unset is the source's value
// where nobody has set it, which nothing tells once yaml has dropped it.
// In the order of their names, as decrypt gives a row back: otherwise every
// start finds it changed and writes it.
type adopted struct {
	Copied  any  `json:"copied,omitempty"`
	Off     bool `json:"off,omitempty"`
	Own     bool `json:"own,omitempty"`
	Refused bool `json:"refused,omitempty"`
	Unset   any  `json:"unset,omitempty"`
}

// adoptAll adopts, for each add-on's block, the settings it takes over, but
// for those its add-on refuses: copied, they would stop every start, and the
// admin page with it. They keep the value they have, and are tried again at
// the next start. It reports the adoptions that changed a block, and why each
// skipped one was, by setting.
func (c *controller) adoptAll(blocks, aside, was, yaml map[string]map[string]any, state map[string]map[string]adopted) (moved []Adoption, skipped map[string]error) {
	skipped = map[string]error{}
	try := func(adopts []Adoption) (tried []Adoption, _ error) {
		block := adopts[0].Block
		before, stateBefore := blocks[block], maps.Clone(state[block])
		m, tried := adopt(adopts, blocks, aside, was, yaml, state, skipped)
		if len(m) > 0 && c.checkAddOn != nil {
			err := c.checkAddOn(block, c.overlaid(blocks))
			if err == nil && (state[block][ranKey].Own || c.enabledEnv(block) != "") {
				// Off for now, or held back, it may be on at the next start,
				// and would then refuse what it took over unchecked.
				err = c.refusedOn(block, blocks)
			}
			if err != nil {
				blocks[block], state[block] = before, stateBefore
				if stateBefore == nil {
					delete(state, block)
				}
				return tried, err
			}
		}
		moved = append(moved, m...)
		return tried, nil
	}
	// Together first, as one group may need another; then group by group,
	// never a client id without its secret.
	for _, all := range grouped(c.adopts, func(a Adoption) []string { return []string{a.Block} }) {
		if _, err := try(all); err == nil {
			continue
		}
		groups := grouped(all, unit(yaml[all[0].Block]))
		// All but one, as the others may need each other.
		for i := range groups {
			if rest := slices.Concat(slices.Delete(slices.Clone(groups), i, i+1)...); len(rest) > 0 {
				if _, err := try(rest); err == nil {
					break
				}
			}
		}
		// Again after each pass that took one over, which another may need.
		refused := map[string]error{}
		for before := -1; before < len(moved); {
			before = len(moved)
			clear(refused)
			for _, group := range groups {
				tried, err := try(group)
				if err == nil {
					continue
				}
				// Only what was tried: the add-on's own and an admin's edit
				// stay so.
				for _, a := range tried {
					refused[a.setting()] = err
				}
			}
		}
		for _, a := range all {
			err, ok := refused[a.setting()]
			if !ok {
				continue
			}
			if state[a.Block] == nil {
				state[a.Block] = map[string]adopted{}
			}
			has, _ := at(blocks[a.Block], a.To)
			state[a.Block][strings.Join(a.To, ".")] = adopted{Copied: has, Refused: true}
			skipped[a.setting()] = err
		}
	}
	return moved, skipped
}

// judge says, by block, why each add-on that refuses the config refuses it, and
// which may be held back: those an env var alone turns on, that take settings
// over and were off when the server last ran. One that was on is relied on, so
// the start stops instead.
func (c *controller) judge(blocks map[string]map[string]any, state map[string]map[string]adopted) (refused map[string]string, mayHold []string) {
	refused = map[string]string{}
	if c.checkAddOn == nil {
		return refused, nil
	}
	cfg := c.overlaid(blocks)
	for block := range c.addOns {
		if err := c.checkAddOn(block, cfg); err != nil {
			refused[block] = err.Error()
		}
	}
	for _, all := range grouped(c.adopts, func(a Adoption) []string { return []string{a.Block} }) {
		block := all[0].Block
		if ran := state[block][ranKey]; c.enabledEnv(block) != "" && (!ran.Own || ran.Off) {
			mayHold = append(mayHold, block)
		}
	}
	return refused, mayHold
}

// offAgain are the blocks of the add-ons that were on when the server last ran
// and that this one runs without, those it was not built with among them.
func offAgain(state map[string]map[string]adopted, on []string) []string {
	var off []string
	for block, settings := range state {
		if ran := settings[ranKey]; ran.Own && !ran.Off && !slices.Contains(on, block) {
			off = append(off, block)
		}
	}
	return off
}

// refusedOn is why the add-on reading block refuses the config of blocks with
// it on, whether or not it is.
func (c *controller) refusedOn(block string, blocks map[string]map[string]any) error {
	if c.checkAddOn == nil {
		return nil
	}
	on := maps.Clone(blocks)
	on[block] = put(on[block], []string{"enabled"}, true)
	return c.checkAddOn(block, c.overlaid(on))
}

// setting is where the setting goes, its block first.
func (a Adoption) setting() string { return a.Block + "." + strings.Join(a.To, ".") }

// unit gives the path in block, yaml's, of what an adoption's setting is taken
// over with, kept with and refused with: the group it is in, as a client id
// is with its secret, or itself, for a whole group, a list or one at the top.
func unit(block map[string]any) func(Adoption) []string {
	return func(a Adoption) []string {
		def, _ := at(block, a.To)
		switch def.(type) {
		case map[string]any, []any:
			return a.To
		}
		return a.To[:max(1, len(a.To)-1)]
	}
}

// grouped is adopts by key, in order.
func grouped(adopts []Adoption, key func(Adoption) []string) [][]Adoption {
	var out [][]Adoption
	for _, a := range adopts {
		i := slices.IndexFunc(out, func(g []Adoption) bool { return slices.Equal(key(g[0]), key(a)) })
		if i < 0 {
			out = append(out, []Adoption{a})
			continue
		}
		out[i] = append(out[i], a)
	}
	return out
}

// overlaid is the config with blocks laid over yaml's, which was read before.
func (c *controller) overlaid(blocks map[string]map[string]any) config.Service {
	vals := map[string][]byte{}
	for _, key := range c.keys() {
		vals[key], _ = json.Marshal(blocks[key])
	}
	svc, _ := c.overlay(vals)
	return svc
}

// adopt brings the settings of adopts, all into one block, up to their sources
// in blocks or, where the server no longer has one, in aside. A unit with one
// the add-on has made its own, or an admin has changed, stays whole as it is:
// half of it would be another client's. was are the add-ons' blocks as they
// were stored, yaml as yaml has them. It reports the adoptions it took over,
// tried, and those that changed a block.
func adopt(adopts []Adoption, blocks, aside, was, yaml map[string]map[string]any, state map[string]map[string]adopted, skipped map[string]error) (moved, tried []Adoption) {
	block := adopts[0].Block
	if state[block] == nil {
		state[block] = map[string]adopted{}
	}
	for _, group := range grouped(adopts, unit(yaml[block])) {
		srcs := map[string]any{}
		keep, set, filled := false, false, false
		atDefault, lacks, adds := true, false, false
		// A group with no old setting at all has none to warn about.
		old := slices.ContainsFunc(group, func(a Adoption) bool {
			_, ok := source(blocks[a.FromBlock], aside[a.FromBlock], a.From)
			return ok
		})
		for _, a := range group {
			to := strings.Join(a.To, ".")
			st, known := state[block][to]
			known = known && st.Unset == nil
			src, ok := source(blocks[a.FromBlock], aside[a.FromBlock], a.From)
			def, _ := at(yaml[block], a.To)
			untouched := def
			if known {
				untouched = fit(st.Copied, def)
			}
			// A value that is neither yaml's nor the one copied is an admin's,
			// but for the source's own, from an env var changed since.
			if cur, stored := at(was[block], a.To); st.Own || stored && !same(fit(cur, def), untouched) && (known || !ok || !same(fit(cur, def), fit(src, def))) {
				keep = true
				if old && !known && !st.Own {
					skipped[a.setting()] = errOwnValue
				}
			}
			if !ok {
				continue
			}
			srcs[to] = src
			srcDef, live := at(yaml[a.FromBlock], a.From)
			never := neverSet(src, srcDef, live) || !live && equal(src, st.Unset)
			set = set || known || !never
			atDefault = atDefault && !known && (never || live && equal(src, srcDef))
			cur, _ := at(blocks[block], a.To)
			filled = filled || !unset(cur)
			less, more := compare(src, cur)
			lacks, adds = lacks || less, adds || more
		}
		// One still at yaml's defaults, a host say, counts as nobody's where
		// all it would do is take away the client the add-on has.
		if atDefault && lacks && !adds {
			set = false
		}
		for _, a := range group {
			to := strings.Join(a.To, ".")
			src, ok := srcs[to]
			if keep || !ok {
				continue
			}
			// A source nobody ever filled in, not even to clear it, takes
			// nothing from the add-on's own defaults and env vars.
			if !set && filled {
				if !blank(src, src) {
					skipped[a.setting()] = errLacksOwn
				}
				delete(state[block], to)
				if src != nil { // a null is nobody's, recorded or not
					state[block][to] = adopted{Unset: src}
				}
				continue
			}
			def, _ := at(yaml[block], a.To)
			for k, left := range leftOut(src, def) {
				if !neverSet(left, nil, false) {
					skipped[a.setting()+"."+k] = errNotInDefaults
				}
			}
			src = fit(src, def)
			tried = append(tried, a)
			if cur, _ := at(blocks[block], a.To); !same(cur, src) {
				moved = append(moved, a)
			}
			blocks[block] = put(blocks[block], a.To, src)
			state[block][to] = adopted{Copied: src}
		}
	}
	if len(state[block]) == 0 {
		delete(state, block)
	}
	return moved, tried
}

// compare is whether src has nothing where cur, the add-on's, has something,
// and something where cur has nothing. A setting only cur has is neither.
func compare(src, cur any) (lacks, adds bool) {
	group, ok := cur.(map[string]any)
	if !ok {
		has, had := !blank(src, src), !blank(cur, cur)
		return !has && had, has && !had
	}
	srcGroup, _ := src.(map[string]any)
	for k, item := range group {
		if _, ok := srcGroup[k]; !ok {
			continue
		}
		less, more := compare(srcGroup[k], item)
		lacks, adds = lacks || less, adds || more
	}
	return lacks, adds
}

// leftOut is what fit leaves of v.
func leftOut(v, def any) map[string]any {
	group, ok := v.(map[string]any)
	defGroup, defOK := def.(map[string]any)
	if !ok || !defOK {
		return nil
	}
	return setAside(nil, group, defGroup)
}

// AddOnsOn makes the settings the add-ons reading blocks took over their own,
// but for those they refused and have run without, which the page is not told
// were taken over either, and records that they ran: one that adopts nothing
// too, as a later release of it may. The others that have run and are turned
// off are off again.
func (c *controller) AddOnsOn(ctx context.Context, blocks []string) error {
	var taken []Adoption
	unrecorded := map[string]error{}
	own := func(rows []model.AppConfiguration) ([]model.AppConfiguration, error) {
		stored, err := c.decrypt(rows)
		if err != nil {
			return nil, err
		}
		state, err := adoptions(stored)
		if err != nil {
			return nil, err
		}
		config := map[string]map[string]any{}
		for _, key := range c.keys() {
			yaml, _ := c.yamlBlock(key) // Load read it
			block, _ := decodeObject(stored[key])
			config[key] = known(block, yaml)
		}
		for _, block := range offAgain(state, blocks) {
			// One on that was not built, as for want of a license, was not
			// turned off: held off later, the server would do its work for it.
			if on, _ := config[block]["enabled"].(bool); !on && c.enabledEnv(block) == "" {
				state[block][ranKey] = adopted{Own: true, Off: true}
			}
		}
		// One that refuses what is stored loaded something else: another
		// instance, still without its env var, has stored this since.
		clear(unrecorded)
		ran := slices.DeleteFunc(slices.Clone(blocks), func(block string) bool {
			err := c.refusedOn(block, config)
			if err != nil {
				unrecorded[block] = err
			}
			return err != nil
		})
		for _, block := range ran {
			if state[block] == nil {
				state[block] = map[string]adopted{}
			}
			state[block][ranKey] = adopted{Own: true}
		}
		on := slices.DeleteFunc(slices.Clone(c.adopts), func(a Adoption) bool { return !slices.Contains(ran, a.Block) })
		taken = nil
		for _, all := range grouped(on, func(a Adoption) []string { return []string{a.Block} }) {
			key := all[0].Block
			yaml, _ := c.yamlBlock(key) // Load read it
			block := config[key]
			for _, group := range grouped(all, unit(yaml)) {
				refused, ranWith := false, false
				for _, a := range group {
					st := state[key][strings.Join(a.To, ".")]
					def, _ := at(yaml, a.To)
					cur, _ := at(block, a.To)
					refused = refused || st.Refused
					ranWith = ranWith || !blank(st.Copied, def) || !blank(cur, def)
				}
				if refused && !ranWith {
					continue
				}
				taken = append(taken, group...)
				for _, a := range group {
					state[key][strings.Join(a.To, ".")] = adopted{Own: true}
				}
			}
		}
		if len(state) == 0 {
			return nil, nil
		}
		return c.changedRow(nil, stored, adoptedKey, state), nil
	}
	// Every start with the add-on on comes here, and most find it recorded:
	// they take no lock, nor write.
	rows, err := c.repo.List(ctx)
	if err != nil {
		return fmt.Errorf("read config: %w", err)
	}
	changed, err := own(rows)
	if err == nil && len(changed) > 0 {
		err = c.repo.Change(ctx, own)
	}
	for block, reason := range unrecorded {
		zlog.Warn().Str("block", block).Err(reason).
			Msg("config: the add-on refuses the config now stored, so it is not recorded as on: a later start may hold it off rather than stop")
	}
	if err == nil {
		c.taken.Store(&taken)
	}
	return err
}

// takenOver are the settings of the block key that an add-on the server runs
// with has taken over, a dot between a path's parts.
func (c *controller) takenOver(key string) (paths []string) {
	taken := c.taken.Load()
	if taken == nil {
		return nil
	}
	for _, a := range *taken {
		if a.FromBlock == key {
			paths = append(paths, strings.Join(a.From, "."))
		}
	}
	return paths
}

// rollBackAdoptions gives state what the adoptions into block had copied in a
// version, old and then, that is put back: its settings go on following their
// source if they did then. One the add-on has made its own stays so, and one
// whose source yaml has dropped, and which has changed since, is as an admin's
// edit: the source can't be put back with it, and would replace it at the next
// start. now are the rows in use.
func (c *controller) rollBackAdoptions(state, then map[string]map[string]adopted, was, now map[string][]byte, block string, old, current map[string]any) {
	for _, a := range c.adopts {
		to := strings.Join(a.To, ".")
		back, put := at(old, a.To)
		has, known := state[block][to]
		known = known && has.Unset == nil
		if a.Block != block || !put || has.Own {
			continue
		}
		next := map[string]adopted{}
		maps.Copy(next, state[block])
		yaml, _ := c.yamlBlock(a.FromBlock) // a bad one stops config.Overlay
		dropped := func(rows map[string][]byte) any {
			from, _ := decodeObject(rows[a.FromBlock])
			v, _ := at(setAside(nil, from, yaml), a.From)
			return v
		}
		_, live := at(yaml, a.From)
		st, followed := then[block][to]
		if !same(dropped(was), dropped(now)) || !live && !followed {
			// Nothing recorded tells yaml's value from one put back, nor does
			// the last copy tell itself.
			target, _ := c.yamlBlock(block)
			def, _ := at(target, a.To)
			cur, _ := at(current, a.To)
			if !same(back, cur) && (!known || same(fit(back, def), fit(has.Copied, def))) {
				next[to] = adopted{Own: true}
				state[block] = next
			}
			continue
		}
		if !known && !followed {
			continue
		}
		delete(next, to)
		if followed {
			next[to] = st
		}
		state[block] = next
	}
}

// adoptions reads the adoptedKey row.
func adoptions(stored map[string][]byte) (map[string]map[string]adopted, error) {
	state := map[string]map[string]adopted{}
	raw, ok := stored[adoptedKey]
	if !ok {
		return state, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&state); err != nil {
		return nil, fmt.Errorf("config %s: %w", adoptedKey, err)
	}
	return state, nil
}

// setAside is kept, the settings of a block set aside so far, with those
// stored has and yaml no longer does. The stored one counts, cleared or not:
// it is what an older release, run in between, last used.
func setAside(kept, stored, yaml map[string]any) map[string]any {
	out := maps.Clone(kept)
	if out == nil {
		out = map[string]any{}
	}
	for k, sv := range stored {
		yv, inYAML := yaml[k]
		if !inYAML {
			out[k] = fill(sv, out[k])
			continue
		}
		sg, sIsGroup := sv.(map[string]any)
		yg, yIsGroup := yv.(map[string]any)
		if sIsGroup && yIsGroup {
			old, _ := out[k].(map[string]any)
			if sub := setAside(old, sg, yg); len(sub) > 0 {
				out[k] = sub
			}
		}
	}
	return out
}

// withDropped is block with the settings old has and yaml no longer does. Old's
// count: a page opened before the upgrade still sends them, secrets masked.
func withDropped(block, old, yaml map[string]any) map[string]any {
	out := maps.Clone(block)
	if out == nil {
		out = map[string]any{}
	}
	for k, ov := range old {
		yv, inYAML := yaml[k]
		if !inYAML {
			out[k] = ov
			continue
		}
		sent, isSent := out[k]
		bg, bIsGroup := sent.(map[string]any)
		og, oIsGroup := ov.(map[string]any)
		yg, yIsGroup := yv.(map[string]any)
		if !oIsGroup || !yIsGroup || isSent && !bIsGroup {
			continue
		}
		if sub := withDropped(bg, og, yg); isSent || len(sub) > 0 {
			out[k] = sub
		}
	}
	return out
}

// takeDropped takes the settings old has and yaml no longer does out of block,
// and reports whether any was sent with another value, a masked secret being
// old's.
func takeDropped(block, old, yaml map[string]any) bool {
	changed := false
	for k, ov := range old {
		sent, isSent := block[k]
		yv, inYAML := yaml[k]
		if !isSent {
			continue
		}
		if !inYAML {
			was := map[string]any{k: sent}
			keepSecrets(was, map[string]any{k: ov})
			changed = changed || !same(was[k], ov)
			delete(block, k)
			continue
		}
		bg, bIsGroup := sent.(map[string]any)
		og, oIsGroup := ov.(map[string]any)
		yg, yIsGroup := yv.(map[string]any)
		if bIsGroup && oIsGroup && yIsGroup && takeDropped(bg, og, yg) {
			changed = true
		}
	}
	return changed
}

// source is the setting at path: the block's, a group with what was set
// aside of it, or else the one set aside.
func source(block, aside map[string]any, path []string) (any, bool) {
	live, isLive := at(block, path)
	old, isAside := at(aside, path)
	if !isLive {
		return old, isAside
	}
	return fill(live, old), true
}

// fill is v and, when both are groups, the settings of old it lacks.
func fill(v, old any) any {
	group, ok := v.(map[string]any)
	oldGroup, oldOK := old.(map[string]any)
	if !ok || !oldOK {
		return v
	}
	out := maps.Clone(oldGroup)
	for k, item := range group {
		out[k] = fill(item, oldGroup[k])
	}
	return out
}

// fit is v with the settings def, yaml's value for it, has.
func fit(v, def any) any {
	group, ok := v.(map[string]any)
	defGroup, defOK := def.(map[string]any)
	if !ok || !defOK {
		return v
	}
	return reconcile(group, defGroup)
}

// same is whether two settings hold the same values, those not filled in
// alike: the admin page saves "" where yaml has null.
func same(a, b any) bool {
	if unset(a) && unset(b) {
		return true
	}
	ag, aIsGroup := a.(map[string]any)
	bg, bIsGroup := b.(map[string]any)
	if !aIsGroup || !bIsGroup {
		aj, _ := json.Marshal(a)
		bj, _ := json.Marshal(b)
		return bytes.Equal(aj, bj)
	}
	for k := range ag {
		if !same(ag[k], bg[k]) {
			return false
		}
	}
	for k := range bg {
		if _, ok := ag[k]; !ok && !unset(bg[k]) {
			return false
		}
	}
	return true
}

// blank is a setting with nothing of its own beside def, yaml's value for it:
// a switch, a 0 or a list left as def has it is none, but a text or a number
// is, as a client id may come from an env var, which reads digits as a number.
func blank(v, def any) bool {
	if unset(v) {
		return true
	}
	group, ok := v.(map[string]any)
	if !ok {
		return !isTextOrNumber(v) && same(v, def) || v != "0" && fmt.Sprint(v) == "0"
	}
	defGroup, _ := def.(map[string]any)
	for k, item := range group {
		if !blank(item, defGroup[k]) {
			return false
		}
	}
	return true
}

// neverSet is a source's setting that nobody, an admin clearing it either, has
// set: the admin page saves a cleared text as "", so a null is none. While
// yaml has the setting, live, neither is one still at def, yaml's value, that
// is nothing. Without it a true, a number or a "" counts as set.
func neverSet(v, def any, live bool) bool {
	switch v := v.(type) {
	case nil:
		return true
	case string:
		return v == "" && live && def == ""
	case bool:
		return !live && !v || live && v == def
	case map[string]any:
		defGroup, _ := def.(map[string]any)
		for k, item := range v {
			if !neverSet(item, defGroup[k], live) {
				return false
			}
		}
		return true
	}
	return blank(v, def) && (!live || equal(v, def))
}

// equal is whether two settings are stored alike, null apart from "".
func equal(a, b any) bool {
	aj, _ := json.Marshal(a)
	bj, _ := json.Marshal(b)
	return bytes.Equal(aj, bj)
}

// isTextOrNumber is whether v may be a client id.
func isTextOrNumber(v any) bool {
	switch v.(type) {
	case nil, bool, []any, map[string]any:
		return false
	}
	return true
}

// mispaired is whether v, sent for old, has a masked secret, or lacks one old
// has, which keepSecrets fills in alike, beside a text or a number that is not
// old's: the secret may be another client's.
func mispaired(v, old any) bool {
	if list, ok := v.([]any); ok {
		oldList, _ := old.([]any)
		return slices.ContainsFunc(list, func(item any) bool {
			group, ok := item.(map[string]any)
			return ok && mispaired(group, byID(oldList, group["id"]))
		})
	}
	group, ok := v.(map[string]any)
	if !ok {
		return false
	}
	oldGroup, _ := old.(map[string]any)
	masked, changed := false, false
	for k, item := range oldGroup {
		_, isSent := group[k]
		masked = masked || !isSent && addon.IsSecret(k) && !unset(item)
	}
	for k, item := range group {
		if item == SecretMask {
			masked = true
			continue
		}
		if isTextOrNumber(item) && fmt.Sprint(item) != fmt.Sprint(oldGroup[k]) && !same(item, oldGroup[k]) {
			changed = true
		}
		if mispaired(item, oldGroup[k]) {
			return true
		}
	}
	return masked && changed
}

// unset is a setting nobody filled in: null, "", or a list or group with
// nothing in it. false and 0 are values.
func unset(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case string:
		return v == ""
	case []any:
		return len(v) == 0
	case map[string]any:
		for _, item := range v {
			if !unset(item) {
				return false
			}
		}
		return true
	}
	return false
}

// at is the setting at path in a block.
func at(block map[string]any, path []string) (any, bool) {
	v, ok := block[path[0]]
	if len(path) == 1 || !ok {
		return v, ok
	}
	group, _ := v.(map[string]any)
	return at(group, path[1:])
}

// put is the block with v at path; the block itself stays as it is.
func put(block map[string]any, path []string, v any) map[string]any {
	out := maps.Clone(block)
	if out == nil {
		out = map[string]any{}
	}
	if len(path) > 1 {
		group, _ := out[path[0]].(map[string]any)
		v = put(group, path[1:], v)
	}
	out[path[0]] = v
	return out
}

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

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/config"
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
// tried again even once the add-on has been on.
type adopted struct {
	Copied  any  `json:"copied,omitempty"`
	Own     bool `json:"own,omitempty"`
	Refused bool `json:"refused,omitempty"`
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
			if err := c.checkAddOn(block, c.overlaid(blocks)); err != nil {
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
	for _, all := range grouped(c.adopts, func(a Adoption) string { return a.Block }) {
		if _, err := try(all); err == nil {
			continue
		}
		groups := grouped(all, Adoption.group)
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

// setting is where the setting goes, its block first.
func (a Adoption) setting() string { return a.Block + "." + strings.Join(a.To, ".") }

// group is the group in the add-on's block the setting goes to, or, for one
// at its top, the setting itself.
func (a Adoption) group() string { return strings.Join(a.To[:max(1, len(a.To)-1)], ".") }

// grouped is adopts by key, in order.
func grouped(adopts []Adoption, key func(Adoption) string) [][]Adoption {
	var out [][]Adoption
	for _, a := range adopts {
		i := slices.IndexFunc(out, func(g []Adoption) bool { return key(g[0]) == key(a) })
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
	svc, _ := config.Overlay(c.base, vals)
	return svc
}

// adopt brings each setting of adopts that the add-on has not made its own
// up to its source in blocks or, where the server no longer has it, in aside.
// was are the add-ons' blocks as they were stored, yaml as yaml has them. It
// reports the adoptions it took over, tried, and those that changed a block.
func adopt(adopts []Adoption, blocks, aside, was, yaml map[string]map[string]any, state map[string]map[string]adopted, skipped map[string]error) (moved, tried []Adoption) {
	for _, a := range adopts {
		to := strings.Join(a.To, ".")
		st, known := state[a.Block][to]
		src, ok := source(blocks[a.FromBlock], aside[a.FromBlock], a.From)
		if st.Own || !ok {
			continue
		}
		def, _ := at(yaml[a.Block], a.To)
		untouched := def
		if known {
			untouched = fit(st.Copied, def)
		}
		// A value that is neither yaml's nor the one copied is an admin's.
		if cur, ok := at(was[a.Block], a.To); ok && !same(fit(cur, def), untouched) {
			if known {
				continue
			}
			if !same(fit(cur, def), fit(src, def)) {
				skipped[a.setting()] = errOwnValue
				continue
			}
			// The source's own, from an env var that has changed since.
		}
		// A source nobody ever filled in, not even to clear it, takes nothing
		// from the add-on's own defaults and env vars.
		srcDef, live := at(yaml[a.FromBlock], a.From)
		if !known && (live && blank(srcDef, srcDef) && blank(src, srcDef) || !live && neverSet(src)) {
			if cur, _ := at(blocks[a.Block], a.To); !unset(cur) {
				continue
			}
		}
		if group, ok := src.(map[string]any); ok {
			if defGroup, ok := def.(map[string]any); ok {
				for k, left := range setAside(nil, group, defGroup) {
					if !neverSet(left) {
						skipped[a.setting()+"."+k] = errNotInDefaults
					}
				}
			}
		}
		src = fit(src, def)
		tried = append(tried, a)
		if cur, _ := at(blocks[a.Block], a.To); !same(cur, src) {
			moved = append(moved, a)
		}
		blocks[a.Block] = put(blocks[a.Block], a.To, src)
		if state[a.Block] == nil {
			state[a.Block] = map[string]adopted{}
		}
		state[a.Block][to] = adopted{Copied: src}
	}
	return moved, tried
}

// AddOnsOn makes the settings the add-ons reading blocks took over their own,
// but for those they refused and have run without.
func (c *controller) AddOnsOn(ctx context.Context, blocks []string) error {
	on := slices.DeleteFunc(slices.Clone(c.adopts), func(a Adoption) bool { return !slices.Contains(blocks, a.Block) })
	if len(on) == 0 {
		return nil
	}
	return c.repo.Change(ctx, func(rows []model.AppConfiguration) ([]model.AppConfiguration, error) {
		stored, err := c.decrypt(rows)
		if err != nil {
			return nil, err
		}
		state, err := adoptions(stored)
		if err != nil {
			return nil, err
		}
		for _, a := range on {
			to := strings.Join(a.To, ".")
			yaml, _ := c.yamlBlock(a.Block) // Load read it
			def, _ := at(yaml, a.To)
			if st := state[a.Block][to]; st.Refused && blank(st.Copied, def) {
				block, _ := decodeObject(stored[a.Block])
				// A client id alone is one the add-on ran with too.
				if !slices.ContainsFunc(c.adopts, func(b Adoption) bool {
					cur, _ := at(block, b.To)
					def, _ := at(yaml, b.To)
					return b.Block == a.Block && b.group() == a.group() && !blank(cur, def)
				}) {
					continue
				}
			}
			if state[a.Block] == nil {
				state[a.Block] = map[string]adopted{}
			}
			state[a.Block][to] = adopted{Own: true}
		}
		return c.changedRow(nil, stored, adoptedKey, state), nil
	})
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

// neverSet is a setting of a source yaml has dropped that nobody, an admin
// clearing it either, ever set: the admin page saves a cleared text as "". A
// number or a true may be yaml's default or an admin's, and counts as set.
func neverSet(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case bool:
		return !v
	case []any:
		return len(v) == 0
	case map[string]any:
		for _, item := range v {
			if !neverSet(item) {
				return false
			}
		}
		return true
	}
	return false
}

// isTextOrNumber is whether v may be a client id.
func isTextOrNumber(v any) bool {
	switch v.(type) {
	case nil, bool, []any, map[string]any:
		return false
	}
	return true
}

// mispaired is whether v, sent for old, has a masked secret beside a text or a
// number that is not old's: the secret may be another client's.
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

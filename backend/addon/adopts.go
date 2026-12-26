// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"fmt"
	"slices"
	"strings"
)

// Adoption is a setting an add-on takes over from another block of the
// server's config, as AddOn.Adopts lists them: a whole group, such as google,
// goes over as one.
type Adoption struct {
	// Block and Path name the setting it takes over, a dot between a path's
	// parts: auth and google. A setting the server no longer has counts too:
	// its last value is kept for an add-on that adopts it.
	Block string
	Path  string
	// To is where it goes in the add-on's own block, a setting Defaults has.
	To string
}

// checkAdopts refuses an adoption that could not take a setting over, or
// that would turn the add-on on. def is the add-on's Defaults.
func checkAdopts(a AddOn, def map[string]any) error {
	var tos []string
	into := map[string]string{}
	for _, d := range a.Adopts {
		from := d.Block + "." + d.Path
		if d.Block == "" || slices.Contains(strings.Split(d.Path, "."), "") {
			return fmt.Errorf("%s adopts %q, which names no setting", a.Name, from)
		}
		if d.Block == a.Block {
			return fmt.Errorf("%s adopts %s from its own block", a.Name, from)
		}
		if d.To == "enabled" {
			return fmt.Errorf("%s adopts %s as its enabled: an admin turns it on", a.Name, from)
		}
		target, ok := settingAt(def, strings.Split(d.To, "."))
		if !ok {
			return fmt.Errorf("%s adopts %s as %q, which its defaults do not have", a.Name, from, d.To)
		}
		group, isGroup := target.(map[string]any)
		if isGroup && len(group) == 0 {
			return fmt.Errorf("%s adopts %s as %s, whose settings its defaults do not name", a.Name, from, d.To)
		}
		for _, to := range tos {
			if strings.HasPrefix(d.To+".", to+".") || strings.HasPrefix(to+".", d.To+".") {
				return fmt.Errorf("%s adopts two settings as %s and %s", a.Name, to, d.To)
			}
		}
		// A client id is taken over, refused and saved with its secret, which
		// is found in the same group.
		name := func(path string) string { return path[strings.LastIndex(path, ".")+1:] }
		if !isGroup && IsSecret(name(d.Path)) && !IsSecret(name(d.To)) {
			return fmt.Errorf("%s adopts the secret %s as %s, whose name does not say it is one: the config page would show it", a.Name, from, d.To)
		}
		if _, isList := target.([]any); !isGroup && !isList {
			source := from[:strings.LastIndex(from, ".")]
			parent := d.To[:strings.LastIndex(d.To, ".")+1]
			if other, ok := into[source]; ok && (parent == "" || parent != other) {
				return fmt.Errorf("%s adopts the settings of %s apart: put them in one group, or name those of a group in its defaults", a.Name, source)
			}
			into[source] = parent
		}
		tos = append(tos, d.To)
	}
	return nil
}

// settingAt is the setting a block has at path, if it has one.
func settingAt(block map[string]any, path []string) (any, bool) {
	v, ok := block[path[0]]
	if len(path) == 1 || !ok {
		return v, ok
	}
	group, _ := v.(map[string]any)
	return settingAt(group, path[1:])
}

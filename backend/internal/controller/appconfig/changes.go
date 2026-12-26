// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/addon"
)

// change is one setting a save changed, for the audit trail.
type change struct {
	Field  string `json:"field"`
	Before any    `json:"before"`
	After  any    `json:"after"`
}

// changes lists the settings that differ between a block as it was stored
// and as it is saved, by dotted path, in order, as JSON. A secret shows only
// whether it is set, as the mask or "", so a changed secret is seen to change
// and its value never is; who someone is never shows either (shownValue).
func changes(before, after map[string]any) json.RawMessage {
	var out []change
	diff("", before, after, &out)
	if len(out) == 0 {
		return json.RawMessage("[]")
	}
	b, _ := json.Marshal(out) // plain data
	return b
}

func diff(prefix string, before, after map[string]any, out *[]change) {
	keys := make([]string, 0, len(before))
	for k := range before {
		keys = append(keys, k)
	}
	for k := range after {
		if _, ok := before[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		b, a := before[k], after[k]
		bg, bIsGroup := b.(map[string]any)
		ag, aIsGroup := a.(map[string]any)
		if bIsGroup && aIsGroup {
			diff(prefix+k+".", bg, ag, out)
			continue
		}
		if reflect.DeepEqual(b, a) {
			continue
		}
		*out = append(*out, change{Field: prefix + k, Before: shownValue(k, b), After: shownValue(k, a)})
	}
}

// personalField names a setting whose text says who someone is: an
// address, a user name. The trail shows only whether it is set.
var personalField = regexp.MustCompile(`(?i)(email|user|from|login|recipient)`)

// personalNumber names one that says so in digits too, unlike maxUsers.
var personalNumber = regexp.MustCompile(`(?i)(email|username)$`)

// shownValue is a setting's value as the trail may show it: under a secret's
// key, whatever its type, only whether it is set; under a personal key, a
// string or a user name of digits the same way; any text holding an @ only what follows it (an
// address's domain, a URL's host past its credentials); a group or list as a
// copy shown the same way.
func shownValue(key string, v any) any {
	if addon.IsSecret(key) {
		return setOrNot(v)
	}
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[k] = shownValue(k, item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = shownValue(key, item)
		}
		return out
	case string:
		if at := strings.LastIndex(v, "@"); at >= 0 {
			return SecretMask + v[at:]
		}
		if personalField.MatchString(key) {
			return setOrNot(v)
		}
	case json.Number:
		if personalNumber.MatchString(key) {
			return SecretMask
		}
	}
	return v
}

// setOrNot is whether a value is set: the mask, or "".
func setOrNot(v any) any {
	if unset(v) {
		return ""
	}
	return SecretMask
}

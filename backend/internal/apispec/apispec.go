// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package apispec reads the REST API's OpenAPI document as a server with
// add-ons serves the API: the server's own, backend/openapi.yaml, with the
// fragment of each add-on linked in merged into it. An add-on in this
// repository describes its routes in an openapi.yaml beside its Go package,
// backend/addons/<name>/openapi.yaml, so the add-on's folder carries it.
//
// A fragment is a document of the same OpenAPI version whose paths, tags and
// components are added to the server's; its `$ref`s to `#/components/...`
// name either document's. A path or component both name is refused, so a
// fragment never changes what the server's document says. The tests that
// check the document against the server read it through here; nothing
// serves it.
package apispec

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"gopkg.in/yaml.v3"
)

// Core is the server's own document, relative to the backend folder.
const Core = "openapi.yaml"

// Fragment is where add-on name's fragment is, under the backend folder.
func Fragment(backend, name string) string {
	return filepath.Join(backend, "addons", name, "openapi.yaml")
}

// Fragments are the fragments of every add-on in this repository, linked or
// not, by path.
func Fragments(backend string) ([]string, error) {
	return filepath.Glob(Fragment(backend, "*"))
}

// Load is the server's document under backend with the fragments of the
// add-ons named merged in, as YAML. An add-on that ships no fragment adds
// nothing.
func Load(backend string, addOns ...string) ([]byte, error) {
	var fragments []string
	for _, name := range addOns {
		path := Fragment(backend, name)
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		fragments = append(fragments, path)
	}
	return Merge(filepath.Join(backend, Core), fragments...)
}

// fragmentKeys are the top-level keys a fragment may have. Its own servers
// or security would say something of the server's routes too.
var fragmentKeys = []string{"openapi", "info", "tags", "paths", "components"}

// Merge is the document at core with each fragment's paths, tags and
// components added, as YAML.
func Merge(core string, fragments ...string) ([]byte, error) {
	doc, err := read(core)
	if err != nil {
		return nil, err
	}
	for _, path := range fragments {
		frag, err := read(path)
		if err != nil {
			return nil, err
		}
		if err := merge(doc, frag); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	return yaml.Marshal(doc)
}

func read(path string) (map[string]any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if doc == nil {
		return nil, fmt.Errorf("%s: empty", path)
	}
	return doc, nil
}

// merge adds frag's paths, tags and components to doc.
func merge(doc, frag map[string]any) error {
	for key := range frag {
		if !slices.Contains(fragmentKeys, key) {
			return fmt.Errorf("a fragment may not set %q", key)
		}
	}
	if frag["openapi"] != doc["openapi"] {
		return fmt.Errorf("openapi %v, not the server's %v", frag["openapi"], doc["openapi"])
	}
	paths, err := mapAt(doc, "paths")
	if err != nil {
		return err
	}
	fragPaths, err := mapAt(frag, "paths")
	if err != nil {
		return err
	}
	if err := add(paths, fragPaths, "path"); err != nil {
		return err
	}
	if err := addTags(doc, frag); err != nil {
		return err
	}
	fragComponents, err := mapAt(frag, "components")
	if err != nil {
		return err
	}
	components, err := mapAt(doc, "components")
	if err != nil {
		return err
	}
	for kind, v := range fragComponents {
		entries, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("components.%s is not a map", kind)
		}
		into, err := mapAt(components, kind)
		if err != nil {
			return err
		}
		if err := add(into, entries, "components."+kind); err != nil {
			return err
		}
	}
	return nil
}

// mapAt is m's map under key, made when m has none.
func mapAt(m map[string]any, key string) (map[string]any, error) {
	switch v := m[key].(type) {
	case nil:
		made := map[string]any{}
		m[key] = made
		return made, nil
	case map[string]any:
		return v, nil
	default:
		return nil, fmt.Errorf("%s is not a map", key)
	}
}

// add puts each of from's entries in into, refusing one into has.
func add(into, from map[string]any, what string) error {
	for name, v := range from {
		if _, ok := into[name]; ok {
			return fmt.Errorf("%s %s is the server's already", what, name)
		}
		into[name] = v
	}
	return nil
}

// addTags appends frag's tags that doc does not list, by name.
func addTags(doc, frag map[string]any) error {
	fragTags, _ := frag["tags"].([]any)
	tags, _ := doc["tags"].([]any)
	named := func(t any) (string, error) {
		m, ok := t.(map[string]any)
		name, _ := m["name"].(string)
		if !ok || name == "" {
			return "", fmt.Errorf("a tag has no name: %v", t)
		}
		return name, nil
	}
	have := map[string]bool{}
	for _, t := range tags {
		name, err := named(t)
		if err != nil {
			return err
		}
		have[name] = true
	}
	for _, t := range fragTags {
		name, err := named(t)
		if err != nil {
			return err
		}
		if !have[name] {
			have[name] = true
			tags = append(tags, t)
		}
	}
	if len(tags) > 0 {
		doc["tags"] = tags
	}
	return nil
}

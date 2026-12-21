// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package apispec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const core = `openapi: 3.0.3
info: { title: Core, version: 1.0.0 }
tags:
  - name: Tasks
paths:
  /tasks:
    get:
      responses:
        '200': { $ref: '#/components/responses/Ok' }
components:
  responses:
    Ok: { description: ok }
`

// backend writes a backend folder: core's document and each add-on's
// fragment, by name.
func backend(t *testing.T, fragments map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	write := func(path, body string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, Core), core)
	for name, body := range fragments {
		write(Fragment(dir, name), body)
	}
	return dir
}

type doc struct {
	Tags       []struct{ Name string } `yaml:"tags"`
	Paths      map[string]any          `yaml:"paths"`
	Components map[string]map[string]any
}

func load(t *testing.T, dir string, addOns ...string) doc {
	t.Helper()
	raw, err := Load(dir, addOns...)
	if err != nil {
		t.Fatal(err)
	}
	var d doc
	if err := yaml.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// The add-ons named add their paths, tags and components; one not named,
// or with no fragment, adds nothing.
func TestLoadMergesTheAddOnsNamed(t *testing.T) {
	dir := backend(t, map[string]string{
		"notes": `openapi: 3.0.3
info: { title: Notes, version: 1.0.0 }
tags:
  - name: Notes
  - name: Tasks
paths:
  /notes:
    get:
      responses:
        '200': { $ref: '#/components/responses/Ok' }
        '404': { $ref: '#/components/responses/NoNote' }
components:
  responses:
    NoNote: { description: no such note }
  schemas:
    Note: { type: object }
`,
		"other": "openapi: 3.0.3\npaths:\n  /other: {}\n",
	})

	d := load(t, dir, "notes", "plain")
	if _, ok := d.Paths["/notes"]; !ok {
		t.Errorf("paths = %v, want /notes merged in", d.Paths)
	}
	if _, ok := d.Paths["/other"]; ok {
		t.Error("an add-on not named added its path")
	}
	var tags []string
	for _, tag := range d.Tags {
		tags = append(tags, tag.Name)
	}
	if strings.Join(tags, ",") != "Tasks,Notes" {
		t.Errorf("tags = %v, want the server's, then the fragment's new ones", tags)
	}
	if d.Components["responses"]["NoNote"] == nil || d.Components["responses"]["Ok"] == nil || d.Components["schemas"]["Note"] == nil {
		t.Errorf("components = %v, want both documents'", d.Components)
	}

	if d := load(t, dir); len(d.Paths) != 1 {
		t.Errorf("with no add-on, paths = %v, want the server's alone", d.Paths)
	}
}

// A fragment may only add: a path or component the server's document has,
// another version, a key of the document's own, or a nameless tag is
// refused.
func TestLoadRefusesAFragmentThatChangesTheServers(t *testing.T) {
	for name, fragment := range map[string]string{
		"a path":      "openapi: 3.0.3\npaths:\n  /tasks: {}\n",
		"a component": "openapi: 3.0.3\ncomponents:\n  responses:\n    Ok: { description: mine }\n",
		"a version":   "openapi: 3.1.0\npaths:\n  /notes: {}\n",
		"servers":     "openapi: 3.0.3\nservers:\n  - url: /elsewhere\n",
		"a tag":       "openapi: 3.0.3\ntags:\n  - description: no name\n",
		"paths":       "openapi: 3.0.3\npaths: [a]\n",
		"components":  "openapi: 3.0.3\ncomponents:\n  schemas: [a]\n",
		"empty":       "",
		"yaml":        "openapi: [\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(backend(t, map[string]string{"notes": fragment}), "notes"); err == nil {
				t.Error("merged")
			}
		})
	}
}

func TestLoadNeedsTheServersDocument(t *testing.T) {
	if _, err := Load(t.TempDir()); err == nil {
		t.Error("loaded with no openapi.yaml")
	}
}

func TestFragmentsAreEveryAddOns(t *testing.T) {
	dir := backend(t, map[string]string{"notes": "openapi: 3.0.3\n", "other": "openapi: 3.0.3\n"})
	got, err := Fragments(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Errorf("fragments = %v, want both add-ons'", got)
	}
}

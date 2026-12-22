// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package apitest

import (
	"os"
	"path/filepath"
	"strconv"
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

// files writes core's document, then each fragment, and returns their paths.
func files(t *testing.T, fragments ...string) []string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for i, body := range append([]string{core}, fragments...) {
		path := filepath.Join(dir, strconv.Itoa(i)+".yaml")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	return paths
}

type doc struct {
	Tags       []struct{ Name string } `yaml:"tags"`
	Paths      map[string]any          `yaml:"paths"`
	Components map[string]map[string]any
}

func merged(t *testing.T, paths []string) doc {
	t.Helper()
	raw, err := Merge(paths[0], paths[1:]...)
	if err != nil {
		t.Fatal(err)
	}
	var d doc
	if err := yaml.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// Each fragment adds its paths, tags and components.
func TestMergeAddsEachFragment(t *testing.T) {
	d := merged(t, files(t, `openapi: 3.0.3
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
`, "openapi: 3.0.3\npaths:\n  /other: {}\n"))
	for _, path := range []string{"/tasks", "/notes", "/other"} {
		if _, ok := d.Paths[path]; !ok {
			t.Errorf("paths = %v, want %s", d.Paths, path)
		}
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

	if d := merged(t, files(t)); len(d.Paths) != 1 {
		t.Errorf("with no fragment, paths = %v, want the server's alone", d.Paths)
	}
}

// A fragment may only add: a path or component the server's document has,
// another version, a key of the document's own, or a nameless tag is
// refused.
func TestMergeRefusesAFragmentThatChangesTheServers(t *testing.T) {
	for name, fragment := range map[string]string{
		"a path":      "openapi: 3.0.3\npaths:\n  /tasks: {}\n",
		"a component": "openapi: 3.0.3\ncomponents:\n  responses:\n    Ok: { description: mine }\n",
		"a version":   "openapi: 3.1.0\npaths:\n  /notes: {}\n",
		"servers":     "openapi: 3.0.3\nservers:\n  - url: /elsewhere\n",
		"a tag":       "openapi: 3.0.3\ntags:\n  - description: no name\n",
		"paths":       "openapi: 3.0.3\npaths: [a]\n",
		"components":  "openapi: 3.0.3\ncomponents:\n  schemas: [a]\n",
		"no map":      "openapi: 3.0.3\ncomponents: [a]\n",
		"empty":       "",
		"yaml":        "openapi: [\n",
	} {
		t.Run(name, func(t *testing.T) {
			paths := files(t, fragment)
			if _, err := Merge(paths[0], paths[1]); err == nil {
				t.Error("merged")
			}
		})
	}
}

func TestMergeNeedsEveryDocument(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "openapi.yaml")
	if _, err := Merge(missing); err == nil {
		t.Error("merged with no server's document")
	}
	if _, err := Merge(files(t)[0], missing); err == nil {
		t.Error("merged a fragment that is not there")
	}
}

// So is a server's document that has no room for one.
func TestMergeRefusesAMalformedServersDocument(t *testing.T) {
	for name, server := range map[string]string{
		"paths":      "openapi: 3.0.3\npaths: [a]\n",
		"components": "openapi: 3.0.3\ncomponents: [a]\n",
		"a kind":     "openapi: 3.0.3\ncomponents:\n  schemas: [a]\n",
		"a tag":      "openapi: 3.0.3\ntags:\n  - description: no name\n",
	} {
		t.Run(name, func(t *testing.T) {
			// files' first is the test's usual document.
			paths := files(t, server, "openapi: 3.0.3\ncomponents:\n  schemas:\n    Note: { type: object }\n")
			if _, err := Merge(paths[1], paths[2]); err == nil {
				t.Error("merged")
			}
		})
	}
}

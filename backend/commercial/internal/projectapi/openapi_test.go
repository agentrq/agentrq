// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectapi

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"gopkg.in/yaml.v3"
)

// openapi.yaml describes the projects' routes on paths it marks as the
// commercial edition's: they are exactly the routes Routes registers.
func TestOpenAPIDescribesTheRoutes(t *testing.T) {
	raw, err := os.ReadFile("../../../openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	methods := map[string]bool{"get": true, "post": true, "put": true, "patch": true, "delete": true}
	spec := map[string]bool{}
	for path, item := range doc.Paths {
		edition, ok := item["x-edition"]
		if !ok {
			continue
		}
		if edition.Value != "commercial" {
			t.Errorf("%s is marked the %q edition's", path, edition.Value)
		}
		for key := range item {
			if methods[key] {
				spec[strings.ToUpper(key)+" "+path] = true
			}
		}
	}

	app := fiber.New()
	Routes(nil, nil)(app)
	param := regexp.MustCompile(`:([A-Za-z0-9_]+)`)
	served := map[string]bool{}
	for _, r := range app.GetRoutes(true) {
		if methods[strings.ToLower(r.Method)] {
			served[r.Method+" "+param.ReplaceAllString(r.Path, "{$1}")] = true
		}
	}
	var diff []string
	for op := range spec {
		if !served[op] {
			diff = append(diff, "described, not served: "+op)
		}
	}
	for op := range served {
		if !spec[op] {
			diff = append(diff, "served, not described: "+op)
		}
	}
	sort.Strings(diff)
	if len(diff) > 0 || len(spec) == 0 {
		t.Errorf("openapi.yaml and the routes differ:\n  %s", strings.Join(diff, "\n  "))
	}
}

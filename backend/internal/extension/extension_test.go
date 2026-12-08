// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package extension

import (
	"errors"
	"reflect"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/internal/handler/api"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// Nothing registers in the open-source edition, and the registry says so:
// no tables, blocks, hooks or parts, and every config passes its check.
func TestAnEmptyRegistryIsTheOpenSourceEdition(t *testing.T) {
	var r Registry
	if got := r.Edition(); got != OpenSource {
		t.Fatalf("edition = %q, want %q", got, OpenSource)
	}
	if r.Models() != nil || r.Blocks() != nil || !reflect.DeepEqual(r.Hooks(), base.Hooks{}) || r.Check(nil) != nil {
		t.Error("an empty registry adds something")
	}
	parts, err := r.Build(Core{})
	if err != nil || !reflect.DeepEqual(parts, Parts{}) || !reflect.DeepEqual(parts.Served(Services{}), Served{}) {
		t.Errorf("an empty registry builds %+v, %v", parts, err)
	}
	if Default() != Default() {
		t.Fatal("Default is not one registry")
	}
}

// A registered edition names itself and adds what it registered, built on
// the core it is handed.
func TestAnEditionAddsItsParts(t *testing.T) {
	var r Registry
	refused := errors.New("refused")
	var built Core
	r.Register(Edition{
		Name:   "commercial",
		Models: []any{1},
		Blocks: []string{"extra"},
		Check:  func(config.Service) error { return refused },
		Hooks:  base.Hooks{WorkspaceIDTables: []any{2}},
		Build: func(c Core) (Parts, error) {
			built = c
			return Parts{TeamProjects: true, Serve: func(Services) Served { return Served{API: api.Extension{Routes: func(fiber.Router) {}}} }}, nil
		},
	})
	if r.Edition() != "commercial" || len(r.Models()) != 1 || r.Blocks()[0] != "extra" || r.Check(nil) != refused || len(r.Hooks().WorkspaceIDTables) != 1 {
		t.Errorf("registered %+v", r)
	}
	parts, err := r.Build(Core{Origin: "https://rq"})
	if err != nil || !parts.TeamProjects || built.Origin != "https://rq" || parts.Served(Services{}).API.Routes == nil {
		t.Errorf("built %+v, %v on %+v", parts, err, built)
	}
}

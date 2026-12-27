// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package signedin

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
)

func TestSetNamesThePersonAndTheAccountApart(t *testing.T) {
	app := fiber.New()
	app.Get("/", func(c fiber.Ctx) error {
		if PersonID(c) != "" || AccountID(c) != "" {
			t.Errorf("before Set: person %q, account %q", PersonID(c), AccountID(c))
		}
		// A string key anyone could write names nobody.
		c.Locals("user_id", "other")
		Set(c, "person", "account")
		if PersonID(c) != "person" || AccountID(c) != "account" {
			t.Errorf("after Set: person %q, account %q", PersonID(c), AccountID(c))
		}
		return nil
	})
	if _, err := app.Test(httptest.NewRequest(http.MethodGet, "/", nil)); err != nil {
		t.Fatal(err)
	}
}

// A read by the old string key compiles and finds nothing: every one says
// which of the two it wants.
func TestNobodyReadsTheSignedInIDByAStringKey(t *testing.T) {
	err := filepath.WalkDir("../../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := os.ReadFile(path)
		if strings.Contains(string(src), `Locals("user_id"`) {
			t.Errorf("%s reads or writes Locals(\"user_id\"): use signedin.PersonID or AccountID", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

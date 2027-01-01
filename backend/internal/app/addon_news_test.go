// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
)

func TestCheckAddOnNews(t *testing.T) {
	refused := func(*gorm.DB, []addon.User) ([]int64, error) { return nil, nil }
	chose := func(context.Context, addon.User, bool, bool) error { return nil }
	noSender := "add-on shop: News to everybody needs a Sender, in one line"
	whole := &addon.News{Refused: refused, Chose: chose}
	other := []builtAddOn{{name: "none"}, {name: "first", parts: addon.Parts{News: whole}}}
	for name, c := range map[string]struct {
		news   *addon.News
		before []builtAddOn
		want   string
	}{
		"none, after one":   {before: other},
		"whole":             {news: whole, before: other[:1]},
		"not whole":         {news: &addon.News{Refused: refused}, want: "add-on shop: News needs Refused and Chose"},
		"to everybody":      {news: &addon.News{Refused: refused, Chose: chose, Everybody: true, Sender: "Example Ltd, 1 Main St"}},
		"from nobody":       {news: &addon.News{Refused: refused, Chose: chose, Everybody: true, Sender: " "}, want: noSender},
		"two lines":         {news: &addon.News{Refused: refused, Chose: chose, Sender: "Example Ltd\n1 Main St"}, want: noSender},
		"a second one does": {news: whole, before: other, want: "add-on shop: first has its part in the news already"},
	} {
		err := checkAddOnParts("shop", addon.Parts{News: c.news}, c.before)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	if addOnNews(other) != whole || addOnNews(other[:1]) != nil {
		t.Error("the add-on's part is not found")
	}
}

// newsRefusals is who refused news, in place of the repository.
type newsRefusals []int64

func (n *newsRefusals) ListRefused(context.Context) ([]int64, error) { return *n, nil }

func (n *newsRefusals) EndNews(_ context.Context, userID int64) (bool, error) {
	*n = append(*n, userID)
	return true, nil
}

func TestAddOnHostNews(t *testing.T) {
	h, err := (&addOnServices{storageDir: t.TempDir(), repo: &fakeAddOnRepo{}, news: &newsRefusals{7}}).host(addon.AddOn{Name: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.RefuseNews(context.Background(), 8); err != nil {
		t.Fatal(err)
	}
	if got, err := h.NewsRefused(context.Background()); err != nil || !slices.Equal(got, []int64{7, 8}) {
		t.Errorf("%v, %v", got, err)
	}
}

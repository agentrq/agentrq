// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package region

import (
	"errors"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	us, eu := Region{ID: "us", Name: "United States"}, Region{ID: "eu-west-1", Name: "Europe"}
	for name, tc := range map[string]struct {
		config Config
		want   error
		at     string
	}{
		"nothing set":             {Config{}, nil, ""},
		"an own region, no list":  {Config{Current: "us", Home: true}, nil, ""},
		"a list with the own":     {Config{Current: "us", List: []Region{us, eu}}, nil, ""},
		"the longest id and name": {Config{Current: "a" + strings.Repeat("1", 19), List: []Region{{ID: "a" + strings.Repeat("1", 19), Name: strings.Repeat("é", 40)}}}, nil, ""},
		"a bad own region":        {Config{Current: "US"}, ErrID, `AGENTRQ_REGION: "US"`},
		"a reserved own region":   {Config{Current: "mcp"}, ErrReserved, `AGENTRQ_REGION: "mcp"`},
		"no id":                   {Config{Current: "us", List: []Region{us, {Name: "x"}}}, ErrID, "regions.list[1].id"},
		"one character":           {Config{Current: "us", List: []Region{{ID: "u", Name: "x"}}}, ErrID, "regions.list[0].id"},
		"too long an id":          {Config{Current: "us", List: []Region{{ID: "a" + strings.Repeat("1", 20), Name: "x"}}}, ErrID, "regions.list[0].id"},
		"a digit first":           {Config{Current: "us", List: []Region{{ID: "1us", Name: "x"}}}, ErrID, "regions.list[0].id"},
		"a hyphen last":           {Config{Current: "us", List: []Region{{ID: "us-", Name: "x"}}}, ErrID, "regions.list[0].id"},
		"a newline last":          {Config{Current: "us", List: []Region{{ID: "us\n", Name: "x"}}}, ErrID, "regions.list[0].id"},
		"a dot":                   {Config{Current: "us", List: []Region{{ID: "us.east", Name: "x"}}}, ErrID, "regions.list[0].id"},
		"a reserved id":           {Config{Current: "us", List: []Region{us, {ID: "admin", Name: "x"}}}, ErrReserved, "regions.list[1].id"},
		"an id ending in mcp":     {Config{Current: "eu-mcp"}, ErrReserved, `AGENTRQ_REGION: "eu-mcp"`},
		"an id twice":             {Config{Current: "us", List: []Region{us, us}}, ErrDuplicate, "regions.list[1].id"},
		"no name":                 {Config{Current: "us", List: []Region{{ID: "us", Name: " "}}}, ErrName, "regions.list[0].name"},
		"too long a name":         {Config{Current: "us", List: []Region{{ID: "us", Name: strings.Repeat("x", 41)}}}, ErrName, "regions.list[0].name"},
		"a list, no own region":   {Config{List: []Region{us}}, ErrNoCurrent, "regions: "},
		"the own region left out": {Config{Current: "us", List: []Region{eu}}, ErrNotListed, `regions.list: "us"`},
	} {
		t.Run(name, func(t *testing.T) {
			err := Check(tc.config)
			if !errors.Is(err, tc.want) || (err != nil && !strings.HasPrefix(err.Error(), tc.at)) {
				t.Fatalf("Check = %v, want %v at %q", err, tc.want, tc.at)
			}
		})
	}
}

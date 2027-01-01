// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// The sections are read as they are written, wherever they are in the file,
// and what follows them is read on.
func TestAccountImportFileReadsItsSections(t *testing.T) {
	const mib = 1 << 20
	for name, c := range map[string]struct {
		json string
		want map[string]entity.AccountExportSection
	}{
		"in the middle": {
			`{"version":1,"sections" : { "teams" : {"version": 2 , "data": {"a":"}\\\"]", "b":[1,{}]} } , "x":{"data":[ ],"later":{"y":[1,"z"]},"version":1}},"tasks":[{"title":"after"}]}`,
			map[string]entity.AccountExportSection{"teams": {Version: 2, Data: json.RawMessage(`{"a":"}\\\"]", "b":[1,{}]}`)}, "x": {Version: 1, Data: json.RawMessage(`[ ]`)}},
		},
		"first":            {`{"sections":{},"tasks":[{"title":"after"}],"version":1}`, map[string]entity.AccountExportSection{}},
		"null":             {`{"sections":null ,"tasks":[{"title":"after"}],"version":1}`, map[string]entity.AccountExportSection{}},
		"a section null":   {`{"sections":{"teams":null},"tasks":[{"title":"after"}],"version":1}`, map[string]entity.AccountExportSection{"teams": {}}},
		"last, of numbers": {`{"tasks":[{"title":"after"}],"version":1,"sections":{"t":{"version":1,"data":-1.5e3},"s":{"data":"\u00e9","version":3}}}`, map[string]entity.AccountExportSection{"t": {Version: 1, Data: json.RawMessage(`-1.5e3`)}, "s": {Version: 3, Data: json.RawMessage(`"\u00e9"`)}}},
		"twice": {`{"sections":{"a":{"version":1,"data":1}},"version":1,"sections":{"b":{"version":1,"data":2}},"tasks":[{"title":"after"}]}`,
			map[string]entity.AccountExportSection{"a": {Version: 1, Data: json.RawMessage(`1`)}, "b": {Version: 1, Data: json.RawMessage(`2`)}}},
	} {
		got := FromAccountImportFileToEntity(strings.NewReader(c.json))
		if got == nil || got.Version != 1 || len(got.Tasks) != 1 || got.Tasks[0].Title != "after" || !reflect.DeepEqual(got.Sections, c.want) {
			t.Errorf("%s: read %+v", name, got)
		}
	}

	// Larger than any other record, and of several pieces.
	data := `"` + strings.Repeat("a", entity.AccountImportMaxSectionBytes-2) + `"`
	got := FromAccountImportFileToEntity(io.MultiReader(strings.NewReader(`{"sections":{"projects":{"version":1,"data":`), strings.NewReader(data), strings.NewReader(`}},"version":1}`)))
	if got == nil || got.Version != 1 || string(got.Sections["projects"].Data) != data {
		t.Error("a section of the most it may be was not read whole")
	}
	// One byte more: it alone is left out, whatever it holds.
	for name, start := range map[string]string{"text": `"`, "a list": `["`} {
		end := map[string]string{"text": `"`, "a list": `"]`}[name]
		got = FromAccountImportFileToEntity(io.MultiReader(
			strings.NewReader(`{"sections":{"projects":{"version":1,"data":`+start), repeated("", strings.Repeat("a", mib), "", entity.AccountImportMaxSectionBytes/mib),
			strings.NewReader(end+`},"teams":{"version":1,"data":{}}},"tasks":[{"title":"after"}],"version":1}`)))
		want := map[string]entity.AccountExportSection{"projects": {Version: 1, TooLarge: true}, "teams": {Version: 1, Data: json.RawMessage(`{}`)}}
		if got == nil || got.Version != 1 || len(got.Tasks) != 1 || !reflect.DeepEqual(got.Sections, want) {
			t.Errorf("a section too large, %s: read %v", name, got != nil)
		}
	}
	// Sections count as records.
	many := FromAccountImportFileToEntity(repeated(`{"sections":{"a":{}`, `,"a":{}`, `}}`, entity.AccountImportMaxRecords+5))
	if many == nil {
		t.Error("a file of too many sections is not told as one")
	}
}

func TestAccountImportFileRefusesSectionsThatAreNotJSON(t *testing.T) {
	whole := `{"sections":{"teams":{"version":1,"data":{"a":[1]},"x":2}},"version":1}`
	for i := 1; i < len(whole); i++ {
		if FromAccountImportFileToEntity(strings.NewReader(whole[:i])) != nil {
			t.Errorf("cut to %q it was read", whole[:i])
		}
	}
	for _, sections := range []string{
		`[]`, `1`, `nul`, `"teams"`, `{1:{}}`, `{"teams"{}}`, `{"teams":{} "x":{}}`, `{"teams":{},}`, `{"teams":1}`, `{,}`,
		`{"teams":{"version":"one"}}`, `{"teams":{"version":}}`, `{"teams":{"data":}}`, `{"teams":{"data":{"a":}}}`, `{"teams":{"data":nope}}`,
		`{"teams":{"data":[1}]}}`, `{"teams":{"data":` + strings.Repeat("[", 20000) + strings.Repeat("]", 20000) + `}}`,
		`{"` + strings.Repeat("k", 2000) + `":{}}`, `{"teams":{"version":` + strings.Repeat("1", 2000) + `}}`,
	} {
		if got := FromAccountImportFileToEntity(strings.NewReader(`{"sections":` + sections + `,"version":1}`)); got != nil {
			t.Errorf("%.60s was read: %+v", sections, got.Sections)
		}
	}
	if FromAccountImportFileToEntity(strings.NewReader(`{"sections" {}}`)) != nil {
		t.Error("sections with no colon were read")
	}
}

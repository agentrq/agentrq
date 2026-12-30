// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// What is written is read back, and is said to be as long as it is.
func TestDataFileWriter(t *testing.T) {
	at := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	var b bytes.Buffer
	x := NewDataFileWriter(&b)
	if err := errors.Join(x.Begin("team", 3, at), x.Set("name", "Core"), x.Add("people", 1), x.Add("people", 2, 3), x.Set("last", nil)); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"a list again": x.Add("people", 4), "a value again": x.Set("name", "x"),
	} {
		if !errors.Is(err, ErrExportOrder) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if x.Add("more", func() {}) == nil || x.Set("other", func() {}) == nil {
		t.Error("what is no JSON is written")
	}
	size, err := x.End()
	if err != nil || size.Size != b.Len() || size.Records["people"] != 3 {
		t.Fatalf("ended as %+v, %v, with %d bytes", size, err, b.Len())
	}
	zr, err := gzip.NewReader(&b)
	if err != nil {
		t.Fatal(err)
	}
	f := FromDataFileToEntity(zr)
	const data = `{"name":"Core","people":[1,2,3],"last":null,"more":[]}`
	if f == nil || f.Kind != "team" || f.Version != 3 || !f.ExportedAt.Equal(at) || string(f.Data) != data || size.Data != len(data) {
		t.Errorf("read back %+v, said to be %d", f, size.Data)
	}
}

func TestDataFileRequests(t *testing.T) {
	app := fiber.New()
	app.Get("/:kind", func(c fiber.Ctx) error {
		return c.JSON([]any{FromHTTPRequestToDataFileRequestEntity(c), FromHTTPRequestToAccountImportUploadRequestEntity(c)})
	})
	for query, want := range map[string]string{
		"?of=" + monoflake.ID(5).String(): `[{"Kind":"team","Of":5,`, "": `[{"Kind":"team","Of":0,`, "?of=-": `[null,`,
	} {
		res, err := app.Test(httptest.NewRequest("GET", "/team"+query, nil))
		if err != nil {
			t.Fatal(err)
		}
		if body, _ := io.ReadAll(res.Body); !strings.HasPrefix(string(body), want) || !strings.Contains(string(body), `"Kind":"account"`) {
			t.Errorf("%q is %s", query, body)
		}
	}
}

func TestDataFileWriter_WithNothing(t *testing.T) {
	var b bytes.Buffer
	x := NewDataFileWriter(&b)
	_ = x.Begin("team", 1, time.Time{})
	size, err := x.End()
	zr, _ := gzip.NewReader(&b)
	if text, _ := io.ReadAll(zr); err != nil || !strings.HasSuffix(string(text), `,"data":{}}`) || size.Data != 2 {
		t.Errorf("wrote %s, %v", text, err)
	}
}

// failsAfter takes n bytes.
type failsAfter struct{ n int }

func (f *failsAfter) Write(p []byte) (int, error) {
	if f.n -= len(p); f.n < 0 {
		return 0, io.ErrShortWrite
	}
	return len(p), nil
}

// A write that fails fails the export, wherever it comes.
func TestDataFileWriter_Fails(t *testing.T) {
	failed := map[string]bool{}
	for n := range 200 {
		x := NewDataFileWriter(&failsAfter{n: n << 10})
		step := func(name string, err error) bool {
			failed[name] = failed[name] || err != nil
			return err == nil
		}
		_ = step("begin", x.Begin("team", 1, time.Time{})) &&
			step("add", x.Add("a", noise(64<<10), noise(64<<10))) && step("set", x.Set("b", noise(64<<10))) &&
			step("end", func() error { _, err := x.End(); return err }())
	}
	for _, name := range []string{"add", "set", "end"} {
		if !failed[name] {
			t.Errorf("%s never failed", name)
		}
	}
}

func TestDataFileWriter_FailsAtOnce(t *testing.T) {
	x := NewDataFileWriter(&failsAfter{})
	_ = x.gz.Close() // every write after it fails
	x.list = "a"
	if x.Begin("team", 1, time.Time{}) == nil || x.Set("b", 1) == nil || x.Add("c") == nil {
		t.Error("a write that failed is none")
	}
	if _, err := x.End(); err == nil {
		t.Error("the end that failed is none")
	}
	x.list, x.names = "", map[string]bool{}
	if x.Add("d") == nil || x.Set("e", 1) == nil {
		t.Error("a name that was not written is taken")
	}
	x.list, x.records = "f", map[string]int{}
	if x.Add("f", 1) == nil {
		t.Error("a record that was not written is taken")
	}
}

func noise(n int) string {
	b := make([]byte, n)
	r := uint32(1)
	for i := range b {
		r = r*1664525 + 1013904223
		b[i] = 'a' + byte(r>>24)%26
	}
	return string(b)
}

func TestFromDataFileToEntity(t *testing.T) {
	const head = `{"kind":"team","version":1,"exportedAt":"2026-12-30T09:00:00Z",`
	for name, tc := range map[string]struct {
		file string
		kind string // "" for one that is none
		more func(f *entity.DataFile) bool
	}{
		"no JSON":            {file: "x"},
		"a list":             {file: "[]"},
		"nothing":            {file: "{}"},
		"null":               {file: "null"},
		"of no kind":         {file: `{"data":{}}`},
		"a kind that is not": {file: `{"kind":7}`},
		"cut short":          {file: head + `"data":{`},
		"no JSON in it":      {file: head + `"data":{x}}`},
		"more after it":      {file: head + `"data":{}}{}`},
		"a field cut short":  {file: head + `"other":[`},
		"an account's":       {file: `{"kind":"account","version":1,"x":`, kind: "account"},
		"of an older server": {file: `{"version":1,"exportedAt":"x"`, kind: "account"},
		"with other fields":  {file: head + `"other":[{}],"data":{"a":1}}`, kind: "team", more: func(f *entity.DataFile) bool { return string(f.Data) == `{"a":1}` }},
		"too large": {file: head + `"data":"` + strings.Repeat("a", entity.AccountImportMaxSectionBytes) + `"}`, kind: "team",
			more: func(f *entity.DataFile) bool { return f.TooLarge && f.Data == nil }},
	} {
		f := FromDataFileToEntity(strings.NewReader(tc.file))
		if (f == nil) != (tc.kind == "") || f != nil && (f.Kind != tc.kind || tc.more != nil && !tc.more(f)) {
			t.Errorf("%s: read as %+v", name, f)
		}
	}
}

// An account's import reads no further than the kind of another file.
func TestFromAccountImportFileToEntity_AnotherKind(t *testing.T) {
	if f := FromAccountImportFileToEntity(strings.NewReader(`{"kind":"team","data":{`)); f == nil || f.Kind != "team" {
		t.Errorf("read as %+v", f)
	}
	if f := FromAccountImportFileToEntity(strings.NewReader(`{"kind":7}`)); f != nil {
		t.Errorf("a kind that is none is read as %+v", f)
	}
}

func TestFromDataNotesToHeader(t *testing.T) {
	got := string(FromDataNotesToHeader([]addon.DataNote{{Text: "Zoë 🙂", Link: "/t", LinkText: "T"}}))
	if want := `[{"text":"Zo\u00eb \ud83d\ude42","link":"/t","linkText":"T"}]`; got != want {
		t.Errorf("answered %s, want %s", got, want)
	}
}

// What an add-on's file shows is answered under its names, and a text there was
// no room for is null.
func TestAccountImportResponse_ADataFile(t *testing.T) {
	j := entity.AccountImportJob{AccountImportResult: entity.AccountImportResult{Imported: entity.AccountImported{
		Shown:      []entity.AccountImportedList{{Label: "People", Items: []string{"ada"}}, {Label: "None"}},
		AgentTexts: []entity.AccountImportText{{Kind: "mission", Title: "Core"}, {Kind: "memory", Title: "m", Apart: true}},
		Notes:      []addon.DataNote{{Text: "n"}},
	}}}
	got := string(FromAccountImportJobEntityToHTTPResponse(&j))
	for _, want := range []string{
		`"shown":[{"label":"People","items":["ada"]},{"label":"None","items":[]}]`,
		`"agentTexts":[{"kind":"mission","title":"Core","text":""},{"kind":"memory","title":"m","text":null}]`,
		`"addOnNotes":[{"text":"n"}]`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("answered %s, want %s in it", got, want)
		}
	}
}

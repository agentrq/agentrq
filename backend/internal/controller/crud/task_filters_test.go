// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"reflect"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// A filter field added without its line in the mapper reads as zero in the
// repository, and the listing silently stops narrowing by it.
func TestTaskFilterOf_CarriesEveryField(t *testing.T) {
	var req entity.ListTasksRequest
	fillFields(t, reflect.ValueOf(&req).Elem())
	wantSameFields(t, req, taskFilterOf(req))
}

func TestTaskChangesFilterOf_CarriesEveryField(t *testing.T) {
	var req entity.ListTaskChangesRequest
	fillFields(t, reflect.ValueOf(&req).Elem())
	wantSameFields(t, req, taskChangesFilterOf(req))
}

// fillFields gives every field of the struct v a value other than its zero.
func fillFields(t *testing.T, v reflect.Value) {
	t.Helper()
	for i := 0; i < v.NumField(); i++ {
		f, name := v.Field(i), v.Type().Field(i).Name
		switch {
		case f.Kind() == reflect.Int || f.Kind() == reflect.Int64:
			f.SetInt(int64(i + 1))
		case f.Kind() == reflect.String:
			f.SetString(name)
		case f.Kind() == reflect.Bool:
			f.SetBool(true)
		case f.Type() == reflect.TypeOf([]string(nil)):
			f.Set(reflect.ValueOf([]string{name}))
		case f.Type() == reflect.TypeOf(time.Time{}):
			f.Set(reflect.ValueOf(time.Date(2026, 12, 5, 9, 30, i, 0, time.UTC)))
		default:
			t.Fatalf("fillFields cannot fill %s, a %s", name, f.Type())
		}
	}
}

// wantSameFields wants each field of filter to equal req's field of that name.
func wantSameFields(t *testing.T, req, filter any) {
	t.Helper()
	rv, fv := reflect.ValueOf(req), reflect.ValueOf(filter)
	for i := 0; i < fv.NumField(); i++ {
		name := fv.Type().Field(i).Name
		if name == "Ready" {
			continue // the agent's queue asks for it, never a page
		}
		src := rv.FieldByName(name)
		if !src.IsValid() {
			t.Errorf("%s.%s: the request has no field of that name", fv.Type().Name(), name)
			continue
		}
		if got := fv.Field(i).Interface(); !reflect.DeepEqual(got, src.Interface()) {
			t.Errorf("%s.%s = %v, want %v", fv.Type().Name(), name, got, src.Interface())
		}
	}
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
)

type safe struct {
	ID     int64  `gorm:"primaryKey"`
	Secret string `gorm:"column:token"`
	Note   string `gorm:"type:text;not null"`
	Short  string `gorm:"type:varchar(32)"`
	Size   int64
	Tags   []string `gorm:"serializer:json;type:text"`
}

func (safe) TableName() string { return "addon_safe_items" }

type keyless struct{ Secret string }

func (keyless) TableName() string { return "addon_safe_keyless" }

type stranger struct {
	ID     int64 `gorm:"primaryKey"`
	Secret string
}

func (stranger) TableName() string { return "addon_safe_strangers" }

type broken struct{ C chan int }

func TestSealedTables(t *testing.T) {
	a := addon.AddOn{
		Name: "safe", Block: "safe", Models: []any{&safe{}, &keyless{}},
		Build: func(addon.Host) (addon.Parts, error) { return addon.Parts{}, nil },
	}
	sealed := func(model any, column string) addon.AddOn {
		a.Sealed = &addon.Sealed{Columns: []addon.SealedColumn{{Model: model, Column: column}}}
		return a
	}
	for name, a := range map[string]addon.AddOn{"says nothing": a, "seals nothing": func() addon.AddOn { b := a; b.Sealed = &addon.Sealed{}; return b }()} {
		if got, err := addon.SealedTables(a); got != nil || err != nil {
			t.Errorf("%s = %v, %v", name, got, err)
		}
	}
	got, err := addon.SealedTables(sealed(&safe{}, "token"))
	want := []addon.SealedTable{{Table: "addon_safe_items", Keys: []string{"id"}, Column: "token"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("tables = %+v, %v", got, err)
	}
	// A column whose database type a tag names holds text all the same.
	for _, column := range []string{"note", "short"} {
		if _, err := addon.SealedTables(sealed(&safe{}, column)); err != nil {
			t.Errorf("%s: %v", column, err)
		}
	}
	for _, tc := range []struct {
		model  any
		column string
		want   string
	}{
		{&safe{}, "secret", "no text column secret"},
		{&safe{}, "size", "no text column size"},
		{&safe{}, "tags", "no text column tags"},
		{&stranger{}, "secret", "not one of its Models"},
		{&keyless{}, "secret", "no primary key"},
		{&broken{}, "c", "sealed column c"},
	} {
		if _, err := addon.SealedTables(sealed(tc.model, tc.column)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%T %s: %v", tc.model, tc.column, err)
		}
	}
	bad := sealed(&safe{}, "token")
	bad.Models = []any{&broken{}}
	if _, err := addon.SealedTables(bad); err == nil {
		t.Error("a model that does not parse passed")
	}

	// Register refuses a column that is not there.
	defer func() {
		if r := recover(); r == nil || !strings.Contains(r.(string), "no text column") {
			t.Errorf("Register = %v", r)
		}
	}()
	b := sealed(&safe{}, "nope")
	b.Name, b.Block, b.Models = "safe", "safeblock", []any{&safe{}}
	addon.Register(b)
}

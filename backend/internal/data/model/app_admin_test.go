// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"reflect"
	"testing"
)

func TestTheAdminTablesAreMigratedUnderTheirNames(t *testing.T) {
	want := map[string]bool{"_app_admins": true, "_app_admin_oidc": true}
	for _, m := range Migrated() {
		if named, ok := m.(interface{ TableName() string }); ok {
			delete(want, named.TableName())
		}
	}
	if len(want) != 0 {
		t.Errorf("not migrated: %v", want)
	}
}

// A save of a whole row must not move when the admin was added.
func TestAnAdminsCreatedAtIsWrittenOnce(t *testing.T) {
	f, _ := reflect.TypeFor[AppAdmin]().FieldByName("CreatedAt")
	if got := f.Tag.Get("gorm"); got != "<-:create;not null" {
		t.Errorf("tag %q", got)
	}
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"errors"
	"strings"
	"testing"
)

type note struct {
	ID int64
}

func (note) TableName() string { return "addon_notes_notes" }

type plain struct {
	ID int64
}

type bare struct {
	ID int64
}

func (bare) TableName() string { return "addon_notes_" }

func build(Host) (Parts, error) { return Parts{}, nil }

func valid() AddOn {
	return AddOn{Name: "notes", Block: "notes", Defaults: []byte("enabled: false\ngreeting: hi\n"), Models: []any{&note{}}, Build: build}
}

func TestRegisterKeepsTheOrder(t *testing.T) {
	t.Cleanup(Reset)
	Reset()
	if got := Registered(); len(got) != 0 {
		t.Fatalf("a new registry holds %v", got)
	}
	Register(valid())
	// enabled may be a placeholder the environment fills in.
	second := AddOn{Name: "board2", Block: "board", Build: build, Defaults: []byte("enabled: ${AGENTRQ_BOARD_ON:false}\n")}
	Register(second)
	got := Registered()
	if len(got) != 2 || got[0].Name != "notes" || got[1].Name != "board2" {
		t.Fatalf("registered %v", got)
	}
	// A copy: changing it changes nothing registered.
	got[0].Name = "changed"
	if Registered()[0].Name != "notes" {
		t.Error("Registered handed out the registry itself")
	}
}

func TestRegisterRefusesWhatIsNotValid(t *testing.T) {
	t.Cleanup(Reset)
	for name, tc := range map[string]struct {
		a    AddOn
		want string
	}{
		"an empty name":        {AddOn{Block: "b", Build: build}, "is not an add-on name"},
		"an upper case name":   {AddOn{Name: "Notes", Block: "b", Build: build}, "is not an add-on name"},
		"a name with a dash":   {AddOn{Name: "my-notes", Block: "b", Build: build}, "is not an add-on name"},
		"a leading digit":      {AddOn{Name: "1notes", Block: "b", Build: build}, "is not an add-on name"},
		"a name too long":      {AddOn{Name: "a" + strings.Repeat("b", 31), Block: "b", Build: build}, "is not an add-on name"},
		"no block":             {AddOn{Name: "notes", Build: build}, "names no config block"},
		"no build":             {AddOn{Name: "notes", Block: "b"}, "has no Build"},
		"a table of another":   {AddOn{Name: "notes", Block: "b", Build: build, Models: []any{&plain{}}}, "table plains does not start with addon_notes_"},
		"a table named prefix": {AddOn{Name: "notes", Block: "b", Build: build, Models: []any{&bare{}}}, "does not start with addon_notes_"},
		"a model gorm refuses": {AddOn{Name: "notes", Block: "b", Build: build, Models: []any{42}}, "notes: "},
		"defaults not yaml":    {AddOn{Name: "notes", Block: "b", Build: build, Defaults: []byte("[1, 2")}, "notes's defaults: "},
		"defaults turned on":   {AddOn{Name: "notes", Block: "b", Build: build, Defaults: []byte("enabled: true\n")}, "notes's defaults turn it on"},
	} {
		if err := check(tc.a, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}

	Reset()
	Register(valid())
	for name, tc := range map[string]struct {
		a    AddOn
		want string
	}{
		"the same name":  {AddOn{Name: "notes", Block: "other", Build: build}, "notes is registered twice"},
		"the same block": {AddOn{Name: "other", Block: "notes", Build: build}, "notes and other both read the notes block"},
	} {
		func() {
			defer func() {
				r, _ := recover().(string)
				if !strings.HasPrefix(r, "addon: ") || !strings.Contains(r, tc.want) {
					t.Errorf("%s: panicked with %q, want %q", name, r, tc.want)
				}
			}()
			Register(tc.a)
		}()
	}
	if got := Registered(); len(got) != 1 {
		t.Errorf("a refused add-on was registered: %v", got)
	}
}

type config map[string]string

func (c config) Populate(block string, v any) error {
	raw, ok := c[block]
	if !ok {
		return nil
	}
	if raw == "!" {
		return errors.New("unreadable")
	}
	*(v.(*struct {
		Enabled bool `yaml:"enabled"`
	})) = struct {
		Enabled bool `yaml:"enabled"`
	}{Enabled: raw == "on"}
	return nil
}

func TestEnabledReadsTheBlock(t *testing.T) {
	a := valid()
	for raw, want := range map[string]bool{"on": true, "off": false} {
		if got, err := Enabled(config{"notes": raw}, a); err != nil || got != want {
			t.Errorf("%s: %v, %v", raw, got, err)
		}
	}
	if got, err := Enabled(config{}, a); err != nil || got {
		t.Errorf("no block: %v, %v", got, err)
	}
	if _, err := Enabled(config{"notes": "!"}, a); err == nil || !strings.HasPrefix(err.Error(), "notes: ") {
		t.Errorf("unreadable: %v", err)
	}
}

func TestTablePrefix(t *testing.T) {
	if got := TablePrefix("webhook"); got != "addon_webhook_" {
		t.Errorf("TablePrefix = %q", got)
	}
}

// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"errors"
	"fmt"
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
		"an empty name":             {AddOn{Block: "b", Build: build}, "is not an add-on name"},
		"an upper case name":        {AddOn{Name: "Notes", Block: "b", Build: build}, "is not an add-on name"},
		"a name with a dash":        {AddOn{Name: "my-notes", Block: "b", Build: build}, "is not an add-on name"},
		"a leading digit":           {AddOn{Name: "1notes", Block: "b", Build: build}, "is not an add-on name"},
		"a name too long":           {AddOn{Name: "a" + strings.Repeat("b", 31), Block: "b", Build: build}, "is not an add-on name"},
		"no block":                  {AddOn{Name: "notes", Build: build}, "names no config block"},
		"no build":                  {AddOn{Name: "notes", Block: "b"}, "has no Build"},
		"a table of another":        {AddOn{Name: "notes", Block: "b", Build: build, Models: []any{&plain{}}}, "table plains does not start with addon_notes_"},
		"a table named prefix":      {AddOn{Name: "notes", Block: "b", Build: build, Models: []any{&bare{}}}, "does not start with addon_notes_"},
		"a model gorm refuses":      {AddOn{Name: "notes", Block: "b", Build: build, Models: []any{42}}, "notes: "},
		"defaults not yaml":         {AddOn{Name: "notes", Block: "b", Build: build, Defaults: []byte("[1, 2")}, "notes's defaults: "},
		"defaults turned on":        {AddOn{Name: "notes", Block: "b", Build: build, Defaults: []byte("enabled: true\n")}, "notes's defaults turn it on"},
		"a telemetry dash":          {AddOn{Name: "notes", Block: "b", Build: build, Telemetry: []TelemetryAction{{Name: "note-add"}}}, `telemetry action "note-add" is not a name`},
		"a telemetry digit":         {AddOn{Name: "notes", Block: "b", Build: build, Telemetry: []TelemetryAction{{Name: "1add"}}}, `telemetry action "1add" is not a name`},
		"a license link not https":  {AddOn{Name: "notes", Block: "b", Build: build, License: "L", LicenseEmail: "hi@example.com", LicenseURL: "javascript:alert(1)"}, `notes's license link "javascript:alert(1)" is not an https URL`},
		"a license link no host":    {AddOn{Name: "notes", Block: "b", Build: build, License: "L", LicenseEmail: "hi@example.com", LicenseURL: "https:///x"}, "is not an https URL"},
		"a license link unparsed":   {AddOn{Name: "notes", Block: "b", Build: build, License: "L", LicenseEmail: "hi@example.com", LicenseURL: "https://x/%zz"}, "is not an https URL"},
		"a license link unnamed":    {AddOn{Name: "notes", Block: "b", Build: build, LicenseURL: "https://example.com/l"}, "notes links a license it does not name"},
		"a license with no contact": {AddOn{Name: "notes", Block: "b", Build: build, License: "L"}, "notes names a license but no license email to ask for another"},
		"a contact with no license": {AddOn{Name: "notes", Block: "b", Build: build, LicenseEmail: "hi@example.com"}, "notes names a license contact but no license"},
		"a subject with no license": {AddOn{Name: "notes", Block: "b", Build: build, LicenseSubject: "s"}, "notes names a license contact but no license"},
		"a contact not an address":  {AddOn{Name: "notes", Block: "b", Build: build, License: "L", LicenseEmail: "hi"}, `notes's license email "hi" is not a bare address`},
		"a contact with a name":     {AddOn{Name: "notes", Block: "b", Build: build, License: "L", LicenseEmail: "Hi <hi@example.com>"}, "is not a bare address"},
		"a contact as a mail link":  {AddOn{Name: "notes", Block: "b", Build: build, License: "L", LicenseEmail: "hi@example.com?cc=x@example.com"}, "is not a bare address"},
		"a subject of two lines":    {AddOn{Name: "notes", Block: "b", Build: build, License: "L", LicenseEmail: "hi@example.com", LicenseSubject: "a\nBcc: x@example.com"}, "notes's license subject is not one line of up to 200 bytes"},
		"a subject too long":        {AddOn{Name: "notes", Block: "b", Build: build, License: "L", LicenseEmail: "hi@example.com", LicenseSubject: strings.Repeat("s", 201)}, "is not one line"},
		"telemetry twice":           {AddOn{Name: "notes", Block: "b", Build: build, Telemetry: []TelemetryAction{{Name: "add"}, {Name: "add", NotStored: true}}}, "notes counts add twice"},
		"an outcome not a name":     {AddOn{Name: "notes", Block: "b", Build: build, Telemetry: []TelemetryAction{{Name: "push", Outcomes: []string{"Failed"}}}}, `push has an outcome "Failed" that is not a name`},
		"an outcome twice":          {AddOn{Name: "notes", Block: "b", Build: build, Telemetry: []TelemetryAction{{Name: "push", Outcomes: []string{"ok", "ok"}}}}, `push has an outcome "ok"`},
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

// The variable alone turns the add-on on: a default that stored its value
// would leave the add-on on once the variable is gone.
func TestRegisterChecksTheVariableThatTurnsItOn(t *testing.T) {
	for name, tc := range map[string]struct{ env, defaults, want string }{
		"plain":          {"AGENTRQ_NOTES_ENABLED", "enabled: false\n", ""},
		"no enabled":     {"AGENTRQ_NOTES_ENABLED", "greeting: hi\n", ""},
		"no defaults":    {"AGENTRQ_NOTES_ENABLED", "", ""},
		"none named":     {"", "enabled: ${AGENTRQ_NOTES_ENABLED:false}\n", ""},
		"another's name": {"NOTES_ENABLED", "enabled: false\n", `notes is turned on by "NOTES_ENABLED", which is not a variable's name`},
		"lower case":     {"AGENTRQ_notes", "enabled: false\n", "not a variable's name"},
		"no name":        {"AGENTRQ_", "enabled: false\n", "not a variable's name"},
		"placeholder":    {"AGENTRQ_NOTES_ENABLED", "enabled: ${AGENTRQ_NOTES_ENABLED:false}\n", "notes is turned on by AGENTRQ_NOTES_ENABLED, so its defaults' enabled must be false"},
	} {
		t.Run(name, func(t *testing.T) {
			a := valid()
			a.EnabledEnv, a.Defaults = tc.env, []byte(tc.defaults)
			err := check(a, nil)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("check = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestTablePrefix(t *testing.T) {
	if got := TablePrefix("webhook"); got != "addon_webhook_" {
		t.Errorf("TablePrefix = %q", got)
	}
}

// An add-on may count its own actions under names of its own, and name its
// license.
func TestRegisterTakesTelemetryNames(t *testing.T) {
	a := valid()
	a.Telemetry = []TelemetryAction{{Name: "add"}, {Name: "deliver_failed", NotStored: true}}
	a.License, a.LicenseURL = "PolyForm Noncommercial License 1.0.0", "https://polyformproject.org/licenses/noncommercial/1.0.0"
	a.LicenseEmail, a.LicenseSubject = "hi@example.com", "Commercial License for Notes Add-on"
	if err := check(a, nil); err != nil {
		t.Fatal(err)
	}
}

// The events are listed once each, under a namespace, and a caller cannot
// change the list.
func TestEventTypes(t *testing.T) {
	got := EventTypes()
	seen := map[string]bool{}
	for _, e := range got {
		if ns, name, ok := strings.Cut(e.Type, "."); !ok || ns == "" || name == "" || e.Description == "" {
			t.Errorf("%+v is not a namespaced, described event", e)
		}
		if seen[e.Type] {
			t.Errorf("%s is listed twice", e.Type)
		}
		seen[e.Type] = true
	}
	got[0].Type = "changed"
	if EventTypes()[0].Type != "task.created" {
		t.Error("a caller changed the list")
	}
}

// A refusal reads as its message, and is found in a wrapped error.
func TestRefusal(t *testing.T) {
	var r *Refusal
	err := fmt.Errorf("issue: %w", &Refusal{Status: 429, Message: "rate limit exceeded"})
	if !errors.As(err, &r) || r.Status != 429 || r.Error() != "rate limit exceeded" {
		t.Errorf("%v = %+v", err, r)
	}
}

// An adoption names a setting of another block, and one of the add-on's
// defaults that nothing else goes to.
func TestRegisterChecksAdoptions(t *testing.T) {
	for name, tc := range map[string]struct {
		adopts []Adoption
		want   string
	}{
		"fine":              {[]Adoption{{"auth", "google", "google"}, {"auth", "a.b", "more.b"}, {"auth", "a.c", "more.c"}}, ""},
		"no block":          {[]Adoption{{"", "google", "google"}}, "names no setting"},
		"no path":           {[]Adoption{{"auth", "", "google"}}, "names no setting"},
		"half a path":       {[]Adoption{{"auth", "google.", "google"}}, "names no setting"},
		"its own block":     {[]Adoption{{"notes", "google", "google"}}, "from its own block"},
		"enabled":           {[]Adoption{{"auth", "google", "enabled"}}, "an admin turns it on"},
		"no such setting":   {[]Adoption{{"auth", "google", "gogle"}}, `as "gogle", which its defaults do not have`},
		"none in a value":   {[]Adoption{{"auth", "google", "google.id"}}, "which its defaults do not have"},
		"nowhere":           {[]Adoption{{"auth", "google", ""}}, "which its defaults do not have"},
		"two in one":        {[]Adoption{{"auth", "google", "google"}, {"auth", "github", "google"}}, "two settings as google and google"},
		"one in the other":  {[]Adoption{{"auth", "google", "more.b"}, {"auth", "github", "more"}}, "two settings as more.b and more"},
		"an empty group":    {[]Adoption{{"auth", "google", "none"}}, "as none, whose settings its defaults do not name"},
		"a pair at the top": {[]Adoption{{"auth", "google.id", "google"}, {"auth", "google.name", "top"}}, "the settings of auth.google apart"},
		"a pair in two":     {[]Adoption{{"auth", "google.id", "more.b"}, {"auth", "google.name", "other.b"}}, "the settings of auth.google apart"},
		"two groups of one": {[]Adoption{{"auth", "login.google", "more"}, {"auth", "login.github", "other"}}, ""},
		"a block's pair":    {[]Adoption{{"githubApp", "id", "google"}, {"githubApp", "name", "top"}}, "the settings of githubApp apart"},
		"a secret in clear": {[]Adoption{{"auth", "hookSecret", "top"}}, "adopts the secret auth.hookSecret as top"},
		"a secret kept":     {[]Adoption{{"auth", "google.clientSecret", "apiToken"}}, ""},
		"one at the top":    {[]Adoption{{"auth", "google.id", "google"}}, ""},
	} {
		a := valid()
		a.Defaults = []byte("enabled: false\ngoogle: x\ntop: x\nnone: {}\nmore:\n  b: 1\n  c: 2\nother:\n  b: 1\napiToken: x\n")
		a.Adopts = tc.adopts
		err := check(a, nil)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The setting that holds the add-on's own license key is declared with who
// says that the server's license covers the add-on, and is text in its defaults.
func TestRegisterChecksTheLicenseField(t *testing.T) {
	covers := func(string, string, []string) bool { return true }
	for name, tc := range map[string]struct {
		field  string
		covers func(edition, key string, names []string) bool
		want   string
	}{
		"both":            {"licenseKey", covers, ""},
		"filled from env": {"envLicenseKey", covers, ""},
		"without a value": {"unsetLicenseKey", covers, ""},
		"neither":         {"", nil, ""},
		"no function":     {"licenseKey", nil, "names the license setting licenseKey but not when the server's license covers it"},
		"no setting":      {"", covers, "says when the server's license covers it but not which setting holds its own key"},
		"no such setting": {"licenceKey", covers, `"licenceKey" for its license key, which is no text setting at the top of its defaults`},
		"one shown":       {"greeting", covers, `"greeting" for its license key, which the config page and the audit log would show`},
		"a nested one":    {"more.key", covers, "which is no text setting"},
		"a group":         {"more", covers, "which is no text setting"},
		"a number":        {"most", covers, "which is no text setting"},
		"its switch":      {"enabled", covers, "which is no text setting"},
	} {
		a := valid()
		a.Defaults = []byte("enabled: ${AGENTRQ_NOTES_ON:false}\nlicenseKey: \"\"\nenvLicenseKey: ${AGENTRQ_NOTES_KEY:}\nunsetLicenseKey:\ngreeting: hi\nmost: 1\nmore:\n  key: x\n")
		a.LicenseField, a.LicensedBy = tc.field, tc.covers
		err := check(a, nil)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
}

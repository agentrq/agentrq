// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"strings"
	"testing"
)

// Each enum's names, from 0, one past its last value: the API's words, which
// parse back to their value.
func TestProjectEnumNames(t *testing.T) {
	names := func(n int, name func(i int) string) string {
		out := make([]string, n)
		for i := range out {
			out[i] = name(i)
		}
		return strings.Join(out, " ")
	}
	for what, c := range map[string]struct{ got, want string }{
		"statuses":   {names(9, func(i int) string { return ProjectStatus(i).String() }), "unknown backlog notstarted ongoing blocked archived completed rejected unknown"},
		"priorities": {names(6, func(i int) string { return IssuePriority(i).String() }), "none urgent high medium low none"},
		"kinds":      {names(8, func(i int) string { return LinkKind(i).String() }), "unknown task pullRequest issue run pano external unknown"},
		"providers":  {names(6, func(i int) string { return LinkProvider(i).String() }), "unknown agentrq github gitlab other unknown"},
		"colours":    {names(7, func(i int) string { return ProjectColor(i).String() }), "gray blue purple pink red sky gray"},
		"active":     {names(9, func(i int) string { return map[bool]string{true: "y", false: "n"}[ProjectStatus(i).Active()] }), "n y y y y n n n n"},
	} {
		if c.got != c.want {
			t.Errorf("%s: %q, want %q", what, c.got, c.want)
		}
	}
	for s := ProjectStatusBacklog; s <= ProjectStatusRejected; s++ {
		if ParseProjectStatus(s.String()) != s {
			t.Errorf("%s does not parse back", s)
		}
	}
	for p := IssuePriorityNone; p <= IssuePriorityLow; p++ {
		if got, ok := ParseIssuePriority(p.String()); !ok || got != p {
			t.Errorf("%s does not parse back", p)
		}
	}
	for c := ProjectColorGray; c <= ProjectColorSky; c++ {
		if got, ok := ParseProjectColor(c.String()); !ok || got != c {
			t.Errorf("%s does not parse back", c)
		}
	}
	if ParseProjectStatus("done") != ProjectStatusUnknown {
		t.Error("an unknown status parsed")
	}
	if _, ok := ParseIssuePriority("p1"); ok {
		t.Error("an unknown priority parsed")
	}
	if _, ok := ParseProjectColor("green"); ok {
		t.Error("an unknown colour parsed")
	}
}

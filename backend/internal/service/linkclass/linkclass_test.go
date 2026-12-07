// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package linkclass

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

type fixture struct {
	Origin string `json:"origin"`
	Cases  []struct {
		Href string `json:"href"`
		Text string `json:"text"`
		Want *struct {
			Kind     string `json:"kind"`
			Provider string `json:"provider"`
			Key      string `json:"key"`
			Label    string `json:"label"`
		} `json:"want"`
	} `json:"cases"`
}

// The same cases run against the Links panel's classifyLink in a vitest,
// so the server and the panel agree on every one.
func TestClassifyAgreesWithTheLinksPanel(t *testing.T) {
	b, err := os.ReadFile("testdata/classify.json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Cases) < 20 {
		t.Fatalf("the fixture has %d cases", len(f.Cases))
	}
	for _, c := range f.Cases {
		got, ok := Classify(c.Href, c.Text, f.Origin)
		if c.Want == nil {
			if ok {
				t.Errorf("%s is listed as %+v, want not listed", c.Href, got)
			}
			continue
		}
		if !ok {
			t.Errorf("%s is not listed, want %+v", c.Href, *c.Want)
			continue
		}
		if string(got.Kind) != c.Want.Kind || string(got.Provider) != c.Want.Provider || got.Key != c.Want.Key || got.Label != c.Want.Label {
			t.Errorf("%s (%q) is %s/%s %q %q, want %s/%s %q %q", c.Href, c.Text, got.Kind, got.Provider, got.Key, got.Label,
				c.Want.Kind, c.Want.Provider, c.Want.Key, c.Want.Label)
		}
	}
}

func TestClassifyNamesTheIDOfAnAgentRQLink(t *testing.T) {
	for href, id := range map[string]string{
		"https://a.example/pano/0nP":                     "0nP",
		"https://a.example/workspaces/w/tasks/0nT":       "0nT",
		"https://a.example/teams/t/issues/ENG-7":         "ENG-7",
		"https://a.example/teams/t/workspaces/w/tasks/x": "x",
	} {
		got, ok := Classify(href, "", "https://a.example")
		if !ok || got.ID != id {
			t.Errorf("%s names %q, want %q", href, got.ID, id)
		}
	}
	if got, _ := Classify("https://b.example/x", "", "https://a.example"); got.ID != "" {
		t.Errorf("an external link names %q", got.ID)
	}
}

func TestClassifyRefusesWhatDoesNotParse(t *testing.T) {
	for _, href := range []string{"https://a.example/%zz", "%zz", "https://", "/relative"} {
		origin := "https://a.example"
		if href == "/relative" {
			origin = ""
		}
		if got, ok := Classify(href, "", origin); ok {
			t.Errorf("%q is listed as %+v", href, got)
		}
	}
	if _, ok := Classify("/relative", "", "%zz"); ok {
		t.Error("a relative link is listed against an origin that does not parse")
	}
	if got, ok := Classify("https://b.example/x", "", "%zz"); !ok || got.Kind != KindExternal {
		t.Errorf("an absolute link with no origin to compare is %+v %v, want external", got, ok)
	}
}

func TestClassifyWritesTheUserAndAnEmptyQuery(t *testing.T) {
	got, _ := Classify("https://u:p@b.example/x?", "", "https://a.example")
	if got.Key != "https://u:p@b.example/x?" {
		t.Errorf("the key is %q", got.Key)
	}
}

func TestValid(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://example.com/x":   true,
		"HTTP://example.com":      true,
		"":                        false,
		"javascript:alert(1)":     false,
		"ftp://example.com":       false,
		"/pano/x":                 false,
		"https://":                false,
		"https://example.com/a b": false,
		"https://example.com/%zz": false,
		"https://example.com/" + strings.Repeat("a", 2028): true,
		"https://example.com/" + strings.Repeat("a", 2029): false,
	} {
		if got := Valid(raw); got != want {
			t.Errorf("Valid(%.40q…) = %v, want %v", raw, got, want)
		}
	}
}

func TestKeyHashIsStable(t *testing.T) {
	if KeyHash("agentrq/agentrq#12") != KeyHash("agentrq/agentrq#12") || KeyHash("a") == KeyHash("b") {
		t.Error("the key hash is not a function of the key")
	}
	// xxhash64 of the empty string, reinterpreted as int64.
	if got := KeyHash(""); got != -1205034819632174695 {
		t.Errorf("KeyHash(\"\") = %d", got)
	}
}

func TestPathTitle(t *testing.T) {
	for path, want := range map[string]string{
		"/":              "",
		"/12":            "12",
		"/a/-":           "-",
		"/one_two+three": "one two three",
		"/bad%zz":        "bad%zz",
	} {
		if got := PathTitle(path); got != want {
			t.Errorf("PathTitle(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestOrIsEmptyWhenEveryValueIs(t *testing.T) {
	if got := or("", ""); got != "" {
		t.Errorf("or of empties is %q", got)
	}
}

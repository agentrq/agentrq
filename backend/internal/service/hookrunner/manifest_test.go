// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hookrunner

import (
	"encoding/json"
	"strings"
	"testing"
)

func validManifest() Manifest {
	return Manifest{
		ABIVersion: ABIVersion, Name: "github", Version: "1.0.0", Description: "GitHub",
		Inputs: []Input{
			{Name: "webhookSecret", Label: "Webhook secret", Type: InputString, Secret: true, Required: true},
			{Name: "branches", Type: InputArray, Items: InputString},
			{Name: "minutes", Type: InputNumber},
			{Name: "drafts", Type: InputBoolean},
		},
		Events: []Event{{Name: "ci.failed", Description: "A run failed"}, {Name: "pr_opened-2"}},
	}
}

func TestParseManifestAcceptsAValidOne(t *testing.T) {
	b, _ := json.Marshal(validManifest())
	m, err := parseManifest(b)
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "github" || !m.Declares("ci.failed") || m.Declares("push") {
		t.Errorf("manifest = %+v", m)
	}
}

func TestParseManifestAcceptsAnIcon(t *testing.T) {
	for _, icon := range []string{"data:image/svg+xml;base64,PHN2Zy8+", "data:image/png;base64,iVBORw0KGgo="} {
		m := validManifest()
		m.Icon = icon
		b, _ := json.Marshal(m)
		got, err := parseManifest(b)
		if err != nil || got.Icon != icon {
			t.Errorf("icon %q: manifest = %+v, err = %v", icon, got, err)
		}
	}
}

func TestParseManifestKeepsASecretFromTheProvider(t *testing.T) {
	m := validManifest()
	m.Inputs[0].FromProvider = true
	b, _ := json.Marshal(m)
	got, err := parseManifest(b)
	if err != nil || !got.Inputs[0].FromProvider {
		t.Errorf("manifest = %+v, err = %v", got, err)
	}
}

func TestParseManifestRefuses(t *testing.T) {
	long := strings.Repeat("x", maxTextSize+1)
	for _, tc := range []struct {
		name   string
		change func(*Manifest)
		want   string
	}{
		{"another ABI", func(m *Manifest) { m.ABIVersion = 2 }, "abiVersion 2"},
		{"a bad name", func(m *Manifest) { m.Name = "GitHub" }, "name"},
		{"no version", func(m *Manifest) { m.Version = "" }, "version"},
		{"a long version", func(m *Manifest) { m.Version = strings.Repeat("1", 33) }, "version"},
		{"a long description", func(m *Manifest) { m.Description = long }, "description"},
		{"an icon that is a URL", func(m *Manifest) { m.Icon = "https://example.com/icon.svg" }, "icon"},
		{"an icon of another type", func(m *Manifest) { m.Icon = "data:text/html;base64,PGI+" }, "icon"},
		{"an icon not base64", func(m *Manifest) { m.Icon = "data:image/svg+xml;base64,<svg/>" }, "icon"},
		{"an empty icon", func(m *Manifest) { m.Icon = "data:image/png;base64," }, "icon"},
		{"a large icon", func(m *Manifest) {
			m.Icon = "data:image/png;base64," + strings.Repeat("A", MaxIconSize)
		}, "icon"},
		{"too many inputs", func(m *Manifest) {
			for i := range maxInputs {
				m.Inputs = append(m.Inputs, Input{Name: "i" + strings.Repeat("x", i), Type: InputString})
			}
		}, "inputs"},
		{"no events", func(m *Manifest) { m.Events = nil }, "events"},
		{"too many events", func(m *Manifest) { m.Events = make([]Event, maxEvents+1) }, "events"},
		{"a bad input name", func(m *Manifest) { m.Inputs[1].Name = "1st" }, "input name"},
		{"a long label", func(m *Manifest) { m.Inputs[1].Label = long }, "label"},
		{"a long placeholder", func(m *Manifest) { m.Inputs[1].Placeholder = long }, "placeholder"},
		{"an unknown type", func(m *Manifest) { m.Inputs[1].Type = "object" }, "type"},
		{"a secret number", func(m *Manifest) { m.Inputs[2].Secret = true }, "only a string"},
		{"a plain input from the provider", func(m *Manifest) { m.Inputs[1].FromProvider = true }, "only a secret"},
		{"an array of booleans", func(m *Manifest) { m.Inputs[1].Items = InputBoolean }, "items"},
		{"items on a string", func(m *Manifest) { m.Inputs[0].Items = InputString }, "items is for an array"},
		{"an input twice", func(m *Manifest) { m.Inputs[1].Name = "webhookSecret" }, "twice"},
		{"no required secret", func(m *Manifest) { m.Inputs[0].Required = false }, "required secret"},
		{"a bad event name", func(m *Manifest) { m.Events[0].Name = "CI failed" }, "event name"},
		{"an event twice", func(m *Manifest) { m.Events[1].Name = "ci.failed" }, "twice"},
		{"a long event description", func(m *Manifest) { m.Events[0].Description = long }, "description"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := validManifest()
			tc.change(&m)
			b, _ := json.Marshal(m)
			if _, err := parseManifest(b); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one naming %q", err, tc.want)
			}
		})
	}
	if _, err := parseManifest([]byte("{")); err == nil || !strings.Contains(err.Error(), "not JSON") {
		t.Errorf("err = %v", err)
	}
}

func TestParseResult(t *testing.T) {
	m := validManifest()
	big := strings.Repeat("x", 1025)
	for _, tc := range []struct {
		name string
		out  string
		want string // an error, or the first payload
	}{
		{"a string payload as is", `{"accept":true,"events":[{"name":"ci.failed","payload":"a \"b\""}]}`, `a "b"`},
		{"an object compacted", `{"accept":true,"events":[{"name":"ci.failed","payload":{ "a" : [1, 2] }}]}`, `{"a":[1,2]}`},
		{"a number", `{"accept":true,"events":[{"name":"ci.failed","payload":42}]}`, `42`},
		{"no payload", `{"accept":true,"events":[{"name":"ci.failed"}]}`, ``},
		{"a null payload", `{"accept":true,"events":[{"name":"ci.failed","payload":null}]}`, ``},
		{"not JSON", `nope`, "not JSON"},
		{"a long reason", `{"accept":false,"reason":"` + strings.Repeat("r", maxReasonSize+1) + `"}`, "reason"},
		{"a rejection with events", `{"accept":false,"events":[{"name":"ci.failed"}]}`, "rejected"},
		{"too many events", `{"accept":true,"events":[` + strings.TrimSuffix(strings.Repeat(`{"name":"ci.failed"},`, MaxEventsPerRequest+1), ",") + `]}`, "at most 32"},
		{"an undeclared event", `{"accept":true,"events":[{"name":"push"}]}`, "not declared"},
		{"a long dedup key", `{"accept":true,"events":[{"name":"ci.failed","dedupKey":"` + strings.Repeat("k", maxDedupKeySize+1) + `"}]}`, "dedupKey"},
		{"a long subject", `{"accept":true,"events":[{"name":"ci.failed","subject":"` + strings.Repeat("é", MaxSubjectLength+1) + `"}]}`, "subject is over 76 characters"},
		{"a subject of exactly the limit", `{"accept":true,"events":[{"name":"ci.failed","payload":"p","subject":"` + strings.Repeat("é", MaxSubjectLength) + `"}]}`, "p"},
		{"a subject on two lines", `{"accept":true,"events":[{"name":"ci.failed","subject":"Jira issue ABC-1\nmore"}]}`, "not one line of text"},
		{"a subject with a carriage return", `{"accept":true,"events":[{"name":"ci.failed","subject":"Jira issue ABC-1\r"}]}`, "not one line of text"},
		{"a subject with a NUL", `{"accept":true,"events":[{"name":"ci.failed","subject":"Bug\u0000x"}]}`, "not one line of text"},
		{"a subject with a tab", `{"accept":true,"events":[{"name":"ci.failed","subject":"Bug\tx"}]}`, "not one line of text"},
		{"a subject with a line separator", `{"accept":true,"events":[{"name":"ci.failed","subject":"Bug\u2028x"}]}`, "not one line of text"},
		{"a subject with a paragraph separator", `{"accept":true,"events":[{"name":"ci.failed","subject":"Bug\u2029x"}]}`, "not one line of text"},
		{"too many faq", `{"accept":true,"events":[{"name":"ci.failed","faq":[` + strings.TrimSuffix(strings.Repeat(`{"q":"q","a":"a"},`, maxFAQs+1), ",") + `]}]}`, "faq entries"},
		{"a large payload", `{"accept":true,"events":[{"name":"ci.failed","payload":"` + big + `"}]}`, "at most 1024"},
		{"a large faq", `{"accept":true,"events":[{"name":"ci.failed","payload":"p","faq":[{"q":"` + big + `","a":""}]}]}`, "at most 1024"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := parseResult([]byte(tc.out), m, 1024)
			if err != nil {
				if _, final := err.(*OutputError); !final || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("err = %v, want an OutputError naming %q", err, tc.want)
				}
				return
			}
			if len(res.Events) != 1 || res.Events[0].Payload != tc.want {
				t.Errorf("result = %+v, want payload %q", res, tc.want)
			}
		})
	}
}

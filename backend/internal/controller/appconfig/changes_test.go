// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"strings"
	"testing"
)

func TestChangesNameWhatASaveChanged(t *testing.T) {
	obj := func(t *testing.T, s string) map[string]any {
		t.Helper()
		m, err := decodeObject([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	for name, tc := range map[string]struct{ before, after, want string }{
		"nothing changed": {`{"a":1}`, `{"a":1}`, `[]`},
		"a value, by its path": {`{"rateLimit":{"perMinute":1200,"on":true}}`, `{"rateLimit":{"perMinute":600,"on":true}}`,
			`[{"field":"rateLimit.perMinute","before":1200,"after":600}]`},
		"added and removed, in order": {`{"b":"x"}`, `{"a":"y"}`,
			`[{"field":"a","before":null,"after":"y"},{"field":"b","before":"x","after":null}]`},
		"a secret set, changed and cleared": {`{"clientSecret":"","apiKey":"old","password":"p"}`, `{"clientSecret":"new","apiKey":"newer","password":""}`,
			`[{"field":"apiKey","before":"********","after":"********"},{"field":"clientSecret","before":"","after":"********"},{"field":"password","before":"********","after":""}]`},
		"a group that became a value": {`{"g":{"token":"t"}}`, `{"g":"plain"}`,
			`[{"field":"g","before":{"token":"********"},"after":"plain"}]`},
		"a list, its secrets masked": {`{"providers":[{"id":"a","clientSecret":"s1"}]}`, `{"providers":[{"id":"a","clientSecret":"s2"},{"id":"b","clientSecret":"s3"}]}`,
			`[{"field":"providers","before":[{"clientSecret":"********","id":"a"}],"after":[{"clientSecret":"********","id":"a"},{"clientSecret":"********","id":"b"}]}]`},
		"a secret that is not text": {`{"providers":[{"id":"a","apiKey":123456,"privateKey":{"pem":"PEMDATA"}}]}`, `{"providers":[{"id":"a","apiKey":654321,"privateKey":{"pem":"PEMDATA2"}}]}`,
			`[{"field":"providers","before":[{"apiKey":"********","id":"a","privateKey":"********"}],"after":[{"apiKey":"********","id":"a","privateKey":"********"}]}]`},
		"an address keeps only its domain": {`{"from":"ops@acme.example","letsencryptEmail":"a@b.example"}`, `{"from":"alerts@acme.example","letsencryptEmail":"c@d.example"}`,
			`[{"field":"from","before":"********@acme.example","after":"********@acme.example"},{"field":"letsencryptEmail","before":"********@b.example","after":"********@d.example"}]`},
		"a user name shows only as set": {`{"smtp":{"username":"jdoe","port":25}}`, `{"smtp":{"username":"mroe","port":25}}`,
			`[{"field":"smtp.username","before":"********","after":"********"}]`},
		"credentials in a URL": {`{"endpoint":"https://ak:sk@store.example/b"}`, `{"endpoint":"https://ak2:sk2@store.example/b"}`,
			`[{"field":"endpoint","before":"********@store.example/b","after":"********@store.example/b"}]`},
		"a list of addresses": {`{"admins":["x@one.example"]}`, `{"admins":["x@one.example","y@two.example"]}`,
			`[{"field":"admins","before":["********@one.example"],"after":["********@one.example","********@two.example"]}]`},
		"a user name of digits": {`{"username":5551234}`, `{"username":5559999}`,
			`[{"field":"username","before":"********","after":"********"}]`},
		"numbers under a personal key stay": {`{"maxUsers":5}`, `{"maxUsers":6}`,
			`[{"field":"maxUsers","before":5,"after":6}]`},
	} {
		t.Run(name, func(t *testing.T) {
			got := string(changes(obj(t, tc.before), obj(t, tc.after)))
			if want := strings.ReplaceAll(tc.want, "********", SecretMask); got != want {
				t.Errorf("changes = %s\nwant      %s", got, want)
			}
			for _, secret := range []string{"s1", "s2", "s3", "old", "newer", `"new"`, `"p"`, `"t"`, "123456", "654321", "PEMDATA", "555",
				"ops", "alerts", "jdoe", "mroe", "ak", "sk", `"a@`, `"c@`, "x@", "y@"} {
				if strings.Contains(got, secret) {
					t.Errorf("secret %s shown: %s", secret, got)
				}
			}
		})
	}
}

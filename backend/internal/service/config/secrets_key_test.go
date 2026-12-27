// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package config

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// The one variable gives the key, or two while it changes, exactly as set; and
// no refusal shows any of it.
func TestSecretsKey(t *testing.T) {
	const (
		a      = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		b      = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		commas = ",c,cccccccccccccccccccccccccccc," // 32 bytes
		digits = "00123456789012345678901234567890"
		spaces = " s ssssssssssssssssssssssssssss "
		umlaut = "üüüüüüüüüüüüüüüü" // 32 bytes, 16 letters
	)
	for name, tc := range map[string]struct {
		key, old       string // the env vars; empty is as Compose passes one on
		current, other string
		want           error
	}{
		"none":                                {},
		"one key":                             {key: a, current: a},
		"one key in quotes":                   {key: `"` + a + `"`, current: a},
		"one key with commas":                 {key: commas, current: commas},
		"one key of digits":                   {key: digits, current: digits},
		"one key with spaces around":          {key: spaces, current: spaces},
		"two keys":                            {key: a + "," + b, current: a, other: b},
		"two keys in quotes":                  {key: "'" + a + "," + b + "'", current: a, other: b},
		"two keys with commas":                {key: commas + "," + commas, current: commas, other: commas},
		"two keys of digits":                  {key: digits + "," + digits, current: digits, other: digits},
		"two keys with spaces around":         {key: spaces + "," + spaces, current: spaces, other: spaces},
		"two keys, bytes not letters":         {key: umlaut + "," + a, current: umlaut, other: a},
		"two keys under the old name":         {old: a + "," + b, current: a, other: b},
		"two keys and one under the old name": {key: a + "," + b, old: b, want: ErrRenamedEnvConflict},
		"31 bytes":                            {key: a[1:], want: ErrSecretsKey},
		"33 bytes":                            {key: a + "a", want: ErrSecretsKey},
		"a comma and no second key":           {key: a + ",", want: ErrSecretsKey},
		"a comma and no first key":            {key: "," + a, want: ErrSecretsKey},
		"64 bytes":                            {key: a + b, want: ErrSecretsKey},
		"65 bytes without a comma":            {key: a + "a" + b, want: ErrSecretsKey},
		"65 bytes, the comma too early":       {key: a[1:] + ",b" + b, want: ErrSecretsKey},
		"65 bytes, the comma too late":        {key: a + "a," + b[1:], want: ErrSecretsKey},
		"a space after the comma":             {key: a + ", " + b, want: ErrSecretsKey},
		"each key in quotes":                  {key: `"` + a + `","` + b + `"`, want: ErrSecretsKey},
		"two keys, the first in quotes":       {key: `"` + a[2:] + `",` + b, want: ErrSecretsKeyQuoted},
		"two keys, the second in quotes":      {key: a + `,'` + b[2:] + `'`, want: ErrSecretsKeyQuoted},
		"two keys with other quotes":          {key: `"` + a[1:] + "," + `"` + b[2:] + `'`, current: `"` + a[1:], other: `"` + b[2:] + `'`},
		"three keys":                          {key: a + "," + b + "," + a, want: ErrSecretsKey},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("ENV", "development")
			for k, v := range map[string]string{"AGENTRQ_SECRETS_ENCRYPTION_KEY": tc.key, "AGENTRQ_AUTH_WORKSPACE_TOKEN_KEY": tc.old} {
				t.Setenv(k, v)
			}
			svc, err := NewFS(os.DirFS("../../../cmd/server")) // the server's own config
			if !errors.Is(err, tc.want) {
				t.Fatalf("NewFS: %v, want %v", err, tc.want)
			}
			if err != nil {
				for _, part := range []string{"aaa", "bbb", "ccc"} {
					if strings.Contains(err.Error(), part) {
						t.Errorf("the refusal shows a key")
					}
				}
				return
			}
			var auth struct {
				Key string `yaml:"secretsEncryptionKey"`
			}
			if err := svc.Populate("auth", &auth); err != nil || auth.Key != tc.current || SecretsOtherKey() != tc.other {
				t.Errorf("keys %q and %q, want %q and %q (%v)", auth.Key, SecretsOtherKey(), tc.current, tc.other, err)
			}
			// Either of two is the same key once it is left alone.
			for _, key := range []string{tc.current, tc.other} {
				if tc.other == "" {
					break
				}
				t.Setenv("AGENTRQ_AUTH_WORKSPACE_TOKEN_KEY", "")
				t.Setenv("AGENTRQ_SECRETS_ENCRYPTION_KEY", key)
				svc, err := NewFS(os.DirFS("../../../cmd/server"))
				if err != nil {
					t.Fatalf("one of them alone: %v", err)
				}
				if err := svc.Populate("auth", &auth); err != nil || auth.Key != key || SecretsOtherKey() != "" {
					t.Errorf("alone it reads %q, want %q (%v)", auth.Key, key, err)
				}
			}
		})
	}
}

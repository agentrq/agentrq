// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package config

import "fmt"

const (
	// SecretsKeyEnv holds the key that encrypts what the server stores, or
	// "<key>,<other key>" while it changes.
	SecretsKeyEnv = "AGENTRQ_SECRETS_ENCRYPTION_KEY"

	secretsKeyLen = 32

	// ErrSecretsKey is a value that is neither one key nor two.
	ErrSecretsKey err = SecretsKeyEnv + " must be one key of exactly 32 bytes, or, while the key changes, two such keys with only a comma between them: first the one to write with, then the other"
	// ErrSecretsKeyQuoted is one of two keys that alone would lose its quotes,
	// and so not open what it wrote.
	ErrSecretsKeyQuoted err = SecretsKeyEnv + " holds two keys, and one of them begins and ends with the same quote, which would be dropped once that key is set alone: use another key"
)

// SecretsOtherKey is the second key in SecretsKeyEnv, only read with while the
// key changes, and empty when it holds one. It is no setting: it comes from
// nowhere else.
func SecretsOtherKey() string {
	val, _ := renamedEnvValue(SecretsKeyEnv)
	_, other, _ := splitSecretsKey(val)
	return other
}

// splitSecretsKey is the key in val to write with, and the other one when val
// holds two. Its length alone says which: a comma can be part of a key. A value
// that is neither is answered whole, never cut.
func splitSecretsKey(val string) (key, other string, err error) {
	switch {
	case val == "" || len(val) == secretsKeyLen:
		return val, "", nil
	case len(val) == 2*secretsKeyLen+1 && val[secretsKeyLen] == ',':
		key, other = val[:secretsKeyLen], val[secretsKeyLen+1:]
		if unquote(key) != key || unquote(other) != other {
			return val, "", ErrSecretsKeyQuoted
		}
		return key, other, nil
	}
	return val, "", fmt.Errorf("%w. It has %d bytes", ErrSecretsKey, len(val))
}

// checkSecretsKey refuses a key the server could not use, or could misread.
func checkSecretsKey() error {
	val, _ := renamedEnvValue(SecretsKeyEnv)
	_, _, err := splitSecretsKey(val)
	return err
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package security

import "slices"

// Keys are the keys of what the server keeps encrypted: it writes with
// Current and reads with either, so the key can be changed while it runs.
type Keys struct {
	Current string
	// Other is only ever read with: empty when there is none.
	Other string
}

// Encrypt is Encrypt with the current key.
func (k Keys) Encrypt(plaintext string) (string, string, error) {
	return Encrypt(plaintext, k.Current)
}

// Decrypt is Decrypt with the current key, or the other one when that opens
// it and the current one does not. Its error is the current key's.
func (k Keys) Decrypt(ciphertextHex, nonceHex string) (string, error) {
	plain, err := Decrypt(ciphertextHex, k.Current, nonceHex)
	if err != nil && k.Other != "" {
		if other, oerr := Decrypt(ciphertextHex, k.Other, nonceHex); oerr == nil {
			return other, nil
		}
	}
	return plain, err
}

// BuiltInKey is the key of a server that set none. A new server is refused
// with it; one that has run keeps it until its operator changes it, as
// nothing else opens what it stored.
const BuiltInKey = "agentrq-token-key-change-me-32by"

// publishedKeys are written in the server's own files and guides, so none of
// them is a key of one's own.
var publishedKeys = []string{
	BuiltInKey,
	"CHANGE-ME-EXACTLY-32-BYTES-LONG!",
	"0123456789abcdef0123456789abcdef",
	"fedcba9876543210fedcba9876543210",
}

// IsPublishedKey is whether key is one anybody can read.
func IsPublishedKey(key string) bool {
	return slices.Contains(publishedKeys, key)
}

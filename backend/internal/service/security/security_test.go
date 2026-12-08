// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package security

import (
	"strings"
	"testing"
)

func TestSecurity(t *testing.T) {
	key := "12345678901234567890123456789012" // 32 bytes
	plaintext := "hello situational security"

	t.Run("EncryptDecrypt", func(t *testing.T) {
		ciphertext, nonce, err := Encrypt(plaintext, key)
		if err != nil {
			t.Fatalf("failed to encrypt: %v", err)
		}
		if ciphertext == "" || nonce == "" {
			t.Fatal("empty ciphertext or nonce")
		}

		decrypted, err := Decrypt(ciphertext, key, nonce)
		if err != nil {
			t.Fatalf("failed to decrypt: %v", err)
		}
		if decrypted != plaintext {
			t.Errorf("expected %s, got %s", plaintext, decrypted)
		}
	})

	t.Run("InvalidKeySize", func(t *testing.T) {
		_, _, err := Encrypt(plaintext, "short")
		if err == nil {
			t.Error("expected error for short key in Encrypt")
		}

		_, err = Decrypt("ct", "short", "nonce")
		if err == nil {
			t.Error("expected error for short key in Decrypt")
		}
	})

	t.Run("InvalidHex", func(t *testing.T) {
		_, err := Decrypt("invalid hex", key, "abc")
		if err == nil {
			t.Error("expected error for invalid hex")
		}

		_, err = Decrypt("abc", key, "invalid hex")
		if err == nil {
			t.Error("expected error for invalid hex nonce")
		}
	})

	t.Run("DecryptFail", func(t *testing.T) {
		ciphertext, nonce, _ := Encrypt(plaintext, key)
		_, err := Decrypt(ciphertext, "different key 123456789012345678", nonce)
		if err == nil {
			t.Error("expected error for different key")
		}
	})

	t.Run("GenerateSecret", func(t *testing.T) {
		s, err := GenerateSecret(16)
		if err != nil {
			t.Fatal(err)
		}
		if len(s) != 16 {
			t.Errorf("expected length 16, got %d", len(s))
		}
		// Check charset (very crude check)
		for _, c := range s {
			if !strings.ContainsAny(string(c), "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") {
				t.Errorf("secret contains invalid character: %c", c)
			}
		}
	})

	t.Run("SecureCompare", func(t *testing.T) {
		if !SecureCompare("hello", "hello") {
			t.Error("expected true for equal strings")
		}
		if SecureCompare("hello", "world") {
			t.Error("expected false for different strings")
		}
		if SecureCompare("hello", "hell") {
			t.Error("expected false for different length strings")
		}
		if !SecureCompare("", "") {
			t.Error("expected true for empty strings")
		}
	})
}

func TestEncryptAAD_OpensOnlyWithTheSameData(t *testing.T) {
	key := "12345678901234567890123456789012"
	sealed, nonce, err := EncryptAAD("value", key, []byte("user 1, KEY"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := DecryptAAD(sealed, key, nonce, []byte("user 1, KEY")); err != nil || got != "value" {
		t.Fatalf("same aad = %q, %v", got, err)
	}
	for _, other := range [][]byte{[]byte("user 2, KEY"), []byte("user 1, OTHER"), nil} {
		if _, err := DecryptAAD(sealed, key, nonce, other); err == nil {
			t.Fatalf("opened with aad %q", other)
		}
	}
	if _, err := Decrypt(sealed, key, nonce); err == nil {
		t.Fatal("opened without its aad")
	}
}

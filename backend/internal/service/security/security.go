// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"math/big"
)

// Encrypt encrypts a plain text string using AES-256 GCM with the provided key.
// It returns the hex-encoded ciphertext and the hex-encoded nonce.
func Encrypt(plaintext, key string) (string, string, error) {
	return EncryptAAD(plaintext, key, nil)
}

// EncryptAAD is Encrypt with additional data bound to the ciphertext:
// DecryptAAD opens it only with the same aad, so a value copied to another
// row, whose aad differs, does not open.
func EncryptAAD(plaintext, key string, aad []byte) (string, string, error) {
	if len(key) != 32 {
		return "", "", fmt.Errorf("situational security: encryption key must be 32 bytes for AES-256")
	}

	block, err := aes.NewCipher([]byte(key))
	if err != nil {
		return "", "", err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", "", err
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", "", err
	}

	ciphertext := gcm.Seal(nil, nonce, []byte(plaintext), aad)
	return hex.EncodeToString(ciphertext), hex.EncodeToString(nonce), nil
}

// Decrypt decrypts a hex-encoded ciphertext using AES-256 GCM with the provided key and nonce.
func Decrypt(ciphertextHex, key, nonceHex string) (string, error) {
	return DecryptAAD(ciphertextHex, key, nonceHex, nil)
}

// DecryptAAD opens what EncryptAAD sealed with the same aad.
func DecryptAAD(ciphertextHex, key, nonceHex string, aad []byte) (string, error) {
	if len(key) != 32 {
		return "", fmt.Errorf("situational security: decryption key must be 32 bytes for AES-256")
	}

	block, err := aes.NewCipher([]byte(key))
	if err != nil {
		return "", err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	ciphertext, err := hex.DecodeString(ciphertextHex)
	if err != nil {
		return "", err
	}

	nonce, err := hex.DecodeString(nonceHex)
	if err != nil {
		return "", err
	}

	plaintext, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return "", err
	}

	return string(plaintext), nil
}

// GenerateSecret generates a random base62 string of a certain length.
// It uses crypto/rand.Int to ensure a uniform distribution and eliminate modulo bias.
func GenerateSecret(n int) (string, error) {
	const charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, n)
	max := big.NewInt(int64(len(charset)))
	for i := 0; i < n; i++ {
		num, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b[i] = charset[num.Int64()]
	}
	return string(b), nil
}

// SecureCompare performs a constant-time comparison of two strings.
// It wraps crypto/subtle.ConstantTimeCompare to mitigate timing attacks.
func SecureCompare(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

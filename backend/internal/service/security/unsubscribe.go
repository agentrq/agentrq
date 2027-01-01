// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package security

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strings"

	"github.com/mustafaturan/monoflake"
)

// NewsToken is what an unsubscribe link names its account by: the id, signed
// with a key of secret's used for nothing else. It does not expire, as an old
// email's link must still work, and it can do nothing but unsubscribe.
func NewsToken(secret string, accountID int64) string {
	id := monoflake.ID(accountID).String()
	return id + "." + newsSignature(secret, id)
}

// NewsAccount is the account a NewsToken of secret's names; false for any
// other text.
func NewsAccount(secret, token string) (int64, bool) {
	id, signature, _ := strings.Cut(token, ".")
	if !hmac.Equal([]byte(signature), []byte(newsSignature(secret, id))) {
		return 0, false
	}
	account := monoflake.IDFromBase62(id).Int64()
	return account, account != 0
}

func newsSignature(secret, id string) string {
	sign := func(key, message []byte) []byte {
		mac := hmac.New(sha256.New, key)
		mac.Write(message)
		return mac.Sum(nil)
	}
	return base64.RawURLEncoding.EncodeToString(sign(sign([]byte(secret), []byte("news-unsubscribe")), []byte(id)))
}

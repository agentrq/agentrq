// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import "testing"

func TestAppTokensNameTheirAccount(t *testing.T) {
	if got := AppTokenAccount(NewAppToken(4200101, "s_e-cret")); got != 4200101 {
		t.Errorf("a token names the account %d", got)
	}
	if got := AppTokenAccount(AppTokenPrefix + "5_secret"); got != 5 {
		t.Errorf("an id without its zeros is the account %d", got)
	}
	for _, token := range []string{"", AppTokenPrefix, AppTokenPrefix + "secret", AppTokenPrefix + "5_", "5_secret",
		// No account's id: characters, length, size, and 0.
		AppTokenPrefix + "not-an-id_secret", AppTokenPrefix + "000000000005_secret", AppTokenPrefix + "zzzzzzzzzzz_secret", AppTokenPrefix + "0_secret"} {
		if got := AppTokenAccount(token); got != 0 {
			t.Errorf("%q names the account %d", token, got)
		}
	}
}

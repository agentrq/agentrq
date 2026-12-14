// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

//go:build !agentrq_qa

package license

import "testing"

// Only a server built with -tags agentrq_qa verifies with the QA key.
func TestABuildWithoutTheQATagVerifiesWithTheRealKey(t *testing.T) {
	if !verifyKey.Equal(mustPublicKey(publicKey)) || qaBuild {
		t.Fatal("verifyKey is not the real public key, or the build says it is a QA one")
	}
}

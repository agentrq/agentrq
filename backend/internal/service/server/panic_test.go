// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package server

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
// noStore is a certificate store that panics when asked.
type noStore struct{ CertStore }

func TestAPanicRenewingTheCertificateIsRecovered(t *testing.T) {
	recoverytest.Want(t, "certificate renewal", func() {
		if (&service{certStore: noStore{}}).refreshCertificate(context.Background(), "", "", []string{"example.com"}) {
			t.Error("a renewal that panicked was taken for done")
		}
	})
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

//go:build !agentrq_qa

package license

import (
	"bytes"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

// Only a server built with -tags agentrq_qa verifies with the QA key.
func TestABuildWithoutTheQATagVerifiesWithTheRealKey(t *testing.T) {
	if !verifyKey.Equal(mustPublicKey(publicKey)) || qaBuild {
		t.Fatal("verifyKey is not the real public key, or the build says it is a QA one")
	}
}

// A release names the key it verifies with once, at start: the end of the
// published key's line, which a log reader compares.
func TestAReleaseNamesItsPublicKeyAtStart(t *testing.T) {
	var buf bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(&buf)
	t.Cleanup(func() { zlog.Logger = old })
	New(Config{}, nil, nil)
	if got := strings.Count(buf.String(), `"public_key":"3nRoXeRq1SyPoKMKAyCv28CNkN6kp802wXncZMCM1mw="`); got != 1 {
		t.Fatalf("lines naming the production key: %d, want 1: %s", got, buf.String())
	}
}

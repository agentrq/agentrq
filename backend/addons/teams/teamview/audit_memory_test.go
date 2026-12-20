// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamview

import (
	"bytes"
	"context"
	"testing"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
)

// Leaving a teammate's memory out or back in is a person's choice about
// their own work: not audited.
func TestSetTeammateMemoryIsNotAudited(t *testing.T) {
	_, c := newFake()
	var buf bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(&buf)
	t.Cleanup(func() { zlog.Logger = old })

	ctx := audit.ContextWithClient(context.Background(), audit.Client{Actor: audit.ActorUser, RequestSource: audit.RequestSourceAPI, UserID: monoflake.ID(2).String()})
	for _, included := range []bool{false, true} {
		if _, err := c.SetTeammateMemory(ctx, 2, 200, 1, included); err != nil {
			t.Fatal(err)
		}
	}
	if bytes.Contains(buf.Bytes(), []byte(`"audit":1`)) {
		t.Errorf("wrote an audit line: %s", buf.String())
	}
}

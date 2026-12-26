// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	zlog "github.com/rs/zerolog/log"
)

// A card that could not be changed is logged, since nothing else says so.
func TestPatchMessageLogsAFailure(t *testing.T) {
	var out bytes.Buffer
	was := zlog.Logger
	zlog.Logger = was.Output(&out)
	t.Cleanup(func() { zlog.Logger = was })
	failed := errors.New("database unavailable")
	ps := &WorkspaceServer{updateMessageMetadata: func(context.Context, int64, int64, any) error { return failed }}

	ps.patchMessage(context.Background(), 42, 555, map[string]any{"status": "allow"})

	for _, want := range []string{"failed to update the message's card", failed.Error(), `"taskID":42`, `"messageID":555`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("log %q has no %q", out.String(), want)
		}
	}
}

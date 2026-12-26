// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

// lockedConfig refuses to record the add-ons on as often as busy says.
type lockedConfig struct {
	Controller
	busy, calls int
}

func (c *lockedConfig) AddOnsOn(context.Context, []string) error {
	c.calls++
	if c.calls <= c.busy {
		return errors.New("database is locked")
	}
	return nil
}

// A record that cannot be written is tried again, then left to the next
// start: a server that listens is never stopped for it.
func TestAFailedRecordNeverStopsTheServer(t *testing.T) {
	for _, tc := range []struct{ busy, calls int }{{0, 1}, {2, 3}, {recordTries - 1, recordTries}, {100, recordTries}} {
		log := &bytes.Buffer{}
		old := zlog.Logger
		zlog.Logger = zerolog.New(log)
		t.Cleanup(func() { zlog.Logger = old })
		c := &lockedConfig{busy: tc.busy}
		RecordAddOnsOn(context.Background(), c, nil)
		if c.calls != tc.calls {
			t.Errorf("busy %d times: %d calls", tc.busy, c.calls)
		}
		if logged := strings.Contains(log.String(), "database is locked"); logged != (tc.busy >= recordTries) {
			t.Errorf("busy %d times: logged %s", tc.busy, log)
		}
	}
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/agentrq/agentrq/daemon/wire"
)

// The limit reaches a daemon this instance holds as a sessionLimit message,
// 0 included; one held elsewhere, or no registry, is an error to log.
func TestSendSessionLimit(t *testing.T) {
	r := NewRegistry("pod-a")
	c := &fakeConn{}
	r.Add(11, c)
	for _, n := range []int{24, 0} {
		if err := SendSessionLimit(r, 11, n); err != nil {
			t.Fatalf("SendSessionLimit(%d): %v", n, err)
		}
	}
	for i, want := range []int{24, 0} {
		ctl, err := wire.ParseControl(c.sent[i])
		var got wire.SessionLimit
		if err == nil {
			err = json.Unmarshal(ctl.Body, &got)
		}
		if err != nil || ctl.Op != wire.OpSessionLimit || got.Limit != want {
			t.Errorf("frame %d = %s %+v (%v), want sessionLimit %d", i, ctl.Op, got, err, want)
		}
	}
	if err := SendSessionLimit(r, 12, 8); !errors.Is(err, ErrNotConnected) {
		t.Errorf("a machine held elsewhere: %v, want ErrNotConnected", err)
	}
	if err := SendSessionLimit(nil, 11, 8); !errors.Is(err, ErrNoConnections) {
		t.Errorf("no registry: %v, want ErrNoConnections", err)
	}
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hook

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// A sweep that deleted deliveries writes one line with how many, as the
// server's own work across every account; one that deleted none writes
// nothing.
func TestTheDeliverySweepIsAudited(t *testing.T) {
	f := qSetup(t)
	f.receive(t)
	f.receive(t)
	old := log.Logger
	t.Cleanup(func() { log.Logger = old })
	var buf bytes.Buffer
	log.Logger = zerolog.New(&buf)
	sweeps := func() []map[string]any {
		var out []map[string]any
		sc := bufio.NewScanner(bytes.NewReader(buf.Bytes()))
		for sc.Scan() {
			var l map[string]any
			if json.Unmarshal(sc.Bytes(), &l) == nil && l["audit"] == float64(1) && l["action"] == "account.hook.delivery.sweep" {
				out = append(out, l)
			}
		}
		buf.Reset()
		return out
	}

	f.ctl().sweep(context.Background())
	if got := sweeps(); len(got) != 0 {
		t.Fatalf("a sweep within the retention wrote %v", got)
	}

	*f.clock = f.clock.Add(48 * time.Hour)
	f.ctl().sweep(context.Background())
	got := sweeps()
	if len(got) != 1 {
		t.Fatalf("lines %v", got)
	}
	if l := got[0]; l["outcome"] != "success" || l["actor"] != "system" || l["request_source"] != "internal" || l["deleted"] != float64(2) || l["user_id"] != nil {
		t.Errorf("line %v", l)
	}

	f.ctl().sweep(context.Background())
	if got := sweeps(); len(got) != 0 {
		t.Errorf("a sweep with nothing left wrote %v", got)
	}
}

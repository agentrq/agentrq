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

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/service/hookrunner"
)

// Each event a delivery publishes is audited with the delivery, and carries
// it on, so what the event sets off can name the request that started it.
func TestAPublishedEventNamesItsDelivery(t *testing.T) {
	f := qSetup(t)
	f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "ci.failed", Payload: "{}"}, {Name: "push", Payload: "pushed"}}}
	id := f.receive(t)
	l := auditCapture(t)
	f.ctl().drain(context.Background())

	events, _ := f.published()
	if len(events) != 2 || events[0].DeliveryID != id || events[1].DeliveryID != id {
		t.Fatalf("published %+v, want both from delivery %d", events, id)
	}
	var lines []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(l.buf.Bytes()))
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) == nil && m["action"] == string(audit.EventPublish) {
			lines = append(lines, m)
		}
	}
	if len(lines) != 2 {
		t.Fatalf("%d event.publish lines, want 2: %s", len(lines), l.buf.String())
	}
	for i, ev := range []int64{ciFailed, pushed} {
		want := map[string]any{
			"audit": float64(1), "outcome": "success", "actor": audit.ActorService, "request_source": audit.RequestSourceWebhook,
			"user_id": monoflake.ID(user).String(), "registration_id": monoflake.ID(f.reg.ID).String(),
			"delivery_id": monoflake.ID(id).String(), "event_id": monoflake.ID(ev).String(),
		}
		for k, v := range want {
			if lines[i][k] != v {
				t.Errorf("line %d: %s is %v, want %v", i, k, lines[i][k], v)
			}
		}
	}
}

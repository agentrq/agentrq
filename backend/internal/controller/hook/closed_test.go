// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hook

import (
	"context"
	"errors"
	"github.com/agentrq/agentrq/backend/audit"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/hookrunner"
)

// A closed account's hook URL refuses, and what it took before waits as it is
// until the account is open: queued, or routed and not yet published.
func TestAClosedAccountsHooksWait(t *testing.T) {
	// Its refusals are of the same address as other tests'.
	audit.ResetRefusalLimits()
	t.Cleanup(audit.ResetRefusalLimits)
	ctx := context.Background()
	for name, routed := range map[string]bool{"a queued delivery": false, "a routed one": true} {
		t.Run(name, func(t *testing.T) {
			f := qSetup(t)
			closed := false
			f.ctl().closed = func(userID int64) bool { return closed && userID == user }
			f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push", Payload: "p"}}}
			id := f.receive(t)
			waiting := model.HookDeliveryQueued
			if routed {
				// Routed, its publish put off.
				f.events.getErr = errors.New("boom")
				f.ctl().drain(ctx)
				f.events.getErr = nil
				*f.clock = f.clock.Add(backoff[0])
				waiting = model.HookDeliveryRouted
			}
			attempts := f.delivery(t, id).Attempts

			closed = true
			var refused *entity.HookError
			if _, err := f.c.Receive(ctx, f.incoming(f.token)); !errors.As(err, &refused) || refused.Kind != entity.HookForbidden {
				t.Errorf("received: %v", err)
			}
			// Without the token nothing is said of the account.
			if _, err := f.c.Receive(ctx, f.incoming("wrong")); !errors.Is(err, base.ErrNotFound) {
				t.Errorf("a wrong token: %v", err)
			}
			// As often as it is looked at.
			for range 2 {
				f.ctl().drain(ctx)
				d := f.delivery(t, id)
				if d.Status != waiting || d.Attempts != attempts || !d.NextAttemptAt.Equal(f.clock.Add(closedWait)) || d.Request == nil && !routed {
					t.Fatalf("closed, and the delivery is %+v", d)
				}
				*f.clock = f.clock.Add(closedWait)
			}
			// And past the retention.
			*f.clock = f.clock.Add(f.ctl().retention + time.Hour)
			f.ctl().drain(ctx)
			f.ctl().sweep(ctx)
			if d := f.delivery(t, id); d.Status != waiting {
				t.Fatalf("closed past the retention: %+v", d)
			}
			*f.clock = f.clock.Add(closedWait)
			if events, _ := f.published(); len(events) != 0 || f.tasks(t) != 0 {
				t.Fatalf("published for a closed account: %v", events)
			}

			closed = false
			f.ctl().drain(ctx)
			if d := f.delivery(t, id); d.Status != model.HookDeliveryPublished {
				t.Errorf("open again, and the delivery is %+v", d)
			}
		})
	}
}

// A delivery that cannot be held is left to its claim's end, and not run.
func TestAHoldThatFailsLeavesTheDeliveryToItsClaim(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	id := f.receive(t)
	f.ctl().closed = func(int64) bool { return true }
	f.repo.fail["HoldHookDelivery"] = errBoom
	f.ctl().drain(ctx)
	if d := f.delivery(t, id); d.Status != model.HookDeliveryProcessing || f.tasks(t) != 0 {
		t.Errorf("delivery = %+v", d)
	}
}

// Two copies of one signed event: the first routed and not yet published, the
// second queued. Held past the retention, they still publish it once.
func TestHeldCopiesOfOneEventArePublishedOnce(t *testing.T) {
	ctx := context.Background()
	f := qSetup(t)
	closed := false
	f.ctl().closed = func(userID int64) bool { return closed && userID == user }
	f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push", Payload: "p", DedupKey: "one"}}}
	f.receive(t)
	f.events.getErr = errors.New("boom")
	f.ctl().drain(ctx)
	f.events.getErr = nil
	f.receive(t)

	closed = true
	*f.clock = f.clock.Add(backoff[0])
	f.ctl().drain(ctx)
	*f.clock = f.clock.Add(f.ctl().retention + time.Hour)
	f.ctl().drain(ctx)
	f.ctl().sweep(ctx)

	closed = false
	*f.clock = f.clock.Add(closedWait)
	f.ctl().drain(ctx)
	f.ctl().drain(ctx)
	if n := f.tasks(t); n != 1 {
		t.Errorf("%d tasks for one event", n)
	}
}

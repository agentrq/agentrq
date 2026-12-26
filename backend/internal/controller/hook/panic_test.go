// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hook

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/hookrunner"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

type testErr string

func (e testErr) Error() string { return string(e) }

const errPanic testErr = "panic"

func boom() { panic("boom") }

// failedOnce requires the delivery to be kept for another attempt, and the
// attempt after it to publish.
func failedOnce(t *testing.T, f qFixture, id int64, status int16) {
	t.Helper()
	d := f.delivery(t, id)
	if d.Status != status || d.Error == "" {
		t.Fatalf("delivery = status %d, error %q", d.Status, d.Error)
	}
	if n := f.tasks(t); n != 0 {
		t.Fatalf("tasks = %d", n)
	}
	*f.clock = d.NextAttemptAt.Add(lease)
	f.ctl().drain(context.Background())
	if got := f.delivery(t, id); got.Status != model.HookDeliveryPublished {
		t.Fatalf("after another attempt: status %d", got.Status)
	}
	if n := f.tasks(t); n != 1 {
		t.Fatalf("tasks after another attempt = %d", n)
	}
}

func panicFixture(t *testing.T) (qFixture, int64) {
	t.Helper()
	f := qSetup(t)
	f.run.res.Events = []hookrunner.EventOut{{Name: "push", Payload: "p"}}
	return f, f.receive(t)
}

func TestAPanicInAHooksRunIsAFailedAttempt(t *testing.T) {
	f, id := panicFixture(t)
	f.run.during = boom
	f.ctl().drain(context.Background())
	if d := f.delivery(t, id); d.Error != string(recovery.ErrPanicked) {
		t.Fatalf("error = %q", d.Error)
	}
	failedOnce(t, f, id, model.HookDeliveryQueued)
}

func TestAPanicWhilePublishingLeavesTheDeliveryRouted(t *testing.T) {
	f, id := panicFixture(t)
	f.fire.preparing = boom
	f.ctl().drain(context.Background())
	f.fire.preparing = nil
	failedOnce(t, f, id, model.HookDeliveryRouted)
}

// One add-on's work that panics holds back neither another's nor the task.
func TestAPanicInOneAddOnsWorkLeavesTheRestMade(t *testing.T) {
	f, id := panicFixture(t)
	f.fire.addOns = []int64{7, 8}
	var made int
	f.fire.during = func() {
		if made++; made == 1 {
			boom()
		}
	}
	f.ctl().drain(context.Background())
	if d := f.delivery(t, id); d.Status != model.HookDeliveryPublished {
		t.Fatalf("status %d, error %q", d.Status, d.Error)
	}
	if n := f.tasks(t); made != 2 || n != 1 {
		t.Errorf("made %d add-ons' work and %d tasks", made, n)
	}
}

func TestAPanicClaimingOrListingLeavesTheWorkersFree(t *testing.T) {
	for _, name := range []string{"ListDueHookDeliveries", "ClaimHookDelivery"} {
		f, id := panicFixture(t)
		f.repo.fail = map[string]error{name: errPanic}
		if n := f.ctl().dispatch(context.Background()); n != 0 {
			t.Fatalf("%s: started %d", name, n)
		}
		f.repo.fail = nil
		f.ctl().drain(context.Background())
		if d := f.delivery(t, id); d.Status != model.HookDeliveryPublished {
			t.Fatalf("%s: status %d", name, d.Status)
		}
	}
}

func TestAPanicInAWorkerFreesIt(t *testing.T) {
	f, id := panicFixture(t)
	// Before the run has anything to fail: only the worker's recover is left.
	f.repo.fail = map[string]error{"GetHookDelivery": errPanic}
	f.ctl().drain(context.Background())
	f.repo.fail = nil
	*f.clock = f.clock.Add(2 * lease)
	f.ctl().drain(context.Background())
	if d := f.delivery(t, id); d.Status != model.HookDeliveryPublished {
		t.Fatalf("status %d", d.Status)
	}
}

func TestAPanicSweepingOrWarmingIsRecovered(t *testing.T) {
	f := qSetup(t)
	f.repo.fail = map[string]error{"DeleteHookDeliveriesBefore": errPanic, "ListHooksInUse": errPanic}
	f.ctl().sweep(context.Background())
	f.ctl().warm(context.Background())
}

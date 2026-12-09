// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// receiver is an endpoint that records what it is sent and answers with
// the next status of its script, then its last.
type receiver struct {
	*httptest.Server
	mu       sync.Mutex
	statuses []int
	got      []*http.Request
	bodies   [][]byte
}

func newReceiver(t *testing.T, statuses ...int) *receiver {
	r := &receiver{statuses: statuses}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		if strings.Contains(string(b), `"type":"`+VerificationEventType+`"`) {
			var v struct {
				Data struct {
					Challenge string `json:"challenge"`
				} `json:"data"`
			}
			_ = json.Unmarshal(b, &v)
			_, _ = w.Write([]byte(v.Data.Challenge))
			return
		}
		r.mu.Lock()
		r.got = append(r.got, req)
		r.bodies = append(r.bodies, b)
		status := r.statuses[0]
		if len(r.statuses) > 1 {
			r.statuses = r.statuses[1:]
		}
		r.mu.Unlock()
		if status >= 300 && status < 400 {
			w.Header().Set("Location", "https://elsewhere.example")
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte("answer " + strconv.Itoa(status)))
	}))
	t.Cleanup(r.Close)
	r.URL = asReceiver(r.URL)
	return r
}

func (r *receiver) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.got)
}

// run drives every queued job through attempt, as the workers would, until
// the queues are empty.
func (f fixture) run(t *testing.T) {
	t.Helper()
	for progress := true; progress; {
		progress = false
		for tier := range tiers {
			if j, ok := f.pop(t, tier); ok {
				f.c.sleep(context.Background(), j.due.Sub(f.clock.now()))
				f.c.attempt(context.Background(), j)
				progress = true
			}
		}
	}
}

func TestADeliveryIsSignedAsStandardWebhooksSays(t *testing.T) {
	f, ctx := setup(t), context.Background()
	rcv := newReceiver(t, 204)
	w := f.create(t, rcv.URL+"/in", "*")
	d, err := f.c.Test(ctx, owner, wsID, w.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.run(t)
	if rcv.count() != 1 {
		t.Fatalf("sent %d", rcv.count())
	}
	req, body := rcv.got[0], rcv.bodies[0]
	ts, _ := strconv.ParseInt(req.Header.Get(headerTimestamp), 10, 64)
	want, _ := signature(w.Secret, d.MessageID, ts, body)
	if req.Method != http.MethodPost || req.Header.Get(headerID) != d.MessageID || req.Header.Get(headerSignature) != want ||
		req.Header.Get("Content-Type") != "application/json" || req.Header.Get("User-Agent") != userAgent || string(body) != d.Payload ||
		ts != f.clock.now().Unix() {
		t.Fatalf("request %v %v: %s", req.Method, req.Header, body)
	}
	got := f.delivery(t, d.ID)
	if got.Status != model.WebhookDeliverySucceeded || got.Attempts != 1 || got.ResponseStatus != 204 || got.Error != "" ||
		!strings.Contains(got.History, `"status":204`) {
		t.Errorf("delivery = %+v", got)
	}
	row := f.webhook(t, w.ID)
	if row.LastStatus != model.WebhookDeliverySucceeded || row.LastDeliveryAt == nil || row.FailingSince != nil {
		t.Errorf("webhook = %+v", row)
	}
	if !f.bus.has(entity.ActionWebhookDeliver) {
		t.Errorf("published %v", f.bus.actions())
	}
}

func TestAFailingDeliveryIsRetriedOnTheScheduleThenFails(t *testing.T) {
	f, ctx := setup(t), context.Background()
	rcv := newReceiver(t, 500)
	w := f.create(t, rcv.URL, "*")
	start := f.clock.now()
	d, _ := f.c.Test(ctx, owner, wsID, w.ID)
	f.run(t)
	got := f.delivery(t, d.ID)
	if rcv.count() != len(tiers) || got.Status != model.WebhookDeliveryFailed || int(got.Attempts) != len(tiers) ||
		got.ResponseStatus != 500 || got.ResponseBody != "answer 500" || !strings.Contains(got.Error, "500 Internal Server Error") {
		t.Fatalf("sent %d; delivery = %+v", rcv.count(), got)
	}
	var hist []model.WebhookAttempt
	_ = json.Unmarshal([]byte(got.History), &hist)
	var total time.Duration
	for i, a := range hist {
		total += tiers[i]
		if !a.At.Equal(start.Add(total)) {
			t.Errorf("attempt %d at %v, want %v", i+1, a.At, start.Add(total))
		}
	}
	// The last attempt is under 18 hours in, so the webhook stays on.
	if row := f.webhook(t, w.ID); !row.Enabled || row.FailingSince == nil || !row.FailingSince.Equal(start) || row.LastStatus != model.WebhookDeliveryFailed {
		t.Errorf("webhook = %+v", row)
	}
}

func TestAWebhookFailingForADayIsTurnedOffOnce(t *testing.T) {
	f, ctx := setup(t), context.Background()
	rcv := newReceiver(t, 503)
	w := f.create(t, rcv.URL, "*")
	if _, err := f.c.Test(ctx, owner, wsID, w.ID); err != nil {
		t.Fatal(err)
	}
	f.run(t)
	f.clock.add(7 * time.Hour) // past a day since its first failure
	d, _ := f.c.Test(ctx, owner, wsID, w.ID)
	f.run(t)
	got := f.delivery(t, d.ID)
	if got.Status != model.WebhookDeliveryFailed || got.Attempts != 1 {
		t.Fatalf("delivery = %+v", got)
	}
	row := f.webhook(t, w.ID)
	if row.Enabled || row.DisabledReason != DisabledFailing {
		t.Fatalf("webhook = %+v", row)
	}
	n := 0
	for _, a := range f.bus.actions() {
		if a == entity.ActionWebhookDisable {
			n++
		}
	}
	if n != 1 {
		t.Errorf("disabled %d times: %v", n, f.bus.actions())
	}
	entity, _ := f.c.Get(ctx, owner, wsID, w.ID)
	if entity.DisabledReason != DisabledFailing || entity.FailingSince == nil {
		t.Errorf("entity = %+v", entity)
	}
}

func TestAPendingDeliveryOfAWebhookTurnedOffFails(t *testing.T) {
	f, ctx := setup(t), context.Background()
	rcv := newReceiver(t, 200)
	w := f.create(t, rcv.URL, "*")
	d, _ := f.c.Test(ctx, owner, wsID, w.ID)
	if _, err := f.c.Update(ctx, owner, wsID, w.ID, entity.WebhookRequest{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	f.run(t)
	if got := f.delivery(t, d.ID); rcv.count() != 0 || got.Status != model.WebhookDeliveryFailed || got.Error != "the webhook is off" {
		t.Errorf("sent %d; delivery = %+v", rcv.count(), got)
	}
}

func TestAnAttemptIsMadeOnceHoweverOftenItIsQueued(t *testing.T) {
	f, ctx := setup(t), context.Background()
	rcv := newReceiver(t, 200)
	w := f.create(t, rcv.URL, "*")
	d, _ := f.c.Test(ctx, owner, wsID, w.ID)
	f.c.push(ctx, 0, job{id: d.ID, due: f.clock.now()})
	f.run(t)
	if rcv.count() != 1 {
		t.Errorf("sent %d times", rcv.count())
	}
}

func TestAttemptStopsQuietlyOnWhatItCannotRead(t *testing.T) {
	for _, name := range []string{"ClaimWebhookDelivery", "GetWebhookDelivery", "GetWebhookByID"} {
		f, ctx := setup(t), context.Background()
		rcv := newReceiver(t, 200)
		w := f.create(t, rcv.URL, "*")
		d, _ := f.c.Test(ctx, owner, wsID, w.ID)
		f.repo.failOn(name, errDown)
		f.run(t)
		if rcv.count() != 0 {
			t.Errorf("%s down: sent %d", name, rcv.count())
		}
		_ = d
	}
	f, ctx := setup(t), context.Background()
	rcv := newReceiver(t, 200)
	w := f.create(t, rcv.URL, "*")
	d, _ := f.c.Test(ctx, owner, wsID, w.ID)
	f.repo.notClaimed = true
	f.run(t)
	f.repo.notClaimed = false
	// A webhook deleted after its delivery was claimed: nothing is sent.
	f.c.push(ctx, 0, job{id: d.ID, due: f.clock.now()})
	j, _ := f.pop(t, 0)
	if ok, _ := f.repo.Repository.ClaimWebhookDelivery(ctx, d.ID, 0); !ok {
		t.Fatal("not claimed")
	}
	f.repo.db.Delete(&model.Webhook{}, w.ID)
	j.attempts = 1
	f.repo.db.Model(&model.WebhookDelivery{}).Where("id = ?", d.ID).Update("attempts", 1)
	f.c.attempt(ctx, j)
	if rcv.count() != 0 {
		t.Errorf("sent %d", rcv.count())
	}
}

func TestAnOutcomeThatCannotBeWrittenIsNotRetriedNow(t *testing.T) {
	f, ctx := setup(t), context.Background()
	rcv := newReceiver(t, 500)
	w := f.create(t, rcv.URL, "*")
	d, _ := f.c.Test(ctx, owner, wsID, w.ID)
	f.repo.failOn("FinishWebhookDelivery", errDown)
	f.repo.failOn("RecordWebhookAttempt", errDown)
	f.run(t)
	// Left pending at one attempt: the next start queues it again.
	if got := f.delivery(t, d.ID); rcv.count() != 1 || got.Status != model.WebhookDeliveryPending || got.Attempts != 1 {
		t.Errorf("sent %d; delivery = %+v", rcv.count(), got)
	}
}

func TestSendDescribesWhatWentWrong(t *testing.T) {
	f, ctx := setup(t), context.Background()
	redirect := newReceiver(t, 302)
	w := f.create(t, redirect.URL, "*")
	row := f.webhook(t, w.ID)
	d := f.c.newDelivery(w.ID, TestEventType, f.clock.now(), []byte(`{}`), "")
	if r := f.c.send(ctx, row, d, f.clock.now(), requestTimeout); r.ok || r.status != 302 || !strings.Contains(r.err, "redirects are not followed") {
		t.Errorf("redirect: %+v", r)
	}
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	row.URL = asReceiver(closed.URL)
	if r := f.c.send(ctx, row, d, f.clock.now(), requestTimeout); r.ok || r.status != 0 || !strings.Contains(r.err, "refused") {
		t.Errorf("closed: %+v", r)
	}
	row.URL = "http://exa mple.com"
	if r := f.c.send(ctx, row, d, f.clock.now(), requestTimeout); r.err != "the URL is not valid" {
		t.Errorf("bad URL: %+v", r)
	}
	bad := row
	bad.Secret = "zz:zz"
	if r := f.c.send(ctx, bad, d, f.clock.now(), requestTimeout); r.err != "the signing secret could not be read" {
		t.Errorf("bad seal: %+v", r)
	}
	sealed, _ := f.c.seal("whsec_!!")
	bad.Secret = sealed
	if r := f.c.send(ctx, bad, d, f.clock.now(), requestTimeout); r.err != "the signing secret could not be read" {
		t.Errorf("bad secret: %+v", r)
	}
	if got := describe(context.DeadlineExceeded, time.Second); got != "no answer within 1s" {
		t.Errorf("describe = %q", got)
	}
	if got := describe(errors.New("plain"), time.Second); got != "plain" {
		t.Errorf("describe = %q", got)
	}
}

func TestStartRequeuesPendingDeliveriesAndSends(t *testing.T) {
	f := setup(t)
	f.c.sleep = sleepCtx
	rcv := newReceiver(t, 200)
	w := f.create(t, rcv.URL, "*")
	// Pending from before a restart, in no queue: one never tried, one
	// waiting for its third attempt.
	at := f.clock.now()
	ds := []model.WebhookDelivery{
		f.c.newDelivery(w.ID, TestEventType, at, []byte(`{"n":1}`), ""),
		f.c.newDelivery(w.ID, TestEventType, at, []byte(`{"n":2}`), ""),
	}
	ds[1].Attempts = 2
	if err := f.repo.Repository.CreateWebhookDeliveries(context.Background(), ds); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := f.c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for rcv.count() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	f.c.Wait()
	if rcv.count() != 2 {
		t.Fatalf("sent %d", rcv.count())
	}
	if got := f.delivery(t, ds[1].ID); got.Status != model.WebhookDeliverySucceeded || got.Attempts != 3 {
		t.Errorf("delivery = %+v", got)
	}
}

func TestStartFailsWhenPendingDeliveriesCannotBeRead(t *testing.T) {
	f := setup(t)
	f.repo.failOn("ListPendingWebhookDeliveries", errDown)
	if err := f.c.Start(context.Background()); !errors.Is(err, errDown) {
		t.Errorf("err = %v", err)
	}
}

func TestRecoverPendingPagesThroughEveryDelivery(t *testing.T) {
	f := setup(t)
	w := f.create(t, "https://x.io", "*")
	ds := make([]model.WebhookDelivery, recoverPage+1)
	for i := range ds {
		ds[i] = f.c.newDelivery(w.ID, TestEventType, f.clock.now(), []byte(`{}`), "")
		ds[i].Attempts = int16(min(i, 9))
	}
	if err := f.repo.Repository.CreateWebhookDeliveries(context.Background(), ds); err != nil {
		t.Fatal(err)
	}
	if err := f.c.recoverPending(context.Background()); err != nil {
		t.Fatal(err)
	}
	n := 0
	for tier := range tiers {
		for {
			if _, ok := f.pop(t, tier); !ok {
				break
			}
			n++
		}
	}
	if n != len(ds) {
		t.Errorf("requeued %d of %d", n, len(ds))
	}
}

func TestAStoppingWorkerPutsItsJobBack(t *testing.T) {
	f := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.c.sleep = func(context.Context, time.Duration) bool { cancel(); return false }
	f.c.push(ctx, 2, job{id: 5, attempts: 2, due: f.clock.now().Add(time.Hour)})
	f.c.work(ctx, 2)
	if j, ok := f.pop(t, 2); !ok || j.id != 5 || j.attempts != 2 {
		t.Errorf("queue holds %+v, %v", j, ok)
	}
}

func TestAWorkerSkipsAMalformedJobAndWaitsOnAnEmptyQueue(t *testing.T) {
	f := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	if err := f.queue.Push(ctx, 1, []byte("junk")); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { f.c.work(ctx, 0); close(done) }()
	time.Sleep(50 * time.Millisecond)
	f.c.wake[0] <- struct{}{}
	time.Sleep(20 * time.Millisecond)
	cancel()
	<-done
	if _, ok := f.pop(t, 0); ok {
		t.Error("the junk job is still queued")
	}
}

func TestAQueueThatCannotBeUsedIsLogged(t *testing.T) {
	f := setup(t)
	f.queue.Close(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	f.c.push(ctx, 0, job{id: 1})
	done := make(chan struct{})
	go func() { f.c.work(ctx, 0); close(done) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	<-done
}

func TestSweepDeletesOldDeliveriesAndOrphans(t *testing.T) {
	f := setup(t)
	w := f.create(t, "https://x.io", "*")
	old := f.c.newDelivery(w.ID, TestEventType, f.clock.now().Add(-30*24*time.Hour), []byte(`{}`), "")
	old.Status = model.WebhookDeliverySucceeded
	if err := f.repo.Repository.CreateWebhookDeliveries(context.Background(), []model.WebhookDelivery{old}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.c.sleep = func(context.Context, time.Duration) bool { cancel(); return false }
	f.c.sweep(ctx)
	if _, err := f.repo.Repository.GetWebhookDelivery(context.Background(), old.ID); !isNotFound(err) {
		t.Errorf("old delivery: err = %v", err)
	}
	f.repo.failOn("DeleteWebhookDeliveriesBefore", errDown)
	f.repo.failOn("DeleteOrphanWebhooks", errDown)
	f.c.sweep(context.Background()) // logs both, and stops at the cancelled sleep
}

func TestSleepCtx(t *testing.T) {
	if !sleepCtx(context.Background(), 0) || !sleepCtx(context.Background(), time.Millisecond) {
		t.Error("a sleep was cut short")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if sleepCtx(ctx, time.Hour) || sleepCtx(ctx, 0) {
		t.Error("a cancelled sleep slept")
	}
}

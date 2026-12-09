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
	if d.MessageID != "msg_"+idString(d.ID) || d.EventType != TestEventType || d.Status != 0 || !d.CreatedAt.Equal(f.clock.now()) {
		t.Fatalf("queued = %+v", d)
	}
	f.run(t)
	if rcv.count() != 1 {
		t.Fatalf("sent %d", rcv.count())
	}
	req, body := rcv.got[0], rcv.bodies[0]
	ts, _ := strconv.ParseInt(req.Header.Get(headerTimestamp), 10, 64)
	want, _ := signature(w.Secret, d.MessageID, ts, body)
	if req.Method != http.MethodPost || req.Header.Get(headerID) != d.MessageID || req.Header.Get(headerSignature) != want ||
		req.Header.Get("Content-Type") != "application/json" || req.Header.Get("User-Agent") != userAgent ||
		!strings.Contains(string(body), `"type":"`+TestEventType+`"`) || ts != f.clock.now().Unix() {
		t.Fatalf("request %v %v: %s", req.Method, req.Header, body)
	}
	if got := f.delivery(t, d.ID); got.Status != 204 || got.EventType != testEvent.code || got.WebhookID != w.ID {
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

func TestAFailingDeliveryIsRetriedOnTheScheduleWithTheSameMessage(t *testing.T) {
	f, ctx := setup(t), context.Background()
	rcv := newReceiver(t, 500, 500, 502)
	w := f.create(t, rcv.URL, "*")
	start := f.clock.now()
	d, _ := f.c.Test(ctx, owner, wsID, w.ID)
	var at []time.Time
	for progress := true; progress; {
		progress = false
		for tier := range tiers {
			if j, ok := f.pop(t, tier); ok {
				f.c.sleep(ctx, j.due.Sub(f.clock.now()))
				at = append(at, f.clock.now())
				f.c.attempt(ctx, j)
				progress = true
			}
		}
	}
	if rcv.count() != len(tiers) {
		t.Fatalf("sent %d", rcv.count())
	}
	var total time.Duration
	for i := range at {
		total += tiers[i]
		if !at[i].Equal(start.Add(total)) {
			t.Errorf("attempt %d at %v, want %v", i+1, at[i], start.Add(total))
		}
		if rcv.got[i].Header.Get(headerID) != d.MessageID || string(rcv.bodies[i]) != string(rcv.bodies[0]) {
			t.Errorf("attempt %d sent another message", i+1)
		}
	}
	// The status is the last answer's.
	if got := f.delivery(t, d.ID); got.Status != 502 {
		t.Errorf("delivery = %+v", got)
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
	if got := f.delivery(t, d.ID); got.Status != 503 || rcv.count() != len(tiers)+1 {
		t.Fatalf("sent %d; delivery = %+v", rcv.count(), got)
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

func TestADeliveryOfAWebhookTurnedOffIsNotSent(t *testing.T) {
	f, ctx := setup(t), context.Background()
	rcv := newReceiver(t, 200)
	w := f.create(t, rcv.URL, "*")
	d, _ := f.c.Test(ctx, owner, wsID, w.ID)
	if _, err := f.c.Update(ctx, owner, wsID, w.ID, entity.WebhookRequest{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	f.run(t)
	if got := f.delivery(t, d.ID); rcv.count() != 0 || got.Status != model.WebhookDeliveryNoAnswer {
		t.Errorf("sent %d; delivery = %+v", rcv.count(), got)
	}
}

func TestADeliveryWithNoAnswerSaysSo(t *testing.T) {
	f, ctx := setup(t), context.Background()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	w := f.create(t, "https://x.io", "*")
	f.repo.db.Model(&model.Webhook{}).Where("id = ?", w.ID).Update("url", asReceiver(closed.URL))
	d, _ := f.c.Test(ctx, owner, wsID, w.ID)
	j, _ := f.pop(t, 0)
	f.c.attempt(ctx, j)
	if got := f.delivery(t, d.ID); got.Status != model.WebhookDeliveryNoAnswer {
		t.Errorf("delivery = %+v", got)
	}
	if j, ok := f.pop(t, 1); !ok || j.id != d.ID || j.attempts != 1 {
		t.Errorf("retry = %+v, %v", j, ok)
	}
}

func TestAttemptStopsQuietlyOnWhatItCannotRead(t *testing.T) {
	f, ctx := setup(t), context.Background()
	rcv := newReceiver(t, 200)
	w := f.create(t, rcv.URL, "*")
	d, _ := f.c.Test(ctx, owner, wsID, w.ID)
	f.repo.failOn("GetWebhookByID", errDown)
	f.run(t)
	if rcv.count() != 0 || f.delivery(t, d.ID).Status != 0 {
		t.Errorf("webhook unread: sent %d", rcv.count())
	}

	// A webhook deleted while its delivery waited: nothing is sent.
	f = setup(t)
	rcv = newReceiver(t, 200)
	w = f.create(t, rcv.URL, "*")
	_, _ = f.c.Test(ctx, owner, wsID, w.ID)
	f.repo.db.Delete(&model.Webhook{}, w.ID)
	f.run(t)
	if rcv.count() != 0 {
		t.Errorf("deleted: sent %d", rcv.count())
	}
}

func TestAnOutcomeThatCannotBeWrittenStillRetries(t *testing.T) {
	f, ctx := setup(t), context.Background()
	rcv := newReceiver(t, 500, 200)
	w := f.create(t, rcv.URL, "*")
	d, _ := f.c.Test(ctx, owner, wsID, w.ID)
	f.repo.failOn("SetWebhookDeliveryStatus", errDown)
	f.repo.failOn("RecordWebhookAttempt", errDown)
	f.run(t)
	if got := f.delivery(t, d.ID); rcv.count() != 2 || got.Status != 0 {
		t.Errorf("sent %d; delivery = %+v", rcv.count(), got)
	}
}

func TestADeliveryThatCannotBeLoggedIsNotQueued(t *testing.T) {
	f, ctx := setup(t), context.Background()
	w := f.create(t, "https://x.io", "*")
	f.repo.failOn("CreateWebhookDeliveries", errDown)
	if _, err := f.c.Test(ctx, owner, wsID, w.ID); !errors.Is(err, errDown) {
		t.Errorf("err = %v", err)
	}
	if _, ok := f.pop(t, 0); ok {
		t.Error("queued")
	}
}

func TestSendDescribesWhatWentWrong(t *testing.T) {
	f, ctx := setup(t), context.Background()
	redirect := newReceiver(t, 302)
	w := f.create(t, redirect.URL, "*")
	row := f.webhook(t, w.ID)
	m := message{id: 1, webhookID: w.ID, payload: []byte(`{}`)}
	if r := f.c.send(ctx, row, m, f.clock.now(), requestTimeout); r.ok || r.status != 302 || !strings.Contains(r.err, "redirects are not followed") {
		t.Errorf("redirect: %+v", r)
	}
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	row.URL = asReceiver(closed.URL)
	if r := f.c.send(ctx, row, m, f.clock.now(), requestTimeout); r.ok || r.status != 0 || !strings.Contains(r.err, "refused") {
		t.Errorf("closed: %+v", r)
	}
	row.URL = "http://exa mple.com"
	if r := f.c.send(ctx, row, m, f.clock.now(), requestTimeout); r.err != "the URL is not valid" {
		t.Errorf("bad URL: %+v", r)
	}
	bad := row
	bad.Secret = "zz:zz"
	if r := f.c.send(ctx, bad, m, f.clock.now(), requestTimeout); r.err != "the signing secret could not be read" {
		t.Errorf("bad seal: %+v", r)
	}
	sealed, _ := f.c.seal("whsec_!!")
	bad.Secret = sealed
	if r := f.c.send(ctx, bad, m, f.clock.now(), requestTimeout); r.err != "the signing secret could not be read" {
		t.Errorf("bad secret: %+v", r)
	}
	if got := describe(context.DeadlineExceeded, time.Second); got != "no answer within 1s" {
		t.Errorf("describe = %q", got)
	}
	if got := describe(errors.New("plain"), time.Second); got != "plain" {
		t.Errorf("describe = %q", got)
	}
}

func TestStartSendsWhatTheQueueHolds(t *testing.T) {
	f := setup(t)
	f.c.sleep = sleepCtx
	rcv := newReceiver(t, 200)
	w := f.create(t, rcv.URL, "*")
	// Queued before a restart: the queue is on disk, with each message.
	if _, err := f.c.Test(context.Background(), owner, wsID, w.ID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := f.c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for rcv.count() < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	f.c.Wait()
	if rcv.count() != 1 {
		t.Fatalf("sent %d", rcv.count())
	}
}

func TestAStoppingWorkerPutsItsJobBack(t *testing.T) {
	f := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.c.sleep = func(context.Context, time.Duration) bool { cancel(); return false }
	f.c.push(ctx, 2, job{message: message{id: 5, payload: []byte("x")}, attempts: 2, due: f.clock.now().Add(time.Hour)})
	f.c.work(ctx, 2)
	if j, ok := f.pop(t, 2); !ok || j.id != 5 || j.attempts != 2 || string(j.payload) != "x" {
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
	w := f.create(t, "https://x.io", "*")
	f.queue.Close(context.Background())
	// The delivery is logged, but it cannot be queued: it says so.
	d, err := f.c.Test(context.Background(), owner, wsID, w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.delivery(t, d.ID); got.Status != model.WebhookDeliveryNoAnswer {
		t.Errorf("delivery = %+v", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.c.work(ctx, 0); close(done) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	<-done
}

func TestSweepDeletesOldDeliveriesAndOrphans(t *testing.T) {
	f := setup(t)
	w := f.create(t, "https://x.io", "*")
	now := f.clock.now()
	old := model.WebhookDelivery{ID: 1, WebhookID: w.ID, EventType: testEvent.code, Status: 200, CreatedAt: now.Add(-deliveryRetention - time.Minute)}
	recent := model.WebhookDelivery{ID: 2, WebhookID: w.ID, EventType: testEvent.code, Status: 200, CreatedAt: now.Add(-deliveryRetention + time.Minute)}
	if err := f.repo.Repository.CreateWebhookDeliveries(context.Background(), []model.WebhookDelivery{old, recent}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.c.sleep = func(context.Context, time.Duration) bool { cancel(); return false }
	f.c.sweep(ctx)
	var left []int64
	f.repo.db.Model(&model.WebhookDelivery{}).Pluck("id", &left)
	if len(left) != 1 || left[0] != 2 {
		t.Errorf("left %v", left)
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

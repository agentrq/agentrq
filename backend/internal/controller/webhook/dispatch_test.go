// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package webhook

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// queued returns the payloads of the jobs on the first tier, by webhook.
func (f fixture) queued(t *testing.T) map[int64]map[string]any {
	t.Helper()
	out := map[int64]map[string]any{}
	for {
		j, ok := f.pop(t, 0)
		if !ok {
			return out
		}
		d := f.delivery(t, j.id)
		var body map[string]any
		if err := json.Unmarshal(j.payload, &body); err != nil {
			t.Fatal(err)
		}
		if d.WebhookID != j.webhookID || d.EventType != j.event || eventNames[d.EventType] != body["type"] || d.Status != 0 {
			t.Fatalf("logged %+v for %+v", d, body)
		}
		out[d.WebhookID] = body
	}
}

func TestDispatchSendsAnEventToTheWebhooksThatWantIt(t *testing.T) {
	f, ctx := setup(t), context.Background()
	all := f.create(t, "https://a.io", "*")
	tasks := f.create(t, "https://b.io", "task.*")
	pano := f.create(t, "https://c.io", "pano.created")
	off := f.create(t, "https://d.io", "*")
	if _, err := f.c.Update(ctx, owner, wsID, off.ID, entity.WebhookRequest{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	ev := entity.CRUDEvent{Action: entity.ActionTaskCreate, WorkspaceID: wsID, UserID: owner, ResourceType: entity.ResourceTask,
		ResourceID: 55, Actor: entity.ActorAgent, Origin: entity.OriginMCP}
	if err := f.c.dispatch(ctx, ev); err != nil {
		t.Fatal(err)
	}
	got := f.queued(t)
	if len(got) != 2 || got[all.ID] == nil || got[tasks.ID] == nil || got[pano.ID] != nil {
		t.Fatalf("queued for %v", got)
	}
	body := got[all.ID]
	data := body["data"].(map[string]any)
	if body["type"] != "task.created" || data["workspaceId"] != idString(wsID) || data["actor"] != "agent" ||
		data["origin"] != "mcp" || data["resourceId"] != idString(55) || data["thing"].(map[string]any)["id"] != float64(55) {
		t.Errorf("payload = %v", body)
	}
	if _, err := time.Parse(time.RFC3339, body["timestamp"].(string)); err != nil {
		t.Errorf("timestamp: %v", err)
	}
}

func TestAForksEventsGoToItsParentsWebhooks(t *testing.T) {
	f, ctx := setup(t), context.Background()
	w := f.create(t, "https://a.io", "*")
	f.c.snapshots = snapshots{empty: true}
	if err := f.c.dispatch(ctx, entity.CRUDEvent{Action: entity.ActionWorkspaceUpdate, WorkspaceID: forkID}); err != nil {
		t.Fatal(err)
	}
	got := f.queued(t)
	data, _ := got[w.ID]["data"].(map[string]any)
	if data == nil || data["workspaceId"] != idString(wsID) || data["forkId"] != idString(forkID) || data["resourceId"] != nil || data["thing"] != nil {
		t.Errorf("queued %v", got)
	}
	// The parent's own events name no fork.
	if err := f.c.dispatch(ctx, entity.CRUDEvent{Action: entity.ActionWorkspaceUpdate, WorkspaceID: wsID}); err != nil {
		t.Fatal(err)
	}
	data, _ = f.queued(t)[w.ID]["data"].(map[string]any)
	if _, ok := data["forkId"]; ok || data["workspaceId"] != idString(wsID) {
		t.Errorf("the parent's event = %v", data)
	}
}

func TestADeletedWorkspacesWebhooksAreSentItsDelete(t *testing.T) {
	f, ctx := setup(t), context.Background()
	w := f.create(t, "https://a.io", "workspace.deleted")
	f.repo.db.Delete(&model.Workspace{}, wsID)
	if err := f.c.dispatch(ctx, entity.CRUDEvent{Action: entity.ActionWorkspaceDelete, WorkspaceID: wsID, ResourceType: entity.ResourceWorkspace, ResourceID: wsID}); err != nil {
		t.Fatal(err)
	}
	if got := f.queued(t); got[w.ID]["type"] != "workspace.deleted" {
		t.Errorf("queued %v", got)
	}
}

func TestAPersonsPanoEditGoesToTheDocsWorkspace(t *testing.T) {
	f, ctx := setup(t), context.Background()
	w := f.create(t, "https://a.io", "pano.*")
	f.repo.db.Create(&model.PanoDoc{ID: 9, UserID: owner, Title: "t", CreatedByWorkspaceID: wsID})
	ev := entity.CRUDEvent{Action: entity.ActionPanoUpdate, UserID: owner, ResourceType: entity.ResourcePano, ResourceID: 9, Actor: entity.ActorHuman}
	if err := f.c.dispatch(ctx, ev); err != nil {
		t.Fatal(err)
	}
	if got := f.queued(t); got[w.ID]["type"] != "pano.updated" {
		t.Errorf("queued %v", got)
	}
	// A doc gone, or written by no workspace, goes nowhere.
	for _, id := range []int64{10, 11} {
		f.repo.db.Create(&model.PanoDoc{ID: 11, UserID: owner, Title: "none"})
		ev.ResourceID = id
		if err := f.c.dispatch(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.queued(t); len(got) != 0 {
		t.Errorf("queued %v", got)
	}
	f.repo.failOn("PanoDocWorkspace", errDown)
	if err := f.c.dispatch(ctx, ev); !errors.Is(err, errDown) {
		t.Errorf("err = %v", err)
	}
}

func TestDispatchPassesOnWhatFails(t *testing.T) {
	ev := entity.CRUDEvent{Action: entity.ActionTaskCreate, WorkspaceID: wsID, ResourceType: entity.ResourceTask, ResourceID: 1}
	f := setup(t)
	f.create(t, "https://a.io", "*")
	f.c.snapshots = snapshots{err: errDown}
	if err := f.c.dispatch(context.Background(), ev); !errors.Is(err, errDown) {
		t.Errorf("snapshot: err = %v", err)
	}
	f.c.snapshots = unmarshalable{}
	if err := f.c.dispatch(context.Background(), ev); err == nil {
		t.Error("a payload that cannot be written was queued")
	}
	f.c.snapshots = nil
	f.repo.failOn("CreateWebhookDeliveries", errDown)
	if err := f.c.dispatch(context.Background(), ev); !errors.Is(err, errDown) {
		t.Errorf("store: err = %v", err)
	}
	for _, name := range []string{"SystemGetWorkspace", "ListWebhooks"} {
		f := setup(t)
		f.repo.failOn(name, errDown)
		if err := f.c.dispatch(context.Background(), ev); !errors.Is(err, errDown) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	// A fork whose parent cannot be read.
	f = setup(t)
	f.repo.db.Delete(&model.Workspace{}, wsID)
	ev.WorkspaceID = forkID
	if err := f.c.dispatch(context.Background(), ev); !isNotFound(err) {
		t.Errorf("fork of none: err = %v", err)
	}
	// No workspace, no webhook wanting it: nothing.
	if err := f.c.dispatch(context.Background(), entity.CRUDEvent{Action: entity.ActionMachineSessionCreate}); err != nil {
		t.Error(err)
	}
}

func TestTheCacheMatchesFromMemoryUntilItsTTL(t *testing.T) {
	f, ctx := setup(t), context.Background()
	f.create(t, "https://a.io", "*")
	e1, err := f.c.cache.get(ctx, wsID)
	if err != nil || len(e1.hooks) != 1 {
		t.Fatalf("entry = %+v, %v", e1, err)
	}
	// Added on another instance: not seen until the TTL ends.
	f.repo.db.Create(&model.Webhook{ID: 900, WorkspaceID: wsID, UserID: owner, URL: "https://b.io", Events: `["*"]`, Enabled: true})
	if e, _ := f.c.cache.get(ctx, wsID); len(e.hooks) != 1 {
		t.Errorf("before the TTL: %d hooks", len(e.hooks))
	}
	f.clock.add(cacheTTL)
	if e, _ := f.c.cache.get(ctx, wsID); len(e.hooks) != 2 {
		t.Errorf("after the TTL: %d hooks", len(e.hooks))
	}
	// A change on this instance is seen at once, through a fork's entry too.
	if _, err := f.c.cache.get(ctx, forkID); err != nil {
		t.Fatal(err)
	}
	f.create(t, "https://c.io", "*")
	if e, _ := f.c.cache.get(ctx, forkID); len(e.hooks) != 3 || e.ws.ID != wsID {
		t.Errorf("after a change: %+v", e)
	}
	if len(f.c.cache.m) > 2 {
		t.Errorf("cache holds %d entries", len(f.c.cache.m))
	}
}

func TestExpireKeepsAnEntryLoadedAgain(t *testing.T) {
	now := time.Unix(0, 0)
	var loads atomic.Int32
	h := newHookCache(time.Second, func() time.Time { return now }, func(context.Context, int64) (cacheEntry, error) {
		loads.Add(1)
		return cacheEntry{ws: model.Workspace{ID: 1}}, nil
	})
	ctx := context.Background()
	_, _ = h.get(ctx, 1)
	h.forget(1)
	now = now.Add(500 * time.Millisecond)
	_, _ = h.get(ctx, 1) // a second fifo item for key 1, expiring later
	now = now.Add(600 * time.Millisecond)
	_, _ = h.get(ctx, 1) // the first item expires; the newer entry stays
	if loads.Load() != 2 || len(h.fifo) != 1 {
		t.Errorf("loads %d, fifo %d", loads.Load(), len(h.fifo))
	}
}

func TestSubscribeDispatchesTheBusesEvents(t *testing.T) {
	f := setup(t)
	f.c.snapshots = snapshots{empty: true}
	w := f.create(t, "https://a.io", "task.created")
	ctx, cancel := context.WithCancel(context.Background())
	if err := f.c.subscribe(ctx); err != nil {
		t.Fatal(err)
	}
	f.bus.ch <- "not an event"
	f.bus.ch <- entity.CRUDEvent{Action: entity.ActionUISearch, WorkspaceID: wsID}
	f.bus.ch <- entity.CRUDEvent{Action: entity.ActionTaskCreate, WorkspaceID: wsID}
	// An event whose workspace cannot be read is logged, not fatal.
	f.bus.ch <- entity.CRUDEvent{Action: entity.ActionTaskCreate, WorkspaceID: otherWS + 50}
	deadline := time.Now().Add(5 * time.Second)
	var got map[int64]map[string]any
	for time.Now().Before(deadline) {
		if got = f.queued(t); len(got) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	f.c.Wait()
	if got[w.ID]["type"] != "task.created" {
		t.Errorf("queued %v", got)
	}
	f.bus.subErr = errDown
	if err := f.c.subscribe(context.Background()); !errors.Is(err, errDown) {
		t.Errorf("err = %v", err)
	}
	if err := f.c.Start(context.Background()); !errors.Is(err, errDown) {
		t.Errorf("Start: err = %v", err)
	}
}

func TestSubscribeStopsWhenTheBusCloses(t *testing.T) {
	f := setup(t)
	if err := f.c.subscribe(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(f.bus.ch)
	f.c.Wait()
}

func TestSubscribeStopsWhileAnEventWaitsForADispatcher(t *testing.T) {
	f := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	// Every dispatcher is stuck on a load that waits for the cancel, so the
	// buffer fills and the reader blocks on it.
	block := make(chan struct{})
	f.c.cache.load = func(ctx context.Context, id int64) (cacheEntry, error) {
		<-block
		return cacheEntry{}, errDown
	}
	if err := f.c.subscribe(ctx); err != nil {
		t.Fatal(err)
	}
	for i := range eventBuffer + dispatchers + 1 {
		f.bus.ch <- entity.CRUDEvent{Action: entity.ActionTaskCreate, WorkspaceID: int64(i + 1)}
	}
	cancel()
	time.Sleep(50 * time.Millisecond) // the reader sees the cancel before a slot frees
	close(block)
	f.c.Wait()
}

func TestTheGuardedDialerRefusesSpecialUseAddresses(t *testing.T) {
	ctx := context.Background()
	lookup := func(ips ...string) func(context.Context, string, string) ([]net.IP, error) {
		return func(context.Context, string, string) ([]net.IP, error) {
			out := make([]net.IP, len(ips))
			for i, s := range ips {
				out[i] = net.ParseIP(s)
			}
			return out, nil
		}
	}
	var dialed string
	dial := func(_ context.Context, _, addr string) (net.Conn, error) { dialed = addr; return nil, errDown }
	noProxy := func(*http.Request) (*url.URL, error) { return nil, nil }

	d := &guardedDialer{lookup: lookup("93.184.216.34", "10.0.0.1"), dial: dial, proxy: noProxy}
	if _, err := d.DialContext(ctx, "tcp", "x.io:443"); err == nil || !strings.Contains(err.Error(), "special-use") {
		t.Errorf("a private address: err = %v", err)
	}
	d.allowPrivate = true
	if _, err := d.DialContext(ctx, "tcp", "x.io:443"); !errors.Is(err, errDown) || dialed != "93.184.216.34:443" {
		t.Errorf("allowed: dialed %q, err = %v", dialed, err)
	}
	// Loopback never is, nor the unspecified address that reaches it.
	for _, ip := range []string{"127.0.0.1", "::1", "0.0.0.0"} {
		dialed = ""
		d.lookup = lookup("93.184.216.34", ip)
		if _, err := d.DialContext(ctx, "tcp", "x.io:443"); err == nil || !strings.Contains(err.Error(), "loopback") || dialed != "" {
			t.Errorf("%s, private allowed: dialed %q, err = %v", ip, dialed, err)
		}
	}
	d = &guardedDialer{lookup: lookup(), dial: dial, proxy: noProxy}
	if _, err := d.DialContext(ctx, "tcp", "x.io:443"); err == nil || !strings.Contains(err.Error(), "did not resolve") {
		t.Errorf("no address: err = %v", err)
	}
	d.lookup = func(context.Context, string, string) ([]net.IP, error) { return nil, errDown }
	if _, err := d.DialContext(ctx, "tcp", "x.io:443"); !errors.Is(err, errDown) {
		t.Errorf("lookup: err = %v", err)
	}
	if _, err := d.DialContext(ctx, "tcp", "no-port"); err == nil {
		t.Error("an address without a port was dialed")
	}
	// Through a proxy chosen by the delivery's scheme.
	var scheme string
	d = &guardedDialer{lookup: lookup("93.184.216.34"), dial: dial, proxyTLS: &tls.Config{},
		proxy: func(r *http.Request) (*url.URL, error) {
			scheme = r.URL.Scheme
			return url.Parse("http://proxy.local:3128")
		}}
	if _, err := d.DialContext(context.WithValue(ctx, schemeKey{}, "http"), "tcp", "x.io:80"); err == nil || scheme != "http" || dialed != "proxy.local:3128" {
		t.Errorf("proxied: scheme %q, dialed %q, err = %v", scheme, dialed, err)
	}
	d.proxy = func(r *http.Request) (*url.URL, error) { scheme = r.URL.Scheme; return nil, errDown }
	if _, err := d.DialContext(ctx, "tcp", "x.io:443"); !errors.Is(err, errDown) || scheme != "https" {
		t.Errorf("proxy error: scheme %q, err = %v", scheme, err)
	}
}

func TestTheDeliveryClientRefusesLoopbackEvenWithPrivateNetworksAllowed(t *testing.T) {
	rcv := newReceiver(t, 302)
	loopback := strings.Replace(rcv.URL, receiverHost, "127.0.0.1", 1)
	for _, allowPrivate := range []bool{false, true} {
		_, err := newHTTPClient(time.Second, allowPrivate).Post(loopback, "application/json", nil)
		if err == nil || !strings.Contains(err.Error(), "loopback address 127.0.0.1") {
			t.Errorf("allowPrivate %v: err = %v", allowPrivate, err)
		}
	}
	// A private address, allowed: reached, and a redirect is answered, not
	// followed. The receiver stands in for 10.0.0.7.
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(loopback, "http://"))
	d := &guardedDialer{
		lookup: func(context.Context, string, string) ([]net.IP, error) { return []net.IP{net.ParseIP("10.0.0.7")}, nil },
		dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != "10.0.0.7:"+port {
				return nil, fmt.Errorf("dialed %s", addr)
			}
			return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:"+port)
		},
		proxy:        func(*http.Request) (*url.URL, error) { return nil, nil },
		allowPrivate: true,
	}
	if res, err := clientFor(d, time.Second).Post(rcv.URL, "application/json", nil); err != nil || res.StatusCode != 302 {
		t.Errorf("private, allowed: %v", err)
	}
}

func TestLoopbackHosts(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": true, "LocalHost.": true, "api.localhost": true, "127.0.0.1": true, "127.8.9.10": true,
		"::1": true, "0.0.0.0": true, "::": true, "::ffff:127.0.0.1": true,
		"localhost.example.com": false, "mylocalhost": false, "10.0.0.1": false, "example.com": false, "93.184.216.34": false,
	} {
		if got := isLoopbackHost(host); got != want {
			t.Errorf("isLoopbackHost(%q) = %v, want %v", host, got, want)
		}
	}
}

// unmarshalable snapshots a value JSON cannot write.
type unmarshalable struct{}

func (unmarshalable) Snapshot(context.Context, entity.CRUDEvent, model.Workspace) (string, any, error) {
	return "bad", make(chan int), nil
}

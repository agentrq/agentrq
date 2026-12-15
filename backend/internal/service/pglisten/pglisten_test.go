// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package pglisten

import (
	"context"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// testUnreachableDSN names a Postgres nobody listens on.
const testUnreachableDSN = "host=127.0.0.1 port=1 user=agentrq dbname=agentrq sslmode=disable connect_timeout=1"

const testChannel = "pglisten_test"

// recorder is what a listener told: its connects, whether it listens, and
// the payloads it handed on.
type recorder struct {
	ok, failed atomic.Int32
	listening  atomic.Bool
	payloads   chan string
}

func newRecorder() *recorder {
	return &recorder{payloads: make(chan string, 64)}
}

func (r *recorder) connect(ok bool) {
	if ok {
		r.ok.Add(1)
	} else {
		r.failed.Add(1)
	}
}

// params are fast timings for dsn, reporting to r.
func (r *recorder) params(dsn string) Params {
	return Params{
		DSN: dsn, AppName: "pglisten-test", Setup: "LISTEN " + testChannel,
		CallTimeout: 3 * time.Second, RetryBase: time.Millisecond, RetryMax: 4 * time.Millisecond, IdleCheck: 30 * time.Second,
		OnPayload:   func(p string) { r.payloads <- p },
		OnConnect:   r.connect,
		OnListening: r.listening.Store,
	}
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// run runs s until the test ends, or until the returned stop, which waits
// for Run to return.
func run(t *testing.T, s Service) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(done)
	}()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("Run did not return once its context ended")
			}
		})
	}
	t.Cleanup(stop)
	return stop
}

func receive(t *testing.T, r *recorder) string {
	t.Helper()
	select {
	case p := <-r.payloads:
		return p
	case <-time.After(10 * time.Second):
		t.Fatal("no payload arrived")
		return ""
	}
}

// A listener that cannot reach its database keeps trying, counted, and its
// context ends it; one whose DSN cannot be read never connects.
func TestAListenerThatCannotConnectRetriesUntilStopped(t *testing.T) {
	for name, dsn := range map[string]string{"unreachable": testUnreachableDSN, "unreadable": "host=127.0.0.1 port=notaport"} {
		r := newRecorder()
		stop := run(t, New(r.params(dsn)))
		waitUntil(t, name+" retries", func() bool { return r.failed.Load() >= 3 })
		stop()
		if r.ok.Load() != 0 || r.listening.Load() {
			t.Errorf("%s: connected %d, listening %v", name, r.ok.Load(), r.listening.Load())
		}
	}
}

// A listener waiting out its backoff returns at once when its context ends.
func TestAListenerWaitingToRetryStops(t *testing.T) {
	r := newRecorder()
	p := r.params(testUnreachableDSN)
	p.RetryBase = time.Hour
	stop := run(t, New(p))
	waitUntil(t, "the first failure", func() bool { return r.failed.Load() == 1 })
	stop()
}

// pgDSN is a new empty database on AGENTRQ_TEST_POSTGRES_DSN's server,
// dropped when the test ends, or a skip; and a connection to it.
func pgDSN(t *testing.T) (string, *pgx.Conn) {
	t.Helper()
	server := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if server == "" {
		t.Skip("AGENTRQ_TEST_POSTGRES_DSN is not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, server)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("pglisten_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		_ = admin.Close(context.Background())
	})
	dsn := server + " dbname=" + name
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return dsn, conn
}

func notify(t *testing.T, conn *pgx.Conn, payload string) {
	t.Helper()
	if _, err := conn.Exec(context.Background(), "SELECT pg_notify($1, $2)", testChannel, payload); err != nil {
		t.Fatal(err)
	}
}

// A listener hands on what is notified on its channel, pings its connection
// when nothing came for a while, reconnects when its connection is killed,
// and goes on handing on.
func TestPGAListenerHandsOnPayloadsAndReconnects(t *testing.T) {
	dsn, conn := pgDSN(t)
	r := newRecorder()
	p := r.params(dsn)
	p.RetryBase, p.IdleCheck = 10*time.Millisecond, 50*time.Millisecond
	stop := run(t, New(p))
	waitUntil(t, "the listener", r.listening.Load)
	// Idle checks pass, and the connection stays up.
	time.Sleep(200 * time.Millisecond)
	notify(t, conn, "one")
	if got := receive(t, r); got != "one" || r.ok.Load() != 1 {
		t.Errorf("got %q after %d connects", got, r.ok.Load())
	}

	var killed int64
	if err := conn.QueryRow(context.Background(), "SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity WHERE application_name = $1", "pglisten-test").Scan(&killed); err != nil || killed != 1 {
		t.Fatalf("killed %d: %v", killed, err)
	}
	waitUntil(t, "the reconnect", func() bool { return r.ok.Load() == 2 && r.listening.Load() })
	notify(t, conn, "two")
	if got := receive(t, r); got != "two" {
		t.Errorf("after the reconnect: %q", got)
	}
	stop()
	if r.listening.Load() {
		t.Error("still listening after Run returned")
	}
}

// A listener that connects but cannot run its set-up counts the connect as
// an error, and keeps trying.
func TestPGAListenerThatCannotSetUpRetries(t *testing.T) {
	dsn, _ := pgDSN(t)
	r := newRecorder()
	p := r.params(dsn)
	p.Setup = "CREATE TABLE refused (id int); LISTEN " + testChannel
	p.DSN += " default_transaction_read_only=on"
	run(t, New(p))
	waitUntil(t, "two failed set-ups", func() bool { return r.failed.Load() >= 2 })
	if r.ok.Load() != 0 {
		t.Error("a read-only connection set the listener up")
	}
}

// blackHole forwards TCP connections to target until frozen; frozen, it
// drops what either side sends, as a network that lost the path silently
// does, and holds every connection open.
type blackHole struct {
	ln     net.Listener
	frozen atomic.Bool
	mu     sync.Mutex
	conns  []net.Conn
}

func newBlackHole(t *testing.T, target string) *blackHole {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &blackHole{ln: ln}
	t.Cleanup(func() {
		_ = ln.Close()
		b.mu.Lock()
		defer b.mu.Unlock()
		for _, c := range b.conns {
			_ = c.Close()
		}
	})
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", target)
			if err != nil {
				_ = in.Close()
				continue
			}
			b.mu.Lock()
			b.conns = append(b.conns, in, out)
			b.mu.Unlock()
			go b.pipe(in, out)
			go b.pipe(out, in)
		}
	}()
	return b
}

func (b *blackHole) pipe(from, to net.Conn) {
	buf := make([]byte, 32*1024)
	for {
		n, err := from.Read(buf)
		if err != nil {
			return
		}
		if !b.frozen.Load() {
			if _, err := to.Write(buf[:n]); err != nil {
				return
			}
		}
	}
}

// A listener whose connection went silent, sending no error, notices it
// within its idle check and a ping, reconnects once the path is back, and
// hands on payloads again.
func TestPGAListenerOnASilentConnectionReconnects(t *testing.T) {
	dsn, conn := pgDSN(t)
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	hole := newBlackHole(t, net.JoinHostPort(cfg.Host, fmt.Sprint(cfg.Port)))
	r := newRecorder()
	p := r.params(dsn + " host=127.0.0.1 port=" + fmt.Sprint(hole.ln.Addr().(*net.TCPAddr).Port))
	p.RetryBase, p.IdleCheck, p.CallTimeout = 10*time.Millisecond, 100*time.Millisecond, 500*time.Millisecond
	run(t, New(p))
	waitUntil(t, "the listener", r.listening.Load)

	hole.frozen.Store(true)
	waitUntil(t, "the silent connection to be dropped", func() bool {
		return !r.listening.Load() && r.failed.Load() >= 1
	})
	hole.frozen.Store(false)
	waitUntil(t, "the reconnect", r.listening.Load)
	notify(t, conn, "after")
	if got := receive(t, r); got != "after" {
		t.Errorf("after the reconnect: %q", got)
	}
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/agentrq/agentrq/backend/internal/controller/nodelease"
)

// silentProxy carries connections to a database until it is hushed. From
// then on a connection already open carries nothing more, ever, and a new one
// is accepted and never answered until the proxy speaks again: a failover
// that closes nothing.
type silentProxy struct {
	ln     net.Listener
	target string

	mu     sync.Mutex
	hushed bool
	dead   []*atomic.Bool
	conns  []net.Conn
	held   int
}

func newSilentProxy(t *testing.T, target string) *silentProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &silentProxy{ln: ln, target: target}
	t.Cleanup(p.close)
	go p.serve()
	return p
}

func (p *silentProxy) serve() {
	for {
		client, err := p.ln.Accept()
		if err != nil {
			return
		}
		p.mu.Lock()
		hushed := p.hushed
		p.conns = append(p.conns, client)
		if hushed {
			p.held++
		}
		p.mu.Unlock()
		if hushed {
			continue
		}
		server, err := net.Dial("tcp", p.target)
		if err != nil {
			_ = client.Close()
			continue
		}
		dead := new(atomic.Bool)
		p.mu.Lock()
		p.conns, p.dead = append(p.conns, server), append(p.dead, dead)
		p.mu.Unlock()
		go carry(server, client, dead)
		go carry(client, server, dead)
	}
}

// carry copies src to dst, swallowing everything once dead.
func carry(dst, src net.Conn, dead *atomic.Bool) {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if !dead.Load() && n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				err = werr
			}
		}
		if err != nil {
			if !dead.Load() {
				_ = dst.Close()
			}
			return
		}
	}
}

func (p *silentProxy) hush() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hushed = true
	for _, dead := range p.dead {
		dead.Store(true)
	}
}

func (p *silentProxy) speak() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hushed = false
}

// unanswered is how many connections were accepted while hushed.
func (p *silentProxy) unanswered() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.held
}

func (p *silentProxy) close() {
	_ = p.ln.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		_ = c.Close()
	}
}

// A database that goes silent and then accepts connections it never answers,
// closing none, does not keep the lease lapsed: each such dial is given up,
// so a later one reaches the database.
func TestPGALeaseIsHeldAgainAfterASilentFailover(t *testing.T) {
	leaseTimings = nodelease.Timings{TTL: 3 * time.Second, Renew: 200 * time.Millisecond, Margin: time.Second, GiveUp: time.Hour, Quarantine: 10 * time.Minute}
	t.Cleanup(func() { leaseTimings = nodelease.DefaultTimings })
	dsn := freshPostgres(t)
	cfg, err := pgconn.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	proxy := newSilentProxy(t, net.JoinHostPort(cfg.Host, strconv.Itoa(int(cfg.Port))))
	// Last key wins: the instance reaches the database through the proxy.
	via := dsn + " host=127.0.0.1 port=" + strconv.Itoa(proxy.ln.Addr().(*net.TCPAddr).Port)
	a := newTestApp(t, clusterOnPostgres(t, via, freeAddr(t)))
	// Before the app shuts down, or it would wait on the silent connections.
	t.Cleanup(proxy.close)
	ready := func() bool {
		rec := httptest.NewRecorder()
		a.server.(http.Handler).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://localhost/readyz", nil))
		return rec.Code == http.StatusOK
	}
	waitMembers(t, 10*time.Second, "ready", ready)

	proxy.hush()
	waitMembers(t, 10*time.Second, "the lapse", a.lease.Lapsed)
	// Silent on, so that the pool's dials pile up behind the unanswered one.
	time.Sleep(5 * time.Second)
	if proxy.unanswered() == 0 {
		t.Fatal("no dial was left unanswered")
	}
	proxy.speak()
	waitMembers(t, 40*time.Second, "the lease held again", func() bool { return !a.lease.Lapsed() })
}

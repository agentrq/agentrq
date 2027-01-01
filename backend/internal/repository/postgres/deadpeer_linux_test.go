//go:build linux

// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package postgres

import (
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/sys/unix"
)

func TestDialer_SetsHowLongADeadPeerIsWaitedFor(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	for _, tc := range []struct {
		timeout time.Duration
		want    int
	}{{deadPeerTimeout, 30000}, {0, 0}} {
		conn, err := dialer(tc.timeout).DialContext(context.Background(), "tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		raw, err := conn.(syscall.Conn).SyscallConn()
		if err != nil {
			t.Fatal(err)
		}
		option := func(level, name int) (v int) {
			if cerr := raw.Control(func(fd uintptr) { v, err = unix.GetsockoptInt(int(fd), level, name) }); cerr != nil || err != nil {
				t.Fatal(cerr, err)
			}
			return v
		}
		if got := option(unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT); got != tc.want {
			t.Errorf("%s: TCP_USER_TIMEOUT %d, want %d", tc.timeout, got, tc.want)
		}
		// With 0 the probes are Go's own, or an idle connection would still be
		// dropped after half a minute.
		wantIdle, wantEvery := 10, 5
		if tc.timeout == 0 {
			wantIdle, wantEvery = 15, 15
		}
		if on, idle, every := option(unix.SOL_SOCKET, unix.SO_KEEPALIVE), option(unix.IPPROTO_TCP, unix.TCP_KEEPIDLE), option(unix.IPPROTO_TCP, unix.TCP_KEEPINTVL); on == 0 || idle != wantIdle || every != wantEvery {
			t.Errorf("%s: keepalive %d after %d s every %d s", tc.timeout, on, idle, every)
		}
		_ = conn.Close()
	}
}

// A connection over a Unix socket has no TCP to set anything on.
func TestDialer_ReachesAUnixSocket(t *testing.T) {
	path := t.TempDir() + "/pg.sock"
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conn, err := dialer(deadPeerTimeout).DialContext(context.Background(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
}

// forwarder carries connections to target, and keeps the port each came from.
type forwarder struct {
	ln    net.Listener
	mu    sync.Mutex
	ports []int
}

func forwardTo(t *testing.T, target string) *forwarder {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &forwarder{ln: ln}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			from, err := ln.Accept()
			if err != nil {
				return
			}
			to, err := net.Dial("tcp", target)
			if err != nil {
				_ = from.Close()
				continue
			}
			f.mu.Lock()
			f.ports = append(f.ports, from.RemoteAddr().(*net.TCPAddr).Port)
			f.mu.Unlock()
			go func() { _, _ = io.Copy(to, from); _ = to.Close() }()
			go func() { _, _ = io.Copy(from, to); _ = from.Close() }()
		}
	}()
	return f
}

// drop loses, without a word, every packet of the connections made so far, as
// when their other end is gone, until the test ends. New ones are untouched.
func (f *forwarder) drop(t *testing.T) {
	t.Helper()
	iptables := func(args ...string) ([]byte, error) {
		if os.Geteuid() != 0 {
			return exec.Command("sudo", append([]string{"-n", "iptables"}, args...)...).CombinedOutput()
		}
		return exec.Command("iptables", args...).CombinedOutput()
	}
	here := strconv.Itoa(f.ln.Addr().(*net.TCPAddr).Port)
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.ports {
		for _, way := range [][2]string{{strconv.Itoa(p), here}, {here, strconv.Itoa(p)}} {
			rule := []string{"INPUT", "-i", "lo", "-p", "tcp", "--sport", way[0], "--dport", way[1], "-j", "DROP"}
			if out, err := iptables(append([]string{"-I"}, rule...)...); err != nil {
				t.Fatalf("iptables: %v %s", err, out)
			}
			t.Cleanup(func() { _, _ = iptables(append([]string{"-D"}, rule...)...) })
		}
	}
}

// No query waits for TCP to give up, and a lost write is reported, not resent.
// It changes the firewall, so only where AGENTRQ_TEST_DROP_PACKETS is set.
func TestPGADroppedConnectionIsGivenUp(t *testing.T) {
	dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if dsn == "" || os.Getenv("AGENTRQ_TEST_DROP_PACKETS") == "" {
		t.Skip("AGENTRQ_TEST_POSTGRES_DSN and AGENTRQ_TEST_DROP_PACKETS are not both set")
	}
	cfg, err := pgconn.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	f := forwardTo(t, net.JoinHostPort(cfg.Host, strconv.Itoa(int(cfg.Port))))
	// Last key wins: the pool reaches the database through the forwarder.
	db, err := openDB(dsn + " host=127.0.0.1 port=" + strconv.Itoa(f.ln.Addr().(*net.TCPAddr).Port))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	pool.SetMaxIdleConns(4)
	var warm []interface{ Close() error }
	for range 4 {
		c, err := pool.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		warm = append(warm, c)
	}
	for _, c := range warm {
		_ = c.Close()
	}
	table := "dead_peer_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if err := db.Exec("CREATE TABLE " + table + " (n int)").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Exec("DROP TABLE " + table).Error })

	// A write under way when its connection goes: the database finishes it.
	written := make(chan error, 1)
	go func() { written <- db.Exec("INSERT INTO " + table + " SELECT 1 FROM pg_sleep(10)").Error }()
	// Past the second the driver reuses a connection without a ping within.
	time.Sleep(1500 * time.Millisecond)
	f.drop(t)

	start := time.Now()
	read := make(chan error, 1)
	go func() {
		var one int
		read <- db.Raw("SELECT 1").Scan(&one).Error
	}()
	limit := time.After(75 * time.Second)
	for range 2 {
		select {
		case err := <-read:
			t.Logf("a read answered after %s", time.Since(start).Round(time.Second))
			if err != nil {
				t.Errorf("the read: %v", err)
			}
		case err := <-written:
			t.Logf("the write was answered after %s: %v", time.Since(start).Round(time.Second), err)
			if err == nil {
				t.Error("the write whose answer was lost reported success")
			}
		case <-limit:
			t.Fatal("still waiting on a dropped connection after 75 s")
		}
	}
	var rows int
	if err := db.Raw("SELECT count(*) FROM " + table).Scan(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Errorf("%d rows, want the one write, once", rows)
	}
}

// A query the database has acknowledged leaves nothing to resend: only the
// probes notice, and a shorter tcp_user_timeout needs earlier ones.
func TestPGAShortUserTimeoutHoldsForAQuietConnection(t *testing.T) {
	dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if dsn == "" || os.Getenv("AGENTRQ_TEST_DROP_PACKETS") == "" {
		t.Skip("AGENTRQ_TEST_POSTGRES_DSN and AGENTRQ_TEST_DROP_PACKETS are not both set")
	}
	cfg, err := pgconn.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	f := forwardTo(t, net.JoinHostPort(cfg.Host, strconv.Itoa(int(cfg.Port))))
	db, err := openDB(dsn + " tcp_user_timeout=5000 host=127.0.0.1 port=" + strconv.Itoa(f.ln.Addr().(*net.TCPAddr).Port))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })

	answered := make(chan error, 1)
	go func() { answered <- db.Exec("SELECT pg_sleep(30)").Error }()
	time.Sleep(1500 * time.Millisecond)
	f.drop(t)

	start := time.Now()
	select {
	case err := <-answered:
		t.Logf("the query was given up after %s: %v", time.Since(start).Round(time.Second), err)
		if err == nil {
			t.Error("a query whose connection was dropped reported success")
		}
	case <-time.After(11 * time.Second):
		t.Error("still waiting 11 s after the drop, with a timeout of 5 s")
	}
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package dbconn

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync"
	"testing"
	"time"
)

// dialer is a driver whose connections do nothing, and whose dials wait while
// it is held.
type dialer struct {
	mu   sync.Mutex
	held chan struct{}
}

func (d *dialer) Connect(context.Context) (driver.Conn, error) {
	d.mu.Lock()
	held := d.held
	d.mu.Unlock()
	if held != nil {
		<-held
	}
	return idleConn{}, nil
}

func (d *dialer) Driver() driver.Driver { return nil }

// hold makes later dials wait until the returned function is called.
func (d *dialer) hold() func() {
	d.mu.Lock()
	defer d.mu.Unlock()
	held := make(chan struct{})
	d.held = held
	return func() { close(held) }
}

type idleConn struct{}

func (idleConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not used") }
func (idleConn) Begin() (driver.Tx, error)           { return nil, errors.New("not used") }
func (idleConn) Close() error                        { return nil }

func openPool(t *testing.T, d *dialer, size int) *sql.DB {
	t.Helper()
	db := sql.OpenDB(d)
	db.SetMaxOpenConns(size)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func take(t *testing.T, db *sql.DB) *sql.Conn {
	t.Helper()
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

// A pool closed while it still has a connection to open for a waiting request
// counts that connection as open for good, with nobody holding it.
func TestCloseAndWaitLeavesNoConnectionCountedWhenAFullPoolHasRequestsWaiting(t *testing.T) {
	// Which of two things database/sql does first is random: try often.
	for range 30 {
		d := &dialer{}
		db := openPool(t, d, 2)
		first, second := take(t, db), take(t, db)
		release := d.hold()
		var waiting sync.WaitGroup
		for range 2 {
			waiting.Go(func() {
				if conn, err := db.Conn(context.Background()); err == nil {
					_ = conn.Close()
				}
			})
		}
		for db.Stats().WaitCount < 2 {
			time.Sleep(time.Millisecond)
		}
		// Both broken, as a cancelled query leaves one: the pool queues a new
		// dial for each request waiting.
		for _, conn := range []*sql.Conn{first, second} {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
			_ = conn.Close()
		}
		time.AfterFunc(5*time.Millisecond, release)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		started := time.Now()
		CloseAndWait(ctx, db)
		cancel()
		waiting.Wait()
		if n := db.Stats().OpenConnections; n != 0 {
			t.Fatalf("%d connections still counted open after %s", n, time.Since(started).Round(time.Millisecond))
		}
	}
}

func TestCloseAndWaitLetsAQueryFinishBeforeItClosesThePool(t *testing.T) {
	db := openPool(t, &dialer{}, 2)
	conn := take(t, db)
	done := make(chan struct{})
	go func() {
		defer close(done)
		CloseAndWait(context.Background(), db)
	}()
	select {
	case <-done:
		t.Fatal("returned with a connection in use")
	case <-time.After(50 * time.Millisecond):
	}
	// Not closed under it: what holds a connection may need another to finish.
	take(t, db).Close()
	_ = conn.Close()
	<-done
	if n := db.Stats().OpenConnections; n != 0 {
		t.Errorf("%d connections open", n)
	}
	if _, err := db.Conn(context.Background()); err == nil {
		t.Error("the pool is still open")
	}
}

// A caller that gives no deadline, and a connection never returned.
func TestCloseAndWaitAlwaysEnds(t *testing.T) {
	old := closeLimit
	closeLimit = 50 * time.Millisecond
	t.Cleanup(func() { closeLimit = old })
	db := openPool(t, &dialer{}, 1)
	conn := take(t, db)
	defer conn.Close()
	CloseAndWait(context.Background(), db)
	if _, err := db.Conn(context.Background()); err == nil {
		t.Error("the pool is still open")
	}
}

func TestCloseAndWaitStopsAtTheDeadline(t *testing.T) {
	db := openPool(t, &dialer{}, 1)
	conn := take(t, db)
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	CloseAndWait(ctx, db)
	if ctx.Err() == nil {
		t.Error("returned early with a connection in use")
	}
}

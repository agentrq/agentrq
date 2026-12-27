// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package closedaccounts

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
)

const (
	alice = int64(10)
	bob   = int64(20)
)

// addOn is what the controller asks, and the mark in the database.
type addOn struct {
	mu      sync.Mutex
	ids     []int64
	err     error
	hang    time.Duration
	panics  bool
	reads   int
	mark    int64
	markErr error
	next    int64
	onSet   func() // runs before a mark is stored
}

func (a *addOn) set(f func(a *addOn)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f(a)
}

func (a *addOn) read() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.reads
}

func (a *addOn) list(context.Context) ([]int64, error) {
	a.mu.Lock()
	ids, err, hang, panics := a.ids, a.err, a.hang, a.panics
	a.reads++
	a.mu.Unlock()
	if panics {
		panic("broken add-on")
	}
	time.Sleep(hang) // as one that ignores ctx
	return ids, err
}

func (a *addOn) Read(context.Context) (int64, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.mark, a.markErr
}

func (a *addOn) Set(_ context.Context, mark int64) error {
	if a.onSet != nil {
		a.onSet()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.markErr != nil {
		return a.markErr
	}
	a.mark = mark
	return nil
}

// instance is one server's view of addOn.
func instance(a *addOn) *Accounts {
	return New(Params{List: a.list, Marks: a, NextMark: func() int64 {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.next++
		return a.next
	}})
}

// started is an instance running until the test ends, in a synctest bubble.
func started(t *testing.T, a *addOn) *Accounts {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	c := instance(a)
	c.Start(ctx)
	return c
}

// wait is time passing, with everything it set off done.
func wait(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestTheListSaysWhoIsClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := &addOn{ids: []int64{alice, rootaccount.ID}}
		c := started(t, a)
		// From the first request on, and root never.
		if !c.Closed(alice) || c.Closed(bob) || c.Closed(rootaccount.ID) {
			t.Errorf("closed: alice %v, bob %v, root %v", c.Closed(alice), c.Closed(bob), c.Closed(rootaccount.ID))
		}
		// Closing takes up to the read's time.
		a.set(func(a *addOn) { a.ids = []int64{bob} })
		wait(readEvery + markEvery)
		if c.Closed(alice) || !c.Closed(bob) {
			t.Errorf("read again: alice %v, bob %v", c.Closed(alice), c.Closed(bob))
		}
		if n := a.read(); n != 2 {
			t.Errorf("read %d times in %v", n, readEvery+markEvery)
		}
	})
}

func TestAChangeReachesEveryInstanceAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := &addOn{ids: []int64{alice}}
		here, there := started(t, a), started(t, a)
		a.set(func(a *addOn) { a.ids = nil })
		if err := here.Changed(context.Background()); err != nil {
			t.Fatal(err)
		}
		if here.Closed(alice) {
			t.Error("still closed on the instance that was asked")
		}
		wait(markEvery)
		if there.Closed(alice) {
			t.Errorf("still closed on another instance after %v", markEvery)
		}
	})
}

// A read that fails after the mark moved is tried again, soon.
func TestAChangeThatCouldNotBeReadIsTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := &addOn{ids: []int64{alice}}
		here, there := started(t, a), started(t, a)
		a.set(func(a *addOn) { a.ids, a.err = nil, errors.New("database down") })
		if err := here.Changed(context.Background()); err == nil {
			t.Error("a read that failed answered no error")
		}
		wait(markEvery)
		a.set(func(a *addOn) { a.err = nil })
		wait(markEvery)
		if there.Closed(alice) {
			t.Error("the change was forgotten after one failed read")
		}
	})
}

// A read that fails keeps the last list for a while, and closes nobody new;
// after that nobody is closed, until one succeeds.
func TestAListThatCannotBeReadHoldsForAWhileAndThenOpensEveryone(t *testing.T) {
	for name, fail := range map[string]func(*addOn){
		"an error": func(a *addOn) { a.ids, a.err = []int64{alice, bob}, errors.New("down") },
		"a hang":   func(a *addOn) { a.ids, a.hang = []int64{alice, bob}, keptFor+time.Minute },
		"a panic":  func(a *addOn) { a.ids, a.panics = []int64{alice, bob}, true },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := &addOn{ids: []int64{alice}}
				c := started(t, a)
				a.set(fail)
				wait(keptFor - time.Second)
				if !c.Closed(alice) || c.Closed(bob) {
					t.Errorf("within %v: alice %v, bob %v", keptFor, c.Closed(alice), c.Closed(bob))
				}
				wait(2 * time.Second)
				if c.Closed(alice) || c.Closed(bob) || closed(c.Watch(t.Context(), alice)) {
					t.Errorf("after %v someone is still closed", keptFor)
				}
				a.set(func(a *addOn) { a.ids, a.err, a.hang, a.panics = []int64{bob}, nil, 0, false })
				// A hung call has to return first.
				wait(2*time.Minute + retryEvery + markEvery)
				if !c.Closed(bob) || c.Closed(alice) {
					t.Error("the list was not read once it answered again")
				}
			})
		})
	}
}

func TestAListNeverReadClosesNobody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := &addOn{ids: []int64{alice}, hang: time.Hour}
		before := time.Now()
		c := started(t, a)
		// The start waits no longer than a read does.
		if waited := time.Since(before); waited > readWait {
			t.Errorf("the start waited %v", waited)
		}
		if c.Closed(alice) {
			t.Error("closed by a list never read")
		}
		// An add-on that does not answer is asked again only now and then,
		// however often the mark moves.
		asked := a.read()
		a.set(func(a *addOn) { a.mark++ })
		wait(retryEvery - readWait - markEvery)
		if n := a.read(); n != asked {
			t.Errorf("asked %d times more while it hangs", n-asked)
		}
		a.set(func(a *addOn) { a.hang = 0 })
		wait(2 * time.Hour) // the hung reads return
	})
}

// An add-on that does not return is not asked again until it does: calls that
// pile up would each hold what they hold, such as a database connection.
func TestTheAddOnIsAskedOneCallAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := &addOn{ids: []int64{alice}, hang: time.Hour}
		c := started(t, a)
		for range 3 {
			if err := c.Changed(context.Background()); !errors.Is(err, errSlow) {
				t.Fatalf("a change while a call is under way: %v", err)
			}
		}
		gone, cancel := context.WithCancel(context.Background())
		cancel()
		if err := c.Changed(gone); !errors.Is(err, context.Canceled) {
			t.Errorf("a change whose request ended: %v", err)
		}
		wait(keptFor)
		if n := a.read(); n != 1 {
			t.Errorf("asked %d times while the first call was under way", n)
		}
		a.set(func(a *addOn) { a.hang = 0 })
		wait(time.Hour) // it returns, and the list is read again
		if !c.Closed(alice) {
			t.Error("not read once the call returned")
		}
	})
}

// A list holds from when it was asked for, so an answer that took longer than
// it would be kept for closes nobody.
func TestAnAnswerHoldsFromWhenItWasAskedFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := &addOn{ids: []int64{alice}, hang: 20 * time.Minute}
		c := instance(a)
		watched := c.Watch(t.Context(), alice)
		if err := c.Changed(context.Background()); !errors.Is(err, errSlow) {
			t.Fatalf("a hung read: %v", err)
		}
		wait(20 * time.Minute)
		if c.Closed(alice) || closed(watched) {
			t.Error("closed by an answer 20 minutes old")
		}

		a.set(func(a *addOn) { a.hang = time.Minute })
		if err := c.Changed(context.Background()); !errors.Is(err, errSlow) {
			t.Fatalf("a slow read: %v", err)
		}
		wait(time.Minute)
		if !c.Closed(alice) || !closed(watched) {
			t.Error("a late answer that still holds was dropped")
		}
		wait(keptFor - time.Minute)
		if c.Closed(alice) {
			t.Error("held for longer than from when it was asked for")
		}
	})
}

// A mark that cannot be read or written stops neither reading the list.
func TestAMarkThatFailsLeavesTheListReadInItsTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := &addOn{ids: []int64{alice}, markErr: errors.New("down")}
		c := started(t, a)
		if !c.Closed(alice) {
			t.Error("not read at the start")
		}
		a.set(func(a *addOn) { a.ids = nil })
		wait(readEvery + markEvery)
		if c.Closed(alice) {
			t.Error("not read in its time")
		}
		a.set(func(a *addOn) { a.ids = []int64{bob} })
		if err := c.Changed(context.Background()); err == nil {
			t.Error("a mark that could not be written answered no error")
		}
		if !c.Closed(bob) {
			t.Error("this instance did not read all the same")
		}
	})
}

func TestAnOpenConnectionIsToldWhenItsAccountCloses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := &addOn{}
		c := started(t, a)
		ctx, cancel := context.WithCancel(context.Background())
		mine, others := c.Watch(ctx, alice), c.Watch(ctx, bob)
		gone, forget := context.WithCancel(context.Background())
		left := c.Watch(gone, alice)
		forget()
		synctest.Wait()

		a.set(func(a *addOn) { a.ids = []int64{alice, rootaccount.ID} })
		if err := c.Changed(context.Background()); err != nil {
			t.Fatal(err)
		}
		if !closed(mine) || closed(others) || closed(left) {
			t.Errorf("told: alice %v, bob %v, a connection that ended %v", closed(mine), closed(others), closed(left))
		}
		if !closed(c.Watch(ctx, alice)) {
			t.Error("a connection opened on a closed account is told at once")
		}
		if c.Watch(ctx, rootaccount.ID) != nil {
			t.Error("root's connections are watched")
		}
		cancel()
		synctest.Wait()
		c.mu.Lock()
		defer c.mu.Unlock()
		if len(c.watchers) != 0 {
			t.Errorf("watchers left behind: %v", c.watchers)
		}
	})
}

func TestNoAccountsCloseNobody(t *testing.T) {
	var c *Accounts
	c.Start(context.Background())
	if c.Closed(alice) || c.Watch(context.Background(), alice) != nil {
		t.Error("a server with no such add-on closed someone")
	}
	if err := c.Changed(context.Background()); err != nil {
		t.Error(err)
	}
}

// A list that keeps failing is asked for no more often than each retry, though
// the mark was never taken in, after a few quick tries of a newer one.
func TestAFailingListIsNotAskedAtEveryMark(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := &addOn{err: errors.New("down"), mark: 7}
		started(t, a)
		wait(5 * markEvery)
		if got := a.read(); got != quickTries {
			t.Errorf("read %d times before a retry was due", got)
		}
		wait(retryEvery)
		if got := a.read(); got != quickTries+1 {
			t.Errorf("read %d times after the retry was due", got)
		}
		a.set(func(a *addOn) { a.mark = 8 })
		wait(markEvery)
		if got := a.read(); got != quickTries+2 {
			t.Errorf("read %d times after a newer mark", got)
		}
	})
}

// A stop waits for a list still being read, which may use what stops next.
func TestAStopWaitsForAListUnderWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		returned := false
		a := New(Params{Marks: &addOn{}, NextMark: func() int64 { return 1 }, List: func(ctx context.Context) ([]int64, error) {
			<-ctx.Done()
			// What it does after it is told to stop.
			time.Sleep(time.Second)
			returned = true
			return nil, ctx.Err()
		}})
		ctx, cancel := context.WithCancel(context.Background())
		var done <-chan struct{}
		go func() { done = a.Start(ctx) }()
		synctest.Wait()
		cancel()
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if done == nil || closed(done) {
			t.Fatal("stopped with the list still being read")
		}
		<-done
		if !returned {
			t.Error("done before the list returned")
		}
	})
	var none *Accounts
	if !closed(none.Start(context.Background())) {
		t.Error("nothing to wait for")
	}
}

// A change still storing its mark as the server stops asks for no list after
// the stop was answered for.
func TestNoListIsAskedForAfterAStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		add := &addOn{onSet: func() { <-release }}
		a := instance(add)
		ctx, cancel := context.WithCancel(context.Background())
		done := a.Start(ctx)
		asked := add.read()
		changed := make(chan error, 1)
		go func() { changed <- a.Changed(context.Background()) }()
		synctest.Wait()
		cancel()
		<-done
		close(release)
		if err := <-changed; err == nil {
			t.Error("the change was not told that the list was not read")
		}
		synctest.Wait()
		if got := add.read(); got != asked {
			t.Errorf("the list was asked for %d times after the stop", got-asked)
		}
	})
}

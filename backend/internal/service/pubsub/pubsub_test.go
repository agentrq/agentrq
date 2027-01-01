// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package pubsub

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	entityerr "github.com/agentrq/agentrq/backend/internal/data/entity/err"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeConfig hands Populate the pubsub section, or fails it.
type fakeConfig struct {
	timeout time.Duration
	err     error
}

func (f fakeConfig) Populate(key string, cfg any) error {
	if f.err != nil {
		return f.err
	}
	if key != _cfgKey {
		return errors.New("unexpected config key " + key)
	}
	cfg.(*pubsubConfig).MaxDurationForSubscriberToReceive = f.timeout
	return nil
}
func (fakeConfig) Env() string          { return "test" }
func (fakeConfig) App() string          { return "agentrq" }
func (fakeConfig) AppShortName() string { return "arq" }
func (fakeConfig) Version() string      { return "0.0.0" }
func (fakeConfig) Keys() []string       { return nil }

// counterIDs hands out 1000, 1001, ...
type counterIDs struct{ n atomic.Int64 }

func (c *counterIDs) NextID() int64 { return 1000 + c.n.Add(1) - 1 }

func newService(t *testing.T, timeout time.Duration) *service {
	t.Helper()
	s, err := New(Params{Config: fakeConfig{timeout: timeout}, IDGen: &counterIDs{}})
	require.NoError(t, err)
	return s.(*service)
}

// waitPublishersDone waits until no publish fan-out goroutine is left, which is
// the only way to know a send was given up rather than still pending.
func waitPublishersDone(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		// Not "publish.func": a goroutine yet to run its first line is
		// "publish.gowrap", and named only by what created it.
		if !strings.Contains(string(buf[:n]), "pubsub.(*service).publish") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("publish goroutines still running after 5s:\n%s", buf[:n])
		}
		runtime.Gosched()
	}
}

func errCode(t *testing.T, err error) int {
	t.Helper()
	var e entityerr.Error
	require.True(t, errors.As(err, &e), "want an entity error, got %T: %v", err, err)
	return int(e.Code)
}

func TestNew(t *testing.T) {
	t.Run("a config that cannot be read is an error", func(t *testing.T) {
		s, err := New(Params{Config: fakeConfig{err: errors.New("no pubsub section")}, IDGen: &counterIDs{}})
		assert.Error(t, err)
		assert.Nil(t, s)
	})

	t.Run("keeps the subscriber timeout from config", func(t *testing.T) {
		s := newService(t, 7*time.Second)
		assert.Equal(t, 7*time.Second, s.cfg.MaxDurationForSubscriberToReceive)
	})
}

func TestCreate(t *testing.T) {
	ctx := context.Background()
	s := newService(t, time.Second)

	t.Run("a fixed id is created once and then reused", func(t *testing.T) {
		res, err := s.Create(ctx, CreatePubSubRequest{ID: 3})
		require.NoError(t, err)
		assert.Equal(t, int64(3), res.ID)

		sub, err := s.Subscribe(ctx, SubscribeRequest{PubSubID: 3})
		require.NoError(t, err)

		// Creating it again must not replace the topic and drop its subscribers.
		res, err = s.Create(ctx, CreatePubSubRequest{ID: 3})
		require.NoError(t, err)
		assert.Equal(t, int64(3), res.ID)
		ps, _ := s.pubsubs.Load(int64(3))
		assert.Len(t, ps.(*pubsub).subscribers, 1)
		assert.Equal(t, sub.ID, ps.(*pubsub).subscribers[0].id)
	})

	t.Run("no id takes one from the generator", func(t *testing.T) {
		res, err := s.Create(ctx, CreatePubSubRequest{})
		require.NoError(t, err)
		assert.GreaterOrEqual(t, res.ID, int64(1000))
		_, ok := s.pubsubs.Load(res.ID)
		assert.True(t, ok, "the generated topic should be stored")
	})
}

func TestDelete(t *testing.T) {
	ctx := context.Background()
	s := newService(t, time.Second)

	t.Run("an unknown topic is a no-op", func(t *testing.T) {
		assert.NoError(t, s.Delete(ctx, DeletePubSubRequest{ID: 404}))
	})

	t.Run("a malformed topic is a 500", func(t *testing.T) {
		s.pubsubs.Store(int64(9), "not a pubsub")
		err := s.Delete(ctx, DeletePubSubRequest{ID: 9})
		assert.Equal(t, 500, errCode(t, err))
	})

	t.Run("closes every subscriber and forgets the topic", func(t *testing.T) {
		_, err := s.Create(ctx, CreatePubSubRequest{ID: 1})
		require.NoError(t, err)
		a, err := s.Subscribe(ctx, SubscribeRequest{PubSubID: 1})
		require.NoError(t, err)
		b, err := s.Subscribe(ctx, SubscribeRequest{PubSubID: 1})
		require.NoError(t, err)

		require.NoError(t, s.Delete(ctx, DeletePubSubRequest{ID: 1}))

		for _, ch := range []chan any{a.Events, b.Events} {
			select {
			case _, ok := <-ch:
				assert.False(t, ok, "a deleted topic's subscriber channel should be closed")
			case <-time.After(5 * time.Second):
				t.Fatal("subscriber channel was not closed")
			}
		}
		_, ok := s.pubsubs.Load(int64(1))
		assert.False(t, ok)
	})
}

func TestSubscribe(t *testing.T) {
	ctx := context.Background()
	s := newService(t, time.Second)

	t.Run("an unknown topic is a 404", func(t *testing.T) {
		_, err := s.Subscribe(ctx, SubscribeRequest{PubSubID: 404})
		assert.Equal(t, 404, errCode(t, err))
	})

	t.Run("a malformed topic is a 500", func(t *testing.T) {
		s.pubsubs.Store(int64(9), "not a pubsub")
		_, err := s.Subscribe(ctx, SubscribeRequest{PubSubID: 9})
		assert.Equal(t, 500, errCode(t, err))

		s.pubsubs.Store(int64(10), (*pubsub)(nil))
		_, err = s.Subscribe(ctx, SubscribeRequest{PubSubID: 10})
		assert.Equal(t, 500, errCode(t, err))
	})
}

func TestUnsubscribe(t *testing.T) {
	ctx := context.Background()
	s := newService(t, time.Second)

	t.Run("an unknown topic is a 404", func(t *testing.T) {
		err := s.Unsubscribe(ctx, UnsubscribeRequest{PubSubID: 404, ID: 1})
		assert.Equal(t, 404, errCode(t, err))
	})

	t.Run("a malformed topic is a 500", func(t *testing.T) {
		s.pubsubs.Store(int64(9), "not a pubsub")
		err := s.Unsubscribe(ctx, UnsubscribeRequest{PubSubID: 9, ID: 1})
		assert.Equal(t, 500, errCode(t, err))

		s.pubsubs.Store(int64(10), (*pubsub)(nil))
		err = s.Unsubscribe(ctx, UnsubscribeRequest{PubSubID: 10, ID: 1})
		assert.Equal(t, 500, errCode(t, err))
	})

	t.Run("removes only the named subscriber and closes its channel", func(t *testing.T) {
		_, err := s.Create(ctx, CreatePubSubRequest{ID: 1})
		require.NoError(t, err)
		a, err := s.Subscribe(ctx, SubscribeRequest{PubSubID: 1})
		require.NoError(t, err)
		b, err := s.Subscribe(ctx, SubscribeRequest{PubSubID: 1})
		require.NoError(t, err)
		c, err := s.Subscribe(ctx, SubscribeRequest{PubSubID: 1})
		require.NoError(t, err)

		// An id nobody holds changes nothing.
		require.NoError(t, s.Unsubscribe(ctx, UnsubscribeRequest{PubSubID: 1, ID: -1}))
		ps, _ := s.pubsubs.Load(int64(1))
		assert.Len(t, ps.(*pubsub).subscribers, 3)

		require.NoError(t, s.Unsubscribe(ctx, UnsubscribeRequest{PubSubID: 1, ID: a.ID}))
		select {
		case _, ok := <-a.Events:
			assert.False(t, ok, "the unsubscribed channel should be closed")
		case <-time.After(5 * time.Second):
			t.Fatal("unsubscribed channel was not closed")
		}

		var left []int64
		for _, sub := range ps.(*pubsub).subscribers {
			left = append(left, sub.id)
		}
		assert.ElementsMatch(t, []int64{b.ID, c.ID}, left)
	})
}

func TestPublish(t *testing.T) {
	ctx := context.Background()

	t.Run("an unknown topic is a 404", func(t *testing.T) {
		s := newService(t, time.Second)
		res, err := s.Publish(ctx, PublishRequest{PubSubID: 404, Event: "x"})
		assert.Nil(t, res)
		assert.Equal(t, 404, errCode(t, err))
	})

	t.Run("a malformed topic is a 500", func(t *testing.T) {
		s := newService(t, time.Second)
		s.pubsubs.Store(int64(9), "not a pubsub")
		res, err := s.Publish(ctx, PublishRequest{PubSubID: 9, Event: "x"})
		assert.Nil(t, res)
		assert.Equal(t, 500, errCode(t, err))
	})

	t.Run("every subscriber receives the event", func(t *testing.T) {
		s := newService(t, 5*time.Second)
		_, err := s.Create(ctx, CreatePubSubRequest{ID: 1})
		require.NoError(t, err)
		a, err := s.Subscribe(ctx, SubscribeRequest{PubSubID: 1})
		require.NoError(t, err)
		b, err := s.Subscribe(ctx, SubscribeRequest{PubSubID: 1})
		require.NoError(t, err)

		// With no id to be had, as under a lapsed node lease.
		s.idgen = nil
		res, err := s.Publish(ctx, PublishRequest{PubSubID: 1, Event: "hello"})
		require.NoError(t, err)
		assert.NotNil(t, res)

		var wg sync.WaitGroup
		for _, ch := range []chan any{a.Events, b.Events} {
			wg.Add(1)
			go func(ch chan any) {
				defer wg.Done()
				select {
				case got := <-ch:
					assert.Equal(t, "hello", got)
				case <-time.After(5 * time.Second):
					t.Error("subscriber did not receive the event")
				}
			}(ch)
		}
		wg.Wait()
		waitPublishersDone(t)
	})

	t.Run("a subscriber that never reads is given up after the timeout", func(t *testing.T) {
		s := newService(t, time.Millisecond)
		_, err := s.Create(ctx, CreatePubSubRequest{ID: 1})
		require.NoError(t, err)
		slow, err := s.Subscribe(ctx, SubscribeRequest{PubSubID: 1})
		require.NoError(t, err)

		_, err = s.Publish(ctx, PublishRequest{PubSubID: 1, Event: "dropped"})
		require.NoError(t, err)
		waitPublishersDone(t)

		select {
		case got := <-slow.Events:
			t.Fatalf("the event should have been dropped, got %v", got)
		default:
		}
	})

	t.Run("a subscriber that goes while it is sent to is waited for", func(t *testing.T) {
		for name, leave := range map[string]func(s *service, id int64) error{
			"unsubscribing": func(s *service, id int64) error {
				return s.Unsubscribe(ctx, UnsubscribeRequest{PubSubID: 1, ID: id})
			},
			"deleting the topic": func(s *service, _ int64) error { return s.Delete(ctx, DeletePubSubRequest{ID: 1}) },
		} {
			t.Run(name, func(t *testing.T) {
				s := newService(t, time.Minute)
				_, err := s.Create(ctx, CreatePubSubRequest{ID: 1})
				require.NoError(t, err)
				gone, err := s.Subscribe(ctx, SubscribeRequest{PubSubID: 1})
				require.NoError(t, err)
				for range 20 {
					_, err = s.Publish(ctx, PublishRequest{PubSubID: 1, Event: "x"})
					require.NoError(t, err)
				}

				require.NoError(t, leave(s, gone.ID))
				_, open := <-gone.Events
				assert.False(t, open, "the channel should be closed, with no send left")
				waitPublishersDone(t)
			})
		}
	})
}

func TestPublishWithTimeout(t *testing.T) {
	t.Run("delivers when the subscriber reads", func(t *testing.T) {
		ch := make(chan any, 1)
		require.NoError(t, publishWithTimeout(context.Background(), context.Background(), ch, 1))
		assert.Equal(t, 1, <-ch)
	})

	t.Run("gives up when the publisher's deadline passes", func(t *testing.T) {
		opCtx, cancel := context.WithCancel(context.Background())
		cancel()
		err := publishWithTimeout(opCtx, context.Background(), make(chan any), 1)
		assert.ErrorIs(t, err, context.Canceled)
		assert.NotContains(t, err.Error(), "subscriber canceled")
	})

	t.Run("gives up when the subscriber goes away", func(t *testing.T) {
		subCtx, cancel := context.WithCancel(context.Background())
		cancel()
		err := publishWithTimeout(context.Background(), subCtx, make(chan any), 1)
		assert.ErrorIs(t, err, context.Canceled)
		assert.Contains(t, err.Error(), "subscriber canceled")
	})
}

// Close hands over what is under way, and returns only once each subscriber
// has said it is done with it.
func TestCloseWaitsForTheSubscribers(t *testing.T) {
	s := newService(t, time.Minute)
	ctx := context.Background()
	_, err := s.Create(ctx, CreatePubSubRequest{ID: 1})
	require.NoError(t, err)
	sub, err := s.Subscribe(ctx, SubscribeRequest{PubSubID: 1})
	require.NoError(t, err)
	_, err = s.Publish(ctx, PublishRequest{PubSubID: 1, Event: "one"})
	require.NoError(t, err)

	closed := make(chan error, 1)
	go func() { closed <- s.Close(ctx) }()
	stillOpen := func(why string) {
		t.Helper()
		select {
		case err := <-closed:
			t.Fatalf("Close returned %v %s", err, why)
		case <-time.After(50 * time.Millisecond):
		}
	}
	stillOpen("with an event nobody has taken")
	assert.Equal(t, "one", <-sub.Events)
	_, more := <-sub.Events
	assert.False(t, more, "the channel stays open")
	stillOpen("before the subscriber was done")
	sub.Done()
	sub.Done()
	require.NoError(t, <-closed)

	res, err := s.Publish(ctx, PublishRequest{PubSubID: 1, Event: "late"})
	require.NoError(t, err)
	assert.NotNil(t, res)
	waitPublishersDone(t)
}

// What a subscriber publishes while it handles an event reaches the others,
// whenever the close came: it is ended before them.
func TestCloseHearsWhatASubscriberPublishesWhileHandling(t *testing.T) {
	s := newService(t, time.Minute)
	ctx := context.Background()
	_, err := s.Create(ctx, CreatePubSubRequest{ID: 1})
	require.NoError(t, err)
	hearer, err := s.Subscribe(ctx, SubscribeRequest{PubSubID: 1})
	require.NoError(t, err)
	teller, err := s.Subscribe(ctx, SubscribeRequest{PubSubID: 1, Tells: 2})
	require.NoError(t, err)
	relay, err := s.Subscribe(ctx, SubscribeRequest{PubSubID: 1, Tells: 1})
	require.NoError(t, err)

	// Each publishes a while after it got an event, so after Close began.
	tell := func(sub *SubscribeResponse, on, what string) {
		defer sub.Done()
		for e := range sub.Events {
			if e != on {
				continue
			}
			time.Sleep(20 * time.Millisecond)
			_, err := s.Publish(ctx, PublishRequest{PubSubID: 1, Event: what})
			assert.NoError(t, err)
		}
	}
	go tell(teller, "one", "two")
	go tell(relay, "two", "three")
	var heard []any
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer hearer.Done()
		for e := range hearer.Events {
			heard = append(heard, e)
		}
	}()

	_, err = s.Publish(ctx, PublishRequest{PubSubID: 1, Event: "one"})
	require.NoError(t, err)
	require.NoError(t, s.Close(ctx))
	<-done
	assert.ElementsMatch(t, []any{"one", "two", "three"}, heard)
	waitPublishersDone(t)
}

func TestCloseGivesUpWithItsContext(t *testing.T) {
	for name, take := range map[string]bool{"an event nobody takes": false, "a subscriber never done": true} {
		t.Run(name, func(t *testing.T) {
			s := newService(t, time.Minute)
			_, err := s.Create(context.Background(), CreatePubSubRequest{ID: 1})
			require.NoError(t, err)
			sub, err := s.Subscribe(context.Background(), SubscribeRequest{PubSubID: 1})
			require.NoError(t, err)
			_, err = s.Publish(context.Background(), PublishRequest{PubSubID: 1, Event: "one"})
			require.NoError(t, err)
			if take {
				<-sub.Events
			}

			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			assert.ErrorIs(t, s.Close(ctx), context.DeadlineExceeded)
			_, more := <-sub.Events
			assert.False(t, more, "the channel stays open")
			waitPublishersDone(t)
		})
	}
}

func TestDoneWithoutAServiceDoesNothing(t *testing.T) {
	(&SubscribeResponse{}).Done()
}

type idFunc func() int64

func (f idFunc) NextID() int64 { return f() }

// A closed service takes no subscription, one that began before the close
// included: nothing would ever end it.
func TestNoSubscriptionOnceClosed(t *testing.T) {
	s := newService(t, time.Minute)
	ctx := context.Background()
	_, err := s.Create(ctx, CreatePubSubRequest{ID: 1})
	require.NoError(t, err)

	s.idgen = idFunc(func() int64 {
		assert.NoError(t, s.Close(ctx))
		return 5
	})
	for _, when := range []string{"closed meanwhile", "closed before"} {
		sub, err := s.Subscribe(ctx, SubscribeRequest{PubSubID: 1})
		assert.ErrorContains(t, err, "pubsub is closed", when)
		assert.Nil(t, sub, when)
	}
}

// A subscriber busy for longer than a delivery may take still gets what came
// meanwhile, up to its buffer.
func TestABufferedSubscriberMissesNothingWhileBusy(t *testing.T) {
	s := newService(t, 10*time.Millisecond)
	ctx := context.Background()
	_, err := s.Create(ctx, CreatePubSubRequest{ID: 1})
	require.NoError(t, err)
	sub, err := s.Subscribe(ctx, SubscribeRequest{PubSubID: 1, Buffer: 2})
	require.NoError(t, err)
	for range 2 {
		_, err = s.Publish(ctx, PublishRequest{PubSubID: 1, Event: "one"})
		require.NoError(t, err)
	}
	waitPublishersDone(t)
	time.Sleep(50 * time.Millisecond)
	for range 2 {
		select {
		case ev := <-sub.Events:
			assert.Equal(t, "one", ev)
		default:
			t.Fatal("an event was dropped")
		}
	}
}

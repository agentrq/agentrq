// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package pubsub

import (
	"cmp"
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/entity/err"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	zlog "github.com/rs/zerolog/log"
)

type (
	Service interface {
		Create(ctx context.Context, req CreatePubSubRequest) (*CreatePubSubResponse, error)
		Delete(ctx context.Context, req DeletePubSubRequest) error
		Publish(ctx context.Context, req PublishRequest) (*PublishResponse, error)
		Subscribe(ctx context.Context, req SubscribeRequest) (*SubscribeResponse, error)
		Unsubscribe(ctx context.Context, req UnsubscribeRequest) error
		// Close hands the events under way to their subscribers, ends every
		// subscription and waits until each has handled what it got, within
		// ctx. What is published after it goes to nobody, and Subscribe fails.
		Close(ctx context.Context) error
	}

	service struct {
		cfg     pubsubConfig
		idgen   idgen.Service
		pubsubs sync.Map

		mu     sync.Mutex
		closed bool
		// delivering are the publishes not yet handed to every subscriber,
		// and quiet is closed when there is none, while Close waits for that.
		delivering int
		quiet      chan struct{}
	}

	Params struct {
		Config config.Service
		IDGen  idgen.Service
	}

	pubsub struct {
		id          int64
		subscribers []subscriber
		mutex       sync.RWMutex
	}

	subscriber struct {
		id      int64
		channel chan any
		ctx     context.Context
		cancel  context.CancelFunc
		// sending are the sends to channel under way. One is added under the
		// pubsub's lock, while the subscriber is in it.
		sending *sync.WaitGroup
		// done is closed once the reader has handled its last event.
		done  chan struct{}
		tells int
	}

	pubsubConfig struct {
		MaxDurationForSubscriberToReceive time.Duration `yaml:"maxDurationForSubscriberToReceive"`
	}
)

const (
	_cfgKey = "pubsub"

	_logPrefix = "[pubsub] "
)

func New(p Params) (Service, error) {
	var cfg pubsubConfig
	err := p.Config.Populate(_cfgKey, &cfg)
	if err != nil {
		return nil, err
	}

	c := &service{
		cfg:     cfg,
		idgen:   p.IDGen,
		pubsubs: sync.Map{},
	}
	return c, nil
}

func (c *service) Create(ctx context.Context, req CreatePubSubRequest) (*CreatePubSubResponse, error) {
	id := req.ID
	if id > 0 {
		_, ok := c.pubsubs.Load(id)
		if ok {
			return &CreatePubSubResponse{
				ID: id,
			}, nil
		}
	} else {
		id = c.idgen.NextID()
	}

	c.pubsubs.Store(id, &pubsub{
		id:          id,
		subscribers: make([]subscriber, 0, 1),
		mutex:       sync.RWMutex{},
	})

	return &CreatePubSubResponse{
		ID: id,
	}, nil
}

func (c *service) Delete(ctx context.Context, req DeletePubSubRequest) error {
	t, ok := c.pubsubs.Load(req.ID)
	if !ok {
		return nil
	}
	pubsub, ok := t.(*pubsub)
	if !ok {
		return err.Error{
			Code:    500,
			Message: "malformed pubsub type",
			Data: map[string]any{
				"id": req.ID,
			},
		}
	}

	pubsub.mutex.Lock()
	for _, s := range pubsub.subscribers {
		s.end()
	}
	pubsub.subscribers = nil
	c.pubsubs.Delete(req.ID)
	pubsub.mutex.Unlock()
	return nil
}

func (c *service) Publish(ctx context.Context, req PublishRequest) (*PublishResponse, error) {
	_, err := c.publish(req.PubSubID, req.Event)
	if err != nil {
		return nil, err
	}

	return &PublishResponse{}, nil
}

func (c *service) Subscribe(ctx context.Context, req SubscribeRequest) (*SubscribeResponse, error) {
	t, ok := c.pubsubs.Load(req.PubSubID)
	if !ok {
		return nil, err.Error{
			Code:    404,
			Message: "pubsub not found",
			Data: map[string]any{
				"id": req.PubSubID,
			},
		}
	}

	pubsub, ok := t.(*pubsub)
	if !ok || pubsub == nil {
		return nil, err.Error{
			Code:    500,
			Message: "malformed pubsub",
			Data: map[string]any{
				"id": req.PubSubID,
			},
		}
	}

	id := c.idgen.NextID()

	freshCtx, freshCancel := context.WithCancel(context.Background())
	subscriber := subscriber{
		channel: make(chan any, req.Buffer),
		id:      id,
		ctx:     freshCtx,
		cancel:  freshCancel,
		sending: &sync.WaitGroup{},
		done:    make(chan struct{}),
		tells:   req.Tells,
	}

	// Under the lock: added before Close ends the subscriptions it is one of
	// them, and later it is refused.
	pubsub.mutex.Lock()
	defer pubsub.mutex.Unlock()
	if c.isClosed() {
		freshCancel()
		return nil, err.Error{Code: 503, Message: "pubsub is closed", Data: map[string]any{"id": req.PubSubID}}
	}
	pubsub.subscribers = append(pubsub.subscribers, subscriber)

	return &SubscribeResponse{
		ID:     subscriber.id,
		Events: subscriber.channel,
		done:   sync.OnceFunc(func() { close(subscriber.done) }),
	}, nil
}

func (c *service) Unsubscribe(ctx context.Context, req UnsubscribeRequest) error {
	t, ok := c.pubsubs.Load(req.PubSubID)
	if !ok {
		return err.Error{
			Code:    404,
			Message: "pubsub not found",
			Data: map[string]any{
				"id": req.PubSubID,
			},
		}
	}

	pubsub, ok := t.(*pubsub)
	if !ok || pubsub == nil {
		return err.Error{
			Code:    500,
			Message: "malformed pubsub",
			Data: map[string]any{
				"id": req.PubSubID,
			},
		}
	}

	pubsub.mutex.Lock()
	for i := 0; i < len(pubsub.subscribers); i++ {
		if pubsub.subscribers[i].id == req.ID {
			defer pubsub.subscribers[i].end()

			pubsub.subscribers[i], pubsub.subscribers[len(pubsub.subscribers)-1] = pubsub.subscribers[len(pubsub.subscribers)-1], pubsub.subscribers[i]
			pubsub.subscribers = pubsub.subscribers[0 : len(pubsub.subscribers)-1]
			break
		}
	}
	pubsub.mutex.Unlock()
	return nil
}

func (c *service) publish(id int64, e any) (int, error) {
	t, ok := c.pubsubs.Load(id)
	if !ok {
		return 0, err.Error{
			Code:    404,
			Message: "pubsub not found",
			Data: map[string]any{
				"id": id,
			},
		}
	}

	pubsub, ok := t.(*pubsub)
	if !ok {
		return 0, err.Error{
			Code:    500,
			Message: "malformed pubsub, please create another pubsub",
			Data: map[string]any{
				"id": id,
			},
		}
	}

	if !c.delivery() {
		return 0, nil
	}
	pubsub.mutex.RLock()
	subscribers := make([]subscriber, len(pubsub.subscribers))
	copy(subscribers, pubsub.subscribers)
	for _, s := range subscribers {
		s.sending.Add(1)
	}
	pubsub.mutex.RUnlock()

	go func(e any, subscribers []subscriber) {
		defer c.delivered()
		timeoutDuration := c.cfg.MaxDurationForSubscriberToReceive
		opCtx, cancel := context.WithTimeout(context.Background(), timeoutDuration)
		defer cancel()
		wg := sync.WaitGroup{}
		for _, s := range subscribers {
			wg.Add(1)
			go func(s subscriber) {
				defer wg.Done()
				defer s.sending.Done()

				err := publishWithTimeout(opCtx, s.ctx, s.channel, e)
				if err != nil {
					zlog.Error().Err(err).Dur("timeout", timeoutDuration).
						Msg(_logPrefix + "failed to send message to subscriber within the given timeout duration")
				}
			}(s)
		}
		wg.Wait()
	}(e, subscribers)

	return len(subscribers), nil
}

func (c *service) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// delivery counts a publish in, and is false once the service is closed.
func (c *service) delivery() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return false
	}
	c.delivering++
	return true
}

func (c *service) delivered() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.delivering--; c.delivering == 0 && c.quiet != nil {
		close(c.quiet)
		c.quiet = nil
	}
}

func (c *service) Close(ctx context.Context) error {
	highest := 0
	c.each(func(p *pubsub) {
		for _, sub := range p.subscribers {
			highest = max(highest, sub.tells)
		}
	})
	var err error
	// Those that publish while they handle go first, while the subscribers
	// that hear them are still there.
	for tells := highest; tells >= 0; tells-- {
		err = cmp.Or(err, c.waitForDeliveries(ctx, tells == 0))
		err = cmp.Or(err, waitDone(ctx, c.end(tells)))
	}
	return err
}

// each runs f on every pubsub, under its lock.
func (c *service) each(f func(*pubsub)) {
	c.pubsubs.Range(func(_, v any) bool {
		p := v.(*pubsub)
		p.mutex.Lock()
		defer p.mutex.Unlock()
		f(p)
		return true
	})
}

// end ends the subscriptions that tell this much or more, and answers them.
func (c *service) end(tells int) []subscriber {
	var ended []subscriber
	c.each(func(p *pubsub) {
		var kept []subscriber
		for _, s := range p.subscribers {
			if s.tells < tells {
				kept = append(kept, s)
				continue
			}
			s.end()
			ended = append(ended, s)
		}
		p.subscribers = kept
	})
	return ended
}

// waitDone waits until each subscriber has handled what it got.
func waitDone(ctx context.Context, ended []subscriber) error {
	for _, s := range ended {
		select {
		case <-s.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// waitForDeliveries waits until no publish is under way, those a subscriber
// makes while handling one included; last closes the service to more.
func (c *service) waitForDeliveries(ctx context.Context, last bool) error {
	for {
		c.mu.Lock()
		if c.delivering == 0 || ctx.Err() != nil {
			c.closed = c.closed || last
			c.mu.Unlock()
			return ctx.Err()
		}
		if c.quiet == nil {
			c.quiet = make(chan struct{})
		}
		quiet := c.quiet
		c.mu.Unlock()
		select {
		case <-quiet:
		case <-ctx.Done():
		}
	}
}

// utility functions

// end ends a subscriber no longer in its pubsub: a send still waiting for it
// gives up, and only then is its channel closed.
func (s subscriber) end() {
	s.cancel()
	s.sending.Wait()
	close(s.channel)
}

func publishWithTimeout(
	opCtx context.Context, // For operation timeout
	subCtx context.Context, // For subscriber lifetime
	ch chan any,
	e any,
) error {

	select {
	case ch <- e:
		return nil // Success
	case <-opCtx.Done():
		// Timed out from the publisher's side
		return opCtx.Err() // e.g., "context deadline exceeded"
	case <-subCtx.Done():
		// The subscriber went away and canceled its context
		return fmt.Errorf("subscriber canceled: %w", subCtx.Err())
	}
}

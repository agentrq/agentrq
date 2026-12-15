// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package pglisten owns a Postgres LISTEN connection of its own: it
// connects, runs a set-up statement that listens, hands each notification's
// payload on, notices a connection that went silent, and reconnects with a
// backoff until its context ends. A notification sent while it reconnects is
// never seen: at most once, never twice.
package pglisten

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	zlog "github.com/rs/zerolog/log"
)

// Service listens until its context ends.
type Service interface {
	// Run keeps a connection listening, and returns when ctx ends.
	Run(ctx context.Context)
}

// Params sets a listener up.
type Params struct {
	// DSN names the database; AppName is the connection's
	// application_name, so an operator can tell it in pg_stat_activity.
	DSN, AppName string
	// Setup runs once a connection is up, in one simple-protocol round
	// trip: it must LISTEN.
	Setup string
	// CallTimeout bounds the connect, the set-up, a ping and the close: a
	// server that accepts and never answers must not hold the listener for
	// good.
	CallTimeout time.Duration
	// A lost connection is retried after RetryBase, doubling to at most
	// RetryMax while it keeps failing.
	RetryBase, RetryMax time.Duration
	// IdleCheck is how long to wait for a notification before pinging the
	// connection: one a failover or a partition left dead may send no error
	// for minutes.
	IdleCheck time.Duration
	// OnPayload receives each notification's payload, on the listener's
	// goroutine, in the order they were committed.
	OnPayload func(payload string)
	// OnConnect is told whether each connection and set-up succeeded.
	OnConnect func(ok bool)
	// OnListening is told when the listener starts and stops listening.
	OnListening func(on bool)
}

type service struct {
	p Params
}

// New returns p's listener; nothing runs before Run.
func New(p Params) Service {
	return &service{p: p}
}

func (s *service) Run(ctx context.Context) {
	wait := s.p.RetryBase
	for {
		listened := s.session(ctx)
		s.p.OnListening(false)
		if ctx.Err() != nil {
			return
		}
		if listened {
			wait = s.p.RetryBase
		}
		zlog.Warn().Dur("retryIn", wait).Msg("[cluster] the notification listener lost its connection")
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(2*wait, s.p.RetryMax)
	}
}

// session connects, sets up, listens and hands on payloads until the
// connection fails, and says whether it listened.
func (s *service) session(ctx context.Context) bool {
	cfg, err := pgx.ParseConfig(s.p.DSN)
	if err != nil {
		s.p.OnConnect(false)
		zlog.Error().Err(err).Msg("[cluster] the notification listener cannot read postgres.dsn")
		return false
	}
	cfg.RuntimeParams["application_name"] = s.p.AppName
	setup, cancel := context.WithTimeout(ctx, s.p.CallTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(setup, cfg)
	if err != nil {
		s.p.OnConnect(false)
		return false
	}
	defer func() {
		closing, cancel := context.WithTimeout(context.Background(), s.p.CallTimeout)
		defer cancel()
		_ = conn.Close(closing)
	}()
	if _, err := conn.Exec(setup, s.p.Setup); err != nil {
		s.p.OnConnect(false)
		return false
	}
	s.p.OnConnect(true)
	s.p.OnListening(true)
	for {
		n, err := s.wait(ctx, conn)
		if err != nil {
			return true
		}
		if n != nil {
			s.p.OnPayload(n.Payload)
		}
	}
}

// wait waits for the next notification, and after IdleCheck with none pings
// the connection: nil, nil when it answers. An error means the connection is
// lost, or ctx ended.
func (s *service) wait(ctx context.Context, conn *pgx.Conn) (*pgconn.Notification, error) {
	idle, cancel := context.WithTimeout(ctx, s.p.IdleCheck)
	defer cancel()
	n, err := conn.WaitForNotification(idle)
	if err == nil || ctx.Err() != nil || idle.Err() == nil {
		return n, err
	}
	// pgx keeps the connection after a timeout.
	ping, cancel := context.WithTimeout(ctx, s.p.CallTimeout)
	defer cancel()
	return nil, conn.Ping(ping)
}

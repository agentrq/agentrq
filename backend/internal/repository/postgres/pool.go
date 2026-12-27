// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package postgres

import (
	"fmt"
	"strconv"
)

const (
	defaultMaxOpenConns = 100
	defaultMaxIdleConns = 10

	// MinOpenConns is the smallest pool the server runs on: nothing takes a
	// second connection while it holds one, and cluster mode's liveness has
	// a pool of its own (see Aside). Keep it so: with a small pool, a query
	// outside its transaction, or under open rows, waits for itself. database/sql
	// reads 0 as no limit at all.
	MinOpenConns = 1

	_envMaxOpenConns = "AGENTRQ_POSTGRES_MAX_OPEN_CONNS"
	_envMaxIdleConns = "AGENTRQ_POSTGRES_MAX_IDLE_CONNS"
)

const (
	// ErrPoolNotANumber is a pool size that is not a whole number.
	ErrPoolNotANumber err = "a pool size must be a whole number"
	// ErrPoolTooSmall is a pool below MinOpenConns.
	ErrPoolTooSmall err = "the connection pool is too small for the server to run on"
	// ErrPoolIdleNegative is a negative number of idle connections.
	ErrPoolIdleNegative err = "the pool cannot keep a negative number of idle connections"
	// ErrPoolIdleAboveOpen is more idle connections than the pool may open.
	ErrPoolIdleAboveOpen err = "the pool cannot keep more idle connections than it may open"
)

// poolSize is how many connections the pool may open, and how many of them
// it keeps while idle. An unset or empty setting takes its default; the idle
// default shrinks with a smaller pool, so that setting the open one is
// enough.
func poolSize(cfg postgresConfig) (open, idle int, err error) {
	open, err = poolSetting(_envMaxOpenConns, cfg.MaxOpenConns, defaultMaxOpenConns)
	if err != nil {
		return 0, 0, err
	}
	if open < MinOpenConns {
		return 0, 0, fmt.Errorf("%w: %s is %d, and the smallest is %d", ErrPoolTooSmall, _envMaxOpenConns, open, MinOpenConns)
	}
	idle, err = poolSetting(_envMaxIdleConns, cfg.MaxIdleConns, min(defaultMaxIdleConns, open))
	if err != nil {
		return 0, 0, err
	}
	if idle < 0 {
		return 0, 0, fmt.Errorf("%w: %s is %d", ErrPoolIdleNegative, _envMaxIdleConns, idle)
	}
	if idle > open {
		return 0, 0, fmt.Errorf("%w: %s is %d, and %s is %d", ErrPoolIdleAboveOpen, _envMaxIdleConns, idle, _envMaxOpenConns, open)
	}
	return open, idle, nil
}

// poolSetting is the number value holds, or unset when it is empty.
func poolSetting(env, value string, unset int) (int, error) {
	if value == "" {
		return unset, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%w: %s is %q", ErrPoolNotANumber, env, value)
	}
	return n, nil
}

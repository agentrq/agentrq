// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package postgres

import (
	"net"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// A database that moves, as in a failover, leaves connections whose other end
// is gone without a word. TCP alone notices one after about 15 minutes of
// retransmits, and whatever picked it from the pool waits that long.
const (
	// deadPeerTimeout is how long sent data, a keepalive probe included, may
	// stay unacknowledged before the connection is dropped. A query running
	// for hours is not cut: its server's TCP stack still acknowledges.
	deadPeerTimeout = 30 * time.Second
	// An idle connection, and one waiting for a long answer, has nothing
	// unacknowledged: probes give it something.
	keepAliveIdle     = 10 * time.Second
	keepAliveInterval = 5 * time.Second
	// Unused where the user timeout is set, which decides in its place.
	keepAliveCount = 4
)

// dialer opens a connection that is given up once its peer has acknowledged
// nothing for timeout, or with the system's own patience when it is 0.
func dialer(timeout time.Duration) *net.Dialer {
	return &net.Dialer{
		KeepAliveConfig: net.KeepAliveConfig{Enable: true, Idle: keepAliveIdle, Interval: keepAliveInterval, Count: keepAliveCount},
		Control: func(network, _ string, c syscall.RawConn) error {
			if timeout == 0 || !strings.HasPrefix(network, "tcp") {
				return nil
			}
			return setUserTimeout(c, timeout)
		},
	}
}

// userTimeout is the DSN's tcp_user_timeout, which the server is sent too:
// milliseconds as libpq reads it, or with a unit, and 0 for the system's own.
// Unset, or one the server will refuse, it is deadPeerTimeout.
func userTimeout(setting string) time.Duration {
	if ms, err := strconv.Atoi(setting); err == nil && ms >= 0 {
		return time.Duration(ms) * time.Millisecond
	}
	if d, err := time.ParseDuration(setting); err == nil && d >= 0 {
		return d
	}
	return deadPeerTimeout
}

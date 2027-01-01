// Copyright 2027 Contextual, Inc. https://agentrq.com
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

// A failover leaves pooled connections whose other end is gone without a word,
// and TCP alone waits about 15 minutes on one.
const (
	// How long sent data, probes included, may stay unacknowledged. A long
	// query is not cut: its server's TCP stack still acknowledges.
	deadPeerTimeout = 30 * time.Second
	// Probes give a quiet connection something to have acknowledged. The count
	// decides only where there is no user timeout. These are the longest: see
	// probes.
	keepAliveIdle     = 10 * time.Second
	keepAliveInterval = 5 * time.Second
	keepAliveCount    = 4
)

// dialer opens a connection that is given up once its peer has acknowledged
// nothing for timeout; with 0, as Go and the system would on their own.
func dialer(timeout time.Duration) *net.Dialer {
	if timeout == 0 {
		return &net.Dialer{}
	}
	return &net.Dialer{
		KeepAliveConfig: probes(timeout),
		Control: func(network, _ string, c syscall.RawConn) error {
			if !strings.HasPrefix(network, "tcp") {
				return nil
			}
			return setUserTimeout(c, timeout)
		},
	}
}

// probes are keepalives early enough for timeout: a quiet connection is given
// up no sooner than the first probe after it. The system takes whole seconds.
func probes(timeout time.Duration) net.KeepAliveConfig {
	return net.KeepAliveConfig{
		Enable:   true,
		Idle:     min(keepAliveIdle, max(timeout/3, time.Second)),
		Interval: min(keepAliveInterval, max(timeout/6, time.Second)),
		Count:    keepAliveCount,
	}
}

// timeUnits are Postgres's, milliseconds when a setting names none.
var timeUnits = map[string]time.Duration{
	"": time.Millisecond, "us": time.Microsecond, "ms": time.Millisecond, "s": time.Second,
	"min": time.Minute, "h": time.Hour, "d": 24 * time.Hour,
}

// userTimeout is the DSN's tcp_user_timeout, which the server is sent too, in
// the server's units. Unset, or one it will refuse, it is deadPeerTimeout.
func userTimeout(setting string) time.Duration {
	s := strings.TrimSpace(setting)
	unit := strings.TrimLeft(s, "0123456789.")
	n, err := strconv.ParseFloat(s[:len(s)-len(unit)], 64)
	size, known := timeUnits[strings.TrimSpace(unit)]
	if err != nil || !known {
		return deadPeerTimeout
	}
	return time.Duration(n * float64(size))
}

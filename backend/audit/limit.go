// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package audit

import (
	"sync"
	"time"

	"github.com/rs/zerolog"
)

// A refusal is written by a client nobody has authenticated, so a client
// could otherwise fill the trail, which operators keep for a year or more.
// Each address gets maxRefusals refusal lines a window; the first one past
// that writes a single AuditSuppressed line, and the rest of the window
// writes nothing. Enough lines stay to show a brute-force attempt.
const (
	maxRefusals     = 30
	refusalWindow   = time.Minute
	maxRefusalPeers = 10000
	// maxUserAgent bounds the user agent a line carries: a client chooses it.
	maxUserAgent = 256
)

// AuditSuppressed is the line saying an address's refusals stop being
// written for the rest of the window.
const AuditSuppressed Action = "audit.suppressed"

type refusalCount struct {
	start time.Time
	n     int
}

type refusalLimiter struct {
	mu    sync.Mutex
	peers map[string]refusalCount
}

var (
	refusals = refusalLimiter{peers: map[string]refusalCount{}}
	// now is the limiter's clock; tests move it.
	now = time.Now
)

// allow counts a refusal from ip: whether its line is written, and whether
// this is the one refusal past the limit, which says the rest are not.
func (l *refusalLimiter) allow(ip string, at time.Time) (write, suppressedNow bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, ok := l.peers[ip]
	if !ok || at.Sub(c.start) >= refusalWindow {
		if !ok && len(l.peers) >= maxRefusalPeers {
			l.prune(at)
			if len(l.peers) >= maxRefusalPeers {
				// Too many addresses at once: a flood; write none of them.
				return false, false
			}
		}
		l.peers[ip] = refusalCount{start: at, n: 1}
		return true, false
	}
	c.n++
	l.peers[ip] = c
	return c.n <= maxRefusals, c.n == maxRefusals+1
}

func (l *refusalLimiter) prune(at time.Time) {
	for ip, c := range l.peers {
		if at.Sub(c.start) >= refusalWindow {
			delete(l.peers, ip)
		}
	}
}

// ClientFailure is Failure for a refusal of the client at ip, with ip. It is
// nil, which writes nothing, past the client's limit of refusal lines: every
// refusal of a client goes through it.
func ClientFailure(ip string, a Action, actor, source, reason string) *zerolog.Event {
	write, suppressedNow := refusals.allow(ip, now())
	if suppressedNow {
		Failure(AuditSuppressed, actor, source, "too_many_refusals").Str("ip", ip).Str("refused_action", string(a)).
			Msg("refusals from this address are not written for the rest of the minute")
	}
	if !write {
		return nil
	}
	return Failure(a, actor, source, reason).Str("ip", ip)
}

// TrimUserAgent is ua bounded for a line: a client chooses it.
func TrimUserAgent(ua string) string {
	if len(ua) > maxUserAgent {
		return ua[:maxUserAgent]
	}
	return ua
}

// ResetRefusalLimits forgets every client's count of refusal lines. For
// tests, whose refusals all come from one address and would otherwise stop
// being written part way through a package.
func ResetRefusalLimits() {
	refusals.mu.Lock()
	defer refusals.mu.Unlock()
	clear(refusals.peers)
}

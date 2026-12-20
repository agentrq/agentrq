// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package audit

import (
	"net/netip"
	"sync"
	"time"

	"github.com/rs/zerolog"
)

// A refusal is written by a client nobody has authenticated, so a client
// could otherwise fill the trail, which operators keep for a year or more.
// Each address gets maxRefusals refusal lines a window; the first one past
// that writes a single AuditSuppressed line, and the rest of the window
// writes nothing. Enough lines stay to show a brute-force attempt. An IPv6
// client is its /64, which a network hands out whole: rotating through it
// neither escapes the limit nor fills the count. A count full of clients
// writes one AuditSuppressed line a window, so the trail says it went quiet.
const (
	maxRefusals     = 30
	refusalWindow   = time.Minute
	maxRefusalPeers = 10000
	ipv6ClientBits  = 64
	// pruneEvery bounds how often a full count is swept: under a flood each
	// new address would otherwise sweep it, holding the lock.
	pruneEvery = time.Second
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
	// full is when a refusal last found the count full and said so; pruned,
	// when it was last swept.
	full, pruned time.Time
}

// Why refusals stop being written.
const (
	tooManyRefusals = "too_many_refusals"
	tooManyClients  = "too_many_clients"
)

var (
	refusals = refusalLimiter{peers: map[string]refusalCount{}}
	// now is the limiter's clock; tests move it.
	now = time.Now
)

// allow counts a refusal from the client key: whether its line is written,
// and, for the one refusal that stops them, why the rest are not.
func (l *refusalLimiter) allow(key string, at time.Time) (write bool, suppressed string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, ok := l.peers[key]
	if !ok || at.Sub(c.start) >= refusalWindow {
		if !ok && len(l.peers) >= maxRefusalPeers {
			l.prune(at)
			if len(l.peers) >= maxRefusalPeers {
				// Too many clients at once: a flood; write none of them, and
				// say so once a window.
				if at.Sub(l.full) < refusalWindow {
					return false, ""
				}
				l.full = at
				return false, tooManyClients
			}
		}
		l.peers[key] = refusalCount{start: at, n: 1}
		return true, ""
	}
	c.n++
	l.peers[key] = c
	if c.n == maxRefusals+1 {
		return false, tooManyRefusals
	}
	return c.n <= maxRefusals, ""
}

// refusalKey is what a refusal from ip is counted under: an IPv6 address's
// /64, any other address as it is.
func refusalKey(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is6() || addr.Is4In6() {
		return ip
	}
	p, _ := addr.Prefix(ipv6ClientBits)
	return p.String()
}

func (l *refusalLimiter) prune(at time.Time) {
	if at.Sub(l.pruned) < pruneEvery {
		return
	}
	l.pruned = at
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
	write, suppressed := refusals.allow(refusalKey(ip), now())
	switch suppressed {
	case tooManyRefusals:
		Failure(AuditSuppressed, actor, source, suppressed).Str("ip", ip).Str("refused_action", string(a)).
			Msg("refusals from this address are not written for the rest of the minute")
	case tooManyClients:
		Failure(AuditSuppressed, actor, source, suppressed).Str("ip", ip).Str("refused_action", string(a)).
			Msg("refusals from new addresses are not written for the rest of the minute")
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
	refusals.full, refusals.pruned = time.Time{}, time.Time{}
}

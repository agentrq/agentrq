// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

// SetServerLimit applies the most agents a profile's server lets it run here,
// 0 for no cap, and reports whether it changed anything. It is the only cap:
// until a server sends one, the server's own check before a launch holds.
func (s *Supervisor) SetServerLimit(profile string, limit int) bool {
	if limit < 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if was, ok := s.serverLimits[profile]; ok && was == limit {
		return false
	}
	s.serverLimits[profile] = limit
	return true
}

// ServerLimit is the limit a profile's server sent, 0 for no cap, and whether
// it has sent one.
func (s *Supervisor) ServerLimit(profile string) (limit int, sent bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	limit, sent = s.serverLimits[profile]
	return limit, sent
}

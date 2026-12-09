// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"slices"

	"github.com/agentrq/agentrq/daemon/wire"
)

// Cap is one session cap and where it came from, a wire.CapFrom constant.
// 0 is no cap.
type Cap struct {
	Limit int
	From  string
}

// Caps are what the daemon was started with.
//
// PerProfile applies to a profile until its server sends a limit, which then
// wins whatever the flag or variable said: the server is where the operator
// and the machine's owner set it. PerMachine nil is the automatic machine cap.
// Profiles are the ones this daemon serves, whose caps the automatic one
// covers.
type Caps struct {
	PerProfile Cap
	PerMachine *Cap
	Profiles   []string
}

// AutoMachineFloor is the automatic machine cap's least, the old fixed default.
const AutoMachineFloor = 16

// SetServerLimit applies the limit a profile's server sent, 0 for no cap, and
// reports whether it changed anything.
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

// Caps are the caps in force for a profile, and for the whole machine.
func (s *Supervisor) Caps(profile string) (perProfile, perMachine Cap) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.profileCapLocked(profile), s.machineCapLocked()
}

// profileCapLocked is the server's limit for the profile, once it sent one,
// and the daemon's own until then.
func (s *Supervisor) profileCapLocked(profile string) Cap {
	if n, ok := s.serverLimits[profile]; ok {
		return Cap{Limit: n, From: wire.CapFromServer}
	}
	return s.caps.PerProfile
}

// machineCapLocked is the machine cap that was set, or the automatic one: the
// largest per-profile cap in force, and never below [AutoMachineFloor], so a
// server's higher limit is not undone by the machine's. No cap when any
// profile has none.
func (s *Supervisor) machineCapLocked() Cap {
	if s.caps.PerMachine != nil {
		return *s.caps.PerMachine
	}
	profiles := slices.Clone(s.caps.Profiles)
	for p := range s.serverLimits {
		profiles = append(profiles, p)
	}
	most := AutoMachineFloor
	if len(profiles) == 0 {
		profiles = []string{""}
	}
	for _, p := range profiles {
		n := s.profileCapLocked(p).Limit
		if n == 0 {
			return Cap{Limit: 0, From: wire.CapFromAuto}
		}
		most = max(most, n)
	}
	return Cap{Limit: most, From: wire.CapFromAuto}
}

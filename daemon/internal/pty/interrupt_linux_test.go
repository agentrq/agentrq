// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package pty

import (
	"errors"
	"syscall"
	"testing"
	"time"
)

func TestARefusedKillStillReachesTheProgramThroughItsTerminal(t *testing.T) {
	s, ended := deaf(t)
	refuse := func(int, syscall.Signal) error { return syscall.EPERM }
	old := kill
	kill = refuse
	t.Cleanup(func() { kill = old })

	if err := s.Terminate(false); !errors.Is(err, syscall.EPERM) {
		t.Fatalf("Terminate = %v, want the refusal", err)
	}
	if endsWithin(ended, 300*time.Millisecond) {
		t.Fatal("asking politely went through a refusal")
	}
	if err := s.Terminate(true); !errors.Is(err, syscall.EPERM) {
		t.Errorf("forced Terminate = %v, want the refusal", err)
	}
	if !endsWithin(ended, 10*time.Second) {
		t.Error("the terminal's interrupt did not reach it")
	}
}

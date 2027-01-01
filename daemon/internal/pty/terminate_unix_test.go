// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package pty

import (
	"bufio"
	"testing"
	"time"
)

// deaf starts a program that ignores the hang-up, and waits until it does.
func deaf(t *testing.T) (Session, <-chan struct{}) {
	t.Helper()
	s, err := Start(t.Context(), helperSpec(t, "deaf"))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := bufio.NewReader(s).ReadString('\n'); err != nil {
		t.Fatalf("not ready: %v", err)
	}
	ended := make(chan struct{})
	go func() { _, _ = s.Wait(); close(ended) }()
	return s, ended
}

func endsWithin(ended <-chan struct{}, d time.Duration) bool {
	select {
	case <-ended:
		return true
	case <-time.After(d):
		return false
	}
}

func TestTerminateAsksThenForcesAndKeepsTheTerminal(t *testing.T) {
	s, ended := deaf(t)

	// The error is not asserted: a host may refuse the signal, and then only
	// whether the process went counts.
	_ = s.Terminate(false)
	if endsWithin(ended, 300*time.Millisecond) {
		t.Fatal("a hang-up ended a program that ignores it")
	}
	if err := s.Resize(90, 30); err != nil {
		t.Fatalf("the terminal did not stay open: %v", err)
	}

	_ = s.Terminate(true)
	if !endsWithin(ended, 10*time.Second) {
		t.Fatal("still running after being forced")
	}
	// Nothing left to signal is not a failure.
	if err := s.Terminate(true); err != nil {
		t.Errorf("Terminate after the end: %v", err)
	}
}

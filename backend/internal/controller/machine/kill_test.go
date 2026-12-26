// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/daemon/wire"
)

func TestKillSession(t *testing.T) {
	session := monoflake.ID(500).String()
	if err := KillSession(nil, 1, session); !errors.Is(err, ErrNoConnections) {
		t.Errorf("no registry: err = %v", err)
	}
	r := NewRegistry("pod-a")
	if err := KillSession(r, 1, session); !errors.Is(err, ErrNotConnected) {
		t.Errorf("not connected: err = %v", err)
	}

	c := &fakeConn{}
	r.Add(1, c)
	if err := KillSession(r, 1, session); err != nil {
		t.Fatalf("err = %v", err)
	}
	ctl, err := wire.ParseControl(c.sent[0])
	if err != nil || ctl.Op != wire.OpKillSession || !strings.Contains(string(ctl.Body), "500") {
		t.Errorf("sent %+v, %v; want a kill of session 500", ctl, err)
	}

	c.sendErr = errors.New("socket closed")
	if err := KillSession(r, 1, session); !errors.Is(err, ErrUnreachable) {
		t.Errorf("send fails: err = %v", err)
	}
}

func TestStopSession(t *testing.T) {
	var sent []wire.Frame
	var sendErr error
	send := func(f wire.Frame) error {
		sent = append(sent, f)
		return sendErr
	}
	if !StopSession(1, 500, send) {
		t.Error("the kill was not sent")
	}
	ctl, err := wire.ParseControl(sent[0])
	if err != nil || ctl.Op != wire.OpKillSession || !strings.Contains(string(ctl.Body), "500") {
		t.Errorf("sent %+v, %v; want a kill of session 500", ctl, err)
	}
	sendErr = errors.New("socket closed")
	if StopSession(1, 500, send) {
		t.Error("a kill that could not be sent counted as sent")
	}
}

func TestRemoveForkDir(t *testing.T) {
	if err := RemoveForkDir(nil, 1, 20); !errors.Is(err, ErrNoConnections) {
		t.Errorf("no registry: err = %v", err)
	}
	r := NewRegistry("pod-a")
	if err := RemoveForkDir(r, 1, 20); !errors.Is(err, ErrNotConnected) {
		t.Errorf("not connected: err = %v", err)
	}
	if CanRemoveForkDir(nil, 1) || CanRemoveForkDir(r, 1) {
		t.Error("a machine that is not connected can remove a folder")
	}

	c := &fakeConn{}
	r.Add(1, c)
	if CanRemoveForkDir(r, 1) {
		t.Error("a daemon that did not say so can remove a folder")
	}
	r.SetCapabilities(1, c, []string{wire.CapabilityForkCleanup})
	if !CanRemoveForkDir(r, 1) {
		t.Error("a daemon that said so cannot")
	}
	if err := RemoveForkDir(r, 1, 20); err != nil {
		t.Fatalf("err = %v", err)
	}
	ctl, err := wire.ParseControl(c.sent[0])
	if err != nil || ctl.Op != wire.OpRemoveForkDir || !strings.Contains(string(ctl.Body), monoflake.ID(20).String()) {
		t.Errorf("sent %+v, %v; want a removeForkDir naming the fork", ctl, err)
	}

	c.sendErr = errors.New("socket closed")
	if err := RemoveForkDir(r, 1, 20); !errors.Is(err, ErrUnreachable) {
		t.Errorf("send fails: err = %v", err)
	}
}

// A deleted account's machines are told to stop its agents before their
// sockets close, as agentrqd keeps them through a lost connection. Another
// account's machine is left alone.
func TestStopAll(t *testing.T) {
	StopAll(nil, []model.MachineSession{{MachineID: 1, ID: 500}}, []int64{1})
	synctest.Test(t, func(t *testing.T) {
		r, mine, other := NewRegistry("pod-a"), &fakeConn{}, &fakeConn{}
		r.Add(1, mine)
		r.Add(2, other)
		StopAll(r, []model.MachineSession{{MachineID: 1, ID: 500}, {MachineID: 3, ID: 501}}, []int64{1, 3})
		if ctl, err := wire.ParseControl(mine.sent[0]); err != nil || ctl.Op != wire.OpKillSession || !strings.Contains(string(ctl.Body), "500") {
			t.Errorf("sent %+v, %v; want a kill of session 500", ctl, err)
		}
		if _, err := r.Get(1); err != nil {
			t.Error("the socket closed before what was sent could arrive")
		}
		time.Sleep(dropDelay)
		synctest.Wait()
		if _, err := r.Get(1); err == nil {
			t.Error("the machine's socket is still open")
		}
		if _, err := r.Get(2); err != nil || other.count() != 0 {
			t.Error("another account's machine was told something, or closed")
		}
	})
}

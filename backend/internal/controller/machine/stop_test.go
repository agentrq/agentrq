// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/daemon/wire"
)

// answeringConn replies to each request with reply, when it has one.
type answeringConn struct {
	fakeConn
	reg   *Registry
	reply *wire.Control
}

func (c *answeringConn) Send(f wire.Frame) error {
	if ctl, err := wire.ParseControl(f); err == nil && c.reply != nil {
		reply := *c.reply
		reply.ID = ctl.ID
		go c.reg.Deliver(reply)
	}
	return c.fakeConn.Send(f)
}

func stopResult(body string) *wire.Control {
	return &wire.Control{Op: wire.OpStopResult, Body: []byte(body)}
}

func TestStop(t *testing.T) {
	session := monoflake.ID(500).String()
	long := strings.Repeat("é", maxStopReason+50)
	for name, tc := range map[string]struct {
		reply   *wire.Control
		sendErr error
		want    error
		why     string
	}{
		"ended":               {reply: stopResult(`{"sessionId":500}`)},
		"still running":       {reply: stopResult(`{"error":"kill: permission denied"}`), why: "kill: permission denied"},
		"a long, broken line": {reply: stopResult(`{"error":"a\u001b\n\nb` + long + `"}`), why: "a b" + strings.Repeat("é", maxStopReason-3)},
		"another reply":       {reply: &wire.Control{Op: wire.OpError}, want: ErrStopUnanswered},
		"unreadable":          {reply: stopResult(`[]`), want: ErrStopUnanswered},
		"no answer":           {want: ErrStopUnanswered},
		"not sent":            {sendErr: errors.New("socket closed"), want: ErrUnreachable},
	} {
		t.Run(name, func(t *testing.T) {
			r := NewRegistry("pod-a")
			c := &answeringConn{reg: r, reply: tc.reply}
			c.sendErr = tc.sendErr
			r.Add(1, c)
			r.SetCapabilities(1, c, []string{wire.CapabilityStopResult})

			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer cancel()
			err := Stop(ctx, r, 1, session)

			var still *StillRunningError
			switch {
			case tc.why != "":
				if !errors.As(err, &still) || still.Why != tc.why || !strings.HasSuffix(err.Error(), tc.why) {
					t.Errorf("Stop = %v, want still running: %s", err, tc.why)
				}
			case !errors.Is(err, tc.want):
				t.Errorf("Stop = %v, want %v", err, tc.want)
			}
		})
	}
}

// A daemon too old to answer is only asked, as it always was.
func TestStopOnAnOlderDaemon(t *testing.T) {
	session := monoflake.ID(500).String()
	if err := Stop(t.Context(), nil, 1, session); !errors.Is(err, ErrNoConnections) {
		t.Errorf("no registry: %v", err)
	}
	r := NewRegistry("pod-a")
	if err := Stop(t.Context(), r, 1, session); !errors.Is(err, ErrNotConnected) {
		t.Errorf("not connected: %v", err)
	}
	c := &fakeConn{}
	r.Add(1, c)
	if err := Stop(t.Context(), r, 1, session); err != nil {
		t.Fatal(err)
	}
	ctl, err := wire.ParseControl(c.sent[0])
	if err != nil || ctl.Op != wire.OpKillSession || ctl.ID != "" {
		t.Errorf("sent %+v, %v; want a kill that asks for no answer", ctl, err)
	}
}

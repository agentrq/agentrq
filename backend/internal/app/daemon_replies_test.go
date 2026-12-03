// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/daemon/wire"
)

// askedConn hands over each frame a daemon is sent, so a test can answer it.
type askedConn chan wire.Frame

func (c askedConn) Send(f wire.Frame) error { c <- f; return nil }
func (askedConn) Close() error              { return nil }

// replyOps reads every op the daemon sends as a reply from its wire list, so
// one added there is checked here without anybody remembering to.
func replyOps(t *testing.T) []wire.Op {
	t.Helper()
	path := filepath.Join("..", "..", "..", "daemon", "wire", "control.go")
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("reading the wire ops failed: %v", err)
	}
	var ops []wire.Op
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST {
			continue
		}
		for _, spec := range g.Specs {
			v := spec.(*ast.ValueSpec)
			if v.Comment == nil || !strings.Contains(v.Comment.Text(), "daemon → backend, reply") {
				continue
			}
			op, err := strconv.Unquote(v.Values[0].(*ast.BasicLit).Value)
			if err != nil {
				t.Fatalf("%s is not a quoted op: %v", v.Names[0], err)
			}
			ops = append(ops, wire.Op(op))
		}
	}
	// Four today: a smaller count is a comment reworded, not ops removed.
	if len(ops) < 4 {
		t.Fatalf("found %d reply ops in %s, want at least 4: did their comments change?", len(ops), path)
	}
	return ops
}

// Every reply reaches the request waiting for it, a refusal included. One the
// dispatcher drops leaves the request waiting out its whole timeout.
func TestEveryReplyReachesTheRequestWaitingForIt(t *testing.T) {
	for _, op := range append(replyOps(t), wire.OpError) {
		t.Run(string(op), func(t *testing.T) {
			asked := make(askedConn, 1)
			reg := machine.NewRegistry("pod-a")
			reg.Add(11, asked)
			handle := daemonFrames(machine.NewRelay(reg), &recordedState{}, nil)

			answered := make(chan wire.Control, 1)
			go func() {
				reply, err := reg.Ask(context.Background(), 11, wire.Control{ID: "q1", Op: "question"}, 5*time.Second)
				if err != nil {
					t.Errorf("the request got no reply: %v", err)
				}
				answered <- reply
			}()
			<-asked

			f, err := wire.ControlFrame(wire.Control{ID: "q1", Op: op, Body: []byte(`{}`)})
			if err != nil {
				t.Fatal(err)
			}
			if err := handle(context.Background(), &machine.Session{}, f); err != nil {
				t.Fatalf("a reply ended the connection: %v", err)
			}
			if reply := <-answered; reply.Op != op {
				t.Errorf("the request got %q, want the %q reply", reply.Op, op)
			}
		})
	}
}

// A reply nothing waits for, as one that came after its request timed out, is
// dropped and the connection kept.
func TestAReplyNothingWaitsForIsDropped(t *testing.T) {
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), &recordedState{}, nil)
	f, err := wire.ControlFrame(wire.Control{ID: "gone", Op: wire.OpError, Body: []byte(`{"error":"too late"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if err := handle(context.Background(), &machine.Session{}, f); err != nil {
		t.Fatalf("a stray reply ended the connection: %v", err)
	}
}

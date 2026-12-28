// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package smtptest is a mail server for tests: it keeps what it is sent and
// delivers nothing, so no test email leaves the machine.
package smtptest

import (
	"net"
	"net/textproto"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// Catcher is a mail server on 127.0.0.1.
type Catcher struct {
	ln net.Listener

	mu       sync.Mutex
	got      []Message
	refuse   map[string]string
	mailSays string
	silent   map[string]bool
}

// _hangUp is what Refuse never says: HangUp's mark.
const _hangUp = "hang up"

// Message is one the Catcher was sent.
type Message struct{ To, Data string }

// New starts a Catcher, ended with the test.
func New(t testing.TB) *Catcher {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := &Catcher{ln: ln, refuse: map[string]string{}, silent: map[string]bool{}}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer recovery.Log("smtp catcher")
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func() {
				defer recovery.Log("smtp catcher")
				defer wg.Done()
				c.serve(conn)
			}()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	return c
}

// Port is where it listens.
func (c *Catcher) Port() int { return c.ln.Addr().(*net.TCPAddr).Port }

// Refuse answers the RCPT of to with reply.
func (c *Catcher) Refuse(to, reply string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refuse[to] = reply
}

// MailSays answers every MAIL with reply, "" to take it again.
func (c *Catcher) MailSays(reply string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mailSays = reply
}

// HangUp closes the connection at the RCPT of to, with no answer.
func (c *Catcher) HangUp(to string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refuse[to] = _hangUp
}

// Silent takes the message to to and hangs up with no answer.
func (c *Catcher) Silent(to string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.silent[to] = true
}

// Messages are what it was sent, in the order they came.
func (c *Catcher) Messages() []Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.got)
}

// Recipients are who was sent a message, in order of address.
func (c *Catcher) Recipients() []string {
	var to []string
	for _, m := range c.Messages() {
		to = append(to, m.To)
	}
	slices.Sort(to)
	return to
}

// Forget drops what was caught so far.
func (c *Catcher) Forget() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.got = nil
}

func (c *Catcher) serve(conn net.Conn) {
	defer conn.Close()
	tp := textproto.NewConn(conn)
	say := func(line string) { _ = tp.PrintfLine("%s", line) }
	say("220 catcher")
	var to string
	for {
		line, err := tp.ReadLine()
		if err != nil {
			return
		}
		verb, rest, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "EHLO", "HELO":
			say("250-catcher")
			say("250 AUTH PLAIN")
		case "AUTH":
			say("235 ok")
		case "MAIL":
			c.mu.Lock()
			reply := c.mailSays
			c.mu.Unlock()
			if reply == "" {
				reply = "250 ok"
			}
			say(reply)
		case "RCPT":
			to = strings.Trim(strings.TrimPrefix(rest, "TO:"), "<>")
			c.mu.Lock()
			reply := c.refuse[to]
			c.mu.Unlock()
			if reply == _hangUp {
				return
			}
			if reply == "" {
				reply = "250 ok"
			}
			say(reply)
		case "DATA":
			say("354 go on")
			data, err := tp.ReadDotBytes()
			if err != nil {
				return
			}
			c.mu.Lock()
			silent := c.silent[to]
			c.got = append(c.got, Message{To: to, Data: string(data)})
			c.mu.Unlock()
			if silent {
				return
			}
			say("250 queued")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

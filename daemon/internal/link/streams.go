// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"io"
	"maps"
	"sync"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/stream"
	"github.com/agentrq/agentrq/daemon/wire"
)

// FlushInterval is how often a pending batch is checked for.
//
// The coalescer only sends when a batch comes due during a read, so a burst
// that stops mid-window would otherwise sit unsent until the program produced
// more output. That is exactly the case of a prompt: the last thing written
// before somebody is asked to type is the thing they most need to see.
const FlushInterval = 25 * time.Millisecond

// streams owns one pump per running session.
//
// Separate from the supervisor because the supervisor knows about processes
// and this knows about the connection: a reconnect replaces every pump without
// touching a single running agent.
type streams struct {
	mu    sync.Mutex
	pumps map[uint64]*stream.Pump
	// sender is the connection held now, nil before the first: a launch may
	// end on another than it began on.
	sender stream.Sender
	stop   map[uint64]chan struct{}
	// ended holds the screens of the streams that closed last, until their end
	// is reported, oldest first in order.
	ended map[uint64]*stream.Screen
	order []uint64
	// unsent holds the last screens of ends that no connection took.
	unsent map[uint64]string
	// reading closes once a stream's terminal has been read to its end.
	reading map[uint64]<-chan struct{}
	// signIns are the sessions that are a sign-in: what their terminal shows
	// is its dialog's alone, and nothing of it is taken.
	signIns map[uint64]bool
}

// signIn marks a session as a sign-in, before it has a stream.
func (s *streams) signIn(id uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.signIns[id] = true
}

func (s *streams) isSignIn(id uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.signIns[id]
}

// endedScreens is how many closed streams' screens are kept.
const endedScreens = 16

func newStreams() *streams {
	return &streams{pumps: map[uint64]*stream.Pump{}, stop: map[uint64]chan struct{}{}, ended: map[uint64]*stream.Screen{}, unsent: map[uint64]string{},
		reading: map[uint64]<-chan struct{}{}, signIns: map[uint64]bool{}}
}

// add starts pumping a session's terminal to the backend.
func (s *streams) add(id uint64, cols, rows uint16, r io.Reader, sender stream.Sender) *stream.Pump {
	p := s.open(id, cols, rows, sender)
	s.run(id, p, r)
	return p
}

// open makes a session's stream before it has a terminal to read, so what a
// launch does first can be fed into it and watched; [streams.run] reads the
// terminal once there is one. A session that never gets one is [streams.remove]d.
func (s *streams) open(id uint64, cols, rows uint16, sender stream.Sender) *stream.Pump {
	p, _ := s.place(id, cols, rows, sender, true)
	return p
}

// openNew is [streams.open] for a session that has no stream yet, and
// reports false, leaving the stream alone, for one that has: a second start
// for a running session must not replace the stream its terminal feeds.
func (s *streams) openNew(id uint64, cols, rows uint16, sender stream.Sender) (*stream.Pump, bool) {
	return s.place(id, cols, rows, sender, false)
}

func (s *streams) place(id uint64, cols, rows uint16, sender stream.Sender, replace bool) (*stream.Pump, bool) {
	screen := stream.NewScreen(int(cols), int(rows))
	done := make(chan struct{})
	s.mu.Lock()
	if _, taken := s.pumps[id]; taken && !replace {
		s.mu.Unlock()
		return nil, false
	}
	// Under the lock rebind takes: the pump gets the new connection from here
	// or from there.
	if s.sender != nil {
		sender = s.sender
	}
	p := stream.NewPump(id, screen, sender)
	s.pumps[id] = p
	s.stop[id] = done
	delete(s.ended, id)
	delete(s.unsent, id)
	s.mu.Unlock()

	go s.flush(p, done)
	return p, true
}

// run pumps r, a session's terminal, into the stream [streams.open] made. The
// channel closes once the terminal has been read to its end.
func (s *streams) run(id uint64, p *stream.Pump, r io.Reader) <-chan struct{} {
	read := make(chan struct{})
	s.mu.Lock()
	s.reading[id] = read
	s.mu.Unlock()
	go func() {
		_ = p.Run(r)
		close(read)
		s.remove(id)
	}()
	return read
}

// flush sends a batch that came due while the terminal was quiet.
func (s *streams) flush(p *stream.Pump, done <-chan struct{}) {
	t := time.NewTicker(FlushInterval)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			_ = p.Flush()
		}
	}
}

func (s *streams) get(id uint64) (*stream.Pump, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pumps[id]
	return p, ok
}

// lastScreen is what a session's terminal shows, or showed when its stream
// closed, as plain text. A program's end is known before what it printed last
// is read, so that is waited for, as long as an exit's reason is. A sign-in has
// none.
func (s *streams) lastScreen(id uint64) string {
	s.mu.Lock()
	screen := s.ended[id]
	delete(s.ended, id)
	var read <-chan struct{}
	if p, ok := s.pumps[id]; ok {
		screen, read = p.Screen, s.reading[id]
	}
	if s.signIns[id] {
		screen = nil
	}
	s.mu.Unlock()
	if screen == nil {
		return ""
	}
	if read != nil {
		select {
		case <-read:
		case <-time.After(lastWordsWait):
		}
	}
	return screen.Text()
}

// keepScreen holds a screen no connection took, for the next one.
func (s *streams) keepScreen(id uint64, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for old := range s.unsent {
		if len(s.unsent) < endedScreens {
			break
		}
		delete(s.unsent, old)
	}
	s.unsent[id] = text
}

// sendKept sends the screens no connection took, and keeps those this one does
// not take either.
func (s *streams) sendKept(send func(id uint64, text string) error) {
	s.mu.Lock()
	kept := maps.Clone(s.unsent)
	s.mu.Unlock()
	for id, text := range kept {
		if send(id, text) != nil {
			continue
		}
		s.mu.Lock()
		delete(s.unsent, id)
		s.mu.Unlock()
	}
}

func (s *streams) remove(id uint64) {
	s.mu.Lock()
	if p, ok := s.pumps[id]; ok {
		s.ended[id] = p.Screen
		s.order = append(s.order, id)
		if len(s.order) > endedScreens {
			delete(s.ended, s.order[0])
			s.order = s.order[1:]
		}
	}
	done, ok := s.stop[id]
	delete(s.pumps, id)
	delete(s.stop, id)
	delete(s.reading, id)
	s.mu.Unlock()
	if ok {
		close(done)
	}
}

// detachAll forgets the viewers, which is what a lost connection means.
//
// The pumps stay, and so do the sessions. A pump belongs to a session rather
// than to a socket for two reasons: it holds the screen, which has to survive
// a reconnect or the next viewer sees a blank terminal it will never get back;
// and it is blocked reading a pseudo-terminal that nothing has closed, so a
// second pump on the same session would not replace the first, it would race
// it for every byte the agent produced.
func (s *streams) detachAll() {
	for _, p := range s.all() {
		p.Detach()
	}
}

// rebind points every pump at the new connection.
//
// This is the other half of surviving a reconnect. The sessions kept running
// across the gap — that is what reconnecting is for — but their output was
// going to a socket that has gone, so without this a surviving agent's
// terminal goes silent for good: nothing reaches the backend and an attach
// finds a stream that cannot answer.
//
// `watched` says which sessions somebody is still looking at, and those are
// repainted: the browser's own socket is unaffected by the daemon's
// reconnecting, so the person watching never asked to attach again and the
// backend has no reason to ask on their behalf.
func (s *streams) rebind(sender stream.Sender, watched func(uint64) bool) []error {
	s.mu.Lock()
	s.sender = sender
	s.mu.Unlock()
	var errs []error
	for id, p := range s.snapshot() {
		p.Rebind(sender)
		if watched == nil || !watched(id) {
			continue
		}
		if err := p.Attach(); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

// activity is the heartbeat's line for each of ids that has a stream.
func (s *streams) activity(ids []uint64) []wire.SessionActivity {
	var out []wire.SessionActivity
	for _, id := range ids {
		if p, ok := s.get(id); ok {
			out = append(out, p.Activity())
		}
	}
	return out
}

// all is the pumps, copied so a caller can work without the lock.
func (s *streams) all() []*stream.Pump {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*stream.Pump, 0, len(s.pumps))
	for _, p := range s.pumps {
		out = append(out, p)
	}
	return out
}

// snapshot is the pumps with their session ids, copied for the same reason.
func (s *streams) snapshot() map[uint64]*stream.Pump {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[uint64]*stream.Pump, len(s.pumps))
	for id, p := range s.pumps {
		out[id] = p
	}
	return out
}

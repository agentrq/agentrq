// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/daemon/wire"
)

const errViewerInput err = "machine: a viewer may only send input or a resize"

// Viewer is one browser watching a session.
type Viewer interface {
	Send(wire.Frame) error
	Close() error
	// Name is what the other viewers are shown. A display name, never an
	// email address: presence answers "who else is typing", and that does not
	// require handing every viewer another person's contact details.
	Name() string
}

// holder is a viewer that knows who watches it and whose terminal it is.
type holder interface{ heldBy(id int64) bool }

// Errors from attaching a viewer.
const (
	ErrSessionNotHere err = "machine: that session's machine is held by another instance"
	errAccountDeleted err = "machine: the account was deleted"
	ErrRateExceeded   err = "machine: session output rate exceeded"
)

// RateLimit bounds one session's output through the relay.
//
// A terminal a person is reading produces a few KB a second. Megabytes a
// second is not somebody working, it is a process that has gone wrong — and
// the right response is to say so rather than to throttle it silently
// forever, which just moves the problem somewhere nobody is looking.
const RateLimit = 2 << 20 // 2 MiB/s

// RateWindow is the period the limit is measured over.
const RateWindow = time.Second

// A daemon normally batches output every 25 ms per terminal. Count even
// empty and unwatched frames against a single budget on the connection, wide
// enough for what queued up while the server was slow to read: a frame dropped
// here is not repainted.
const daemonFrameLimit = 1 << 15

// Leave room for a full repaint to reach every viewer in one window.
const (
	maxSessionViewers = 8
	maxPersonViewers  = 32
	maxViewers        = 512
	maxSessionEgress  = maxSessionViewers * maxFrame
)

// Relay carries frames between the viewers of a session and its daemon.
//
// The backend never parses the stream. It authorises the attach and then
// copies bytes — a relay that interpreted terminal output would be a relay
// that could get it wrong.
type Relay struct {
	registry *Registry

	// turns is held for a session from working out what to tell the daemon
	// (attach, detach, a size) to sending it, so it arrives in that order. One
	// a session: a send may wait for the database.
	turns sessionLocks
	mu    sync.RWMutex
	// session → viewers, each with the window it last reported (zero until
	// it has). The terminal is one size for all of them; see [Relay.FromViewer].
	viewers map[uint64]map[Viewer]wire.Resize
	// Reservations include upgrades and attaches still in progress.
	perPerson  map[int64]int
	perSession map[uint64]int
	total      int
	// gone are the deleted ids CloseAccount was told of: one that passed its
	// check just before must not attach just after.
	gone     map[int64]bool
	machines map[uint64]int64 // session → machine
	rates    map[uint64]*rate
	// unsized holds, for each session whose size could not be sent, the one
	// timer that tries it again.
	unsized map[uint64]*time.Timer
}

// sessionLocks is a lock for each session, kept while somebody wants it.
type sessionLocks struct {
	mu    sync.Mutex
	locks map[uint64]*sessionLock
}

type sessionLock struct {
	sync.Mutex
	wanted int
}

// lock waits for a session's lock and answers what lets go of it.
func (l *sessionLocks) lock(sessionID uint64) (unlock func()) {
	l.mu.Lock()
	s := l.locks[sessionID]
	if s == nil {
		s = &sessionLock{}
		l.locks[sessionID] = s
	}
	s.wanted++
	l.mu.Unlock()
	s.Lock()
	return func() {
		s.Unlock()
		l.mu.Lock()
		defer l.mu.Unlock()
		if s.wanted--; s.wanted == 0 {
			delete(l.locks, sessionID)
		}
	}
}

// NewRelay makes one.
func NewRelay(r *Registry) *Relay {
	return &Relay{
		registry:   r,
		perPerson:  map[int64]int{},
		perSession: map[uint64]int{},
		viewers:    map[uint64]map[Viewer]wire.Resize{},
		gone:       map[int64]bool{},
		machines:   map[uint64]int64{},
		rates:      map[uint64]*rate{},
		unsized:    map[uint64]*time.Timer{},
		turns:      sessionLocks{locks: map[uint64]*sessionLock{}},
	}
}

// reserve counts sockets before upgrade. A ticket can be used more than once.
func (r *Relay) reserve(person int64, session uint64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.total >= maxViewers || r.perPerson[person] >= maxPersonViewers || r.perSession[session] >= maxSessionViewers {
		return false
	}
	r.total++
	r.perPerson[person]++
	r.perSession[session]++
	return true
}

func (r *Relay) release(person int64, session uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.total--
	if r.perPerson[person]--; r.perPerson[person] == 0 {
		delete(r.perPerson, person)
	}
	if r.perSession[session]--; r.perSession[session] == 0 {
		delete(r.perSession, session)
	}
}

// Attach registers a viewer and asks the daemon to start streaming.
//
// Refused when this instance does not hold the machine's socket. That is a
// real answer rather than a silent nothing: the alternative is a terminal
// panel that opens, shows nothing, and gives the person no idea why.
func (r *Relay) Attach(sessionID uint64, machineID int64, v Viewer) error {
	if _, err := r.registry.Get(machineID); err != nil {
		return ErrSessionNotHere
	}

	// Somebody joining waits for the first one's attach, and is the first
	// where that failed.
	defer r.turns.lock(sessionID)()
	r.mu.Lock()
	if h, ok := v.(holder); ok {
		for id := range r.gone {
			if h.heldBy(id) {
				r.mu.Unlock()
				return errAccountDeleted
			}
		}
	}
	if r.viewers[sessionID] == nil {
		r.viewers[sessionID] = map[Viewer]wire.Resize{}
		r.rates[sessionID] = &rate{}
	}
	r.viewers[sessionID][v] = wire.Resize{}
	r.machines[sessionID] = machineID
	first := len(r.viewers[sessionID]) == 1
	r.mu.Unlock()

	// Everyone watching is told who is now here, including the viewer that
	// just arrived — which is how it learns it is not alone.
	r.announce(sessionID)

	// Only the first viewer asks the daemon to attach; the rest join a stream
	// that is already flowing. Asking again would make the daemon repaint for
	// everyone every time somebody opened a second tab.
	if !first {
		return nil
	}
	if err := r.control(machineID, wire.OpAttach, wire.KillSession{SessionID: sessionID}); err != nil {
		// Or the next viewer would not be the first, and nothing would ever
		// ask the daemon for the terminal.
		r.mu.Lock()
		r.forget(sessionID)
		r.mu.Unlock()
		return err
	}
	return nil
}

// forget drops what is kept of a session nobody watches. mu is held.
func (r *Relay) forget(sessionID uint64) {
	delete(r.viewers, sessionID)
	delete(r.machines, sessionID)
	delete(r.rates, sessionID)
	r.stopResizing(sessionID)
}

// stopResizing drops a session's retry, and says whether it had one. mu is
// held.
func (r *Relay) stopResizing(sessionID uint64) bool {
	t := r.unsized[sessionID]
	if t == nil {
		return false
	}
	t.Stop()
	delete(r.unsized, sessionID)
	return true
}

// Detach removes a viewer, and tells the daemon when the last one leaves.
func (r *Relay) Detach(sessionID uint64, v Viewer) {
	defer r.turns.lock(sessionID)()
	r.mu.Lock()
	vs := r.viewers[sessionID]
	before := smallest(vs)
	delete(vs, v)
	after := smallest(vs)
	last := len(vs) == 0
	machineID := r.machines[sessionID]
	if last {
		r.forget(sessionID)
	}
	r.mu.Unlock()

	if last && machineID != 0 {
		// A held machine too: it would go on streaming to nobody.
		_ = r.controlBy(r.registry.sendEnding, machineID, wire.OpDetach, wire.KillSession{SessionID: sessionID})
		return
	}
	// Somebody left and somebody is still here. They are told, so a terminal
	// that has stopped being shared stops saying it is.
	r.announce(sessionID)
	// The window that left may have been the one holding the terminal small,
	// or large: either way the ones still here get it back at their size.
	if after != before && after != (wire.Resize{}) && machineID != 0 {
		_ = r.resize(machineID, sessionID, after)
	}
}

// CloseAccount closes the terminals open here that a deleted id has a part
// in, as who watches or as whose terminal it is. Each one's handler then
// detaches it, as when the browser goes.
func (r *Relay) CloseAccount(id int64) {
	r.mu.Lock()
	r.gone[id] = true
	r.mu.Unlock()
	r.CloseOpen(id)
}

// CloseOpen closes what CloseAccount closes, of an account that stays: its
// terminals may be opened again.
func (r *Relay) CloseOpen(id int64) {
	r.mu.Lock()
	var held []Viewer
	for _, vs := range r.viewers {
		for v := range vs {
			if h, ok := v.(holder); ok && h.heldBy(id) {
				held = append(held, v)
			}
		}
	}
	r.mu.Unlock()
	for _, v := range held {
		_ = v.Close()
	}
}

// CloseEvery closes every terminal open here.
func (r *Relay) CloseEvery() {
	r.mu.Lock()
	var open []Viewer
	for _, vs := range r.viewers {
		for v := range vs {
			open = append(open, v)
		}
	}
	r.mu.Unlock()
	for _, v := range open {
		_ = v.Close()
	}
}

// announce tells every viewer of a session who is watching it.
//
// Send errors are ignored rather than detaching: a viewer whose socket has
// gone is already on its way out through its own read loop, and reaping it
// from here would re-enter [Relay.Detach] from inside an announcement it
// triggered.
func (r *Relay) announce(sessionID uint64) {
	type seat struct {
		v    Viewer
		name string
	}

	r.mu.RLock()
	seats := make([]seat, 0, len(r.viewers[sessionID]))
	for v := range r.viewers[sessionID] {
		seats = append(seats, seat{v: v, name: v.Name()})
	}
	r.mu.RUnlock()
	if len(seats) == 0 {
		return
	}
	// Sorted because the map is not: an unsorted list would reshuffle the
	// names in the UI on every announcement for no reason.
	sort.SliceStable(seats, func(i, j int) bool { return seats[i].name < seats[j].name })

	names := make([]string, len(seats))
	for i, s := range seats {
		names[i] = s.name
	}

	// Built per viewer, because each one is told which entry is itself. Two
	// tabs belonging to the same person are two identical names, and there is
	// no way to work out from the list alone which of them you are.
	for i, s := range seats {
		b, err := jsonMarshal(wire.Presence{SessionID: sessionID, Viewers: names, You: i})
		if err != nil {
			return
		}
		f, err := wire.ControlFrame(wire.Control{Op: wire.OpPresence, Body: b})
		if err != nil {
			return
		}
		_ = s.v.Send(f)
	}
}

// FromDaemon delivers a session frame to everyone watching it.
//
// A viewer that cannot keep up is dropped rather than allowed to block the
// others: one slow browser must not stall a session for every other person
// looking at it, nor back up into the daemon.
func (r *Relay) FromDaemon(s *Session, f wire.Frame) {
	if !s.terminalFrames.allow(1, daemonFrameLimit) {
		return
	}
	for _, v := range r.recipients(s.Identity.MachineID, f.SessionID, len(f.Payload)) {
		if err := v.Send(f); err != nil {
			_ = v.Close() // the read loop detaches without blocking the daemon
		}
	}
}

// recipients is who gets a frame from machineID: nobody unless that machine
// runs the watched session and both the stream and its copies have room. A
// late frame must neither recreate a counter nor reach a later set of viewers.
func (r *Relay) recipients(machineID int64, sessionID uint64, n int) []Viewer {
	r.mu.RLock()
	defer r.mu.RUnlock()
	viewers := r.viewers[sessionID]
	if len(viewers) == 0 || r.machines[sessionID] != machineID ||
		!r.rates[sessionID].allowCopies(n, len(viewers)) {
		return nil
	}
	vs := make([]Viewer, 0, len(viewers))
	for v := range viewers {
		vs = append(vs, v)
	}
	return vs
}

// FromViewer sends a viewer's input to the daemon.
//
// Input is forwarded immediately and never batched. Output is coalesced on a
// timer because a progress bar redraws constantly; doing the same to input
// would add that delay to every keypress and, worse, merge a deliberate Esc
// with the next key into an escape sequence nobody typed.
//
// A resize is the one frame the relay reads: the terminal is given the smallest
// window watching, as tmux does. Forwarding each one's own size let the last
// win, and a narrower window then drew every row wrapped, lines overlapping.
func (r *Relay) FromViewer(sessionID uint64, v Viewer, f wire.Frame) error {
	r.mu.RLock()
	machineID := r.machines[sessionID]
	r.mu.RUnlock()
	if machineID == 0 {
		return ErrSessionNotHere
	}

	// Only input and resize may travel this way. A viewer must not be able to
	// synthesise output or an exit, which would let one browser lie to every
	// other viewer of the same session.
	switch f.Type {
	case wire.TypeInput:
	case wire.TypeResize:
		var size wire.Resize
		// A malformed one is passed on for the daemon to report, as before.
		if err := json.Unmarshal(f.Payload, &size); err != nil || size.Cols == 0 || size.Rows == 0 {
			break
		}
		defer r.turns.lock(sessionID)()
		r.mu.Lock()
		vs := r.viewers[sessionID]
		_, attached := vs[v]
		if attached {
			vs[v] = size
		}
		size = smallest(vs)
		r.mu.Unlock()
		// A viewer already detached has no say in the size.
		if !attached {
			return nil
		}
		return dropUnchecked(r.resize(machineID, sessionID, size))
	default:
		return errViewerInput
	}
	return dropUnchecked(r.registry.Send(machineID, f))
}

// dropUnchecked lets go what a viewer sent while the machine could not be
// checked: an error would close the terminal.
func dropUnchecked(err error) error {
	if errors.Is(err, errNotChecked) {
		return nil
	}
	return err
}

// resize tells the daemon a session's terminal size, and again later where it
// could not: no window need change for it to be asked. The session's turn is
// held.
func (r *Relay) resize(machineID int64, sessionID uint64, size wire.Resize) error {
	b, _ := json.Marshal(size) // two integers: it cannot fail
	err := r.registry.Send(machineID, wire.Frame{Type: wire.TypeResize, SessionID: sessionID, Payload: b})
	r.mu.Lock()
	defer r.mu.Unlock()
	if err == nil {
		r.stopResizing(sessionID)
		return nil
	}
	if r.unsized[sessionID] == nil {
		r.unsized[sessionID] = time.AfterFunc(checkedFor, func() {
			defer recovery.Log("[terminal] sending a size again")
			r.resizeAgain(sessionID)
		})
	}
	return err
}

// resizeAgain sends a size that could not be sent, as it is by now, while
// somebody watches.
func (r *Relay) resizeAgain(sessionID uint64) {
	defer r.turns.lock(sessionID)()
	r.mu.Lock()
	machineID, size := r.machines[sessionID], smallest(r.viewers[sessionID])
	unsized := r.stopResizing(sessionID)
	r.mu.Unlock()
	if unsized && size != (wire.Resize{}) {
		_ = r.resize(machineID, sessionID, size)
	}
}

// smallest is the size that fits every window that has reported one: the
// fewest columns and, separately, the fewest rows. Zero when none has.
func smallest(vs map[Viewer]wire.Resize) wire.Resize {
	var out wire.Resize
	for _, s := range vs {
		if s.Cols == 0 || s.Rows == 0 {
			continue
		}
		if out.Cols == 0 || s.Cols < out.Cols {
			out.Cols = s.Cols
		}
		if out.Rows == 0 || s.Rows < out.Rows {
			out.Rows = s.Rows
		}
	}
	return out
}

// SendInput writes bytes into a session's terminal on the server's own behalf.
//
// Separate from [Relay.FromViewer] deliberately. That path answers "may this
// browser send this frame", and its bookkeeping — `r.machines[sessionID]` — is
// only populated when somebody *attaches*. A server-originated write has no
// viewer and usually no attach: it is sent to a session that is running on a
// machine whose socket this instance holds, whether or not anyone is watching.
// Routing it through the viewer path would mean either weakening that check or
// faking an attach, and both are worse than one honest extra method.
//
// The daemon needs no attach either — it writes input to any *running*
// session's PTY — so the only thing that has to be true is that this instance
// holds the machine, which [Registry.Send] answers.
func (r *Relay) SendInput(machineID int64, sessionID uint64, data []byte) error {
	f, err := wire.SessionFrame(wire.TypeInput, sessionID, data)
	if err != nil {
		return err
	}
	return r.registry.Send(machineID, f)
}

// Viewers is how many people are watching a session.
func (r *Relay) Viewers(sessionID uint64) int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.viewers[sessionID])
}

func (r *Relay) control(machineID int64, op wire.Op, body any) error {
	return r.controlBy(r.registry.Send, machineID, op, body)
}

func (r *Relay) controlBy(send func(int64, wire.Frame) error, machineID int64, op wire.Op, body any) error {
	b, err := jsonMarshal(body)
	if err != nil {
		return err
	}
	f, err := wire.ControlFrame(wire.Control{Op: op, Body: b})
	if err != nil {
		return err
	}
	return send(machineID, f)
}

// rate counts frames on a connection or bytes on a watched terminal.
type rate struct {
	mu           sync.Mutex
	windowStart  time.Time
	used, egress int
}

func (r *rate) allow(n, limit int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.roll()
	if r.used <= limit {
		r.used += n
	}
	return r.used <= limit
}

// allowCopies bounds both a terminal's stream and all its copies.
func (r *rate) allowCopies(n, copies int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.roll()
	cost := (wire.HeaderSize + n) * copies
	if r.used+n > RateLimit || r.egress+cost > maxSessionEgress {
		return false
	}
	r.used += n
	r.egress += cost
	return true
}

// roll starts a new window once the last has passed. mu is held.
func (r *rate) roll() {
	if now := time.Now(); now.Sub(r.windowStart) >= RateWindow {
		r.windowStart, r.used, r.egress = now, 0, 0
	}
}

// Deliver routes a correlated reply from a daemon to whatever backend request
// is waiting for it, such as an on-demand acp-gateway lookup. See
// [Registry.Deliver].
func (r *Relay) Deliver(c wire.Control) bool {
	return r.registry.Deliver(c)
}

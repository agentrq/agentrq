// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"container/list"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// delivery is one message for a task, stamped with where it fell in the
// stream of events so a cancel only stops what was queued before it; or a
// restart of the task's session, which takes a turn's place so it never runs
// during one.
type delivery struct {
	taskID      int64
	content     string
	attachments []agentlink.Attachment
	messages    []int64 // the person's messages it holds
	seq         uint64
	at          time.Time // when it was handed over
	restart     bool
	command     string             // content as typed, for when it opens with a command of the agent's; "" for no such message
	taken       *takenTurn         // the running turn this one is, taken over; nil for any other
	cut         *agentlink.CutTurn // the cut turn this one carries on; nil for a message
	asks        *agentlink.CutTurn // the question after an outage this one is, as marked; nil for any other
	told        int64              // the note whose denial its prompt tells the agent of; 0 for none
	offer       bool               // a task not yet started (agentlink.WithTaskOffer)
	check       bool               // the server's status check (agentlink.WithStatusCheck)
	brief       string             // what the offered task asks
}

// chain is a task's turns: one running or waiting for the slot, the rest
// parked behind it. A parked delivery holds no place in the FIFO, so a chatty
// task cannot crowd out the others (the gateway's runTurnForTask rule). The
// repeat guard and the cancel mark live here too, and go with the chain: both
// only matter while the task has a turn queued or running, so nothing about a
// finished task is kept.
type chain struct {
	parked     []delivery
	last       string // the content of the task's last delivery
	cancelled  uint64 // seq of the task's last cancel, 0 for none
	offered    uint64 // seq of the task's offer in this chain, 0 for none
	brief      string // what that offer asked
	restarting bool   // a restart is queued and has not started
}

// turnQueue decides which turn runs when: one at a time, since a workspace's
// agent works on one task at a time. Waiting turns are a FIFO (container/list:
// O(1) push and pop); chains are a map keyed by task id, so it holds exactly
// the tasks with a turn queued or running.
type turnQueue struct {
	mu      sync.Mutex
	active  int
	waiting *list.List // of delivery
	chains  map[int64]*chain
	seq     uint64
	start   func(delivery) // runs a turn on its own goroutine
	room    func()         // the slot is free with nothing waiting: ask for work
}

func newTurnQueue(start func(delivery), room func()) *turnQueue {
	return &turnQueue{waiting: list.New(), chains: map[int64]*chain{}, start: start, room: room}
}

// deliver queues a message. A byte-identical repeat of a task's last message
// while that task is still queued or running is dropped: the poller re-pushes
// pending tasks every minute by design. A person's own second "yes" is none.
// typed is the content as the person typed it, if it may be a command.
func (q *turnQueue) deliver(taskID int64, content, typed string, messages []int64, attachments ...agentlink.Attachment) {
	q.queue(delivery{taskID: taskID, content: content, command: typed, messages: messages, attachments: attachments})
}

// carryOn queues a cut turn's carrying on, as deliver queues a message. Its
// prompt is made when it comes up; until then this tells it from a message.
func (q *turnQueue) carryOn(t agentlink.CutTurn) {
	q.queue(delivery{taskID: t.TaskID, content: "carry on", cut: &t})
}

// takeOver puts a turn already running in the slot. Only on a queue that has
// had nothing yet: the turn never waits.
func (q *turnQueue) takeOver(t *takenTurn) uint64 {
	return q.queue(delivery{taskID: t.turn.TaskID, taken: t})
}

// deliverWritten queues a message the person wrote at at, before there was a
// link to hand it to. typed is it without the task named in front.
func (q *turnQueue) deliverWritten(taskID int64, content, typed string, m agentlink.Message) {
	q.queue(delivery{taskID: taskID, content: content, command: typed, at: m.At, messages: []int64{m.ID}, attachments: m.Attachments})
}

// queue reports the delivery's place, 0 for a repeat dropped.
func (q *turnQueue) queue(d delivery) uint64 {
	if d.at.IsZero() {
		d.at = time.Now()
	}
	d.at = d.at.UTC().Truncate(time.Microsecond) // as every database keeps it, to be compared
	taskID, content := d.taskID, d.content
	q.mu.Lock()
	ch := q.chains[taskID]
	if ch != nil && ch.last == content && len(d.messages) == 0 {
		q.mu.Unlock()
		return 0
	}
	// A second copy of an offer still held would run as a turn of its own. One
	// after a Stop, or asking something else, is taken.
	if d.offer && ch != nil && ch.offered > 0 && ch.offered >= ch.cancelled && d.brief == ch.brief {
		q.mu.Unlock()
		return 0
	}
	q.seq++
	d.seq = q.seq
	if ch != nil {
		if d.offer {
			ch.offered, ch.brief = d.seq, d.brief
		}
		ch.last = content
		ch.parked = append(ch.parked, d)
		q.mu.Unlock()
		return d.seq
	}
	q.chains[taskID] = &chain{last: content}
	if d.offer {
		q.chains[taskID].offered, q.chains[taskID].brief = d.seq, d.brief
	}
	q.waiting.PushBack(d)
	toStart := q.fillLocked()
	q.mu.Unlock()
	q.launch(toStart)
	return d.seq
}

// restartAfter queues a restart of a task's session behind whatever the task
// has running or waiting. One restart not yet started covers any number of
// switches: it puts the session on what was picked last.
func (q *turnQueue) restartAfter(taskID int64) {
	q.mu.Lock()
	ch := q.chains[taskID]
	if ch != nil && ch.restarting {
		q.mu.Unlock()
		return
	}
	q.seq++
	d := delivery{taskID: taskID, seq: q.seq, restart: true}
	if ch != nil {
		ch.restarting = true
		ch.parked = append(ch.parked, d)
		q.mu.Unlock()
		return
	}
	q.chains[taskID] = &chain{restarting: true}
	q.waiting.PushBack(d)
	toStart := q.fillLocked()
	q.mu.Unlock()
	q.launch(toStart)
}

// finish releases a finished turn's slot, moves its task's next parked
// message to the back of the FIFO, and starts the turn at its front.
func (q *turnQueue) finish(taskID int64) {
	q.mu.Lock()
	q.active--
	if ch := q.chains[taskID]; ch != nil {
		if len(ch.parked) > 0 {
			q.waiting.PushBack(ch.parked[0])
			ch.parked = ch.parked[1:]
		} else {
			delete(q.chains, taskID)
		}
	}
	toStart := q.fillLocked()
	idle := q.active == 0 && q.waiting.Len() == 0
	q.mu.Unlock()
	q.launch(toStart)
	if idle {
		q.room()
	}
}

// cancel records a cancel for a task and reports whether the task had a turn
// running or waiting. Deliveries queued before now are skipped when they come
// up; one queued after it runs. A task with nothing queued has nothing to
// skip, so nothing is recorded for it.
func (q *turnQueue) cancel(taskID int64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	ch := q.chains[taskID]
	if ch == nil {
		return false
	}
	q.seq++
	ch.cancelled = q.seq
	return true
}

// cancelTurn records a cancel for the delivery seq and none queued after it.
func (q *turnQueue) cancelTurn(taskID int64, seq uint64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if ch := q.chains[taskID]; ch != nil {
		ch.cancelled = max(ch.cancelled, seq+1)
	}
}

// dropChecks drops the status checks waiting behind the task's turn.
func (q *turnQueue) dropChecks(taskID int64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if ch := q.chains[taskID]; ch != nil {
		ch.parked = slices.DeleteFunc(ch.parked, func(d delivery) bool { return d.check })
	}
}

// behind lists the messages of the task's waiting behind its turn.
func (q *turnQueue) behind(taskID int64) []delivery {
	q.mu.Lock()
	defer q.mu.Unlock()
	ch := q.chains[taskID]
	if ch == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(ch.parked), func(d delivery) bool { return d.restart || d.seq <= ch.cancelled })
}

// cancelledSince reports whether the task was cancelled after delivery seq.
func (q *turnQueue) cancelledSince(taskID int64, seq uint64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	ch := q.chains[taskID]
	return ch != nil && ch.cancelled > seq
}

// free reports whether the slot is free with nothing waiting for it.
func (q *turnQueue) free() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.active == 0 && q.waiting.Len() == 0
}

// tasks lists the tasks with a turn queued or running.
func (q *turnQueue) tasks() []int64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.Collect(maps.Keys(q.chains))
}

func (q *turnQueue) owns(taskID int64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.chains[taskID] != nil
}

func (q *turnQueue) fillLocked() []delivery {
	var out []delivery
	for q.active == 0 && q.waiting.Len() > 0 {
		d := q.waiting.Remove(q.waiting.Front()).(delivery)
		if ch := q.chains[d.taskID]; d.restart && ch != nil {
			ch.restarting = false // a switch from now on needs a restart of its own
		}
		q.active++
		out = append(out, d)
	}
	return out
}

func (q *turnQueue) launch(ds []delivery) {
	for _, d := range ds {
		go q.start(d)
	}
}

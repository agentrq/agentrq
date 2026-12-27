// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// A person's message waits, in its row, until the agent is known to have it:
// the client answered a ping sent after it on the same stream, a native turn
// started with it, or the agent read it. What still waits when an agent is
// back is handed over again, so a message sent while its connection was down
// reaches it.

// WaitingMessages is where a workspace's messages wait for its agent.
type WaitingMessages interface {
	// Tasks lists the workspace's tasks with a message waiting.
	Tasks(ctx context.Context) ([]entity.Task, error)
	// Messages lists a task's waiting messages, oldest first.
	Messages(ctx context.Context, taskID int64) ([]entity.Message, error)
	// Read tells the page that the agent has these messages, which wait on.
	Read(taskID int64, ids []int64)
	// Given has these messages wait no more, and tells the page.
	Given(ctx context.Context, taskID int64, ids []int64) error
	// Hold has none of the task's messages wait any more, and marks each as
	// not delivered.
	Hold(ctx context.Context, taskID int64) error
}

// SetWaitingMessages gives the server where messages wait. Called before the
// server is handed out, never after.
func (ps *WorkspaceServer) SetWaitingMessages(w WaitingMessages) {
	ps.waiting, ps.handOverAge, ps.confirmTimeout = w, handOverAge, sessionPingTimeout
}

// handOverAge is how old a message is before it is handed over: the request
// that stored a newer one is about to push it.
const handOverAge = 2 * time.Second

// sent is a push that a client has not been seen to have yet.
type sent struct {
	stream uint64 // the push stream it went out on
	taskID int64
	ids    []int64
	// verdict is the answer to a permission request it was, instead.
	verdict *unheardVerdict
}

// confirming is the pushes of one session that a ping is to confirm.
type confirming struct {
	pending []sent
	asked   []sent // before the ping now on its way
}

// confirm has the client asked whether it has what was just pushed on its
// stream. One ping covers everything pushed before it.
func (ps *WorkspaceServer) confirm(sess *mcp.ServerSession, push sent) {
	if ps.waiting == nil || len(push.ids) == 0 && push.verdict == nil {
		return
	}
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	c := ps.confirming[sess.ID()]
	if c != nil {
		c.pending = append(c.pending, push)
		return
	}
	if ps.confirming == nil {
		ps.confirming = map[string]*confirming{}
	}
	c = &confirming{pending: []sent{push}}
	ps.confirming[sess.ID()] = c
	recovery.Go("mcp: confirming pushes", func() { ps.confirmAll(sess, c) })
}

func (ps *WorkspaceServer) confirmAll(sess *mcp.ServerSession, c *confirming) {
	over := func() {
		if ps.confirming[sess.ID()] == c { // not a newer push's
			delete(ps.confirming, sess.ID())
		}
	}
	defer func() { // over already, but after a panic
		ps.confirmingMu.Lock()
		defer ps.confirmingMu.Unlock()
		over()
	}()
	for {
		ps.confirmingMu.Lock()
		c.asked, c.pending = c.pending, nil
		if len(c.asked) == 0 {
			over() // or the next push would be added to a c nobody reads
			ps.confirmingMu.Unlock()
			return
		}
		asked := c.asked
		ps.confirmingMu.Unlock()

		// A client that never answers has what was written to it, or it would
		// be given every message for ever.
		has := sess.Reach(context.Background(), ps.confirmTimeout) == nil || !sess.Answered()
		stream := sess.PushStream()
		for _, s := range asked {
			if !has || s.stream != stream {
				continue // it may have been lost with the stream before
			}
			ps.given(context.Background(), s.taskID, s.ids)
			if s.verdict != nil {
				ps.hears(context.Background(), s.verdict)
			}
		}
	}
}

// pushes has these messages on their way until the returned func is called: a
// write to a bad connection can outlast handOverAge.
func (ps *WorkspaceServer) pushes(ids []int64) (done func()) {
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	if ps.pushing == nil {
		ps.pushing = map[int64]int{}
	}
	for _, id := range ids {
		ps.pushing[id]++
	}
	return func() {
		ps.confirmingMu.Lock()
		defer ps.confirmingMu.Unlock()
		for _, id := range ids {
			if ps.pushing[id]--; ps.pushing[id] == 0 {
				delete(ps.pushing, id)
			}
		}
	}
}

// onTheirWay is the messages being pushed, and those pushed whose confirmation
// is awaited, on a stream that is still its session's.
func (ps *WorkspaceServer) onTheirWay() []int64 {
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	ids := slices.Collect(maps.Keys(ps.pushing))
	if len(ps.confirming) == 0 {
		return ids
	}
	for sess := range ps.mcpServer.Sessions() {
		c := ps.confirming[sess.ID()]
		if c == nil {
			continue
		}
		stream := sess.PushStream()
		for _, s := range slices.Concat(c.asked, c.pending) {
			if s.stream == stream {
				ids = append(ids, s.ids...)
			}
		}
	}
	return ids
}

// AgentHasMessages records that the agent has these messages.
func (ps *WorkspaceServer) AgentHasMessages(ctx context.Context, taskID int64, ids []int64) {
	ps.given(context.WithoutCancel(ctx), taskID, ids)
}

// AgentReadsMessages has the page say no more that these messages are not with
// the agent. They are handed over again if its connection ends before its turn.
func (ps *WorkspaceServer) AgentReadsMessages(taskID int64, ids []int64) {
	if ps.waiting != nil {
		ps.waiting.Read(taskID, ids)
	}
}

func (ps *WorkspaceServer) given(ctx context.Context, taskID int64, ids []int64) {
	if ps.waiting == nil || len(ids) == 0 {
		return
	}
	if err := ps.waiting.Given(ctx, taskID, ids); err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not record that the agent has a message; it is given again")
	}
}

func (ps *WorkspaceServer) holdWaiting(ctx context.Context, taskID int64) {
	if ps.waiting == nil {
		return
	}
	if err := ps.waiting.Hold(context.WithoutCancel(ctx), taskID); err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not mark the messages waiting for the agent as not delivered")
	}
}

// unseenIn is the ids of the messages the agent does not have: those that wait,
// and those a Stop held. Once it reads one, sending it would give it twice.
func unseenIn(messages []entity.Message) (ids []int64) {
	for _, m := range messages {
		if m.WaitsForAgent || m.NotDelivered {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

// waitingIn is the ids of the messages that wait for the agent.
func waitingIn(messages []entity.Message) (ids []int64) {
	for _, m := range messages {
		if m.WaitsForAgent {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

// handOverOnStream hands over what waits, as a session's push stream opens. A
// client never asked before is asked now: whether it answers pings decides
// whether an unanswered one means that it is gone.
func (ps *WorkspaceServer) handOverOnStream(sessID string) {
	if ps.waiting == nil {
		return
	}
	ps.handOverSoon()
	for sess := range ps.mcpServer.Sessions() {
		if sess.ID() == sessID && !sess.Answered() {
			recovery.Go("mcp: asking a new client", func() {
				_ = sess.Reach(context.Background(), ps.confirmTimeout)
			})
			return
		}
	}
}

// handOverSoon hands over what waits, once the requests that stored the newest
// of it have pushed it.
func (ps *WorkspaceServer) handOverSoon() {
	if ps.waiting == nil {
		return
	}
	time.AfterFunc(ps.handOverAge, func() {
		defer recovery.Log("mcp: handing over waiting messages")
		ctx := context.Background()
		tasks, err := ps.waiting.Tasks(ctx)
		if err != nil {
			zlog.Warn().Err(err).Int64("workspace_id", ps.workspaceID).Msg("could not list the tasks with messages waiting for the agent")
		}
		ps.handOverMu.Lock()
		defer ps.handOverMu.Unlock()
		// One that is back starts anew the next time it is gone.
		maps.DeleteFunc(ps.away, func(_ int64, a away) bool { return ps.agentAttached(a.agentID) })
		ps.handOverAll(ctx, tasks)
	})
}

// HandOver gives the agent the messages waiting for it on these tasks of the
// workspace, unless they are on their way or its turn is to have them. It does
// nothing while another is still at it.
func (ps *WorkspaceServer) HandOver(ctx context.Context, tasks []entity.Task) {
	if ps.handOverMu.TryLock() {
		defer ps.handOverMu.Unlock()
		ps.handOverAll(ctx, tasks)
	}
}

// handOverAll is called with handOverMu held.
func (ps *WorkspaceServer) handOverAll(ctx context.Context, tasks []entity.Task) {
	if ps.waiting == nil || len(tasks) == 0 {
		return
	}
	for _, t := range tasks {
		// At each: a push to a bad connection can take a minute.
		if !ps.takesMessages() {
			return
		}
		ps.handOver(ctx, t, 0)
	}
}

// takesMessages reports whether there is an agent to hand messages to, and this
// server is still the one to.
func (ps *WorkspaceServer) takesMessages() bool {
	select {
	case <-ps.done:
		return false // another server may have the workspace now
	default:
	}
	ps.metadataMu.RLock()
	archived := ps.archivedAt != nil
	ps.metadataMu.RUnlock()
	return !archived && ps.IsAgentConnected()
}

// handOverWith hands over the message ctx holds, just stored, behind the older
// ones of its task that still wait: pushed alone, it would arrive before them.
// False when there are none, or none can be handed over now.
func (ps *WorkspaceServer) handOverWith(ctx context.Context, taskID int64) bool {
	ids := agentlink.MessagesOf(ctx)
	if ps.waiting == nil || len(ids) != 1 || !ps.handOverMu.TryLock() {
		return false // a hand-over's own push comes here too, with the lock held
	}
	defer ps.handOverMu.Unlock()
	if !ps.takesMessages() {
		return false
	}
	t, err := ps.taskRow(ctx, taskID)
	return err == nil && ps.handOver(ctx, t, ids[0])
}

// handOver gives the agent a task's waiting messages. with is a message just
// stored that goes only behind others, 0 for none: it reports whether that one
// went too. One that does not wait, as an approval, is still to be pushed.
// Called with handOverMu held.
func (ps *WorkspaceServer) handOver(ctx context.Context, t entity.Task, with int64) bool {
	if t.Status == "notstarted" || t.Status == "cron" {
		return false // offered whole, once it is its turn
	}
	if _, held := ps.linkHolding(t.ID); held || ps.waitsToCarryOn(ctx, t.ID) || ps.awaitsItsAgent(t) {
		return false // they are queued behind its turn, or carried on with it
	}
	// Before the read too: one confirmed after it still waits in what was read.
	pushed := ps.onTheirWay()
	messages, err := ps.waiting.Messages(ctx, t.ID)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", t.ID).Msg("could not read the messages waiting for the agent")
		return false
	}
	pushed = append(pushed, ps.onTheirWay()...)
	messages = slices.DeleteFunc(messages, func(m entity.Message) bool {
		return m.ID != with && (time.Since(m.CreatedAt) < ps.handOverAge || slices.Contains(pushed, m.ID))
	})
	went := slices.ContainsFunc(messages, func(m entity.Message) bool { return m.ID == with })
	if len(messages) == 0 || went && len(messages) == 1 {
		return false
	}
	// Read after its messages: one that reopens a task is stored first.
	if ps.getTask != nil {
		if t, err = ps.getTask(ctx, t.ID); err != nil {
			zlog.Warn().Err(err).Int64("task_id", t.ID).Msg("could not read a task with messages waiting for the agent")
			return false
		}
	}
	if t.Assignee != "agent" || !isOpen(t) {
		ps.given(ctx, t.ID, waitingIn(messages)) // nobody is to have them
		return false
	}
	left := max(0, len(messages)-carryOnMessages)
	older, messages := messages[:left], messages[left:]
	for len(messages) > 0 {
		// One that may be a slash command goes by itself: it is one only at the
		// start of a prompt.
		n := 1
		if typed := typedCommand(messages[0]); typed != "" {
			ps.handOverCommand(ctx, t, messages[0], typed)
		} else {
			for n < len(messages) && typedCommand(messages[n]) == "" {
				n++
			}
			ps.handOverMessages(ctx, t, older, messages[:n])
			older = nil
		}
		messages = messages[n:]
	}
	return went
}

// staleAfter is how old a message is before the agent is told so, and a slash
// command no longer runs by itself.
const staleAfter = 24 * time.Hour

// away is since when a task's agent has been seen to be missing.
type away struct {
	agentID int64
	since   time.Time
}

// awaitsItsAgent reports whether the task names an agent that is not here and
// may be on its way back: a push would give its task to another. Called with
// handOverMu held.
func (ps *WorkspaceServer) awaitsItsAgent(t entity.Task) bool {
	if ps.agentAttached(t.ChosenAgentID) {
		delete(ps.away, t.ID)
		return false
	}
	if a := ps.away[t.ID]; a.agentID == t.ChosenAgentID {
		return time.Since(a.since) < reconnectGrace
	}
	if ps.away == nil {
		ps.away = map[int64]away{}
	}
	ps.away[t.ID] = away{t.ChosenAgentID, time.Now()}
	return true
}

// typedCommand is a message as it was typed, if it may be a slash command: not
// one from Slack, a click on a card or a follow-up, which never are when pushed.
func typedCommand(m entity.Message) string {
	typed := strings.TrimLeft(m.Text, " \t\r\n")
	if !strings.HasPrefix(typed, "/") || time.Since(m.CreatedAt) >= staleAfter || m.Sender != "human" {
		return ""
	}
	var from struct {
		Click    json.RawMessage `json:"a2uiAction"`
		FollowUp bool            `json:"followUp"`
	}
	if _ = json.Unmarshal(m.MetadataJSON, &from); from.Click != nil || from.FollowUp {
		return ""
	}
	if atts := formatAttachments(m.Attachments); atts != "" {
		typed += "\n" + atts
	}
	return typed
}

func (ps *WorkspaceServer) handOverCommand(ctx context.Context, t entity.Task, m entity.Message, typed string) {
	if !ps.AgentCommands().Opens(typed) {
		// A native agent may still advertise it before its turn starts.
		ps.handOverMessages(agentlink.WithTyped(ctx, typed), t, nil, []entity.Message{m})
		return
	}
	ps.SendChannelNotification(agentlink.WithMessages(ctx, m.ID), t.ID, typed, m.Attachments...)
}

// Sending keeps a message off the hand-over until done is called, from before
// it is made to wait again: it is older than any hand-over lets be.
func (ps *WorkspaceServer) Sending(messageID int64) (done func()) {
	return ps.pushes([]int64{messageID})
}

// SendHeld gives the agent a message a Stop had held, as the kind it was: only
// one that may be a command typed is run as one, and a click keeps its action.
func (ps *WorkspaceServer) SendHeld(ctx context.Context, taskID int64, m entity.Message, reopened bool) {
	content := fmt.Sprintf("[Reply to task %s] %s", monoflake.ID(taskID).String(), m.Text)
	if atts := formatAttachments(m.Attachments); atts != "" {
		content += "\n" + atts
	}
	if typed := typedCommand(m); typed != "" {
		if ps.AgentCommands().Opens(typed) {
			content = typed
		} else {
			// A native agent may still advertise it before its turn starts.
			ctx = agentlink.WithTyped(ctx, typed)
		}
	}
	var from struct {
		Click map[string]any `json:"a2uiAction"`
	}
	if _ = json.Unmarshal(m.MetadataJSON, &from); from.Click != nil {
		if c, _ := from.Click["context"].(map[string]any); len(c) == 0 {
			delete(from.Click, "context")
		}
		b, _ := json.Marshal(from.Click)
		content += "\n[A2UI action] " + string(b)
	}
	if reopened {
		content += "\n" + entity.TaskReopenedNotice
	}
	ps.SendChannelNotification(agentlink.WithMessages(ctx, m.ID), taskID, content, m.Attachments...)
}

// handOverMessages gives the agent messages, and says that the older ones wait.
func (ps *WorkspaceServer) handOverMessages(ctx context.Context, t entity.Task, older, messages []entity.Message) {
	ids := waitingIn(slices.Concat(older, messages))
	var files []entity.Attachment
	for _, m := range messages {
		files = append(files, m.Attachments...)
	}
	note := ""
	if len(older) > 0 {
		note = fmt.Sprintf(" %d older ones are left out: read the task's conversation for them.", len(older))
	}
	if age := time.Since(messages[0].CreatedAt); age >= staleAfter {
		note += fmt.Sprintf(" The oldest here is from %d day(s) ago: check what has changed since before you act on it.", int(age/(24*time.Hour)))
	}
	if t.Status == "ongoing" { // which one of them may have made it
		note += " The task is ongoing: mark it completed when done."
	}
	ps.SendChannelNotification(agentlink.WithMessages(ctx, ids...), t.ID,
		fmt.Sprintf(missedMessages, monoflake.ID(t.ID).String(), note, promptMessages(messages)), files...)
}

// missedMessages is what an agent is sent with the messages of a task it may
// have missed.
const missedMessages = "[Reply to task %s] These messages were sent while your connection may have been down. " +
	"You may have one already: do not act on it twice.%s\n%s"

// listWaitedOn lists these workspaces' tasks with a message waiting.
type listWaitedOn = func(ctx context.Context, workspaceIDs []int64) ([]entity.Task, error)

// StartWaitingCheck looks every minute for messages waiting for an agent that
// is connected here, with one read, list, for all of them.
func (m *Manager) StartWaitingCheck(ctx context.Context, list listWaitedOn) {
	interval := pollInterval
	recovery.Go("mcp: checking for waiting messages", func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.handOverWaiting(ctx, list)
			}
		}
	})
}

func (m *Manager) handOverWaiting(ctx context.Context, list listWaitedOn) {
	defer recovery.Log("mcp: handing over waiting messages")
	m.mu.RLock()
	var ids []int64
	for id, srv := range m.servers {
		if srv != nil && srv.IsAgentConnected() {
			ids = append(ids, id)
		}
	}
	m.mu.RUnlock()
	tasks, err := list(ctx, ids)
	if err != nil {
		zlog.Warn().Err(err).Msg("could not list the tasks with messages waiting for an agent")
		return
	}
	of := map[int64][]entity.Task{}
	for _, t := range tasks {
		of[t.WorkspaceID] = append(of[t.WorkspaceID], t)
	}
	for workspaceID, tasks := range of {
		m.mu.RLock()
		srv := m.servers[workspaceID]
		m.mu.RUnlock()
		if srv != nil {
			// On its own: a write to a dead connection can take a minute.
			recovery.Go("mcp: handing over waiting messages", func() { srv.HandOver(ctx, tasks) })
		}
	}
}

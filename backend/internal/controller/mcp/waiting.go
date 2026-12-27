// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"fmt"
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
	// Given has these messages wait no more, and tells the page.
	Given(ctx context.Context, taskID int64, ids []int64) error
	// Drop has none of the task's messages wait any more.
	Drop(ctx context.Context, taskID int64) error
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
				ps.forgetVerdicts(func(v *unheardVerdict) bool { return v == s.verdict })
			}
		}
	}
}

// onItsWay reports whether a message is pushed and its confirmation awaited, on
// a stream that is still its session's.
func (ps *WorkspaceServer) onItsWay(id int64) bool {
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	if len(ps.confirming) == 0 {
		return false
	}
	for sess := range ps.mcpServer.Sessions() {
		c := ps.confirming[sess.ID()]
		if c == nil {
			continue
		}
		stream := sess.PushStream()
		for _, s := range slices.Concat(c.asked, c.pending) {
			if s.stream == stream && slices.Contains(s.ids, id) {
				return true
			}
		}
	}
	return false
}

// AgentHasMessages records that the agent has these messages.
func (ps *WorkspaceServer) AgentHasMessages(ctx context.Context, taskID int64, ids []int64) {
	ps.given(context.WithoutCancel(ctx), taskID, ids)
}

func (ps *WorkspaceServer) given(ctx context.Context, taskID int64, ids []int64) {
	if ps.waiting == nil || len(ids) == 0 {
		return
	}
	if err := ps.waiting.Given(ctx, taskID, ids); err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not record that the agent has a message; it is given again")
	}
}

func (ps *WorkspaceServer) dropWaiting(ctx context.Context, taskID int64) {
	if ps.waiting == nil {
		return
	}
	if err := ps.waiting.Drop(context.WithoutCancel(ctx), taskID); err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not drop the messages waiting for the agent")
	}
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
	ps.metadataMu.RLock()
	archived := ps.archivedAt != nil
	ps.metadataMu.RUnlock()
	if archived || !ps.IsAgentConnected() {
		return
	}
	for _, t := range tasks {
		ps.handOver(ctx, t)
	}
}

func (ps *WorkspaceServer) handOver(ctx context.Context, t entity.Task) {
	if t.Status == "notstarted" || t.Status == "cron" {
		return // offered whole, once it is its turn
	}
	if _, held := ps.linkHolding(t.ID); held || ps.waitsToCarryOn(ctx, t.ID) || ps.awaitsItsAgent(t) {
		return // they are queued behind its turn, or carried on with it
	}
	messages, err := ps.waiting.Messages(ctx, t.ID)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", t.ID).Msg("could not read the messages waiting for the agent")
		return
	}
	messages = slices.DeleteFunc(messages, func(m entity.Message) bool {
		return time.Since(m.CreatedAt) < ps.handOverAge || ps.onItsWay(m.ID)
	})
	if len(messages) == 0 {
		return
	}
	// Read after its messages: one that reopens a task is stored first.
	if ps.getTask != nil {
		if t, err = ps.getTask(ctx, t.ID); err != nil {
			zlog.Warn().Err(err).Int64("task_id", t.ID).Msg("could not read a task with messages waiting for the agent")
			return
		}
	}
	if t.Assignee != "agent" || t.Status != "ongoing" && t.Status != "blocked" {
		ps.given(ctx, t.ID, waitingIn(messages)) // nobody is to have them
		return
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
}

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

// typedCommand is a message as it was typed, if it may be a slash command.
func typedCommand(m entity.Message) string {
	typed := strings.TrimLeft(m.Text, " \t\r\n")
	if !strings.HasPrefix(typed, "/") {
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

// StartWaitingCheck looks every minute for messages waiting for an agent that
// has a server here, with one read, list, for all of them.
func (m *Manager) StartWaitingCheck(ctx context.Context, list func(context.Context) ([]entity.Task, error)) {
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

func (m *Manager) handOverWaiting(ctx context.Context, list func(context.Context) ([]entity.Task, error)) {
	defer recovery.Log("mcp: handing over waiting messages")
	tasks, err := list(ctx)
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

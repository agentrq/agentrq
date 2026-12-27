// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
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
}

// confirming is the pushes of one session that a ping is to confirm.
type confirming struct {
	pending []sent
	asked   []sent // before the ping now on its way
}

// confirm has the client asked whether it has what was just pushed on its
// stream. One ping covers everything pushed before it.
func (ps *WorkspaceServer) confirm(sess *mcp.ServerSession, stream uint64, taskID int64, ids []int64) {
	if ps.waiting == nil || len(ids) == 0 {
		return
	}
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	c := ps.confirming[sess.ID()]
	if c != nil {
		c.pending = append(c.pending, sent{stream, taskID, ids})
		return
	}
	if ps.confirming == nil {
		ps.confirming = map[string]*confirming{}
	}
	c = &confirming{pending: []sent{{stream, taskID, ids}}}
	ps.confirming[sess.ID()] = c
	recovery.Go("mcp: confirming pushes", func() { ps.confirmAll(sess, c) })
}

func (ps *WorkspaceServer) confirmAll(sess *mcp.ServerSession, c *confirming) {
	defer func() { // empty already, but after a panic
		ps.confirmingMu.Lock()
		delete(ps.confirming, sess.ID())
		ps.confirmingMu.Unlock()
	}()
	for {
		ps.confirmingMu.Lock()
		c.asked, c.pending = c.pending, nil
		if len(c.asked) == 0 {
			delete(ps.confirming, sess.ID()) // or the next push would be added to a c nobody reads
			ps.confirmingMu.Unlock()
			return
		}
		asked := c.asked
		ps.confirmingMu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), ps.confirmTimeout)
		// A client that never answers has what was written to it, or it would
		// be given every message for ever.
		has := sess.Reached(ctx) || !sess.Answered()
		cancel()
		stream := sess.PushStream()
		for _, s := range asked {
			if has && s.stream == stream { // else it may have been lost with the stream before
				ps.given(context.Background(), s.taskID, s.ids)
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
				ctx, cancel := context.WithTimeout(context.Background(), ps.confirmTimeout)
				defer cancel()
				sess.Reached(ctx)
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
		ps.HandOver(ctx, tasks)
	})
}

// HandOver gives the agent the messages waiting for it on these tasks of the
// workspace, unless they are on their way or its turn is to have them.
func (ps *WorkspaceServer) HandOver(ctx context.Context, tasks []entity.Task) {
	if ps.waiting == nil || len(tasks) == 0 {
		return
	}
	ps.metadataMu.RLock()
	archived := ps.archivedAt != nil
	ps.metadataMu.RUnlock()
	if archived || !ps.IsAgentConnected() {
		return
	}
	ps.handOverMu.Lock()
	defer ps.handOverMu.Unlock()
	for _, t := range tasks {
		ps.handOver(ctx, t)
	}
}

func (ps *WorkspaceServer) handOver(ctx context.Context, t entity.Task) {
	switch {
	case t.Status == "notstarted" || t.Status == "cron":
		return // offered whole, once it is its turn
	case t.Assignee != "agent" || t.Status != "ongoing" && t.Status != "blocked":
		ps.dropWaiting(ctx, t.ID)
		return
	}
	if _, held := ps.linkHolding(t.ID); held || ps.waitsToCarryOn(ctx, t.ID) {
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
	ids := waitingIn(messages)
	left := max(0, len(messages)-carryOnMessages)
	messages = messages[left:]
	var files []entity.Attachment
	for i := range messages {
		messages[i].Text = firstRunes(messages[i].Text, carryOnMessageRunes)
		files = append(files, messages[i].Attachments...)
	}
	b, _ := json.Marshal(conversationItems(messages))
	older := ""
	if left > 0 {
		older = fmt.Sprintf(" %d older ones are left out: read the task's conversation for them.", left)
	}
	ps.SendChannelNotification(agentlink.WithMessages(ctx, ids...), t.ID,
		fmt.Sprintf(missedMessages, monoflake.ID(t.ID).String(), older, b), files...)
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
			srv.HandOver(ctx, tasks)
		}
	}
}

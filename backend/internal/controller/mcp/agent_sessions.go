// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// AgentSessionStore keeps the agent session each task of the workspace last
// ran on, across reconnects and restarts.
type AgentSessionStore interface {
	Get(ctx context.Context, taskID int64, agent string) (agentlink.Session, bool, error)
	Save(ctx context.Context, taskID int64, s agentlink.Session) error
	SetTurn(ctx context.Context, taskID int64, at time.Time) (bool, error)
	CutTurns(ctx context.Context, agent string) ([]agentlink.CutTurn, error)
	MovableTurns(ctx context.Context, agent string) ([]agentlink.CutTurn, error)
	StartCarryOn(ctx context.Context, t agentlink.CutTurn, at time.Time) (bool, error)
	RaiseCarryOns(ctx context.Context, taskID int64, atLeast int) error
	Turn(ctx context.Context, taskID int64) (agentlink.CutTurn, bool, error)
	MarkedTurns(ctx context.Context) ([]agentlink.MarkedTurn, error)
	TakeOver(ctx context.Context, t agentlink.CutTurn) (bool, error)
	EndTurn(ctx context.Context, t agentlink.CutTurn) (bool, error)
	StartQuestion(ctx context.Context, taskID int64, at time.Time) (bool, error)
	TurnCalls(ctx context.Context, t agentlink.CutTurn) (map[string][]agentlink.TakenCall, error)
	Choice(ctx context.Context, taskID int64, agent string) (agentlink.Choice, bool)
	// AgentID is the id a task names an agent by: its name's.
	AgentID(name string) int64
	// NameTaskAgent records the agent that took up a task still naming from
	// (0: none).
	NameTaskAgent(ctx context.Context, taskID, from int64, agent string) error
}

// SetAgentSessions gives the server where a native agent's sessions are
// kept. Called before the server is handed out, never after.
func (ps *WorkspaceServer) SetAgentSessions(store AgentSessionStore) {
	ps.agentSessions = store
}

// AgentSession is the session a task last ran on with agent, false when
// none is kept, or it was another agent's.
func (ps *WorkspaceServer) AgentSession(ctx context.Context, taskID int64, agent string) (agentlink.Session, bool, error) {
	if ps.agentSessions == nil {
		return agentlink.Session{}, false, nil
	}
	return ps.agentSessions.Get(ctx, taskID, agent)
}

// AgentChoice is the model and reasoning level a task was created to run on
// with the agent going by names (the name it gave, the id it was started as:
// a task names it by either), false when it was created with no choice, or
// for another agent.
func (ps *WorkspaceServer) AgentChoice(ctx context.Context, taskID int64, names ...string) (agentlink.Choice, bool) {
	if ps.agentSessions == nil {
		return agentlink.Choice{}, false
	}
	for _, name := range names {
		if name == "" {
			continue
		}
		if c, ok := ps.agentSessions.Choice(ctx, taskID, name); ok {
			return c, true
		}
	}
	return agentlink.Choice{}, false
}

// SaveAgentSession keeps the session a task runs on. Best-effort: a session
// not kept only costs the agent its context after the next restart.
func (ps *WorkspaceServer) SaveAgentSession(ctx context.Context, taskID int64, s agentlink.Session) {
	if ps.agentSessions == nil {
		return
	}
	if err := ps.agentSessions.Save(ctx, taskID, s); err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not keep the task's agent session")
	}
}

// HandleAgentSessionState tells the open pages that a task's session is being
// taken up again, or is ready for its turn. It is only ever live: a page
// opened meanwhile learns nothing, and the next turn's own signs take over.
func (ps *WorkspaceServer) HandleAgentSessionState(_ context.Context, _ string, taskID int64, state string) {
	ps.bus.Publish(ps.workspaceID, ps.userID, eventbus.Event{
		Type: "agent.session",
		Payload: map[string]any{
			"workspaceId": monoflake.ID(ps.workspaceID).String(),
			"taskId":      monoflake.ID(taskID).String(),
			"state":       state,
		},
	})
}

// MarkAgentTurn records a turn on a task's session, whose message was handed
// over at at, or with a zero its end. Best-effort: a mark not written only
// loses a cut turn's carrying on. It reports whether it was written: not for a
// task with no session kept.
func (ps *WorkspaceServer) MarkAgentTurn(ctx context.Context, taskID int64, at time.Time) bool {
	if ps.agentSessions == nil {
		return false
	}
	kept, err := ps.agentSessions.SetTurn(ctx, taskID, at)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Bool("running", !at.IsZero()).Msg("could not mark the task's agent turn")
	}
	return kept
}

// CutAgentTurns lists the ongoing tasks whose turn on agent's sessions was cut
// off before it could end, for the link linkID to carry on with. A task
// another attached link holds is still running there, not cut: a second
// gateway, or the old connection in its grace window, keeps it.
func (ps *WorkspaceServer) CutAgentTurns(ctx context.Context, linkID, agent string) ([]agentlink.CutTurn, error) {
	if ps.agentSessions == nil {
		return nil, nil
	}
	cut, err := ps.agentSessions.CutTurns(ctx, agent)
	return ps.notElsewhere(linkID, cut, err)
}

// MovableAgentTurns is CutAgentTurns for the turns the link linkID may take
// over while they run. The agent may have closed the task in the turn: it still
// has its last words to say, and a message that waits behind it to be given.
func (ps *WorkspaceServer) MovableAgentTurns(ctx context.Context, linkID, agent string) ([]agentlink.CutTurn, error) {
	if ps.agentSessions == nil {
		return nil, nil
	}
	movable, err := ps.agentSessions.MovableTurns(ctx, agent)
	return ps.notElsewhere(linkID, movable, err)
}

// notElsewhere leaves out the turns of tasks another attached link holds.
func (ps *WorkspaceServer) notElsewhere(linkID string, turns []agentlink.CutTurn, err error) ([]agentlink.CutTurn, error) {
	if err != nil {
		zlog.Warn().Err(err).Msg("could not list the agent's running turns")
	}
	links := ps.agentLinks()
	return slices.DeleteFunc(turns, func(t agentlink.CutTurn) bool {
		for _, l := range links {
			if owns, _ := l.Dispatch(t.TaskID); owns && l.ID() != linkID {
				return true
			}
		}
		return false
	}), err
}

// waitsToCarryOn is whether an attached agent is to carry the task's cut turn
// on by itself, having none queued or running for it yet. With an error that is
// not known: a message given meanwhile would end the cut turn.
func (ps *WorkspaceServer) waitsToCarryOn(ctx context.Context, taskID int64) (bool, error) {
	if _, held := ps.linkHolding(taskID); held {
		return false, nil
	}
	for _, l := range ps.agentLinks() {
		info := ps.reportedAgent(l.ID())
		if info == nil || info.Name == "" {
			continue
		}
		cut, err := ps.CutAgentTurns(ctx, l.ID(), info.Name)
		if err != nil {
			return false, err
		}
		if slices.ContainsFunc(cut, func(t agentlink.CutTurn) bool { return t.TaskID == taskID }) {
			return true, nil
		}
	}
	return false, nil
}

// mayCarryOn is waitsToCarryOn, or that it is not known.
func (ps *WorkspaceServer) mayCarryOn(ctx context.Context, taskID int64) bool {
	waits, err := ps.waitsToCarryOn(ctx, taskID)
	return waits || err != nil
}

// StartCarryOn counts a carry-on of the cut turn t, false when it is not to
// be run: the turn has ended since, another link or server took it, it could
// not be counted, which would leave it to be retried without a limit, or the
// workspace is archived, where the agent's answer would be refused.
func (ps *WorkspaceServer) StartCarryOn(ctx context.Context, t agentlink.CutTurn, at time.Time) bool {
	if ps.agentSessions == nil || ps.writable(ctx) != nil {
		return false
	}
	ok, err := ps.agentSessions.StartCarryOn(ctx, t, at)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", t.TaskID).Msg("could not count a carry-on of the task's cut turn")
		return false
	}
	return ok
}

const (
	// carryOnMessages is how many of a task's newest messages, and of the
	// person's own, an agent carrying it on is given.
	carryOnMessages = 10
	// The most runes given of one message, or of what goes with it, and of
	// the task's body: a prompt too long for the agent ends its turn.
	carryOnMessageRunes = 4000
	carryOnBodyRunes    = 32000
)

// CarryOnTask is a task and its newest messages, much as get answers them, for
// an agent that carries it on. What it leaves out it says, and never on the
// ground that the agent has it: what reached it before the cut is not known.
func (ps *WorkspaceServer) CarryOnTask(ctx context.Context, taskID int64) (string, error) {
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return "", err
	}
	slices.SortFunc(t.Messages, func(a, b entity.Message) int { return cmp.Compare(b.ID, a.ID) }) // newest first
	var newest []entity.Message
	all, persons := 0, 0
	for i := range t.Messages {
		m := &t.Messages[i]
		person := m.Sender != "agent"
		// One a Stop held is the person's to send, never a prompt's.
		if m.NotDelivered || !person && !inConversation(*m) {
			continue
		}
		// The person's go further back, or an agent that reports often
		// pushes one it never got out of the list.
		if all < carryOnMessages || (person && persons < carryOnMessages) {
			newest = append(newest, *m)
		}
		all++
		if person {
			persons++
		}
	}
	slices.Reverse(newest)
	t.Body = firstRunes(t.Body, carryOnBodyRunes)
	left := ""
	if all > len(newest) {
		left = fmt.Sprintf(" (%d older ones are left out: read them if you do not remember them)", all-len(newest))
	}
	ps.given(ctx, taskID, waitingIn(t.Messages)) // those left out too: it is told of them
	details, _ := ps.taskDetails(ctx, t)
	return taskIDLine(t) + details + "\n\nNewest messages" + left + ":\n" + promptMessages(newest), nil
}

// promptMessages is messages as JSON for a prompt, the long ones cut.
func promptMessages(messages []entity.Message) string {
	items := conversationItems(messages)
	for _, item := range items {
		for _, key := range []string{"text", "metadata"} {
			if s, ok := item[key].(string); ok {
				item[key] = firstRunes(s, carryOnMessageRunes)
			}
		}
	}
	b, _ := json.Marshal(items)
	return string(b)
}

// firstRunes is s, or its first n runes and how many are left out.
func firstRunes(s string, n int) string {
	if len(s) <= n || utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + fmt.Sprintf("… [%d more characters left out]", len(r)-n)
}

// inConversation is whether an agent's message is one to read, rather than a
// permission request, what a turn reports of itself, or a note on why it ended.
func inConversation(m entity.Message) bool {
	if strings.HasPrefix(m.Text, agentlink.NotePrefix) {
		return false
	}
	var meta struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(m.MetadataJSON, &meta)
	switch meta.Type {
	case "permission_request", MessageTypeAgentThought, MessageTypeAgentUsage, MessageTypeAgentNotice:
		return false
	}
	return true
}

// RaiseCarryOns counts a cut turn's carry-ons as at least atLeast.
func (ps *WorkspaceServer) RaiseCarryOns(ctx context.Context, taskID int64, atLeast int) {
	if ps.agentSessions == nil {
		return
	}
	if err := ps.agentSessions.RaiseCarryOns(ctx, taskID, atLeast); err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not slow the carry-ons of the task's cut turn")
	}
}

// taskAgentID is the agent a task names, by its name's id; 0 when it names
// none or cannot be read, and then any agent may have it, as before tasks
// named theirs.
func (ps *WorkspaceServer) taskAgentID(ctx context.Context, taskID int64) int64 {
	return ps.routedTask(ctx, taskID).ChosenAgentID
}

// routedTask is the task as pushes route it, empty when it names no agent
// because it cannot be read or there is no store. Only a not started task is
// claimed, since one already ongoing is some agent's, which may not have said
// so (it took the task up before tasks were named, or before a restart
// emptied held); only an ongoing agent task is taken over.
func (ps *WorkspaceServer) routedTask(ctx context.Context, taskID int64) entity.Task {
	if ps.agentSessions == nil || ps.getTask == nil {
		return entity.Task{}
	}
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return entity.Task{}
	}
	return t
}

// runsAgent reports whether an agent is the one agentID names, by the id it
// was started as or the name it gave: a task chosen in New Task is filed
// under the name. Every agent runs a task that names none.
func (ps *WorkspaceServer) runsAgent(info *agentlink.ClientInfo, agentID int64) bool {
	if agentID == 0 || ps.agentSessions == nil {
		return true
	}
	return info != nil && (ps.agentSessions.AgentID(info.Name) == agentID || ps.agentSessions.AgentID(info.Agent) == agentID)
}

// agentAttached reports whether the agent agentID names is attached here; a
// task naming none is anyone's, attached or not.
func (ps *WorkspaceServer) agentAttached(agentID int64) bool {
	if agentID == 0 || ps.agentSessions == nil {
		return true
	}
	return slices.ContainsFunc(ps.Agents(), func(a agentlink.AgentState) bool { return ps.runsAgent(&a.ClientInfo, agentID) })
}

// launchName is what a task names its agent by: the id it was started as,
// which a launch can start again, else the name it gave.
func launchName(info *agentlink.ClientInfo) string {
	if info == nil {
		return ""
	}
	return cmp.Or(info.Agent, info.Name)
}

// nameTaskAgent records the agent that took up a task, while the task names
// from (0: none), so its follow-ups go back to that agent rather than to
// whichever is free.
func (ps *WorkspaceServer) nameTaskAgent(ctx context.Context, taskID, from int64, info *agentlink.ClientInfo) {
	agent := launchName(info)
	if ps.agentSessions == nil || agent == "" {
		return
	}
	if err := ps.agentSessions.NameTaskAgent(ctx, taskID, from, agent); err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Str("agent", agent).Msg("could not record the agent that took up the task")
	}
}

// roomFor finds the agent a task can go to now, given the tasks ongoing: the
// agent it names, or for one naming none the first attached, while that agent
// has no task of its own ongoing. An ongoing task naming no agent is held
// against every one. With fewer than two agents attached the workspace is one
// lane, as it always was: room only while nothing is ongoing.
func (ps *WorkspaceServer) roomFor(taskAgentID int64, ongoing []entity.Task) (agentlink.ClientInfo, bool) {
	agents := ps.Agents()
	if len(agents) < 2 {
		if len(ongoing) > 0 || !ps.agentAttached(taskAgentID) {
			return agentlink.ClientInfo{}, false
		}
		if len(agents) == 1 {
			return agents[0].ClientInfo, true
		}
		return agentlink.ClientInfo{}, true
	}
	for _, a := range agents {
		if !ps.runsAgent(&a.ClientInfo, taskAgentID) {
			continue
		}
		if !slices.ContainsFunc(ongoing, func(t entity.Task) bool { return t.ChosenAgentID == 0 || ps.runsAgent(&a.ClientInfo, t.ChosenAgentID) }) {
			return a.ClientInfo, true
		}
	}
	return agentlink.ClientInfo{}, false
}

// ongoingTasks lists the agents' ongoing tasks but skipID; the human's own
// hold no agent's lane, as the poller counts them.
func (ps *WorkspaceServer) ongoingTasks(ctx context.Context, skipID int64) ([]entity.Task, error) {
	ongoing, err := ps.listTasks(ctx, ListTasksFilter{Status: []string{"ongoing"}, Assignee: "agent"})
	return slices.DeleteFunc(ongoing, func(t entity.Task) bool { return t.ID == skipID }), err
}

// HasRoomFor reports whether the agent a task would go to is free now, the
// rule the queue offers by. A listing that fails counts as room: a task
// withheld is never re-offered, one pushed too early is.
func (ps *WorkspaceServer) HasRoomFor(ctx context.Context, taskID int64) bool {
	return ps.hasRoom(ctx, taskID, taskID)
}

// HasRoomForFork is HasRoomFor for a fork of sourceID, before the fork
// exists: it names the source's agent, which the source itself, when
// ongoing, keeps busy.
func (ps *WorkspaceServer) HasRoomForFork(ctx context.Context, sourceID int64) bool {
	return ps.hasRoom(ctx, sourceID, 0)
}

// hasRoom reports whether the agent agentOf names is free, with every ongoing
// task but skipID counted.
func (ps *WorkspaceServer) hasRoom(ctx context.Context, agentOf, skipID int64) bool {
	if ps.listTasks == nil {
		return true
	}
	ongoing, err := ps.ongoingTasks(ctx, skipID)
	if err != nil {
		return true
	}
	_, ok := ps.roomFor(ps.taskAgentID(ctx, agentOf), ongoing)
	return ok
}

// claimUnnamed gives a task that names no agent to one free agent, when
// several are attached, and names it on the task: offered to all of them, two
// would start it. 0, and the push goes out as before, with one agent attached,
// none free, the task already in an agent's hands, or nothing to read the
// workspace with.
func (ps *WorkspaceServer) claimUnnamed(ctx context.Context, taskID int64) int64 {
	if ps.agentSessions == nil || ps.listTasks == nil || len(ps.Agents()) < 2 || ps.held(taskID) {
		return 0
	}
	ongoing, err := ps.ongoingTasks(ctx, taskID)
	if err != nil {
		return 0
	}
	agent, ok := ps.roomFor(0, ongoing)
	if !ok {
		return 0
	}
	ps.nameTaskAgent(ctx, taskID, 0, &agent)
	return ps.agentSessions.AgentID(launchName(&agent))
}

// takeOverTask hands an ongoing task whose agent (from) is no longer attached
// to one that is, so a message on it reaches an agent rather than none: a free
// agent, else the first, whose turn queue holds it. It returns the agent the
// task names afterwards. Nothing changes while from is attached, an agent
// still holds the task (a reconnect), or nobody is here.
func (ps *WorkspaceServer) takeOverTask(ctx context.Context, taskID, from int64) int64 {
	agents := ps.Agents()
	if ps.agentAttached(from) || ps.held(taskID) || len(agents) == 0 {
		return from
	}
	agent := agents[0].ClientInfo
	if ps.listTasks != nil {
		if ongoing, err := ps.ongoingTasks(ctx, taskID); err == nil {
			if free, ok := ps.roomFor(0, ongoing); ok {
				agent = free
			}
		}
	}
	ps.nameTaskAgent(ctx, taskID, from, &agent)
	// Read back: a racing push may have moved it first, or the write failed.
	return ps.taskAgentID(ctx, taskID)
}

// held reports whether an agent already has the task: a link holding a
// session for it, or an MCP session working on it.
func (ps *WorkspaceServer) held(taskID int64) bool {
	for _, l := range ps.agentLinks() {
		if owns, _ := l.Dispatch(taskID); owns {
			return true
		}
	}
	return len(ps.sessionsOn(taskID)) > 0
}

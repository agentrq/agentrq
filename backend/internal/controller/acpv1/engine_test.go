// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
)

// recorder is a Workspace that writes down everything the engine asked of it.
// log keeps the order of the replies and telemetry, as the human reads them.
type recorder struct {
	shut      atomic.Bool
	closing   chan struct{}
	mu        sync.Mutex
	links     []agentlink.Link
	replies   []string // "taskID|text"
	telemetry []agentlink.TelemetryReport
	// turnStarts are the "turn" reports, each turn's start.
	turnStarts []agentlink.TelemetryReport
	models     []agentlink.ModelsReport
	effort     []agentlink.EffortReport
	commands   []agentlink.CommandsReport
	ongoing    []int64
	turnsOf    []string // each TurnStarted: link, session, task
	opening    []string // each ToolsOpening: the session's name
	givenUp    []string // each TurnGivenUp: the session's name
	offers     int
	identity   []agentlink.IdentityReport
	detached   []string
	log        []string
	connects   int
	turns      int
	logouts    int
	failReply  error
	failMark   error
	failBlock  error
	// onEndTurn is called once, as the next turn's mark is about to be taken.
	onEndTurn func()
	// denied is the command a person said no to in the turn, noted the one
	// the task's note keeps.
	denied, noted     string
	deniedBy, notedBy string
	wroteSince        bool // the person wrote since the turn was prompted
	blockSince        time.Time
	blockExcept       []int64
	endsAtBlock       int // turn ends posted when the block was asked for
	deniedSince       time.Time
	blocked           []int64
	ended             []int64 // tasks BlockEndedTask was asked about
	endedNot          bool    // BlockEndedTask answers that it left the task alone
	failEnd           error
	// endedUnnamed: BlockEndedTask was called without the agent's context.
	endedUnnamed bool
	leftTo       []int64              // what TasksLeftTo hands over
	onAttach     func(agentlink.Link) // runs as the link attaches, as a push may
	super        bool                 // the supervisor workspace

	permissions []agentlink.PermissionRequest
	closed      []string // permission requests closed
	toolCalls   []recordedCall
	callStatus  []string // "row|status"
	activity    []streamedActivity
	questions   []askedQuestion
	humanTasks  []string // "title|body"
	ask         func(ctx context.Context, q agentlink.Question) (agentlink.Answer, error)
	failCreate  error
	kept        map[int64]agentlink.Session // the session each task last ran on
	keptReads   int
	states      []string            // "taskID|state", as the session reported them
	turnMarks   []string            // "taskID|running", as turns were marked
	cut         []agentlink.CutTurn // the turns marked running, as the store keeps them
	taken       bool                // another link or server takes every carry-on first
	taskErr     error               // CarryOnTask fails with it
	cutErr      error               // CutAgentTurns fails with it
	cutHeldBy   string              // the link that still holds the cut turns, until it is detached
	cutAsked    string              // the agent CutAgentTurns was asked about
	drafts      []draftFrame
	chosen      map[int64]chosenFor // what each task was created to run on
	choiceReads int
	modes       []agentlink.ModeReport

	movedOn      bool                // the task is no longer ongoing as its turn ends
	unfinished   bool                // a task whose turn ends is left ongoing, with nothing waiting
	outageAsks   int                 // questions AskAfterOutage gave out
	onAsk        func()              // called once, as the next of them is marked
	unmarked     bool                // MarkAgentTurn cannot mark a turn started
	past         agentlink.TakenTurn // what TakeOverTurn says the task shows already
	takeovers    int
	openRequest  string                        // the card TakenRequest finds, "" for none
	heldVerdict  string                        // and the answer held on it
	keysAsked    []string                      // what TakenRequest was asked for
	takenAsks    []agentlink.PermissionRequest // as TakenRequest was asked for them
	moved        []int64                       // tasks whose turn TurnMoves recorded
	leftClosed   int                           // times CloseLeftTurns was called
	unmovable    bool                          // no turn is listed: a person took the tasks from the agent
	agentClosed  bool                          // CutAgentTurns lists nothing: the agent completed the tasks
	openQuestion *agentlink.TakenQuestion
	left         []int64 // tasks whose turn was left to another connection
	cutClosed    []int64 // tasks CloseCutTurn was asked about
	written      []agentlink.Message
	onWritten    func() // called as a taken turn is redelivered
	onHolder     func() // called as a turn's holder is asked for
	onLookedFor  func() // called as the card of a replayed request is looked for
	writtenAfter time.Time
	writtenErr   error
	failures     map[string]int                    // by method, how many of its next calls the database fails
	has          []int64                           // the person's messages the agent is known to have
	onStatus     func()                            // runs as a tool call's status is written
	stands       string                            // what a kept answer comes to now, "" for as it was given
	leftRequests []string                          // the answered requests the agent withdrew
	onPermission func(agentlink.PermissionRequest) // called as a request is taken, unless nil
	hasAnswer    []string                          // the requests whose answer the agent is known to have
	shown        []int64                           // those the page says it has
}

// chosenFor is a task's choice, and the agent it was made for.
type chosenFor struct {
	agent  string
	choice agentlink.Choice
}

// draftFrame is one StreamAgentDraft.
type draftFrame struct {
	taskID int64
	d      agentlink.Draft
}

// recordedCall is one RecordToolCall, with the row it was given.
type recordedCall struct {
	taskID int64
	row    int64
	call   agentlink.ToolCall
}

// askedQuestion is one AskHuman call.
type askedQuestion struct {
	taskID int64
	q      agentlink.Question
}

func (r *recorder) AccountClosed() bool { return r.shut.Load() }

func (r *recorder) AccountClosing(context.Context) <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing == nil {
		r.closing = make(chan struct{})
	}
	return r.closing
}

// closeAndOpen closes the account and opens it again before anybody looks.
func (r *recorder) closeAndOpen() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing != nil {
		close(r.closing)
		r.closing = nil
	}
}

func (r *recorder) AttachAgentLink(l agentlink.Link) {
	r.mu.Lock()
	r.links = append(r.links, l)
	onAttach := r.onAttach
	r.mu.Unlock()
	if onAttach != nil {
		onAttach(l)
	}
}

func (r *recorder) DetachAgentLink(_ context.Context, id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.detached = append(r.detached, id)
}

func (r *recorder) HandleAgentIdentity(_ context.Context, _ string, p agentlink.IdentityReport) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.identity = append(r.identity, p)
}

func (r *recorder) HandleAgentModels(_ context.Context, _ string, p agentlink.ModelsReport) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.models = append(r.models, p)
}

func (r *recorder) HandleAgentEffort(_ context.Context, _ string, p agentlink.EffortReport) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.effort = append(r.effort, p)
}

func (r *recorder) HandleAgentMode(_ context.Context, _ string, p agentlink.ModeReport) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.modes = append(r.modes, p)
}

func (r *recorder) HandleAgentCommands(_ context.Context, _ string, p agentlink.CommandsReport) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.commands = append(r.commands, p)
}

// turnEnds is the usage footers posted for a task: one marks each turn's end.
func (r *recorder) turnEnds(taskID int64) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ends(taskID)
}

// ends is turnEnds for a caller holding the lock, as wait's condition does.
func (r *recorder) ends(taskID int64) int {
	n := 0
	for _, u := range r.telemetry {
		if u.Kind == "usage" && u.TaskID == b62(taskID) {
			n++
		}
	}
	return n
}

func (r *recorder) HandleAgentTelemetry(_ context.Context, _ string, p agentlink.TelemetryReport) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p.Kind == "turn" {
		// A mark on the footer, nothing the human reads: kept apart.
		r.turnStarts = append(r.turnStarts, p)
		return
	}
	r.telemetry = append(r.telemetry, p)
	r.log = append(r.log, p.Kind+":"+p.Text)
}

func (r *recorder) HandlePermissionRequest(_ context.Context, _ string, p agentlink.PermissionRequest) {
	r.mu.Lock()
	r.permissions = append(r.permissions, p)
	on := r.onPermission
	r.mu.Unlock()
	if on != nil {
		on(p)
	}
}

func (r *recorder) ClosePermissionRequest(_ context.Context, requestID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = append(r.closed, requestID)
}

func (r *recorder) RecordToolCall(_ context.Context, taskID int64, c agentlink.ToolCall) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	row := int64(100 + len(r.toolCalls))
	r.toolCalls = append(r.toolCalls, recordedCall{taskID, row, c})
	return row
}

func (r *recorder) SetToolCallStatus(_ context.Context, id int64, status, output string) {
	if r.onStatus != nil {
		r.onStatus()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := fmt.Sprintf("%d|%s", id, status)
	if output != "" {
		entry += "|" + output
	}
	r.callStatus = append(r.callStatus, entry)
}

// streamedActivity is one toolCall.activity the engine streamed.
type streamedActivity struct {
	taskID, row int64
	a           agentlink.ToolActivity
}

func (r *recorder) StreamToolCall(_ context.Context, taskID, id int64, a agentlink.ToolActivity) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.activity = append(r.activity, streamedActivity{taskID, id, a})
}

func (r *recorder) PostAgentReply(_ context.Context, _ string, taskID int64, text string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failReply != nil {
		return 0, r.failReply
	}
	r.replies = append(r.replies, fmt.Sprintf("%d|%s", taskID, text))
	r.log = append(r.log, "reply:"+text)
	return int64(len(r.replies)), nil
}

func (r *recorder) StreamAgentDraft(_ context.Context, _ string, taskID int64, d agentlink.Draft) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.drafts = append(r.drafts, draftFrame{taskID, d})
}

func (r *recorder) AskHuman(ctx context.Context, taskID int64, q agentlink.Question) (agentlink.Answer, error) {
	r.mu.Lock()
	r.questions = append(r.questions, askedQuestion{taskID, q})
	ask := r.ask
	r.mu.Unlock()
	if ask == nil {
		return agentlink.Answer{Action: "cancel"}, nil
	}
	return ask(ctx, q)
}

func (r *recorder) CreateHumanTask(_ context.Context, title, body string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failCreate != nil {
		return 0, r.failCreate
	}
	r.humanTasks = append(r.humanTasks, title+"|"+body)
	return 77, nil
}

func (r *recorder) MarkTaskOngoing(_ context.Context, _ string, taskID int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ongoing = append(r.ongoing, taskID)
	return r.failMark
}

func (r *recorder) ToolsOpening(_, toolsID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.opening = append(r.opening, toolsID)
}

func (r *recorder) TurnGivenUp(_, toolsID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.givenUp = append(r.givenUp, toolsID)
}

func (r *recorder) TurnStarted(linkID, toolsID string, taskID int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.turnsOf = append(r.turnsOf, fmt.Sprintf("%s %s %d", linkID, toolsID, taskID))
}

func (r *recorder) TaskOngoing(context.Context, int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.movedOn
}

func (r *recorder) BlockEndedTask(ctx context.Context, _ string, taskID int64) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ended = append(r.ended, taskID)
	if ctx.Value(agentCtxKey{}) == nil {
		r.endedUnnamed = true
	}
	return r.failEnd == nil && !r.endedNot, r.failEnd
}

func (r *recorder) TasksLeftTo(string) []int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	left := r.leftTo
	r.leftTo = nil
	return left
}

// agentCtxKey marks the context TaskAgentContext made.
type agentCtxKey struct{}

func (r *recorder) TaskAgentContext(ctx context.Context, _ string) context.Context {
	return context.WithValue(ctx, agentCtxKey{}, true)
}

func (r *recorder) OfferNextTask(context.Context) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.offers++
	return 0
}

func (r *recorder) AgentSession(_ context.Context, taskID int64, agent string) (agentlink.Session, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keptReads++
	k, ok := r.kept[taskID]
	return k, ok && k.Agent == agent, r.fails("AgentSession")
}

// fails is the database's error for a method that still has some to give.
func (r *recorder) fails(method string) error {
	if r.failures[method] == 0 {
		return nil
	}
	r.failures[method]--
	return errAway
}

var errAway = errors.New("database unavailable")

func (r *recorder) AgentChoice(_ context.Context, taskID int64, names ...string) (agentlink.Choice, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.choiceReads++
	c, ok := r.chosen[taskID]
	return c.choice, ok && slices.Contains(names, c.agent)
}

func (r *recorder) SaveAgentSession(_ context.Context, taskID int64, k agentlink.Session) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.kept == nil {
		r.kept = map[int64]agentlink.Session{}
	}
	r.kept[taskID] = k
}

func (r *recorder) HandleAgentSessionState(_ context.Context, _ string, taskID int64, state string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.states = append(r.states, fmt.Sprintf("%d|%s", taskID, state))
}

func (r *recorder) MarkAgentTurn(_ context.Context, taskID int64, at time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.unmarked && !at.IsZero() {
		return false
	}
	r.turnMarks = append(r.turnMarks, fmt.Sprintf("%d|%v", taskID, !at.IsZero()))
	r.cut = slices.DeleteFunc(r.cut, func(t agentlink.CutTurn) bool { return t.TaskID == taskID })
	if !at.IsZero() {
		r.cut = append(r.cut, agentlink.CutTurn{TaskID: taskID, StartedAt: at})
	}
	return true
}

// marked is the index of the turn marked on a task, -1 for none. r.mu is held.
func (r *recorder) marked(taskID int64) int {
	return slices.IndexFunc(r.cut, func(c agentlink.CutTurn) bool { return c.TaskID == taskID })
}

func (r *recorder) LeftUnfinished(context.Context, int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.unfinished
}

// AskAfterOutage marks the question as the database does: only while no turn is.
func (r *recorder) AskAfterOutage(_ context.Context, taskID int64) (agentlink.CutTurn, string, bool) {
	r.mu.Lock()
	if !r.unfinished || r.marked(taskID) >= 0 {
		r.mu.Unlock()
		return agentlink.CutTurn{}, "", false
	}
	t := agentlink.CutTurn{TaskID: taskID, StartedAt: time.Now().UTC().Truncate(time.Microsecond), Asked: true}
	r.cut = append(r.cut, t)
	r.outageAsks++
	hook := r.onAsk
	r.onAsk = nil
	r.mu.Unlock()
	if hook != nil {
		hook()
	}
	return t, "is it done?", true
}

func (r *recorder) EndAgentTurn(_ context.Context, t agentlink.CutTurn) (ours, marked bool) {
	r.mu.Lock()
	hook := r.onEndTurn
	r.onEndTurn = nil
	r.mu.Unlock()
	if hook != nil {
		hook()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.marked(t.TaskID)
	if i >= 0 && !t.Held(r.cut[i]) {
		return false, false
	}
	r.turnMarks = append(r.turnMarks, fmt.Sprintf("%d|false", t.TaskID))
	if i >= 0 {
		r.cut = slices.Delete(r.cut, i, i+1)
	}
	return true, i >= 0
}

func (r *recorder) HolderOfTurn(_ context.Context, t agentlink.CutTurn) agentlink.TurnHolder {
	if r.onHolder != nil {
		r.onHolder()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fails("HolderOfTurn") != nil {
		return agentlink.TurnUnread
	}
	switch i := r.marked(t.TaskID); {
	case i < 0:
		return agentlink.TurnOver
	case !t.Held(r.cut[i]):
		return agentlink.TurnOthers
	}
	return agentlink.TurnMine
}

func (r *recorder) TakeOverTurn(_ context.Context, _ string, t agentlink.CutTurn) (agentlink.TakenTurn, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.marked(t.TaskID)
	if i < 0 || r.taken || !t.Held(r.cut[i]) {
		return agentlink.TakenTurn{}, false, nil
	}
	if err := r.fails("TakeOverTurn"); err != nil {
		return agentlink.TakenTurn{}, false, err
	}
	r.cut[i].CarryOns++
	if err := r.fails("TakeOverTurn's answer"); err != nil {
		return agentlink.TakenTurn{}, false, fmt.Errorf("%w: %w", agentlink.ErrMaybeTaken, err)
	}
	r.takeovers++
	past := r.past
	past.Turn = r.cut[i]
	return past, true, nil
}

func (r *recorder) TakenRequest(_ context.Context, _ string, _ agentlink.CutTurn, key string, p agentlink.PermissionRequest, wait func(string)) (string, string) {
	if r.onLookedFor != nil {
		r.onLookedFor()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keysAsked = append(r.keysAsked, key)
	r.takenAsks = append(r.takenAsks, p)
	if r.openRequest != "" && r.heldVerdict == "" {
		wait(r.openRequest)
	}
	return r.openRequest, r.heldVerdict
}

func (r *recorder) TakenQuestion(context.Context, agentlink.CutTurn, agentlink.Question) *agentlink.TakenQuestion {
	if r.onLookedFor != nil {
		r.onLookedFor()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.openQuestion
}

func (r *recorder) AnswerNow(_ context.Context, _, _ string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stands, r.stands != ""
}

func (r *recorder) AgentHasAnswer(_ context.Context, _, requestID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hasAnswer = append(r.hasAnswer, requestID)
}

func (r *recorder) AgentLeftRequest(_ context.Context, _, requestID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.leftRequests = append(r.leftRequests, requestID)
}

func (r *recorder) TurnMoves(_ context.Context, t agentlink.CutTurn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.moved = append(r.moved, t.TaskID)
}

func (r *recorder) LeaveTurn(_ string, taskID int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.left = append(r.left, taskID)
}

func (r *recorder) CloseCutTurn(_ context.Context, t agentlink.CutTurn, _ bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cutClosed = append(r.cutClosed, t.TaskID)
}

func (r *recorder) CloseLeftTurns(context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.leftClosed++
}

func (r *recorder) AgentReadsMessages(_ int64, ids []int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.shown = append(r.shown, ids...)
}

func (r *recorder) AgentHasMessages(_ context.Context, taskID int64, ids []int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range ids {
		r.has = append(r.has, id)
	}
	r.log = append(r.log, fmt.Sprintf("has %d %v", taskID, ids))
}

func (r *recorder) WrittenSince(_ context.Context, _ int64, after, _ time.Time) ([]agentlink.Message, error) {
	if r.onWritten != nil {
		r.onWritten()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.writtenAfter = after
	if err := r.fails("WrittenSince"); err != nil {
		return nil, err
	}
	return r.written, r.writtenErr
}

func (r *recorder) CutAgentTurns(_ context.Context, _, agent string) ([]agentlink.CutTurn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cutAsked = agent
	if err := r.fails("CutAgentTurns"); err != nil {
		return nil, err
	}
	if r.agentClosed {
		return nil, nil
	}
	return r.listed()
}

func (r *recorder) MovableAgentTurns(context.Context, string, string) ([]agentlink.CutTurn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.fails("MovableAgentTurns"); err != nil {
		return nil, err
	}
	return r.listed()
}

func (r *recorder) listed() ([]agentlink.CutTurn, error) {
	if r.cutErr != nil {
		return nil, r.cutErr
	}
	if r.unmovable || r.cutHeldBy != "" && !slices.Contains(r.detached, r.cutHeldBy) {
		return nil, nil
	}
	return slices.Clone(r.cut), nil
}

func (r *recorder) StartCarryOn(_ context.Context, t agentlink.CutTurn, at time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := slices.IndexFunc(r.cut, func(c agentlink.CutTurn) bool { return c.TaskID == t.TaskID && c.CarryOns == t.CarryOns })
	if i < 0 || r.taken {
		return false
	}
	r.cut[i].CarryOns, r.cut[i].CarriedOnAt = t.CarryOns+1, at
	return true
}

func (r *recorder) DeniedCommand(_ context.Context, _ int64, since time.Time) agentlink.Denial {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deniedSince = since
	return agentlink.Denial{Command: r.denied, By: r.deniedBy}
}

// BlockAfterDeny refuses as the database does once the person has written.
func (r *recorder) BlockAfterDeny(_ context.Context, _ string, taskID int64, since time.Time, except []int64) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.blockSince, r.blockExcept = since, except
	if r.wroteSince {
		return false, nil
	}
	r.blocked = append(r.blocked, taskID)
	r.endsAtBlock = r.ends(taskID)
	return r.failBlock == nil, r.failBlock
}

func (r *recorder) PostDeniedNote(ctx context.Context, linkID string, taskID int64, note string, d agentlink.Denial) error {
	_, err := r.PostAgentReply(ctx, linkID, taskID, note)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.noted, r.notedBy = d.Command, d.By
	return err
}

func (r *recorder) StoppedOnDeny(context.Context, int64) (agentlink.Denial, int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.noted == "" {
		return agentlink.Denial{}, 0
	}
	return agentlink.Denial{Command: r.noted, By: r.notedBy}, 7
}

func (r *recorder) ToldOfDeny(_ context.Context, _, note int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if note == 7 {
		r.noted = ""
	}
}

func (r *recorder) CarryOnTask(_ context.Context, taskID int64) (string, error) {
	return fmt.Sprintf("task %d as it is now", taskID), r.taskErr
}

func (r *recorder) RaiseCarryOns(_ context.Context, taskID int64, atLeast int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, c := range r.cut {
		if c.TaskID == taskID && c.CarryOns < atLeast {
			r.cut[i].CarryOns = atLeast
		}
	}
}

func (r *recorder) ToolNames() map[string]struct{} {
	return map[string]struct{}{"reply": {}, "task": {}, "updateTaskStatus": {}}
}

func (r *recorder) Supervisor(context.Context) bool { return r.super }

// read runs fn under the recorder's lock.
func (r *recorder) read(fn func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fn()
}

// wait waits until cond, run under the recorder's lock, holds.
func (r *recorder) wait(t *testing.T, cond func() bool) {
	t.Helper()
	waitFor(t, func() bool { r.mu.Lock(); defer r.mu.Unlock(); return cond() })
}

func (r *recorder) link(t *testing.T) agentlink.Link {
	t.Helper()
	r.wait(t, func() bool { return len(r.links) == 1 })
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.links[0]
}

// agent is the test's side of the socket: the bridge and the ACP agent in one.
// It counts the ACP frames it read and keeps those it sent, so it can resume
// the way the bridge does.
type agent struct {
	t        *testing.T
	srv      *httptest.Server
	hdr      http.Header
	ws       *websocket.Conn
	connID   string
	received int64
	sent     [][]byte
	backlog  []rpcMessage
	controls []control
	syncs    int
	hub      *Hub
	newer    bool
}

type agentOpts struct {
	newer  bool // the bridge offers takeoverSubprotocol too
	header map[string]string
	deps   func(*EngineDeps)
}

func startAgent(t *testing.T, rec *recorder) *agent {
	t.Helper()
	return startAgentWith(t, rec, agentOpts{})
}

func startAgentWith(t *testing.T, rec *recorder, o agentOpts) *agent {
	t.Helper()
	deps := EngineDeps{
		Workspace:  func(int64, string) Workspace { return rec },
		MCPURL:     "https://agentrq.test/mcp/ws1",
		AppVersion: "0.9.20",
	}
	if o.deps != nil {
		o.deps(&deps)
	}
	h := &Handler{Hub: NewHub(), Auth: fakeAuth{}, NewEngine: NewEngineFactory(deps)}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	hdr := bridgeHeader("")
	for k, v := range o.header {
		hdr.Set(k, v)
	}
	a := &agent{t: t, srv: srv, hdr: hdr, hub: h.Hub, newer: o.newer}
	a.connect()
	return a
}

// connect opens the bridge's first socket on a connection of its own.
func (a *agent) connect() {
	a.t.Helper()
	d := websocket.Dialer{Subprotocols: []string{bridgeSubprotocol}}
	if a.newer {
		d.Subprotocols = []string{takeoverSubprotocol, bridgeSubprotocol}
	}
	ws, resp, err := d.Dial(wsURL(a.srv), a.hdr)
	if err != nil {
		a.t.Fatalf("dial failed: %v (status %v)", err, resp)
	}
	a.ws = ws
	a.t.Cleanup(func() { _ = a.ws.Close() })
	a.connID = welcomeOf(a.t, readFrame(a.t, ws)).ConnectionID
}

// again is the same bridge on a new connection to the same server.
func (a *agent) again() *agent {
	a.t.Helper()
	b := &agent{t: a.t, srv: a.srv, hdr: a.hdr, hub: a.hub, newer: a.newer}
	b.connect()
	return b
}

// decodeFrame reads one ACP frame.
func decodeFrame(t *testing.T, frame string) rpcMessage {
	t.Helper()
	var m rpcMessage
	if err := json.Unmarshal([]byte(frame), &m); err != nil {
		t.Fatalf("frame %s is not JSON-RPC: %v", frame, err)
	}
	return m
}

// next returns the next ACP frame, keeping control frames aside and skipping
// acks.
func (a *agent) next() rpcMessage {
	a.t.Helper()
	for {
		f := readFrame(a.t, a.ws)
		if isControl([]byte(f)) {
			if ctl, _ := decodeControl([]byte(f)); ctl.Kind != "ack" {
				a.controls = append(a.controls, ctl)
			}
			continue
		}
		a.received++
		return decodeFrame(a.t, f)
	}
}

// expect returns the next frame calling method, keeping any other frame for
// a later expect: calls made on separate goroutines arrive in any order.
func (a *agent) expect(method string) rpcMessage {
	a.t.Helper()
	for i, m := range a.backlog {
		if m.Method == method {
			a.backlog = slices.Delete(a.backlog, i, i+1)
			return m
		}
	}
	for {
		m := a.next()
		if m.Method == method {
			return m
		}
		a.backlog = append(a.backlog, m)
	}
}

// expectParams is expect, also checking the params byte for byte, but for which
// of the agent's sessions its tools are told they are for: <session>.
func (a *agent) expectParams(method, params string) rpcMessage {
	a.t.Helper()
	m := a.expect(method)
	got := regexp.MustCompile(regexp.QuoteMeta("acp1:"+a.connID)+`/\d+`).ReplaceAllString(string(m.Params), "<session>")
	if got != params {
		a.t.Fatalf("%s params were\n%s\nwant\n%s", method, got, params)
	}
	return m
}

// quiet checks that no ACP frame arrives for a while.
func (a *agent) quiet() {
	a.t.Helper()
	if len(a.backlog) > 0 {
		a.t.Fatalf("frames were waiting: %+v, want none", a.backlog)
	}
	_ = a.ws.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	for {
		_, f, err := a.ws.ReadMessage()
		if err != nil {
			// A timed-out gorilla connection cannot be read again: open a
			// fresh socket on the same connection, as the bridge would.
			a.resume()
			return
		}
		if !isControl(f) {
			a.t.Fatalf("got %s, want no frame", f)
		}
	}
}

func (a *agent) write(frame string) {
	a.t.Helper()
	a.sent = append(a.sent, []byte(frame))
	_ = a.ws.WriteMessage(websocket.TextMessage, []byte(frame))
}

func (a *agent) answer(req rpcMessage, result string) {
	a.t.Helper()
	a.write(`{"jsonrpc":"2.0","id":` + string(req.ID) + `,"result":` + result + `}`)
}

func (a *agent) fail(req rpcMessage, code int, message string) {
	a.t.Helper()
	a.write(`{"jsonrpc":"2.0","id":` + string(req.ID) + `,"error":{"code":` + strconv.Itoa(code) + `,"message":"` + message + `"}}`)
}

func (a *agent) update(sessionID, update string) {
	a.t.Helper()
	a.write(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sessionID + `","update":` + update + `}}`)
}

func (a *agent) chunk(sessionID, kind, text string) {
	a.t.Helper()
	a.update(sessionID, `{"sessionUpdate":"`+kind+`","content":{"type":"text","text":`+strconv.Quote(text)+`}}`)
}

// control sends the bridge's control frame.
func (a *agent) control(frame string) {
	a.t.Helper()
	_ = a.ws.WriteMessage(websocket.TextMessage, []byte(frame))
}

// drop loses the socket without a word, as a network blip does.
func (a *agent) drop() { _ = a.ws.Close() }

// resume opens a new socket on the same connection and sends again what the
// server says it did not get.
func (a *agent) resume() {
	a.t.Helper()
	_ = a.ws.Close()
	hdr := a.hdr.Clone()
	hdr.Set("X-AgentRQ-Resume", fmt.Sprintf("%s:%d", a.connID, a.received))
	ws, resp, err := dialWith(a.srv, hdr)
	if err != nil {
		a.t.Fatalf("resume failed: %v (status %v)", err, resp)
	}
	a.ws = ws
	w := welcomeOf(a.t, readFrame(a.t, ws))
	if w.Resumed == nil || !*w.Resumed {
		a.t.Fatalf("the resume was not taken: %+v", w)
	}
	for _, f := range a.sent[*w.Received:] {
		_ = a.ws.WriteMessage(websocket.TextMessage, f)
	}
}

// closeCode reads until the socket closes and returns the close code, keeping
// the control frames it passes.
func (a *agent) closeCode() int {
	a.t.Helper()
	_ = a.ws.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		_, f, err := a.ws.ReadMessage()
		if err != nil {
			var ce *websocket.CloseError
			if !errors.As(err, &ce) {
				a.t.Fatalf("the socket failed with %v, want a close frame", err)
			}
			return ce.Code
		}
		if isControl(f) {
			ctl, _ := decodeControl(f)
			a.controls = append(a.controls, ctl)
		}
	}
}

func (a *agent) controlOf(kind string) control {
	a.t.Helper()
	for _, c := range a.controls {
		if c.Kind == kind {
			return c
		}
	}
	a.t.Fatalf("no %s control frame among %+v", kind, a.controls)
	return control{}
}

// ready runs the handshake and opens the idle session with the given answer,
// then waits for the link.
func (a *agent) ready(rec *recorder, sessionNew string) agentlink.Link {
	a.t.Helper()
	a.answer(a.expect("initialize"), string(fixture(a.t, "initialize.response.json")))
	a.answer(a.expect("session/new"), sessionNew)
	l := rec.link(a.t)
	rec.wait(a.t, func() bool { return rec.offers >= 1 }) // attach asked for work
	return l
}

// readyAsking is ready with the fixture's session, answering the switch to
// the mode that asks.
func (a *agent) readyAsking(rec *recorder) agentlink.Link {
	a.t.Helper()
	a.answer(a.expect("initialize"), string(fixture(a.t, "initialize.response.json")))
	a.answer(a.expect("session/new"), string(fixture(a.t, "session_new.response.json")))
	a.answer(a.expectParams("session/set_mode", `{"sessionId":"sess-1","modeId":"read-only"}`), `{}`)
	l := rec.link(a.t)
	rec.wait(a.t, func() bool { return rec.offers >= 1 })
	return l
}

// sync waits until the engine has applied every frame sent so far: the
// answer to a request proves the reader got past them, and a barrier that
// they were applied.
func (a *agent) sync(l agentlink.Link) {
	a.t.Helper()
	a.syncs++
	id := strconv.Itoa(1_000_000 + a.syncs)
	a.write(`{"jsonrpc":"2.0","id":` + id + `,"method":"agentrq/sync"}`)
	for {
		m := a.next()
		if m.Method == "" && string(m.ID) == id {
			break
		}
		a.backlog = append(a.backlog, m)
	}
	l.(*link).e.barrier()
}

// turn delivers a message, answers the prompt on sessionID with the frames
// in between, and waits until the turn has finished.
func (a *agent) turn(rec *recorder, l agentlink.Link, taskID int64, sessionID, stopReason string, between ...func()) {
	a.t.Helper()
	var offers int
	rec.read(func() { offers = rec.offers })
	l.DeliverTask(context.Background(), taskID, fmt.Sprintf("[Task %d] go", taskID))
	p := a.expect("session/prompt")
	if !strings.Contains(string(p.Params), `"sessionId":"`+sessionID+`"`) {
		a.t.Fatalf("prompt params were %s, want session %s", p.Params, sessionID)
	}
	for _, fn := range between {
		fn()
	}
	a.answer(p, `{"stopReason":"`+stopReason+`"}`)
	rec.wait(a.t, func() bool { return rec.offers > offers }) // a finished turn asks for work
}

const taskReplyID = "0kFbQ0UCE5J"

func TestEngine(t *testing.T) {
	t.Run("AgentRQ opens with initialize declaring no fs and no terminal", func(t *testing.T) {
		a := startAgent(t, &recorder{})
		req := a.expect("initialize")
		want := `{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false,"elicitation":{"form":{},"url":{}},"plan":{},"auth":{"terminal":false},"session":{"notices":{}}},"clientInfo":{"name":"agentrq","title":"AgentRQ","version":"0.9.20"}}`
		if string(req.Params) != want {
			t.Fatalf("initialize params were\n%s\nwant\n%s", req.Params, want)
		}
	})

	t.Run("the idle session gets the workspace MCP server and no folder", func(t *testing.T) {
		a := startAgent(t, &recorder{})
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.expectParams("session/new", `{"mcpServers":`+workspaceServers+`}`)
	})

	t.Run("an agent that refuses http MCP gets no MCP servers", func(t *testing.T) {
		a := startAgent(t, &recorder{})
		a.answer(a.expect("initialize"), `{"protocolVersion":1,"agentCapabilities":{"mcpCapabilities":{"http":false}}}`)
		a.expectParams("session/new", `{"mcpServers":[]}`)
	})

	t.Run("an agent that does not mention http MCP gets no MCP servers", func(t *testing.T) {
		a := startAgent(t, &recorder{})
		a.answer(a.expect("initialize"), `{"protocolVersion":1,"agentCapabilities":{"mcpCapabilities":{"sse":true}}}`)
		a.expectParams("session/new", `{"mcpServers":[]}`)
	})

	t.Run("chunks that arrive just before the prompt answer are in the reply", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		a.turn(rec, l, 42, "idle-1", "end_turn", func() {
			a.chunk("idle-1", "agent_message_chunk", "Hel")
			a.chunk("idle-1", "agent_message_chunk", "lo")
		})
		rec.read(func() {
			if !slices.Equal(rec.replies, []string{"42|Hello"}) {
				t.Fatalf("replies were %q, want both chunks: 42|Hello", rec.replies)
			}
			if !slices.Equal(rec.ongoing, []int64{42}) {
				t.Fatalf("ongoing marks were %v, want [42] before the prompt", rec.ongoing)
			}
		})
	})

	t.Run("messages around a tool call are paragraphs, a message's own chunks are not", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		a.turn(rec, l, 42, "idle-1", "end_turn", func() {
			a.update("idle-1", `{"sessionUpdate":"tool_call","toolCallId":"c0","title":"Read","status":"completed"}`)
			a.chunk("idle-1", "agent_message_chunk", "Wait")
			a.chunk("idle-1", "agent_message_chunk", "ing.")
			a.update("idle-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"Read","status":"completed"}`)
			a.chunk("idle-1", "agent_message_chunk", "\n")
			a.chunk("idle-1", "agent_message_chunk", "\nDone.")
		})
		rec.read(func() {
			if want := []string{"42|Waiting.\n\nDone."}; !slices.Equal(rec.replies, want) {
				t.Fatalf("replies were %q, want %q", rec.replies, want)
			}
		})
	})

	t.Run("an agent answering another protocol version is told which flag to use", func(t *testing.T) {
		a := startAgent(t, &recorder{})
		a.answer(a.expect("initialize"), `{"protocolVersion":2}`)
		if code := a.closeCode(); code != closeVersion {
			t.Fatalf("socket closed with %d, want 4002", code)
		}
		if ctl := a.controlOf("error"); ctl.Error != "version_mismatch" || ctl.Message != "this agent speaks ACP v2; start it with --acp-version 2" {
			t.Fatalf("got %+v, want a version_mismatch naming --acp-version 2", ctl)
		}
	})

	t.Run("an initialize answer with no version is refused as a protocol error", func(t *testing.T) {
		a := startAgent(t, &recorder{})
		a.answer(a.expect("initialize"), `{"agentInfo":{"name":"x"}}`)
		if code := a.closeCode(); code != websocket.ClosePolicyViolation {
			t.Fatalf("socket closed with %d, want 1008", code)
		}
		if ctl := a.controlOf("error"); ctl.Error != "protocol_error" || !strings.HasPrefix(ctl.Message, "the agent's initialize answer could not be read: ") {
			t.Fatalf("got %+v, want a protocol_error saying the answer could not be read", ctl)
		}
	})

	t.Run("an initialize answered with an error ends the connection", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.fail(a.expect("initialize"), codeInternalError, "no")
		if code := a.closeCode(); code != websocket.CloseNormalClosure {
			t.Fatalf("socket closed with %d, want 1000", code)
		}
		rec.read(func() {
			if len(rec.links) != 0 {
				t.Fatal("an agent that failed initialize was attached")
			}
		})
	})

	t.Run("an agent that never answers initialize is restarted", func(t *testing.T) {
		shrink(t, &initializeTimeout, 50*time.Millisecond)
		a := startAgent(t, &recorder{})
		a.expect("initialize")
		if code := a.closeCode(); code != closeRestart {
			t.Fatalf("socket closed with %d, want 4000", code)
		}
		a.controlOf("restart")
	})

	t.Run("the link attaches only after the idle session exists", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		req := a.expect("session/new")
		time.Sleep(50 * time.Millisecond)
		rec.read(func() {
			if len(rec.links) != 0 {
				t.Fatal("the link attached before the idle session was answered")
			}
		})
		a.answer(req, `{"sessionId":"idle-1"}`)
		rec.link(t)
		rec.wait(t, func() bool { return rec.offers == 1 })
	})

	t.Run("a session that will not open still attaches, and the first task opens its own", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.answer(a.expect("session/new"), `{}`) // no session id
		l := rec.link(t)
		l.DeliverTask(context.Background(), 42, "go")
		a.answer(a.expect("session/new"), `{"sessionId":"s-42","modes":{"currentModeId":"x","availableModes":[]}}`) // nothing to switch
		a.expectParams("session/prompt", `{"sessionId":"s-42","prompt":[{"type":"text","text":"go"}]}`)
	})

	t.Run("a task's files go with its text, each as a link to read it at", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.answer(a.expect("session/new"), `{"sessionId":"s-42"}`)
		l := rec.link(t)
		l.DeliverTask(context.Background(), 42, "go", agentlink.Attachment{Name: "spec.pdf", MimeType: "application/pdf", URL: "https://example.com/storage/artifacts/w-1/2/3"})
		a.expectParams("session/prompt", `{"sessionId":"s-42","prompt":[{"type":"text","text":"go"},`+
			`{"type":"resource_link","uri":"https://example.com/storage/artifacts/w-1/2/3","name":"spec.pdf","mimeType":"application/pdf"}]}`)
	})

	t.Run("a task whose session needs a terminal login is told to sign the agent in", func(t *testing.T) {
		rec := &recorder{}
		a := startAgentWith(t, rec, agentOpts{header: map[string]string{"X-AgentRQ-Agent": "example-agent"}})
		a.answer(a.expect("initialize"), `{"protocolVersion":1,"authMethods":[{"id":"api-key","name":"API key","type":"terminal"}]}`)
		a.fail(a.expect("session/new"), codeInternalError, "busy")
		l := rec.link(t)
		l.DeliverTask(context.Background(), 42, "go")
		a.fail(a.expect("session/new"), codeAuthRequired, "auth required")
		rec.wait(t, func() bool { return len(rec.replies) == 1 })
		rec.read(func() {
			if !strings.Contains(rec.replies[0], "sign it in from AgentRQ") || !strings.HasPrefix(rec.replies[0], "42|"+noteErrorPrefix) {
				t.Fatalf("reply was %q, want the error note saying where to sign in", rec.replies[0])
			}
		})
	})

	t.Run("a task whose session will not open gets the error note", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.fail(a.expect("session/new"), codeInternalError, "busy")
		l := rec.link(t)
		l.DeliverTask(context.Background(), 42, "go")
		a.fail(a.expect("session/new"), codeInternalError, "still busy")
		rec.wait(t, func() bool { return len(rec.replies) == 1 })
		rec.read(func() {
			if want := "42|" + noteAnsweredWithError("still busy"); rec.replies[0] != want {
				t.Fatalf("reply was %q, want %q", rec.replies[0], want)
			}
		})
	})

	t.Run("identity comes from agentInfo, else from the bridge's agent header", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.ready(rec, `{"sessionId":"idle-1"}`)
		rec.wait(t, func() bool { return len(rec.identity) == 1 })
		rec.read(func() {
			if got := rec.identity[0]; got != (agentlink.IdentityReport{Name: "example-agent", Title: "Example Agent", Version: "0.9.2"}) {
				t.Fatalf("identity was %+v, want the agentInfo", got)
			}
		})

		rec2 := &recorder{}
		b := startAgentWith(t, rec2, agentOpts{header: map[string]string{"X-AgentRQ-Agent": "other-agent"}})
		b.answer(b.expect("initialize"), `{"protocolVersion":1}`)
		b.answer(b.expect("session/new"), `{"sessionId":"idle-1"}`)
		rec2.wait(t, func() bool { return len(rec2.identity) == 1 })
		rec2.read(func() {
			if got := rec2.identity[0]; got != (agentlink.IdentityReport{Agent: "other-agent", Name: "other-agent"}) {
				t.Fatalf("identity was %+v, want the bridge's agent header", got)
			}
		})

		// The header is the id it was started as, kept beside the name the
		// agent gives itself.
		rec3 := &recorder{}
		c := startAgentWith(t, rec3, agentOpts{header: map[string]string{"X-AgentRQ-Agent": "codex-acp"}})
		c.answer(c.expect("initialize"), `{"protocolVersion":1,"agentInfo":{"name":"codex","title":"Codex","version":"1"}}`)
		c.answer(c.expect("session/new"), `{"sessionId":"idle-1"}`)
		rec3.wait(t, func() bool { return len(rec3.identity) == 1 })
		rec3.read(func() {
			if got := rec3.identity[0]; got != (agentlink.IdentityReport{Agent: "codex-acp", Name: "codex", Title: "Codex", Version: "1"}) {
				t.Fatalf("identity was %+v, want the header's id beside the agentInfo", got)
			}
		})
	})

	t.Run("a title that repeats the name is dropped, and no name reports no identity", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), `{"protocolVersion":1,"agentInfo":{"name":"solo","title":"solo","version":"1"}}`)
		a.answer(a.expect("session/new"), `{"sessionId":"idle-1"}`)
		rec.wait(t, func() bool { return len(rec.identity) == 1 })
		rec.read(func() {
			if got := rec.identity[0]; got != (agentlink.IdentityReport{Name: "solo", Version: "1"}) {
				t.Fatalf("identity was %+v, want no title", got)
			}
		})

		rec2 := &recorder{}
		b := startAgent(t, rec2)
		b.answer(b.expect("initialize"), `{"protocolVersion":1}`)
		b.answer(b.expect("session/new"), `{"sessionId":"idle-1"}`)
		rec2.link(t)
		rec2.wait(t, func() bool { return rec2.offers == 1 }) // attach has run to its end
		rec2.read(func() {
			if len(rec2.identity) != 0 {
				t.Fatalf("identity was %+v, want none for an agent with no name", rec2.identity)
			}
		})
	})

	t.Run("auth_required triggers the agent login and one retry", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.fail(a.expect("session/new"), codeAuthRequired, "auth required")
		a.answer(a.expectParams("authenticate", `{"methodId":"account"}`), `{}`)
		a.answer(a.expect("session/new"), `{"sessionId":"idle-1"}`)
		rec.link(t)
	})

	t.Run("a terminal-only login closes with 4003 and says where to sign in", func(t *testing.T) {
		a := startAgentWith(t, &recorder{}, agentOpts{header: map[string]string{"X-AgentRQ-Agent": "example-agent"}})
		a.answer(a.expect("initialize"), `{"protocolVersion":1,"authMethods":[{"id":"api-key","name":"API key","type":"terminal"}]}`)
		a.fail(a.expect("session/new"), codeAuthRequired, "auth required")
		if code := a.closeCode(); code != closeAuthRequired {
			t.Fatalf("socket closed with %d, want 4003", code)
		}
		ctl := a.controlOf("error")
		if ctl.Error != "auth_required" || ctl.Message != "the agent is not signed in on this machine: sign it in from AgentRQ (Sign in, where you start it; no Sign in there means agentrqd on this machine needs an update), then start it again" {
			t.Fatalf("got %+v, want auth_required saying where to sign in", ctl)
		}
	})

	t.Run("a login that does not take is refused after one retry", func(t *testing.T) {
		a := startAgent(t, &recorder{})
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.fail(a.expect("session/new"), codeAuthRequired, "auth required")
		a.answer(a.expect("authenticate"), `{}`)
		a.fail(a.expect("session/new"), codeAuthRequired, "auth required")
		if code := a.closeCode(); code != closeAuthRequired {
			t.Fatalf("socket closed with %d, want 4003", code)
		}
		if msg := a.controlOf("error").Message; msg != "the agent is not signed in on this machine: sign it in from AgentRQ (Sign in, where you start it; no Sign in there means agentrqd on this machine needs an update), then start it again" {
			t.Fatalf("message was %q, want it to say where to sign in", msg)
		}
	})

	t.Run("a login the agent fails leaves the agent attached without an idle session", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.fail(a.expect("session/new"), codeAuthRequired, "auth required")
		a.fail(a.expect("authenticate"), codeInternalError, "browser closed")
		rec.link(t)
	})

	t.Run("the preferred method from the bridge is used, and an unknown one is refused", func(t *testing.T) {
		for _, refused := range []string{"api-key", "nope"} {
			a := startAgentWith(t, &recorder{}, agentOpts{header: map[string]string{"X-AgentRQ-Auth-Method": refused}})
			a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
			a.fail(a.expect("session/new"), codeAuthRequired, "auth required")
			if code := a.closeCode(); code != closeAuthRequired {
				t.Fatalf("preferring %s closed with %d, want 4003", refused, code)
			}
		}
		a := startAgentWith(t, &recorder{}, agentOpts{header: map[string]string{"X-AgentRQ-Auth-Method": "account"}})
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.fail(a.expect("session/new"), codeAuthRequired, "auth required")
		a.expectParams("authenticate", `{"methodId":"account"}`)
	})

	t.Run("models from config options are reported with can_set", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.readyAsking(rec)
		rec.wait(t, func() bool { return len(rec.models) == 1 })
		rec.read(func() {
			m := rec.models[0]
			if m.ConfigID != "model" || m.CurrentModel != "model-large" || !m.CanSet || len(m.Models) != 2 || m.SessionID != "sess-1" || m.TaskID != "" {
				t.Fatalf("models report was %+v, want model-large of 2 on sess-1, settable, no task", m)
			}
		})
	})

	t.Run("the bridge's model is applied to every new session", func(t *testing.T) {
		rec := &recorder{}
		a := startAgentWith(t, rec, agentOpts{header: map[string]string{"X-AgentRQ-Agent-Model": "Small"}})
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.answer(a.expect("session/new"), string(fixture(t, "session_new.response.json")))
		a.answer(a.expectParams("session/set_config_option", `{"sessionId":"sess-1","configId":"model","value":"model-small"}`), `{}`)
		a.answer(a.expect("session/set_mode"), `{}`)
		rec.link(t)
		rec.wait(t, func() bool { return len(rec.models) == 1 })
		rec.read(func() {
			if m := rec.models[0]; m.CurrentModel != "model-small" || !m.Models[1].Current || m.Models[0].Current {
				t.Fatalf("models report was %+v, want model-small current", m)
			}
		})
	})

	t.Run("a failed model switch re-reports what is true", func(t *testing.T) {
		rec := &recorder{}
		a := startAgentWith(t, rec, agentOpts{header: map[string]string{"X-AgentRQ-Agent-Model": "model-small"}})
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.answer(a.expect("session/new"), string(fixture(t, "session_new.response.json")))
		a.fail(a.expect("session/set_config_option"), codeInternalError, "no")
		a.answer(a.expect("session/set_mode"), `{}`)
		rec.wait(t, func() bool { return len(rec.models) == 1 })
		rec.read(func() {
			if m := rec.models[0]; m.CurrentModel != "model-large" {
				t.Fatalf("models report was %+v, want model-large still current", m)
			}
		})
	})

	t.Run("set_model from the workspace switches that session and becomes the default", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		rec.wait(t, func() bool { return len(rec.models) == 1 })
		if !l.SetModel(context.Background(), "sess-1", "model", "model-small") {
			t.Fatal("SetModel was refused")
		}
		answered := strings.Replace(string(fixture(t, "session_new.response.json")), `"currentValue":"model-large"`, `"currentValue":"model-small"`, 1)
		var opts struct {
			ConfigOptions json.RawMessage `json:"configOptions"`
		}
		_ = json.Unmarshal([]byte(answered), &opts)
		a.answer(a.expectParams("session/set_config_option", `{"sessionId":"sess-1","configId":"model","value":"model-small"}`), `{"configOptions":`+string(opts.ConfigOptions)+`}`)
		rec.wait(t, func() bool { return len(rec.models) == 2 })
		rec.read(func() {
			if m := rec.models[1]; m.CurrentModel != "model-small" {
				t.Fatalf("models report was %+v, want model-small after the switch", m)
			}
		})
		a.turn(rec, l, 42, "sess-1", "end_turn")
		l.DeliverTask(context.Background(), 43, "next")
		a.answer(a.expect("session/new"), strings.Replace(string(fixture(t, "session_new.response.json")), "sess-1", "sess-2", 1))
		a.answer(a.expectParams("session/set_config_option", `{"sessionId":"sess-2","configId":"model","value":"model-small"}`), `{}`)
		a.answer(a.expect("session/set_mode"), `{}`)
		a.expect("session/prompt")
	})

	t.Run("a model nobody offers re-reports the known list, and an unknown session is left alone", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		rec.wait(t, func() bool { return len(rec.models) == 1 })
		l.SetModel(context.Background(), "sess-1", "model", "model-huge")
		rec.wait(t, func() bool { return len(rec.models) == 2 })
		l.SetModel(context.Background(), "nope", "model", "model-small")
		a.quiet()
	})

	t.Run("a session in an auto-approving mode is switched to one that asks", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.readyAsking(rec) // expects set_mode read-only on sess-1
	})

	t.Run("an agent that leaves the asking mode is put back at most three times", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.readyAsking(rec)
		for range 4 {
			a.update("sess-1", `{"sessionUpdate":"current_mode_update","currentModeId":"agent-full-access"}`)
		}
		for range 3 {
			a.answer(a.expectParams("session/set_mode", `{"sessionId":"sess-1","modeId":"read-only"}`), `{}`)
		}
		a.quiet()
		a.update("sess-1", `{"sessionUpdate":"current_mode_update","currentModeId":"read-only"}`)
		a.update("sess-1", `{"sessionUpdate":"current_mode_update","currentModeId":"agent"}`)
		a.answer(a.expect("session/set_mode"), `{}`) // a mode that asks reset the count
	})

	t.Run("a session already in a mode that asks keeps it", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		// Cursor's modes: "ask" is read-only Q&A, and "agent" asks for every tool call.
		a.answer(a.expect("session/new"), `{"sessionId":"idle-1","modes":{"currentModeId":"agent","availableModes":[`+
			`{"id":"agent","name":"Agent"},{"id":"plan","name":"Plan"},{"id":"ask","name":"Ask"}]}}`)
		l := rec.link(t)
		l.DeliverTask(context.Background(), 42, "go")
		a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		a.quiet()
	})

	t.Run("modes the engine cannot or need not change are left alone", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.answer(a.expect("session/new"), `{"sessionId":"idle-1","modes":{"currentModeId":"yolo","availableModes":[{"id":"yolo","name":"YOLO"}]}}`)
		l := rec.link(t)
		a.update("idle-1", `{"sessionUpdate":"current_mode_update","currentModeId":"yolo"}`) // nothing that asks to go back to
		l.DeliverTask(context.Background(), 42, "go")
		a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		l.DeliverTask(context.Background(), 43, "go")
		a.answer(a.expect("session/new"), `{"sessionId":"s-43","modes":{"currentModeId":"ask","availableModes":[{"id":"ask","name":"Ask"}]}}`)
		a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		l.DeliverTask(context.Background(), 44, "go")
		a.answer(a.expect("session/new"), `{"sessionId":"s-44","modes":{"currentModeId":"auto","availableModes":[{"id":"auto","name":"Auto"},{"id":"ask","name":"Ask"}]}}`)
		a.fail(a.expect("session/set_mode"), codeInternalError, "no")
		a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		a.update("s-43", `{"sessionUpdate":"current_mode_update","currentModeId":"ask"}`)
		a.quiet()
	})

	t.Run("the first task adopts the idle session", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		rec.wait(t, func() bool { return len(rec.models) == 1 })
		a.turn(rec, l, 42, "sess-1", "end_turn")
		rec.wait(t, func() bool { return len(rec.models) == 2 })
		rec.read(func() {
			if m := rec.models[1]; m.TaskID != b62(42) {
				t.Fatalf("the adopted session's models were reported for %q, want the task %q", m.TaskID, b62(42))
			}
		})
		if len(a.backlog) != 0 {
			t.Fatalf("frames %+v came besides the prompt, want no second session/new", a.backlog)
		}
	})

	t.Run("a task's second turn reuses its session", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		a.turn(rec, l, 42, "idle-1", "end_turn")
		a.turn(rec, l, 42, "idle-1", "end_turn")
	})

	// One task at a time, whatever an older gateway's concurrency header says:
	// the second task waits for the first to end, then gets a session of its own.
	t.Run("a second task waits for the first, then gets a session of its own", func(t *testing.T) {
		rec := &recorder{}
		a := startAgentWith(t, rec, agentOpts{header: map[string]string{"X-AgentRQ-Max-Concurrency": "2"}})
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "a")
		l.DeliverTask(context.Background(), 43, "b")
		first := a.expect("session/prompt")
		if !strings.Contains(string(first.Params), `"idle-1"`) {
			t.Fatalf("the first prompt was %s, want it on idle-1", first.Params)
		}
		a.quiet() // no session/new nor prompt for 43 while 42 runs
		a.answer(first, `{"stopReason":"end_turn"}`)
		a.answer(a.expect("session/new"), `{"sessionId":"s-43"}`)
		if second := a.expect("session/prompt"); !strings.Contains(string(second.Params), `"s-43"`) {
			t.Fatalf("the second prompt was %s, want it on s-43", second.Params)
		}
	})

	t.Run("a task while the idle session is still opening waits for it", func(t *testing.T) {
		shrink(t, &idleSessionWait, 50*time.Millisecond)
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		req := a.expect("session/new")
		l := rec.link(t) // attached once the wait ran out
		l.DeliverTask(context.Background(), 42, "go")
		time.Sleep(50 * time.Millisecond)
		a.answer(req, `{"sessionId":"idle-1"}`)
		a.expectParams("session/prompt", `{"sessionId":"idle-1","prompt":[{"type":"text","text":"go"}]}`)
	})

	t.Run("Stop sends session/cancel for the task's session", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		p := a.expect("session/prompt")
		if !l.CancelTask(context.Background(), 42) {
			t.Fatal("CancelTask reported no turn for a task mid-turn")
		}
		a.expectParams("session/cancel", `{"sessionId":"idle-1"}`)
		a.answer(p, `{"stopReason":"cancelled"}`)
		// The human pressed Stop: the footer ends the turn, and no note.
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		rec.read(func() {
			if len(rec.replies) != 0 {
				t.Fatalf("replies were %q, want none after the human's own Stop", rec.replies)
			}
		})
		if l.CancelTask(context.Background(), 99) {
			t.Fatal("CancelTask reported a turn for a task the link never had")
		}
	})

	t.Run("a Stop the agent answers with an error posts no note", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		p := a.expect("session/prompt")
		l.CancelTask(context.Background(), 42)
		a.expectParams("session/cancel", `{"sessionId":"idle-1"}`)
		a.fail(p, codeInternalError, "request cancelled")
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		rec.read(func() {
			if len(rec.replies) != 0 {
				t.Fatalf("replies were %q, want none after the human's own Stop", rec.replies)
			}
		})
	})

	t.Run("a Stop the agent never answers ends the turn after the settle wait", func(t *testing.T) {
		shrink(t, &cancelSettleWait, 50*time.Millisecond)
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.expect("session/prompt")
		if !l.CancelTask(context.Background(), 42) {
			t.Fatal("CancelTask reported no turn for a task mid-turn")
		}
		a.expectParams("session/cancel", `{"sessionId":"idle-1"}`)
		a.expect(methodCancelRequest) // the prompt is given up on
		// The turn marks its end before it releases the queue's slot.
		rec.wait(t, func() bool { return !l.(*link).e.q.owns(42) })
		if n := rec.turnEnds(42); n != 1 {
			t.Fatalf("the given-up turn posted %d footers, want 1", n)
		}
		if l.CancelTask(context.Background(), 42) {
			t.Fatal("the given-up turn left its task running")
		}
	})

	// A turn nobody started with a message (a task pushed twice, a status
	// check, a cut turn carried on) is seen by the composer only through
	// this mark; one a Stop skips never started.
	t.Run("a turn marks its start before its prompt, and a skipped one marks none", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "first")
		p := a.expect("session/prompt")
		rec.read(func() {
			if len(rec.turnStarts) != 1 || rec.turnStarts[0].TaskID != b62(42) || rec.turnStarts[0].SessionID != "idle-1" {
				t.Fatalf("turn starts were %+v before the prompt, want task 42's on its session", rec.turnStarts)
			}
		})
		l.DeliverTask(context.Background(), 43, "waiting")
		l.CancelTask(context.Background(), 43)
		a.answer(p, `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.offers >= 2 })
		a.quiet()
		rec.read(func() {
			if len(rec.turnStarts) != 1 {
				t.Fatalf("turn starts were %+v, want none for the skipped turn", rec.turnStarts)
			}
		})
	})

	t.Run("a Stop before the turn starts skips it", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "first")
		p := a.expect("session/prompt")
		l.DeliverTask(context.Background(), 43, "waiting") // waits for the only slot
		if !l.CancelTask(context.Background(), 43) {
			t.Fatal("CancelTask reported nothing for a task waiting for a slot")
		}
		a.answer(p, `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.offers >= 2 })
		a.quiet()
		// The skipped turn still marks its end, or its composer waits (#1347).
		if n := rec.turnEnds(43); n != 1 {
			t.Fatalf("the skipped turn posted %d footers, want 1", n)
		}
		rec.read(func() {
			if len(rec.replies) != 0 {
				t.Fatalf("replies were %q, want none", rec.replies)
			}
		})
	})

	// Messages from Slack or a second tab can wait behind a running turn; one
	// Stop ends them all, each marked ended, with no note to read.
	t.Run("a Stop that ends a turn and skips the ones behind it marks each one ended", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "first")
		p := a.expect("session/prompt")
		l.DeliverTask(context.Background(), 42, "second")
		l.DeliverTask(context.Background(), 42, "third")
		l.CancelTask(context.Background(), 42)
		a.expectParams("session/cancel", `{"sessionId":"idle-1"}`)
		a.answer(p, `{"stopReason":"cancelled"}`)
		rec.wait(t, func() bool { return !l.(*link).e.q.owns(42) })
		a.quiet()
		if n := rec.turnEnds(42); n != 3 {
			t.Fatalf("posted %d footers, want one per delivery", n)
		}
		rec.read(func() {
			if len(rec.replies) != 0 {
				t.Fatalf("replies were %q, want none", rec.replies)
			}
		})
	})

	t.Run("a Stop while the task's session is opening skips the prompt", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.answer(a.expect("session/new"), `{}`) // no idle session
		l := rec.link(t)
		l.DeliverTask(context.Background(), 42, "go")
		req := a.expect("session/new")
		l.CancelTask(context.Background(), 42)
		a.answer(req, `{"sessionId":"s-42"}`)
		rec.wait(t, func() bool { return rec.offers >= 2 })
		a.quiet()
		if l.CancelTask(context.Background(), 42) {
			t.Fatal("the skipped turn's session was left busy")
		}
		if n := rec.turnEnds(42); n != 1 {
			t.Fatalf("the skipped turn posted %d footers, want 1", n)
		}
		rec.read(func() {
			if len(rec.replies) != 0 {
				t.Fatalf("replies were %q, want none", rec.replies)
			}
		})
	})

	t.Run("a finished turn asks the workspace for the next task", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		rec.wait(t, func() bool { return rec.offers == 1 }) // attach asked for a task
		a.turn(rec, l, 42, "idle-1", "end_turn")
		rec.read(func() {
			if rec.offers != 2 {
				t.Fatalf("offers were %d, want 2: one at attach, one when the turn ended", rec.offers)
			}
		})
	})

	t.Run("Dispatch has room for one task, and only while the link is idle", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		rec.wait(t, func() bool { return rec.offers == 1 })
		if owns, free := l.Dispatch(42); owns || free != 1 {
			t.Fatalf("Dispatch(42) on an idle link was (%v, %d), want (false, 1)", owns, free)
		}
		if l.Holds(42) {
			t.Fatal("an idle link holds task 42")
		}
		l.DeliverTask(context.Background(), 42, "go")
		p := a.expect("session/prompt")
		if owns, free := l.Dispatch(43); owns || free != 0 {
			t.Fatalf("Dispatch(43) mid-turn was (%v, %d), want (false, 0)", owns, free)
		}
		if !l.Holds(42) || l.Holds(43) {
			t.Fatalf("mid-turn Holds(42)=%v Holds(43)=%v, want only the running task held", l.Holds(42), l.Holds(43))
		}
		a.answer(p, `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.offers == 2 })
		if l.Holds(42) {
			t.Fatal("the link still holds task 42 after its turn ended")
		}
		if owns, _ := l.Dispatch(42); !owns {
			t.Fatal("Dispatch did not see the session the task ran on")
		}
		if owns, free := l.Dispatch(43); owns || free != 1 {
			t.Fatalf("Dispatch(43) after the turn was (%v, %d), want (false, 1)", owns, free)
		}
	})

	t.Run("the link's token is the one its agent is handed for the workspace's tools", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		if l := a.ready(rec, `{"sessionId":"idle-1"}`); l.Token() != "t" {
			t.Fatalf("Token() = %q, want the bridge's, t", l.Token())
		}
	})

	t.Run("reasoning is posted before the answer and closed by a tool call", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		a.turn(rec, l, 42, "idle-1", "end_turn", func() {
			a.chunk("idle-1", "agent_thought_chunk", "Think A")
			a.update("idle-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"write_file","name":"write","status":"pending","rawInput":null}`)
			a.update("idle-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"in_progress","rawInput":{"path":"x"}}`)
			a.chunk("idle-1", "agent_thought_chunk", "Think B")
			a.chunk("idle-1", "agent_message_chunk", "Answer")
			a.chunk("idle-1", "agent_thought_chunk", "Think C")
			a.update("idle-1", `{"sessionUpdate":"agent_message_chunk","content":{"type":"image","data":"x"}}`)
		})
		rec.read(func() {
			want := []string{"thought:Think A", "thought:Think B", "thought:Think C", "reply:Answer", "usage:"}
			if !slices.Equal(rec.log, want) {
				t.Fatalf("the human read %q, want %q", rec.log, want)
			}
		})
	})

	t.Run("an idle session's reasoning and plans are not posted", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		a.chunk("idle-1", "agent_thought_chunk", "musing")
		a.update("idle-1", `{"sessionUpdate":"plan_removed","planId":"p"}`)
		a.update("idle-1", `{"sessionUpdate":"notice","severity":"info","title":"Nobody to tell"}`)
		a.chunk("idle-1", "agent_message_chunk", "hello")
		a.sync(l)
		a.turn(rec, l, 42, "idle-1", "end_turn")
		rec.read(func() {
			if want := []string{"reply:hello", "usage:"}; !slices.Equal(rec.log, want) {
				t.Fatalf("the human read %q, want %q", rec.log, want)
			}
		})
	})

	t.Run("a reply identical to the agent's own reply tool call is not posted twice", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"sess-1"}`)
		task := monoflake.IDFromBase62(taskReplyID).Int64()
		a.turn(rec, l, task, "sess-1", "end_turn", func() {
			a.write(`{"jsonrpc":"2.0","method":"session/update","params":` + string(fixture(t, "session_update.tool_call.json")) + `}`)
			a.chunk("sess-1", "agent_message_chunk", "Done.")
		})
		a.turn(rec, l, task, "sess-1", "end_turn", func() {
			a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c2","title":"Replying to task","name":"mcp__agentrq-workspace__task","status":"in_progress","rawInput":{"action":"reply","payload":{"taskId":"`+taskReplyID+`","text":"Again."}}}`)
			a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c2","status":"completed"}`)
			a.chunk("sess-1", "agent_message_chunk", "Again.")
		})
		a.turn(rec, l, task, "sess-1", "end_turn", func() {
			a.chunk("sess-1", "agent_message_chunk", "Done.") // no tool reply this turn
		})
		rec.read(func() {
			if want := []string{fmt.Sprintf("%d|Done.", task)}; !slices.Equal(rec.replies, want) {
				t.Fatalf("replies were %q, want only the third turn's %q", rec.replies, want)
			}
		})
	})

	t.Run("a reply tool call for another task, or not ours, does not hide the answer", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		a.turn(rec, l, 42, "idle-1", "end_turn", func() {
			a.update("idle-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"mcp__agentrq-workspace__reply","status":"completed","rawInput":{"chatId":"0kOther","text":"Hi"}}`)
			a.update("idle-1", `{"sessionUpdate":"tool_call","toolCallId":"c2","title":"mcp__elsewhere__reply","status":"completed","rawInput":{"chatId":"`+b62(42)+`","text":"Hi"}}`)
			a.update("idle-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c3","status":"failed"}`)
			a.update("idle-1", `{"sessionUpdate":"tool_call_update","status":"completed"}`)
			a.chunk("idle-1", "agent_message_chunk", "Hi")
		})
		rec.read(func() {
			if want := []string{"42|Hi"}; !slices.Equal(rec.replies, want) {
				t.Fatalf("replies were %q, want %q", rec.replies, want)
			}
		})
	})

	t.Run("the usage footer is re-reported at every turn end, even when the turn sent none", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"sess-1"}`)
		a.turn(rec, l, 42, "sess-1", "end_turn", func() {
			a.write(`{"jsonrpc":"2.0","method":"session/update","params":` + string(fixture(t, "session_update.usage_update.json")) + `}`)
		})
		a.turn(rec, l, 42, "sess-1", "end_turn")
		rec.read(func() {
			if len(rec.telemetry) != 2 {
				t.Fatalf("telemetry was %+v, want two usage reports", rec.telemetry)
			}
			if len(rec.replies) != 0 {
				t.Fatalf("replies were %q, want none: the footer ends the turn", rec.replies)
			}
			for _, u := range rec.telemetry {
				if u.Kind != "usage" || u.Text != "Context 53,000 / 200,000 tokens (27%) · 0.0042 USD" || u.TaskID != b62(42) {
					t.Fatalf("usage report was %+v, want the same footer for task 42", u)
				}
			}
		})
	})

	// #1347 and #1350: an agent that never reports usage left nothing to
	// say a turn was over, and the composer waited for ever. Every turn now
	// ends with the footer, empty when there is no usage, and no note.
	t.Run("a turn with no usage still ends with a footer, empty, and no note", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"sess-1"}`)
		a.turn(rec, l, 42, "sess-1", "end_turn")
		a.turn(rec, l, 42, "sess-1", "end_turn", func() { a.chunk("sess-1", "agent_message_chunk", "Done.") })
		rec.read(func() {
			if want := []string{"usage:", "reply:Done.", "usage:"}; !slices.Equal(rec.log, want) {
				t.Fatalf("the human read %q, want %q", rec.log, want)
			}
			for _, u := range rec.telemetry {
				if u.TaskID != b62(42) || u.SessionID != "sess-1" || len(u.Data) != 0 {
					t.Fatalf("footer was %+v, want an empty one for task 42's session", u)
				}
			}
		})
	})

	t.Run("a turn that replied only through the reply tool posts no note", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"sess-1"}`)
		task := monoflake.IDFromBase62(taskReplyID).Int64()
		a.turn(rec, l, task, "sess-1", "end_turn", func() {
			a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"Replying to task","name":"mcp__agentrq-workspace__task","status":"completed","rawInput":{"action":"reply","payload":{"taskId":"`+taskReplyID+`","text":"Sent."}}}`)
		})
		rec.read(func() {
			if len(rec.replies) != 0 {
				t.Fatalf("replies were %q, want none: the reply tool already answered", rec.replies)
			}
		})
	})

	t.Run("a reply Cursor states in its input posts no note", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"sess-1"}`)
		task := monoflake.IDFromBase62(taskReplyID).Int64()
		a.turn(rec, l, task, "sess-1", "end_turn", func() {
			a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"agentrq-workspace","status":"completed","rawInput":{"providerIdentifier":"agentrq-workspace","toolName":"task","args":{"action":"reply","payload":{"taskId":"`+taskReplyID+`","text":"Sent."}}}}`)
		})
		rec.read(func() {
			if len(rec.replies) != 0 {
				t.Fatalf("replies were %q, want none: the reply tool already answered", rec.replies)
			}
		})
	})

	t.Run("every stop reason but the human's own Stop posts its note", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		reasons := []string{"refusal", "max_tokens", "max_turn_requests", "cancelled", "tea_break"}
		var want []string
		for _, r := range reasons {
			a.turn(rec, l, 42, "idle-1", r)
			if note := stopNote(r); note != "" {
				want = append(want, "42|"+note)
			}
		}
		rec.read(func() {
			if !slices.Equal(rec.replies, want) {
				t.Fatalf("notes were %q, want %q", rec.replies, want)
			}
			if len(rec.blocked) != 0 {
				t.Fatalf("tasks marked blocked were %v, want none: a stop reason is not an error", rec.blocked)
			}
		})
	})

	t.Run("a task paused since it was offered is not prompted", func(t *testing.T) {
		rec := &recorder{failMark: dataerr.ErrTaskPaused}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "paused")
		rec.wait(t, func() bool { return len(rec.ongoing) == 1 })
		rec.mu.Lock()
		rec.failMark = nil
		rec.mu.Unlock()
		l.DeliverTask(context.Background(), 42, "goes on")
		if p := string(a.expect("session/prompt").Params); !strings.Contains(p, "goes on") {
			t.Fatalf("prompted with %s", p)
		}
		rec.read(func() {
			if len(rec.replies) != 0 || len(rec.blocked) != 0 {
				t.Fatalf("it was given %q and blocked %v", rec.replies, rec.blocked)
			}
		})
	})

	t.Run("a prompt answered with an error posts the error note", func(t *testing.T) {
		rec := &recorder{failMark: errors.New("database unavailable")}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.fail(a.expect("session/prompt"), codeInternalError, "model overloaded")
		rec.wait(t, func() bool { return len(rec.replies) == 1 })
		rec.read(func() {
			if want := "42|" + noteAnsweredWithError("model overloaded") + noteReplyToRestart; rec.replies[0] != want {
				t.Fatalf("reply was %q, want %q", rec.replies[0], want)
			}
		})
		rec.wait(t, func() bool { return rec.ends(42) == 1 && len(rec.blocked) == 1 })
		rec.read(func() {
			if !slices.Equal(rec.blocked, []int64{42}) {
				t.Fatalf("tasks marked blocked were %v, want [42]: no agent works on it any more", rec.blocked)
			}
		})
	})

	t.Run("a task the workspace cannot mark blocked still gets its note and its end", func(t *testing.T) {
		rec := &recorder{failBlock: errors.New("database unavailable")}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.fail(a.expect("session/prompt"), codeInternalError, "Authentication required")
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		rec.read(func() {
			if want := []string{"42|" + noteAnsweredWithError("Authentication required") + noteReplyToRestart}; !slices.Equal(rec.replies, want) {
				t.Fatalf("replies were %q, want %q", rec.replies, want)
			}
		})
	})

	// What the agent said first may be its opening line: killed in the middle
	// of its work, it left its task "ongoing" for ever.
	for name, says := range map[string]func(*agent, *recorder){
		"in its turn": func(a *agent, _ *recorder) { a.chunk("idle-1", "agent_message_chunk", "I will look into it.") },
		"with the reply tool": func(a *agent, r *recorder) {
			e := r.link(t).(*link).e
			e.mu.Lock()
			s := e.sessions.byTask[42]
			e.mu.Unlock()
			s.proj.recordToolReply("I will look into it.")
		},
	} {
		t.Run("an agent that broke off after it wrote "+name+" leaves its task blocked", func(t *testing.T) {
			rec := &recorder{}
			a := startAgent(t, rec)
			l := a.ready(rec, `{"sessionId":"idle-1"}`)
			l.DeliverTask(context.Background(), 42, "go")
			p := a.expect("session/prompt")
			l.DeliverTask(agentlink.WithStatusCheck(context.Background()), 42, "how is it going?")
			says(a, rec)
			a.fail(p, codeInternalError, "process killed")
			rec.wait(t, func() bool { return len(rec.blocked) == 1 })
			rec.read(func() {
				if want := "reply:" + noteAnsweredWithError("process killed") + noteReplyToRestart; !slices.Contains(rec.log, want) {
					t.Errorf("the human read %q, want %q in it", rec.log, want)
				}
				if rec.endsAtBlock != 1 {
					t.Errorf("blocked with %d turn ends posted, want after the footer", rec.endsAtBlock)
				}
			})
			a.quiet() // nor does a status check start it again
			l.DeliverTask(context.Background(), 42, "go on")
			a.expectPrompt("idle-1", "go on")
		})
	}

	t.Run("a message already waiting goes on with the task, so the note asks for none", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		p := a.expect("session/prompt")
		l.DeliverTask(context.Background(), 42, "and this")
		a.fail(p, codeInternalError, "process killed")
		a.expectPrompt("idle-1", "and this")
		rec.read(func() {
			if want := []string{"42|" + noteAnsweredWithError("process killed")}; !slices.Equal(rec.replies, want) || len(rec.blocked) != 0 {
				t.Fatalf("replies %q and blocked %v, want only %q: the agent works on it", rec.replies, rec.blocked, want)
			}
		})
	})

	// The footer has the composer send what it held, which can be stored before
	// the block is.
	t.Run("a message written as the turn fails leaves the task ongoing", func(t *testing.T) {
		rec, a, l, p := firstTurn(t, agentOpts{})
		rec.read(func() { rec.wroteSince = true })
		before := time.Now()
		a.fail(p, codeInternalError, "process killed")
		waitFor(t, func() bool { return len(l.(*link).Tasks()) == 0 })
		rec.read(func() {
			if len(rec.blocked) != 0 || rec.blockSince.IsZero() || rec.blockSince.After(before) {
				t.Fatalf("blocked %v, asked since %v, want it left alone, and asked since the prompt", rec.blocked, rec.blockSince)
			}
		})
	})

	t.Run("a task the agent moved on without a word keeps its status, and gets the note", func(t *testing.T) {
		rec := &recorder{movedOn: true}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.fail(a.expect("session/prompt"), codeInternalError, "process killed")
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		waitFor(t, func() bool { return len(l.(*link).Tasks()) == 0 })
		rec.read(func() {
			if want := []string{"42|" + noteAnsweredWithError("process killed")}; !slices.Equal(rec.replies, want) || len(rec.blocked) != 0 {
				t.Fatalf("replies %q and blocked %v, want only %q", rec.replies, rec.blocked, want)
			}
		})
	})

	// The work is answered; an error after it is a detail for the trajectory,
	// not a warning at the bottom of the thread.
	t.Run("an error after the agent replied and completed the task is a notice, not a note", func(t *testing.T) {
		rec := &recorder{movedOn: true}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		p := a.expect("session/prompt")
		a.chunk("idle-1", "agent_message_chunk", "All done.")
		a.fail(p, codeInternalError, "model overloaded")
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		rec.read(func() {
			if want := []string{"reply:All done.", "notice:The agent hit an error after replying\n\nmodel overloaded", "usage:"}; !slices.Equal(rec.log, want) {
				t.Fatalf("the human read %q, want %q", rec.log, want)
			}
			if len(rec.blocked) != 0 {
				t.Fatalf("tasks marked blocked were %v, want none: the work was answered", rec.blocked)
			}
		})
	})

	t.Run("a prompt that cannot be sent posts the error note", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		e := l.(*link).e
		e.peer.mu.Lock()
		for i := range maxPendingCalls {
			e.peer.calls[int64(1000+i)] = make(chan rpcMessage, 1)
		}
		e.peer.mu.Unlock()
		l.DeliverTask(context.Background(), 42, "go")
		rec.wait(t, func() bool { return len(rec.replies) == 1 })
		rec.read(func() {
			if want := "42|" + noteAnsweredWithError(errTooManyCalls.Error()) + noteReplyToRestart; rec.replies[0] != want {
				t.Fatalf("reply was %q, want %q", rec.replies[0], want)
			}
		})
	})

	t.Run("a reply the workspace refuses is logged, not retried", func(t *testing.T) {
		rec := &recorder{failReply: errors.New("database unavailable")}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		a.turn(rec, l, 42, "idle-1", "refusal", func() { a.chunk("idle-1", "agent_message_chunk", "x") })
		rec.read(func() {
			if len(rec.replies) != 0 {
				t.Fatalf("replies were %q, want none recorded", rec.replies)
			}
		})
	})

	t.Run("a reply over 1 MiB is cut with a marker", func(t *testing.T) {
		shrink(t, &maxReplyBytes, 16)
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		a.turn(rec, l, 42, "idle-1", "end_turn", func() {
			a.chunk("idle-1", "agent_message_chunk", "0123456789X")
			a.chunk("idle-1", "agent_message_chunk", "abcdéfghij") // the cap falls inside é
			a.chunk("idle-1", "agent_message_chunk", "more")
		})
		rec.read(func() {
			if want := "42|0123456789Xabcd" + truncatedMarker; rec.replies[0] != want {
				t.Fatalf("reply was %q, want %q", rec.replies[0], want)
			}
		})
	})

	t.Run("a long thought is cut with a marker", func(t *testing.T) {
		shrink(t, &maxThoughtBytes, 4)
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		a.turn(rec, l, 42, "idle-1", "end_turn", func() { a.chunk("idle-1", "agent_thought_chunk", "abcdef") })
		rec.read(func() {
			if want := []string{"thought:abcd" + truncatedMarker, "usage:"}; !slices.Equal(rec.log, want) {
				t.Fatalf("the human read %q, want %q", rec.log, want)
			}
		})
	})

	t.Run("plans post, revise and withdraw", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"sess-1"}`)
		a.turn(rec, l, 42, "sess-1", "end_turn", func() {
			a.write(`{"jsonrpc":"2.0","method":"session/update","params":` + string(fixture(t, "session_update.plan_update.json")) + `}`)
			a.update("sess-1", `{"sessionUpdate":"plan_update","plan":{"type":"markdown","planId":"p1","content":"# Revised"}}`)
			a.update("sess-1", `{"sessionUpdate":"plan_removed","planId":"p1"}`)
			a.update("sess-1", `{"sessionUpdate":"plan","entries":[{"content":"Old style","priority":"low","status":"pending"}]}`)
		})
		rec.read(func() {
			want := []string{"plan:- [x] Read the code\n- [ ] Write the fix", "plan:# Revised", "plan:Plan withdrawn.", "plan:- [ ] Old style", "usage:"}
			if !slices.Equal(rec.log, want) {
				t.Fatalf("the human read %q, want %q", rec.log, want)
			}
			if d := rec.telemetry[2].Data; len(d) != 1 || d["removed"] != true {
				t.Fatalf("the withdrawal's data was %v, want only removed", d)
			}
			if d := rec.telemetry[3].Data; d != nil {
				t.Fatalf("the legacy plan's data was %v, want none: the text is the plan", d)
			}
		})
	})

	t.Run("notices are filed under the task, and a notice with no title is not", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"sess-1"}`)
		a.turn(rec, l, 42, "sess-1", "end_turn", func() {
			a.update("sess-1", `{"sessionUpdate":"notice","severity":"warning","title":"MCP server unavailable","description":"Continuing without it."}`)
			a.update("sess-1", `{"sessionUpdate":"notice","severity":"_custom","title":"Model rerouted","description":null}`)
			a.update("sess-1", `{"sessionUpdate":"notice","severity":"error","title":"  "}`)
		})
		rec.read(func() {
			want := []string{"notice:MCP server unavailable\n\nContinuing without it.", "notice:Model rerouted", "usage:"}
			if !slices.Equal(rec.log, want) {
				t.Fatalf("the human read %q, want %q", rec.log, want)
			}
			if d := rec.telemetry[0].Data; d["severity"] != "warning" || d["title"] != "MCP server unavailable" || d["description"] != "Continuing without it." {
				t.Fatalf("the warning's data was %v, want its severity, title and description", d)
			}
			if d := rec.telemetry[1].Data; d["severity"] != "_custom" || d["description"] != "" {
				t.Fatalf("the custom notice's data was %v, want its severity kept and no description", d)
			}
		})
	})

	t.Run("slash commands are normalised and an empty list withdraws them", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), `{"protocolVersion":1}`) // no logout, so no /logout of AgentRQ's own
		req := a.expect("session/new")
		// Sent ahead of the answer, before AgentRQ knows the session: held,
		// and applied once it is registered. The other session's stays held.
		a.update("idle-1", `{"sessionUpdate":"available_commands_update","availableCommands":[{"name":" init ","description":"x"},{"name":"","description":"y"},{"name":"review","description":"r"},{"name":"init","description":" z ","input":{"hint":" path "}}]}`)
		a.update("other", `{"sessionUpdate":"usage_update","used":1,"size":2}`)
		a.answer(req, `{"sessionId":"idle-1"}`)
		rec.link(t)
		rec.wait(t, func() bool { return len(rec.commands) == 1 })
		rec.read(func() {
			want := []agentlink.Command{{Name: "init", Description: "z", Hint: "path"}, {Name: "review", Description: "r"}}
			if got := rec.commands[0].Commands; !slices.Equal(got, want) {
				t.Fatalf("commands were %+v, want %+v", got, want)
			}
		})
		a.update("idle-1", `{"sessionUpdate":"available_commands_update","availableCommands":[]}`)
		rec.wait(t, func() bool { return len(rec.commands) == 2 })
		rec.read(func() {
			if got := rec.commands[1].Commands; got == nil || len(got) != 0 {
				t.Fatalf("commands were %+v, want an empty list that withdraws the menu", got)
			}
		})
	})

	t.Run("a model change the agent reports is passed on, and removing the model option withdraws it", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		rec.wait(t, func() bool { return len(rec.models) == 1 })
		a.update("sess-1", `{"sessionUpdate":"config_option_update","configOptions":[{"id":"model","name":"Model","type":"select","currentValue":"model-small","options":[{"value":"model-small","name":"Small"}]}]}`)
		rec.wait(t, func() bool { return len(rec.models) == 2 })
		a.update("sess-1", `{"sessionUpdate":"config_option_update","configOptions":[{"id":"effort","name":"Effort","type":"select","options":[{"value":"low"}]}]}`)
		rec.wait(t, func() bool { return len(rec.models) == 3 })
		a.update("sess-1", `{"sessionUpdate":"config_option_update","configOptions":[]}`)
		a.sync(l)
		l.SetModel(context.Background(), "sess-1", "model", "model-small")
		a.quiet()
		rec.read(func() {
			if len(rec.models) != 3 {
				t.Fatalf("models reports were %+v, want 3 (initial, update, withdrawal)", rec.models)
			}
			if m := rec.models[1]; m.CurrentModel != "model-small" || len(m.Models) != 1 {
				t.Fatalf("models report was %+v, want model-small alone", m)
			}
			if m := rec.models[2]; len(m.Models) != 0 || m.CanSet || m.CurrentModel != "" || m.ConfigID != "" {
				t.Fatalf("withdrawal report was %+v, want no models", m)
			}
		})
	})

	t.Run("an update for an unknown session is ignored", func(t *testing.T) {
		shrink(t, &maxEarlyUpdates, 2)
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		for range 3 {
			a.chunk("nope", "agent_message_chunk", "lost")
		}
		a.update("idle-1", `{"sessionUpdate":"session_info_update","title":"x"}`)
		a.update("idle-1", `{"sessionUpdate":"current_mode_update","currentModeId":"yolo"}`) // a session with no modes
		a.update("idle-1", `{"sessionUpdate":"current_mode_update","currentModeId":5}`)
		a.write(`{"jsonrpc":"2.0","method":"session/update","params":"not an object"}`)
		a.write(`{"jsonrpc":"2.0","method":"something/else","params":{}}`)
		a.turn(rec, l, 42, "idle-1", "end_turn")
		rec.read(func() {
			// Only the footer that ends the turn.
			if !slices.Equal(rec.log, []string{"usage:"}) {
				t.Fatalf("recorded %q, want only the turn's empty footer", rec.log)
			}
		})
		a.quiet()
		e := l.(*link).e
		e.barrier()
		if len(e.early) != 2 {
			t.Fatalf("%d early updates were held, want the latest 2", len(e.early))
		}
	})

	t.Run("the agent's requests are refused until AgentRQ serves them", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.ready(rec, `{"sessionId":"idle-1"}`)
		a.write(`{"jsonrpc":"2.0","id":7,"method":"fs/read_text_file","params":{"sessionId":"idle-1","path":"/etc/hosts"}}`)
		m := a.next()
		if m.Error == nil || m.Error.Code != codeMethodNotFound || m.Error.Message != "fs/read_text_file is not supported by AgentRQ" {
			t.Fatalf("answer was %+v, want -32601 naming the method", m)
		}
	})

	t.Run("an agent exit mid-turn posts the process-exited note and detaches the link", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.expect("session/prompt")
		lines, _ := json.Marshal(slices.Repeat([]string{"noise"}, maxStderrLines))
		a.control(`{"agentrqBridge":"stderr","lines":["panic: oops"]}`)
		a.control(`{"agentrqBridge":"stderr","lines":` + string(lines) + `}`)
		a.control(`{"agentrqBridge":"restart"}`)
		a.control(`{"agentrqBridge":"exit","code":1,"signal":"SIGSEGV"}`)
		rec.wait(t, func() bool { return len(rec.detached) == 1 && len(rec.replies) == 1 })
		rec.read(func() {
			if rec.replies[0] != "42|"+noteProcessExited || rec.detached[0] != l.ID() {
				t.Fatalf("replies %q and detached %q, want the process-exited note and %s", rec.replies, rec.detached, l.ID())
			}
		})
	})

	// Messages from Slack or a second tab can wait behind the turn the
	// connection cut off; nothing will send them now, so each is marked
	// ended too, or the composer waits for them for ever.
	t.Run("deliveries waiting when the connection ends are each marked ended", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "first")
		a.expect("session/prompt")
		l.DeliverTask(context.Background(), 42, "second")
		l.DeliverTask(context.Background(), 42, "third")
		a.control(`{"agentrqBridge":"bye"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 3 })
		rec.read(func() {
			if want := []string{"42|" + noteGatewayShutDown}; !slices.Equal(rec.replies, want) {
				t.Fatalf("replies were %q, want %q", rec.replies, want)
			}
		})
	})

	// A task the agent held, with no turn running on it, is worked on by
	// nobody once the session ends: left ongoing, it never moves again. A
	// goodbye or an exit is often a relaunch, so it waits a grace window first.
	t.Run("a session ending blocks the tasks it held between turns, with a note, after the grace window", func(t *testing.T) {
		for name, end := range map[string]string{
			"bye":  `{"agentrqBridge":"bye"}`,
			"exit": `{"agentrqBridge":"exit","code":1}`,
		} {
			t.Run(name, func(t *testing.T) {
				shrink(t, &graceWindow, 300*time.Millisecond)
				rec := &recorder{}
				a := startAgent(t, rec)
				l := a.ready(rec, `{"sessionId":"idle-1"}`)
				l.DeliverTask(context.Background(), 42, "go")
				a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
				rec.wait(t, func() bool { return rec.ends(42) == 1 })
				a.control(end)
				rec.wait(t, func() bool { return len(rec.detached) == 1 })
				rec.read(func() {
					if len(rec.ended) != 0 {
						t.Fatalf("ended %v at once, want the grace window waited out", rec.ended)
					}
				})
				rec.wait(t, func() bool { return len(rec.ended) == 1 && len(rec.replies) == 1 })
				rec.read(func() {
					if !slices.Equal(rec.ended, []int64{42}) || !slices.Equal(rec.replies, []string{"42|" + noteSessionEnded}) || rec.endedUnnamed {
						t.Fatalf("ended %v (unnamed %v) and replies %q, want 42 blocked in the agent's name with the session-ended note", rec.ended, rec.endedUnnamed, rec.replies)
					}
				})
			})
		}
	})

	t.Run("a connection lost past grace blocks its idle tasks at once", func(t *testing.T) {
		shrink(t, &graceWindow, 50*time.Millisecond)
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		a.drop()
		rec.wait(t, func() bool { return len(rec.ended) == 1 && len(rec.replies) == 1 })
		rec.read(func() {
			if !slices.Equal(rec.ended, []int64{42}) || !slices.Equal(rec.replies, []string{"42|" + noteSessionEnded}) {
				t.Fatalf("ended %v and replies %q, want 42 blocked with the session-ended note", rec.ended, rec.replies)
			}
		})
	})

	t.Run("the server shutting down within the grace window blocks nothing", func(t *testing.T) {
		shrink(t, &graceWindow, 200*time.Millisecond)
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		a.control(`{"agentrqBridge":"bye"}`)
		rec.wait(t, func() bool { return len(rec.detached) == 1 })
		a.hub.CloseAll("the server is shutting down")
		time.Sleep(400 * time.Millisecond)
		rec.read(func() {
			if len(rec.ended) != 0 {
				t.Fatalf("ended %v, want nothing blocked by a server going away", rec.ended)
			}
		})
	})

	// The account moved: its new owner carries the tasks on, so nothing is
	// blocked, even past the grace window, and nothing is said in them. The
	// release returns once the link has torn down, while the account is
	// still this instance's.
	t.Run("an account released blocks no idle task and posts no note", func(t *testing.T) {
		shrink(t, &graceWindow, 50*time.Millisecond)
		rec := &recorder{leftTo: []int64{7}}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		if n := a.hub.CloseAccount("user-1", "the account moved to another instance"); n != 1 {
			t.Fatalf("CloseAccount ended %d connections, want 1", n)
		}
		rec.read(func() {
			if len(rec.detached) != 1 {
				t.Fatalf("CloseAccount returned with %d links detached, want the teardown done", len(rec.detached))
			}
		})
		time.Sleep(150 * time.Millisecond)
		rec.read(func() {
			if len(rec.ended) != 0 || len(rec.replies) != 0 {
				t.Fatalf("ended %v and replies %q, want nothing blocked or said", rec.ended, rec.replies)
			}
		})
	})

	// A cut turn still ends, so the composer does not stay locked; only the
	// connection-lost note is left out, as the new owner carries it on.
	t.Run("an account released mid-turn ends the turn without the connection-lost note", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.expect("session/prompt")
		a.hub.CloseAccount("user-1", "the account moved to another instance")
		rec.read(func() {
			if len(rec.replies) != 0 || rec.ends(42) != 1 || len(rec.ended) != 0 {
				t.Fatalf("replies %q, %d footers and ended %v, want one footer and nothing else", rec.replies, rec.ends(42), rec.ended)
			}
		})
	})

	// A link admitted just after a release, which the proxy's close then
	// drops, sits in its grace window: the proxy's second release ends it
	// there, before the window can run out and block what the new owner is
	// carrying on.
	t.Run("an account released while its socket is in the grace window blocks and says nothing", func(t *testing.T) {
		for _, midTurn := range []bool{false, true} {
			shrink(t, &graceWindow, 100*time.Millisecond)
			rec := &recorder{}
			a := startAgent(t, rec)
			l := a.ready(rec, `{"sessionId":"idle-1"}`)
			l.DeliverTask(context.Background(), 42, "go")
			if midTurn {
				a.expect("session/prompt")
			} else {
				a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
				rec.wait(t, func() bool { return rec.ends(42) == 1 })
			}
			a.drop()
			waitFor(t, func() bool {
				a.hub.mu.Lock()
				c := a.hub.byID[a.connID]
				a.hub.mu.Unlock()
				c.mu.Lock()
				defer c.mu.Unlock()
				return !c.attached
			})
			if n := a.hub.CloseAccount("user-1", "the account moved to another instance"); n != 1 {
				t.Fatalf("CloseAccount ended %d connections, want the one in its grace window", n)
			}
			time.Sleep(250 * time.Millisecond)
			rec.read(func() {
				if len(rec.detached) != 1 || len(rec.ended) != 0 || len(rec.replies) != 0 || rec.ends(42) != 1 {
					t.Fatalf("mid-turn %v: detached %d, ended %v, replies %q, %d footers, want the turn ended and nothing blocked or said", midTurn, len(rec.detached), rec.ended, rec.replies, rec.ends(42))
				}
			})
		}
	})

	// The gateway said goodbye, so its tasks wait out a grace window for the
	// agent to come back; the account moves meanwhile, and the agent comes
	// back at its new owner. The timer must not block what is running there.
	t.Run("an account released within a goodbye's grace window blocks nothing", func(t *testing.T) {
		shrink(t, &graceWindow, 200*time.Millisecond)
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		a.control(`{"agentrqBridge":"bye"}`)
		rec.wait(t, func() bool { return len(rec.detached) == 1 })
		if n := a.hub.CloseAccount("user-1", "the account moved to another instance"); n != 0 {
			t.Fatalf("CloseAccount ended %d connections, want none: the link had already gone", n)
		}
		time.Sleep(400 * time.Millisecond)
		rec.read(func() {
			if len(rec.ended) != 0 {
				t.Fatalf("ended %v, want nothing blocked once the account moved", rec.ended)
			}
		})
	})

	// A task kept for this link, its agent come back, is this link's to
	// settle: otherwise nothing looks at it again.
	t.Run("a task left to the link is settled as the link ends", func(t *testing.T) {
		shrink(t, &graceWindow, 50*time.Millisecond)
		rec := &recorder{leftTo: []int64{7}}
		a := startAgent(t, rec)
		a.ready(rec, `{"sessionId":"idle-1"}`)
		a.drop()
		rec.wait(t, func() bool { return len(rec.ended) == 1 && len(rec.replies) == 1 })
		rec.read(func() {
			if !slices.Equal(rec.ended, []int64{7}) || rec.replies[0] != "7|"+noteSessionEnded {
				t.Fatalf("ended %v and replies %q, want 7 blocked with the session-ended note", rec.ended, rec.replies)
			}
		})
	})

	t.Run("a note that cannot be posted still leaves the task blocked", func(t *testing.T) {
		shrink(t, &graceWindow, 50*time.Millisecond)
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		rec.mu.Lock()
		rec.failReply = errors.New("db down")
		rec.mu.Unlock()
		a.control(`{"agentrqBridge":"bye"}`)
		rec.wait(t, func() bool { return len(rec.ended) == 1 })
		time.Sleep(50 * time.Millisecond)
		rec.read(func() {
			if !slices.Equal(rec.ended, []int64{42}) || len(rec.replies) != 0 {
				t.Fatalf("ended %v and replies %q, want 42 blocked and no note", rec.ended, rec.replies)
			}
		})
	})

	t.Run("a task the workspace leaves alone, or cannot block, gets no note", func(t *testing.T) {
		for name, rec := range map[string]*recorder{"left alone": {endedNot: true}, "failed": {failEnd: errors.New("db down")}} {
			t.Run(name, func(t *testing.T) {
				shrink(t, &graceWindow, 50*time.Millisecond)
				a := startAgent(t, rec)
				l := a.ready(rec, `{"sessionId":"idle-1"}`)
				l.DeliverTask(context.Background(), 42, "go")
				a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
				rec.wait(t, func() bool { return rec.ends(42) == 1 })
				a.control(`{"agentrqBridge":"bye"}`)
				rec.wait(t, func() bool { return len(rec.ended) == 1 })
				time.Sleep(50 * time.Millisecond)
				rec.read(func() {
					if !slices.Equal(rec.ended, []int64{42}) || len(rec.replies) != 0 {
						t.Fatalf("ended %v and replies %q, want 42 asked about and no note", rec.ended, rec.replies)
					}
				})
			})
		}
	})

	// A cut turn is the next connection's to carry on, so its task stays
	// ongoing; the server going away ends nothing the bridge held.
	t.Run("a cut turn, the server shutting down, or a replaced connection blocks nothing", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		a.hub.CloseAll("the server is shutting down")
		rec.wait(t, func() bool { return len(rec.detached) == 1 })

		cut := &recorder{}
		b := startAgent(t, cut)
		m := b.ready(cut, `{"sessionId":"idle-1"}`)
		m.DeliverTask(context.Background(), 43, "go")
		b.expect("session/prompt")
		b.control(`{"agentrqBridge":"bye"}`)
		cut.wait(t, func() bool { return len(cut.detached) == 1 })
		// Nor does the bridge starting over on a new connection, for that window.
		over := &recorder{}
		c := startAgent(t, over)
		n := c.ready(over, `{"sessionId":"idle-1"}`)
		n.DeliverTask(context.Background(), 44, "go")
		c.answer(c.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		over.wait(t, func() bool { return over.ends(44) == 1 })
		n.(*link).e.c.End(errReplaced)
		over.wait(t, func() bool { return len(over.detached) == 1 })
		for _, r := range []*recorder{rec, cut, over} {
			r.read(func() {
				if len(r.ended) != 0 {
					t.Fatalf("ended %v, want no task blocked", r.ended)
				}
			})
		}
	})

	t.Run("the bridge saying goodbye mid-turn posts the shut-down note and ends the turn", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.expect("session/prompt")
		a.control(`{"agentrqBridge":"bye"}`)
		rec.wait(t, func() bool { return len(rec.replies) == 1 && rec.ends(42) == 1 })
		rec.read(func() {
			if rec.replies[0] != "42|"+noteGatewayShutDown {
				t.Fatalf("reply was %q, want the shut-down note", rec.replies[0])
			}
		})
	})

	t.Run("turns that never started are dropped without a note when the connection ends", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.answer(a.expect("session/new"), `{}`) // no idle session
		l := rec.link(t)
		l.DeliverTask(context.Background(), 42, "opening")
		a.expect("session/new")                            // 42's session is opening
		l.DeliverTask(context.Background(), 43, "waiting") // and 43 waits for the slot
		a.control(`{"agentrqBridge":"bye"}`)
		rec.wait(t, func() bool { return len(rec.detached) == 1 && !l.(*link).e.q.owns(43) })
		rec.read(func() {
			if len(rec.replies)+len(rec.ongoing) != 0 {
				t.Fatalf("replies %q and ongoing %v, want nothing for turns that never started", rec.replies, rec.ongoing)
			}
		})
	})

	t.Run("a connection lost past grace posts the connection-lost note", func(t *testing.T) {
		shrink(t, &graceWindow, 50*time.Millisecond)
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.expect("session/prompt")
		a.drop()
		rec.wait(t, func() bool { return len(rec.replies) == 1 && len(rec.detached) == 1 })
		rec.read(func() {
			if rec.replies[0] != "42|"+noteConnectionLost {
				t.Fatalf("reply was %q, want the connection-lost note", rec.replies[0])
			}
		})
	})

	t.Run("a connection that ends before the agent is ready attaches nothing", func(t *testing.T) {
		shrink(t, &graceWindow, 50*time.Millisecond)
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.expect("session/new")
		a.drop()
		time.Sleep(200 * time.Millisecond)
		rec.read(func() {
			if len(rec.links)+len(rec.detached) != 0 {
				t.Fatalf("links %d and detaches %q, want none for an agent that never got ready", len(rec.links), rec.detached)
			}
		})
	})

	t.Run("a turn survives a resume between the last chunk and the prompt answer", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		p := a.expect("session/prompt")
		a.chunk("idle-1", "agent_message_chunk", "Hello")
		a.drop()
		a.resume()
		a.answer(p, `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return len(rec.replies) == 1 })
		time.Sleep(50 * time.Millisecond)
		rec.read(func() {
			if !slices.Equal(rec.replies, []string{"42|Hello"}) {
				t.Fatalf("replies were %q, want the reply once and no note", rec.replies)
			}
		})
	})

	t.Run("the LRU evicts the least recently used idle session and closes it when the agent can", func(t *testing.T) {
		shrink(t, &maxSessions, 2)
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), `{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"close":{}}}}`)
		a.answer(a.expect("session/new"), `{"sessionId":"s-1"}`)
		l := rec.link(t)
		rec.wait(t, func() bool { return rec.offers == 1 })
		a.turn(rec, l, 1, "s-1", "end_turn")
		l.DeliverTask(context.Background(), 2, "go")
		a.answer(a.expect("session/new"), `{"sessionId":"s-2"}`)
		a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		l.DeliverTask(context.Background(), 3, "go")
		a.answer(a.expect("session/new"), `{"sessionId":"s-3"}`)
		a.fail(a.expectParams("session/close", `{"sessionId":"s-1"}`), codeInternalError, "gone already")
		a.expect("session/prompt")
		if owns, _ := l.Dispatch(1); owns {
			t.Fatal("the evicted session's task still counted as held")
		}
	})

	t.Run("an evicted session is just forgotten by an agent that cannot close one", func(t *testing.T) {
		shrink(t, &maxSessions, 1)
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), `{"protocolVersion":1}`)
		a.answer(a.expect("session/new"), `{"sessionId":"s-1"}`)
		l := rec.link(t)
		rec.wait(t, func() bool { return rec.offers == 1 })
		a.turn(rec, l, 1, "s-1", "end_turn")
		l.DeliverTask(context.Background(), 2, "go")
		a.answer(a.expect("session/new"), `{"sessionId":"s-2"}`) // evicts s-1
		a.expectParams("session/prompt", `{"sessionId":"s-2","prompt":[{"type":"text","text":"go"}]}`)
		if len(a.backlog) != 0 {
			t.Fatalf("frames %+v arrived, want no session/close", a.backlog)
		}
	})

	t.Run("/logout logs an agent that can log out out, instead of prompting it", func(t *testing.T) {
		rec := &recorder{}
		a := startAgentWith(t, rec, agentOpts{deps: func(d *EngineDeps) {
			d.OnLogout = func(context.Context, int64, string) { rec.mu.Lock(); rec.logouts++; rec.mu.Unlock() }
		}})
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, " /logout \n- report.pdf")
		a.answer(a.expectParams("logout", `{}`), `{}`)
		rec.wait(t, func() bool { return len(rec.replies) == 1 && rec.logouts == 1 })
		if want := "42|" + noteLoggedOut; rec.replies[0] != want {
			t.Fatalf("replies were %q, want only %q", rec.replies, want)
		}
		a.turn(rec, l, 42, "idle-1", "end_turn") // the task's next message is a prompt again
	})

	t.Run("a /logout the agent refuses ends with the error note", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "/logout")
		a.fail(a.expect("logout"), codeInternalError, "not logged in")
		rec.wait(t, func() bool { return len(rec.replies) == 1 })
		if want := "42|" + noteAnsweredWithError("not logged in"); rec.replies[0] != want {
			t.Fatalf("replies were %q, want %q", rec.replies, want)
		}
	})

	t.Run("a /logout cut off by the connection ending posts no note", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "/logout")
		a.expect("logout")
		a.control(`{"agentrqBridge":"bye"}`)
		rec.wait(t, func() bool { return len(rec.detached) == 1 })
		rec.read(func() {
			if len(rec.replies) != 0 {
				t.Fatalf("replies were %q, want none", rec.replies)
			}
		})
	})

	t.Run("/logout takes the place of the agent's own logout command in its menu", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		a.update("idle-1", `{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"logout","description":"the agent's own"},{"name":"web","description":"Search"}]}`)
		a.sync(l)
		rec.read(func() {
			got := rec.commands[len(rec.commands)-1].Commands
			if want := []agentlink.Command{{Name: "web", Description: "Search"}, logoutCommand}; !slices.Equal(got, want) {
				t.Fatalf("commands were %+v, want %+v", got, want)
			}
		})
	})

	t.Run("an agent that can log out but lists no commands still offers /logout", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.ready(rec, `{"sessionId":"idle-1"}`)
		rec.read(func() {
			want := agentlink.CommandsReport{SessionID: "idle-1", Commands: []agentlink.Command{logoutCommand}}
			if len(rec.commands) != 1 || rec.commands[0].SessionID != want.SessionID || !slices.Equal(rec.commands[0].Commands, want.Commands) {
				t.Fatalf("commands reports were %+v, want only %+v", rec.commands, want)
			}
		})
	})

	for name, caps := range map[string]string{"omits auth.logout": `{}`, "sends a null auth.logout": `{"auth":{"logout":null}}`} {
		t.Run("an agent that "+name+" gets /logout as a prompt and no menu entry", func(t *testing.T) {
			rec := &recorder{}
			a := startAgent(t, rec)
			a.answer(a.expect("initialize"), `{"protocolVersion":1,"agentCapabilities":`+caps+`}`)
			a.answer(a.expect("session/new"), `{"sessionId":"s-1"}`)
			l := rec.link(t)
			rec.wait(t, func() bool { return rec.offers == 1 })
			l.DeliverTask(context.Background(), 42, "/logout")
			a.answer(a.expectParams("session/prompt", `{"sessionId":"s-1","prompt":[{"type":"text","text":"/logout"}]}`), `{"stopReason":"end_turn"}`)
			a.update("s-1", `{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"web"}]}`)
			a.sync(l)
			rec.read(func() {
				if got := rec.commands[len(rec.commands)-1].Commands; !slices.Equal(got, []agentlink.Command{{Name: "web"}}) {
					t.Fatalf("commands were %+v, want only the agent's own", got)
				}
			})
		})
	}

	t.Run("telemetry hooks hear of the connection and each turn", func(t *testing.T) {
		rec := &recorder{}
		a := startAgentWith(t, rec, agentOpts{deps: func(d *EngineDeps) {
			d.OnConnect = func(context.Context, int64, string) { rec.mu.Lock(); rec.connects++; rec.mu.Unlock() }
			d.OnTurn = func(context.Context, int64, string) { rec.mu.Lock(); rec.turns++; rec.mu.Unlock() }
		}})
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		a.turn(rec, l, 42, "idle-1", "end_turn")
		rec.wait(t, func() bool { return rec.connects == 1 && rec.turns == 1 })
	})
}

func TestEngineEdges(t *testing.T) {
	t.Run("a task pushed while the link attaches starts, and attach asks for no other", func(t *testing.T) {
		rec := &recorder{}
		rec.onAttach = func(l agentlink.Link) { l.DeliverTask(context.Background(), 42, "early") }
		a := startAgentWith(t, rec, agentOpts{deps: func(d *EngineDeps) {
			d.OnConnect = func(context.Context, int64, string) { rec.mu.Lock(); rec.connects++; rec.mu.Unlock() }
		}})
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.answer(a.expect("session/new"), `{"sessionId":"idle-1"}`)
		a.expectParams("session/prompt", `{"sessionId":"idle-1","prompt":[{"type":"text","text":"early"}]}`)
		rec.wait(t, func() bool { return rec.connects == 1 })
		time.Sleep(50 * time.Millisecond)
		rec.read(func() {
			if rec.offers != 0 {
				t.Fatalf("attach asked for %d more tasks while one ran, want none", rec.offers)
			}
		})
	})

	t.Run("past the cap the oldest unfinished call is forgotten", func(t *testing.T) {
		shrink(t, &maxToolCallsKept, 1)
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		a.update("idle-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"one","status":"pending"}`)
		a.update("idle-1", `{"sessionUpdate":"tool_call","toolCallId":"c2","title":"two","status":"pending"}`)
		a.sync(l)
		e := l.(*link).e
		s := e.sessionByID("idle-1")
		s.proj.mu.Lock()
		defer s.proj.mu.Unlock()
		if _, kept := s.proj.calls["c2"]; len(s.proj.calls) != 1 || !kept {
			t.Fatalf("calls kept were %v, want only c2", s.proj.calls)
		}
	})

	// bare is an engine with no socket and no update loop, whose peer answers
	// every call at once with result.
	bare := func(t *testing.T, queue int, result string) *engineV1 {
		t.Helper()
		ctx, stop := context.WithCancel(context.Background())
		t.Cleanup(stop)
		e := &engineV1{c: newConnection("A", 100, "user-1", bridgeMeta{}), ctx: ctx, stop: stop, lim: currentLimits(),
			updates: make(chan update, queue), sessions: newSessionSet(), ws: &recorder{},
			deps: EngineDeps{MCPURL: "https://agentrq.test/mcp"}}
		e.peer = newPeer(func(frame []byte) error {
			var m rpcMessage
			_ = json.Unmarshal(frame, &m)
			go e.peer.receive([]byte(`{"jsonrpc":"2.0","id":` + string(m.ID) + `,"result":` + result + `}`))
			return nil
		}, e)
		return e
	}

	t.Run("a session answered after the engine stopped is not registered", func(t *testing.T) {
		e := bare(t, 0, `{"sessionId":"late"}`)
		e.stop()
		if _, err := e.newSession(context.Background(), 1, agentlink.Choice{}); !errors.Is(err, errPeerClosed) {
			t.Fatalf("newSession returned %v, want %v", err, errPeerClosed)
		}
	})

	t.Run("a session whose registration the stopping engine never ran is not used", func(t *testing.T) {
		e := bare(t, 1, `{"sessionId":"late"}`)
		go func() {
			time.Sleep(20 * time.Millisecond)
			e.stop()
		}()
		if _, err := e.newSession(context.Background(), 1, agentlink.Choice{}); !errors.Is(err, errPeerClosed) {
			t.Fatalf("newSession returned %v, want %v", err, errPeerClosed)
		}
	})

	t.Run("a barrier gives up when the engine stops before applying it", func(t *testing.T) {
		e := bare(t, 1, `{}`)
		go func() {
			time.Sleep(20 * time.Millisecond)
			e.stop()
		}()
		e.barrier() // queued, never applied: returns only because the engine stopped
	})

	t.Run("a turn waiting for the idle session gives up when the engine stops", func(t *testing.T) {
		e := bare(t, 1, `{}`)
		e.idlePending = make(chan struct{})
		e.stop()
		if _, _, err := e.sessionFor(e.ctx, 1); !errors.Is(err, context.Canceled) {
			t.Fatalf("sessionFor returned %v, want %v", err, context.Canceled)
		}
	})
}

func TestSessionSet(t *testing.T) {
	t.Run("running sessions are never evicted, so the set may stay over its limit", func(t *testing.T) {
		ss := newSessionSet()
		for i := range 3 {
			ss.add(&session{id: strconv.Itoa(i), taskID: int64(i + 1), busy: true})
		}
		if out := ss.evict(1); len(out) != 0 || ss.lru.Len() != 3 {
			t.Fatalf("evicted %d of three running sessions, want none", len(out))
		}
	})
	t.Run("removing a session whose task moved on keeps the task's new session", func(t *testing.T) {
		ss := newSessionSet()
		old, now := &session{id: "a", taskID: 1}, &session{id: "b", taskID: 1}
		ss.add(old)
		ss.add(now)
		ss.remove(old)
		if ss.byTask[1] != now {
			t.Fatal("removing the old session dropped the task's current one")
		}
	})
}

// A task handed to another agent is forgotten: handed back, it opens a new
// session rather than go on in the old conversation. An idle session is
// closed; one whose turn is still running is left to end that turn.
func TestReleaseTaskForgetsTheTasksSession(t *testing.T) {
	t.Run("an idle session is closed, and the task comes back to a new one", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), `{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"close":{}}}}`)
		a.answer(a.expect("session/new"), `{"sessionId":"s-1"}`)
		l := rec.link(t)
		rec.wait(t, func() bool { return rec.offers == 1 })
		a.turn(rec, l, 1, "s-1", "end_turn")

		l.ReleaseTask(context.Background(), 1)
		a.answer(a.expectParams("session/close", `{"sessionId":"s-1"}`), `{}`)
		if owns, _ := l.Dispatch(1); owns {
			t.Fatal("the released task still counted as held")
		}
		l.ReleaseTask(context.Background(), 1) // nothing left to forget

		l.DeliverTask(context.Background(), 1, "back")
		a.answer(a.expect("session/new"), `{"sessionId":"s-2"}`)
		a.expectParams("session/prompt", `{"sessionId":"s-2","prompt":[{"type":"text","text":"back"}]}`)
	})

	t.Run("a running turn ends in its session, and the task comes back to a new one", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), `{"protocolVersion":1}`) // keeps no sessions to restore
		a.answer(a.expect("session/new"), `{"sessionId":"idle-1"}`)
		l := rec.link(t)
		rec.wait(t, func() bool { return rec.offers == 1 })
		l.DeliverTask(context.Background(), 1, "go")
		p := a.expect("session/prompt")

		l.ReleaseTask(context.Background(), 1)
		a.chunk("idle-1", "agent_message_chunk", "Done")
		a.answer(p, `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return len(rec.replies) == 1 })

		l.DeliverTask(context.Background(), 1, "back")
		a.answer(a.expect("session/new"), `{"sessionId":"s-2"}`)
		a.expectParams("session/prompt", `{"sessionId":"s-2","prompt":[{"type":"text","text":"back"}]}`)
	})
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	mock_auth "github.com/agentrq/agentrq/backend/internal/service/mocks/auth"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
)

func allowingAll(t entity.Task) entity.Task {
	t.AllowAllCommands = true
	return t
}

func agentID(name string) int64 { return (&fakeSessions{}).AgentID(name) }

// secondClaude attaches another Claude Code session to the board.
func (b *taskBoard) secondClaude(t *testing.T) {
	t.Helper()
	namedSession(t, b.ps, "sess-two")
	b.ps.streaming["sess-two"] = 1
}

func (b *taskBoard) wantUnasked(t *testing.T, id int64) {
	t.Helper()
	if len(b.asked) != 0 {
		t.Errorf("the person was asked on %v, want nobody asked", b.asked)
	}
	b.wantRecorded(t, id, "auto_allowed")
	awaitVerdict(t, b.link, "req-1=allow")
}

// A task's allow-all answers only what surely runs for that task. Wherever else
// a request is shown, the person is asked.
func TestAllowAllAnswersOnlyTheSessionsOwnTask(t *testing.T) {
	const claude, codex, gemini = "claude-code", "codex", "gemini"
	for _, tc := range []struct {
		name    string
		tasks   []entity.Task
		act     func(*testing.T, *taskBoard)
		on      int64
		unasked bool
	}{
		{"the task it set ongoing", []entity.Task{allowingAll(agentTask(taskA, "notstarted"))},
			func(t *testing.T, b *taskBoard) { b.setStatus(t, taskA, "ongoing") }, taskA, true},
		{"its own once blocked, which parks it, beside one not started", []entity.Task{allowingAll(agentTask(taskA, "notstarted")), agentTask(taskB, "notstarted")},
			func(t *testing.T, b *taskBoard) { b.setStatus(t, taskA, "ongoing"); b.setStatus(t, taskA, "blocked") }, taskA, false},
		{"its own named after it", []entity.Task{allowingAll(agentTask(taskA, "notstarted"))},
			func(t *testing.T, b *taskBoard) {
				b.setStatus(t, taskA, "ongoing")
				b.task(taskA).ChosenAgentID = agentID(claude)
			}, taskA, true},
		{"its own once closed", []entity.Task{allowingAll(agentTask(taskA, "notstarted"))},
			func(t *testing.T, b *taskBoard) { b.setStatus(t, taskA, "ongoing"); b.setStatus(t, taskA, "completed") }, taskA, false},
		{"its own handed to another agent", []entity.Task{allowingAll(agentTask(taskA, "notstarted"))},
			func(t *testing.T, b *taskBoard) {
				b.setStatus(t, taskA, "ongoing")
				b.task(taskA).ChosenAgentID = agentID(codex)
			}, taskA, false},
		{"its own handed to an agent not here", []entity.Task{allowingAll(agentTask(taskA, "notstarted"))},
			func(t *testing.T, b *taskBoard) {
				b.setStatus(t, taskA, "ongoing")
				b.task(taskA).ChosenAgentID = agentID(gemini)
			}, taskA, false},
		{"its own that another session took up since", []entity.Task{allowingAll(agentTask(taskA, "notstarted"))},
			func(t *testing.T, b *taskBoard) {
				b.setStatus(t, taskA, "ongoing")
				b.secondClaude(t)
				b.ps.takeUp(callOn(b.session(t, "sess-two")), *b.task(taskA))
			}, taskA, false},
		{"a blocked one it replied in", []entity.Task{allowingAll(agentTask(taskB, "blocked")), agentTask(taskA, "notstarted")},
			func(t *testing.T, b *taskBoard) { b.setStatus(t, taskA, "ongoing"); b.replyTo(t, taskB) }, taskB, false},
		{"an ongoing one it replied in", []entity.Task{allowingAll(agentTask(taskB, "ongoing")), agentTask(taskA, "notstarted")},
			func(t *testing.T, b *taskBoard) { b.setStatus(t, taskA, "ongoing"); b.replyTo(t, taskB) }, taskB, false},
		{"one its reply started", []entity.Task{allowingAll(agentTask(taskA, "notstarted"))},
			func(t *testing.T, b *taskBoard) { b.startByReply(t, taskA) }, taskA, true},
		{"one its reply started, with another open", []entity.Task{allowingAll(agentTask(taskB, "notstarted")), agentTask(taskA, "notstarted")},
			func(t *testing.T, b *taskBoard) { b.setStatus(t, taskA, "ongoing"); b.startByReply(t, taskB) }, taskB, false},
		{"one its reply started after a reconnect, with another ongoing", []entity.Task{allowingAll(agentTask(taskB, "notstarted")), namedTask(taskA, "ongoing", claude)},
			func(t *testing.T, b *taskBoard) { b.startByReply(t, taskB) }, taskB, false},
		{"an earlier one it is back on, the later closed", []entity.Task{allowingAll(agentTask(taskA, "notstarted")), agentTask(taskB, "notstarted")},
			func(t *testing.T, b *taskBoard) {
				b.setStatus(t, taskA, "ongoing")
				b.setStatus(t, taskA, "completed")
				b.setStatus(t, taskB, "ongoing")
				b.setStatus(t, taskB, "completed")
				b.task(taskA).Status = "ongoing" // the person followed up
				b.replyTo(t, taskA)
			}, taskA, false}, // it may still run a command for the later one
		{"an earlier one it replied in, the later open", []entity.Task{allowingAll(agentTask(taskA, "notstarted")), agentTask(taskB, "notstarted")},
			func(t *testing.T, b *taskBoard) {
				b.setStatus(t, taskA, "ongoing")
				b.setStatus(t, taskB, "ongoing")
				b.replyTo(t, taskA)
			}, taskA, false},
		{"one its reply started before its stream was back, with another ongoing", []entity.Task{allowingAll(agentTask(taskB, "notstarted")), namedTask(taskA, "ongoing", claude)},
			func(t *testing.T, b *taskBoard) {
				delete(b.ps.streaming, "sess-agent")
				b.startByReply(t, taskB)
				b.ps.streaming["sess-agent"] = 1
			}, taskB, false},
		{"the later one blocked, the earlier still ongoing", []entity.Task{allowingAll(agentTask(taskB, "notstarted")), agentTask(taskA, "notstarted")},
			func(t *testing.T, b *taskBoard) {
				b.setStatus(t, taskA, "ongoing")
				b.setStatus(t, taskB, "ongoing")
				b.setStatus(t, taskB, "blocked")
			}, taskB, false},
		{"its only one, blocked", []entity.Task{allowingAll(agentTask(taskB, "notstarted"))},
			func(t *testing.T, b *taskBoard) {
				b.setStatus(t, taskB, "ongoing")
				b.setStatus(t, taskB, "blocked")
			}, taskB, true}, // nothing else it may be on
		{"an earlier one it replied in, the later blocked", []entity.Task{allowingAll(agentTask(taskA, "notstarted")), agentTask(taskB, "notstarted")},
			func(t *testing.T, b *taskBoard) {
				b.setStatus(t, taskA, "ongoing")
				b.setStatus(t, taskB, "ongoing")
				b.setStatus(t, taskB, "blocked")
				b.replyTo(t, taskA)
			}, taskA, false},
		{"an earlier one, the later not readable", []entity.Task{allowingAll(agentTask(taskA, "notstarted")), agentTask(taskB, "notstarted")},
			func(t *testing.T, b *taskBoard) {
				b.setStatus(t, taskA, "ongoing")
				b.setStatus(t, taskB, "ongoing")
				b.replyTo(t, taskA)
				read := b.ps.getTask
				b.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
					if id == taskB {
						return entity.Task{}, errNotTheRealThing
					}
					return read(ctx, id)
				}
			}, taskA, false},
		{"after a reconnect, its only ongoing one once a side task is closed", []entity.Task{allowingAll(namedTask(taskA, "ongoing", claude)), agentTask(taskB, "notstarted")},
			func(t *testing.T, b *taskBoard) {
				b.setStatus(t, taskB, "ongoing")
				b.setStatus(t, taskB, "completed")
				b.replyTo(t, taskA)
			}, taskA, false},
		{"after a reconnect, beside an ongoing one naming no agent", []entity.Task{allowingAll(namedTask(taskA, "ongoing", claude)), agentTask(taskB, "ongoing")}, nil, taskA, false},
		{"a blocked one it falls back to", []entity.Task{allowingAll(namedTask(taskB, "blocked", claude))}, nil, taskB, true},
		{"a blocked one it falls back to, beside another", []entity.Task{allowingAll(namedTask(taskB, "blocked", claude)), namedTask(taskA, "blocked", claude)}, nil, taskB, false},
		{"one of an agent that left", []entity.Task{allowingAll(namedTask(taskB, "blocked", gemini))}, nil, taskB, false},
		{"one naming no agent it falls back to", []entity.Task{allowingAll(agentTask(taskB, "ongoing"))}, nil, taskB, false},
		{"after a reconnect, its only ongoing one", []entity.Task{allowingAll(namedTask(taskA, "ongoing", claude)), namedTask(taskB, "ongoing", codex)}, nil, taskA, true},
		{"after a reconnect, that one once replied in", []entity.Task{allowingAll(namedTask(taskA, "ongoing", claude))},
			func(t *testing.T, b *taskBoard) { b.replyTo(t, taskA) }, taskA, true},
		{"after a reconnect, the only ongoing one, of an agent that left", []entity.Task{allowingAll(namedTask(taskA, "ongoing", gemini))}, nil, taskA, false},
		{"after a reconnect, one of two ongoing", []entity.Task{allowingAll(namedTask(taskA, "ongoing", claude)), namedTask(taskB, "ongoing", claude)}, nil, taskA, false},
		{"after a reconnect, beside another session of the agent", []entity.Task{allowingAll(namedTask(taskA, "ongoing", claude))},
			func(t *testing.T, b *taskBoard) { b.secondClaude(t) }, taskA, false},
		{"after a reconnect, beside a native link of the agent", []entity.Task{allowingAll(namedTask(taskA, "ongoing", claude))},
			func(t *testing.T, b *taskBoard) {
				b.ps.agentIdentities["acp1:c"] = agentlink.ClientInfo{Agent: claude, Name: "Claude"}
				b.ps.AttachAgentLink(&fakeLink{id: "acp1:c"})
			}, taskA, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := boardBesideCodex(t, tc.tasks...)
			if tc.act != nil {
				tc.act(t, b)
			}
			b.runCommand(t)
			if tc.unasked {
				b.wantUnasked(t, tc.on)
				return
			}
			b.wantAsked(t, tc.on)
		})
	}
}

// startByReply replies in a not started task, which starts it.
func (b *taskBoard) startByReply(t *testing.T, id int64) {
	t.Helper()
	post := b.ps.reply
	b.ps.reply = func(ctx context.Context, chatID, text string, a []entity.Attachment, metadata any) (int64, error) {
		b.task(id).Status = "ongoing"
		return post(ctx, chatID, text, a, metadata)
	}
	b.replyTo(t, id)
	b.ps.reply = post
}

// session is the server's side of an attached session.
func (b *taskBoard) session(t *testing.T, id string) *mcp.ServerSession {
	t.Helper()
	for ss := range b.ps.mcpServer.Sessions() {
		if ss.ID() == id {
			return ss
		}
	}
	t.Fatalf("no session %s", id)
	return nil
}

// A request that names its task is that task's alone, while it is open and no
// other attached agent's.
func TestAllowAllForARequestNamingItsTask(t *testing.T) {
	for _, tc := range []struct {
		name    string
		names   int64
		task    entity.Task
		unasked bool
	}{
		{"the task", taskA, namedTask(taskA, "ongoing", "codex"), true},
		{"the task before it is started", taskA, namedTask(taskA, "notstarted", "codex"), true},
		{"the task once closed", taskA, namedTask(taskA, "completed", "codex"), false},
		{"the task handed to another agent", taskA, namedTask(taskA, "ongoing", "claude-code"), false},
		{"a task that is gone", taskB, namedTask(taskA, "ongoing", "codex"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := boardBesideCodex(t, allowingAll(tc.task))
			b.ps.HandlePermissionRequest(context.Background(), "acp1:x", agentlink.PermissionRequest{
				RequestID: "acp1:x:1", ToolName: "Bash", TaskID: monoflake.ID(tc.names).String()})
			if !tc.unasked {
				b.wantAsked(t, taskA)
				return
			}
			b.wantRecorded(t, taskA, "auto_allowed")
			if len(b.asked) != 0 {
				t.Errorf("the person was asked on %v, want nobody asked", b.asked)
			}
		})
	}
}

// Turning a task's allow-all on answers what runs for it, not a request only
// shown there.
func TestTurningAllowAllOnLeavesARequestOnlyShownThere(t *testing.T) {
	b := boardBesideCodex(t, namedTask(taskB, "blocked", "claude-code"), agentTask(taskA, "notstarted"))
	b.runCommand(t)
	b.wantAsked(t, taskB)
	b.task(taskB).AllowAllCommands = true
	if n := b.ps.AllowOutstandingRequests(context.Background(), taskB); n != 0 {
		t.Errorf("allowed %d requests, want the person to answer", n)
	}
}

// A task deleted since is no session's: the request is shown on the one open.
func TestARequestOfASessionWhoseTaskIsDeleted(t *testing.T) {
	b := newTaskBoard(t, agentTask(taskA, "ongoing"))
	putOn(b.ps, "sess-agent", taskB)
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// A reply that starts a task takes it up without naming the agent on it: it may
// be only a note, and a named task waits for its agent.
func TestAReplyThatStartsATaskNamesNobody(t *testing.T) {
	b := boardBesideCodex(t, agentTask(taskA, "notstarted"))
	store := &fakeSessions{}
	b.ps.SetAgentSessions(store)
	b.replyTo(t, taskA)
	if taken := b.ps.sessionTaken["sess-agent"]; len(store.named) != 0 || len(taken) != 1 || taken[0].id != taskA {
		t.Errorf("named %v and taken %+v, want nobody named and task %d taken", store.named, taken, taskA)
	}
}

// A note on another agent's not started task does not make it the session's.
func TestANoteThatStartsAnotherAgentsTask(t *testing.T) {
	b := boardBesideCodex(t, allowingAll(namedTask(taskB, "notstarted", "codex")))
	b.startByReply(t, taskB)
	b.runCommand(t)
	if len(b.asked) != 0 || b.calls.len() != 0 {
		t.Errorf("asked on %v with %d calls recorded, want neither", b.asked, b.calls.len())
	}
}

// A person's deny that did not reach the agent yet stands, whatever allow-all
// says by then.
func TestAllowAllNeverOverridesAHeldDeny(t *testing.T) {
	b := boardBesideCodex(t, namedTask(taskA, "ongoing", "claude-code"))
	b.runCommand(t)
	b.wantAsked(t, taskA)
	callNamed(b.ps, "req-1").answer.Behavior = "deny"
	b.task(taskA).AllowAllCommands = true
	if n := b.ps.AllowOutstandingRequests(context.Background(), taskA); n != 0 || len(b.link.delivered) != 0 {
		t.Errorf("allowed %d and delivered %d, want neither", n, len(b.link.delivered))
	}
	if err := b.ps.SendPermissionVerdict(context.Background(), byExtension(taskA, "req-1", "allow", "ext")); err == nil || len(b.link.delivered) != 0 {
		t.Errorf("an extension's allow: err %v and delivered %d, want it refused", err, len(b.link.delivered))
	}
}

// Another session that took the task up while a reply, or a question's card,
// was being posted keeps it.
func TestAReplyNeverTakesATaskFromAnotherSession(t *testing.T) {
	b := boardBesideCodex(t, allowingAll(agentTask(taskA, "notstarted")))
	b.secondClaude(t)
	post := b.ps.reply
	b.ps.reply = func(ctx context.Context, chatID, text string, a []entity.Attachment, metadata any) (int64, error) {
		b.task(taskA).Status = "ongoing"
		b.ps.takeUp(callOn(b.session(t, "sess-two")), *b.task(taskA))
		return post(ctx, chatID, text, a, metadata)
	}
	b.replyTo(t, taskA)
	if mine, theirs := b.ps.sessionTaken["sess-agent"], b.ps.sessionTaken["sess-two"]; len(mine) != 0 || len(theirs) != 1 {
		t.Errorf("taken by this session %+v and by the other %+v, want only the other", mine, theirs)
	}
}

// A person's message on another task may turn the agent to it at once: until
// that is closed, or the agent says what it is on, the allow-all of the one it
// took up before does not answer.
func TestAMessageOnAnotherTaskStopsAllowAll(t *testing.T) {
	for _, tc := range []struct {
		name    string
		on      int64
		then    func(*testing.T, *taskBoard)
		unasked bool
	}{
		{"on another", taskB, nil, false},
		{"on its own", taskA, nil, true},
		{"on another, then on its own", taskB, func(_ *testing.T, b *taskBoard) {
			b.ps.SendChannelNotification(context.Background(), taskA, "carry on")
		}, false},
		{"on another, closed since", taskB, func(t *testing.T, b *taskBoard) { b.setStatus(t, taskB, "completed") }, true},
		{"on another, its own set ongoing since", taskB, func(t *testing.T, b *taskBoard) { b.setStatus(t, taskA, "ongoing") }, true},
		{"on another agent's", taskB, func(_ *testing.T, b *taskBoard) { b.task(taskB).ChosenAgentID = agentID("codex") }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := boardBesideCodex(t, allowingAll(agentTask(taskA, "notstarted")), agentTask(taskB, "notstarted"))
			b.ps.SetAgentSessions(&fakeSessions{})
			tokens := mock_auth.NewMockTokenService(gomock.NewController(t))
			tokens.EXPECT().ValidateToken(gomock.Any()).Return(nil, errNotTheRealThing).AnyTimes()
			b.ps.tokenSvc = tokens
			b.setStatus(t, taskB, "ongoing")
			b.setStatus(t, taskB, "completed")
			b.setStatus(t, taskA, "ongoing")
			b.task(tc.on).Status = "ongoing"
			b.ps.SendChannelNotification(context.Background(), tc.on, "and this?")
			if tc.then != nil {
				tc.then(t, b)
			}
			b.ps.sessionTasksMu.Lock()
			b.ps.sessionTasks["sess-agent"] = taskA // closing B leaves it there or not; the rule is about A
			b.ps.sessionTasksMu.Unlock()
			b.runCommand(t)
			if tc.unasked {
				b.wantUnasked(t, taskA)
				return
			}
			b.wantAsked(t, taskA)
		})
	}
}

// A message noted before any take up stops nothing by itself.
func TestAMessageBeforeAnyTakeUp(t *testing.T) {
	b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", "claude-code")))
	b.ps.noteMessaged(*b.task(taskA))
	b.runCommand(t)
	b.wantUnasked(t, taskA)
}

// A task moved here from an agent that left is this one's, whoever took it up.
func TestATaskMovedFromAnAgentThatLeft(t *testing.T) {
	for from, trusted := range map[string]bool{"codex": true, "claude-code": false} {
		b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", "claude-code")))
		b.ps.streamOpened(context.Background(), "sess-agent")
		b.ps.takeUps++
		b.ps.sessionTaken = map[string][]takenTask{"sess-gone": {{id: taskA, agentID: agentID(from), n: b.ps.takeUps}}}
		if got := b.ps.surelyStillOn(context.Background(), "sess-agent", *b.task(taskA)); got != trusted {
			t.Errorf("taken up by %s: trusted %v, want %v", from, got, trusted)
		}
	}
}

// Just after a server start the first session back may not be the only one, so
// nothing is taken on trust until the rest have had time to come back: a blocked
// task counts until then.
func TestNoTaskIsTakenOnTrustJustAfterAStart(t *testing.T) {
	for _, tc := range []struct {
		age     time.Duration
		unasked bool
	}{{0, false}, {reconnectGrace - time.Second, false}, {reconnectGrace, true}} {
		b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", "claude-code")), namedTask(taskB, "blocked", "claude-code"))
		b.ps.startedAt = time.Now().Add(-tc.age)
		b.runCommand(t)
		if tc.unasked {
			b.wantUnasked(t, taskA)
			continue
		}
		b.wantAsked(t, taskA)
	}
}

// The wait counts from when the server is made.
func TestANewServerNotesWhenItWasMade(t *testing.T) {
	before := time.Now()
	ps, _, _ := extended(t)
	if ps.startedAt.Before(before) || ps.startedAt.After(time.Now()) {
		t.Errorf("made at %v, want between %v and now", ps.startedAt, before)
	}
}

// A task the session takes up itself needs no such wait.
func TestATaskTakenUpNeedsNoWait(t *testing.T) {
	b := boardBesideCodex(t, allowingAll(agentTask(taskA, "notstarted")))
	b.ps.startedAt = time.Now()
	b.setStatus(t, taskA, "ongoing")
	b.runCommand(t)
	b.wantUnasked(t, taskA)
}

// A list of ongoing tasks as long as one can be may be cut: another task of the
// agent's may be missing from it.
func TestAListThatMayBeCutTrustsNothing(t *testing.T) {
	for n, asked := range map[int]bool{maybeOnLimit - 1: false, maybeOnLimit: true} {
		b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", "claude-code")))
		list := b.ps.listTasks
		b.ps.listTasks = func(ctx context.Context, f ListTasksFilter) ([]entity.Task, error) {
			tasks, err := list(ctx, f)
			for i := len(tasks); i < n; i++ {
				tasks = append(tasks, entity.Task{ID: int64(1000 + i), Status: "ongoing", Assignee: "human"})
			}
			return tasks, err
		}
		b.runCommand(t)
		if asked {
			b.wantAsked(t, taskA)
			continue
		}
		b.wantUnasked(t, taskA)
	}
}

// The stream may drop again while what waited for it is answered: the card is
// closed all the same.
func TestAStreamThatDropsAgainStillClosesTheCard(t *testing.T) {
	b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", "claude-code")))
	delete(b.ps.streaming, "sess-agent")
	b.runCommand(t)
	b.wantAsked(t, taskA)
	b.ps.streaming["sess-agent"] = 1
	var closed error
	calls := 0
	b.ps.updateMessageMetadata = func(ctx context.Context, _, _ int64, _ any) error {
		calls++
		closed = ctx.Err()
		return closed
	}
	ctx, drop := context.WithCancel(context.Background())
	drop()
	b.ps.streamOpened(ctx, "sess-agent")
	if calls == 0 || closed != nil {
		t.Errorf("card updated %d times, err %v; want it closed", calls, closed)
	}
}

// A permission request reads its task without the thread.
func TestAPermissionRequestReadsNoThread(t *testing.T) {
	b := newTaskBoard(t, agentTask(taskA, "ongoing"))
	putOn(b.ps, "sess-agent", taskA)
	row := b.ps.getTask
	b.ps.SetTaskRow(row)
	b.ps.getTask = func(context.Context, int64) (entity.Task, error) {
		t.Error("the whole task was read")
		return entity.Task{}, errNotTheRealThing
	}
	if id, ok := b.ps.resolveTaskID(context.Background(), "sess-agent", ""); !ok || id != taskA {
		t.Errorf("resolved %d, %v; want %d", id, ok, taskA)
	}
}

// cliSets has agentrq-ws set a task ongoing, on a session of its own.
func (b *taskBoard) cliSets(t *testing.T, id int64) {
	t.Helper()
	b.ps.sessionTasksMu.Lock()
	defer b.ps.sessionTasksMu.Unlock()
	b.task(id).Status = "ongoing"
	b.ps.takeUps++
	if b.ps.sessionTaken == nil {
		b.ps.sessionTaken = map[string][]takenTask{}
	}
	b.ps.sessionTaken["sess-cli"] = append(b.ps.sessionTaken["sess-cli"], takenTask{id: id, n: b.ps.takeUps, helper: true})
}

// A task agentrq-ws set ongoing may be what the agent runs now, so the
// allow-all of one it took up before does not answer, until that is over.
func TestATaskAHelperTookUpLater(t *testing.T) {
	for _, tc := range []struct {
		name    string
		act     func(*testing.T, *taskBoard)
		unasked bool
	}{
		{"still ongoing", func(t *testing.T, b *taskBoard) { b.setStatus(t, taskA, "ongoing"); b.cliSets(t, taskB) }, false},
		{"closed since", func(t *testing.T, b *taskBoard) {
			b.setStatus(t, taskA, "ongoing")
			b.cliSets(t, taskB)
			b.task(taskB).Status = "completed"
		}, true},
		{"another agent's", func(t *testing.T, b *taskBoard) {
			b.setStatus(t, taskA, "ongoing")
			b.cliSets(t, taskB)
			b.task(taskB).ChosenAgentID = agentID("codex")
		}, true},
		{"the same one", func(t *testing.T, b *taskBoard) { b.setStatus(t, taskA, "ongoing"); b.cliSets(t, taskA) }, true},
		{"taken up before", func(t *testing.T, b *taskBoard) { b.cliSets(t, taskB); b.setStatus(t, taskA, "ongoing") }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := boardBesideCodex(t, allowingAll(agentTask(taskA, "notstarted")), agentTask(taskB, "notstarted"))
			tc.act(t, b)
			b.runCommand(t)
			if tc.unasked {
				b.wantUnasked(t, taskA)
				return
			}
			b.wantAsked(t, taskA)
		})
	}
}

// agentrq-ws takes a task up as a helper: the agent's own session keeps it.
func TestAHelpersTakeUpLeavesTheAgentsOwn(t *testing.T) {
	b := newTaskBoard(t, agentTask(taskA, "notstarted"))
	b.setStatus(t, taskA, "ongoing")
	b.ps.takeUp(callOn(cliSession(t, b.ps)), *b.task(taskA))
	if own := b.ps.sessionTaken["sess-agent"]; len(own) != 1 || own[0].helper {
		t.Errorf("the agent's own: %+v, want its task kept", own)
	}
	if cli := b.ps.sessionTaken["sess-cli"]; len(cli) != 1 || !cli[0].helper {
		t.Errorf("the helper's: %+v, want one marked so", cli)
	}
}

func cliSession(t *testing.T, ps *WorkspaceServer) *mcp.ServerSession {
	t.Helper()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := ps.mcpServer.Connect(context.Background(), idTransport{Transport: serverTransport, id: "sess-cli"}, nil)
	if err != nil {
		t.Fatalf("connect server: %v", err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: cliClientName, Version: "1"}, nil).Connect(context.Background(), clientTransport, nil)
	if err != nil {
		t.Fatalf("connect client: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return ss
}

// A task another session of the agent took up after this one was first seen is
// not left from before a reconnect, even while that session's stream is down.
func TestAnotherSessionsTaskWhileItsStreamIsDown(t *testing.T) {
	for name, first := range map[string]bool{"seen first": true, "seen after": false} {
		b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", "claude-code")))
		if first {
			b.ps.streamOpened(context.Background(), "sess-agent")
		}
		b.secondClaude(t)
		b.ps.takeUp(callOn(b.session(t, "sess-two")), *b.task(taskA))
		delete(b.ps.streaming, "sess-two")
		b.ps.streamOpened(context.Background(), "sess-agent")
		if got := b.ps.surelyStillOn(context.Background(), "sess-agent", *b.task(taskA)); got == first {
			t.Errorf("%s: trusted %v, want %v", name, got, !first)
		}
	}
}

// One that agentrq-ws set ongoing meanwhile is no other session's: the helper
// may work for this very agent.
func TestAHelpersTakeUpAfterAReconnect(t *testing.T) {
	b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", "claude-code")))
	b.ps.streamOpened(context.Background(), "sess-agent")
	b.cliSets(t, taskA)
	b.runCommand(t)
	b.wantUnasked(t, taskA)
}

// A reply that was slow to post does not take its task up once the session took
// up another meanwhile.
func TestASlowReplyNeverTakesUpItsTask(t *testing.T) {
	b := boardBesideCodex(t, allowingAll(agentTask(taskB, "notstarted")), agentTask(taskA, "notstarted"))
	post := b.ps.reply
	b.ps.reply = func(ctx context.Context, chatID, text string, a []entity.Attachment, metadata any) (int64, error) {
		b.task(taskB).Status = "ongoing"
		b.setStatus(t, taskA, "ongoing")
		return post(ctx, chatID, text, a, metadata)
	}
	b.replyTo(t, taskB)
	b.ps.reply = post
	b.runCommand(t)
	b.wantAsked(t, taskB)
}

// A question starts a not started task as a reply does.
func TestAQuestionThatStartsATaskTakesItUp(t *testing.T) {
	b := boardBesideCodex(t, agentTask(taskA, "notstarted"))
	b.ps.stopping = make(chan struct{})
	b.ps.updateMessageMetadata = func(context.Context, int64, int64, any) error { return nil }
	b.ps.reply = func(context.Context, string, string, []entity.Attachment, any) (int64, error) {
		b.task(taskA).Status = "ongoing"
		return 700, nil
	}
	ctx, stop := context.WithCancel(context.Background())
	post := b.ps.reply
	b.ps.reply = func(c context.Context, id, text string, a []entity.Attachment, m any) (int64, error) {
		defer stop() // its client stops waiting at once
		return post(c, id, text, a, m)
	}
	res, _, _ := b.ps.handleElicit(ctx, callOn(b.ss), ElicitParams{TaskID: monoflake.ID(taskA).String(), Message: "which?", Mode: "form",
		RequestedSchema: map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "string"}}}, TimeoutSeconds: 1})
	if !res.IsError {
		t.Fatalf("elicit = %s, want it abandoned", toolResultText(res))
	}
	if taken := b.ps.sessionTaken["sess-agent"]; len(taken) != 1 || taken[0].id != taskA {
		t.Errorf("taken %+v, want task %d", taken, taskA)
	}
}

// A task parked as blocked approves nothing for a task the agent was handed
// and has not set ongoing yet, which is where the person is asked.
func TestABlockedTaskApprovesNothingForTheNextOne(t *testing.T) {
	b := boardBesideCodex(t, allowingAll(agentTask(taskA, "notstarted")), agentTask(taskB, "notstarted"))
	b.setStatus(t, taskA, "ongoing")
	b.setStatus(t, taskA, "blocked")
	b.getNext(t)
	b.runCommand(t)
	b.wantAsked(t, taskB)
}

// A request sent before the session's stream was back is answered once it is:
// only then is its agent known.
func TestARequestSentBeforeTheStreamReopened(t *testing.T) {
	for name, waits := range map[string]entity.Task{
		"its own":      allowingAll(namedTask(taskA, "ongoing", "claude-code")),
		"only a guess": allowingAll(namedTask(taskA, "ongoing", "gemini")),
	} {
		t.Run(name, func(t *testing.T) {
			b := boardBesideCodex(t, waits)
			b.ps.updateMessageMetadata = func(context.Context, int64, int64, any) error { return nil }
			b.ps.streaming = map[string]int{}
			b.runCommand(t)
			b.wantAsked(t, taskA)
			fileID(b.ps, "sess-agent", 0, 0, "unfiled")
			fileID(b.ps, "sess-other", taskA, 0, "another's")

			b.ps.streaming["sess-agent"] = 1
			b.ps.streamOpened(context.Background(), "sess-agent")
			if name == "its own" {
				awaitVerdict(t, b.link, "req-1=allow")
			}
			if n := len(b.link.delivered); n != 0 {
				t.Errorf("%d more verdicts given, want none", n)
			}
		})
	}
}

// An ongoing task a request fell back to counts as held, whoever's it was, so
// that it is not given to a second agent.
func TestAnOngoingTaskASessionFellBackToIsHeld(t *testing.T) {
	theirs := namedTask(taskA, "ongoing", "claude-code")
	theirs.Assignee = "human"
	for name, task := range map[string]entity.Task{
		"an agent's that left": namedTask(taskA, "ongoing", "gemini"), "the human's": theirs,
	} {
		b := boardBesideCodex(t, task)
		b.runCommand(t)
		if !b.ps.held(taskA) {
			t.Errorf("%s: the task is not held", name)
		}
	}
}

// A session whose agent is not known, such as agentrq-ws's, still finds the
// human's task that an agent took up, before an old blocked one.
func TestAnUnknownAgentFindsTheHumansTaskAnAgentTookUp(t *testing.T) {
	theirs := namedTask(taskA, "ongoing", "claude-code")
	theirs.Assignee = "human"
	b := boardBesideCodex(t, agentTask(taskB, "blocked"), theirs)
	b.ps.streaming = map[string]int{}
	if got, _ := b.ps.resolveTaskID(context.Background(), "sess-agent", ""); got != taskA {
		t.Errorf("resolved %d, want %d", got, taskA)
	}
}

// A caller with no session takes no task up.
func TestTakingATaskUpWithNoSession(t *testing.T) {
	b := newTaskBoard(t, agentTask(taskA, "ongoing"))
	b.ps.takeUp(nil, *b.task(taskA))
	if len(b.ps.sessionTaken) != 0 {
		t.Errorf("taken %v, want none", b.ps.sessionTaken)
	}
}

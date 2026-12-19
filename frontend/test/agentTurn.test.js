// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest'

import { agentIsWorking, agentIsBusy, turnStartedAt, activitySince, formatElapsed, workDurations, workingPlaceholder } from '../src/composables/useAgentTurn'

const gateway = { agentSupportsStop: true, agentConnected: true }
const ongoing = { status: 'ongoing', assignee: 'agent' }

const fromHuman = (id = 'h1') => ({ id, sender: 'human', text: 'do the thing' })
const fromAgent = (id = 'a1') => ({ id, sender: 'agent', text: 'done' })
const usageFooter = (id = 'u1') => ({ id, sender: 'agent', metadata: { type: 'agent_usage' } })

describe('agentIsWorking', () => {
  // The whole point: the ACP gateway does not interrupt, so a message sent
  // after somebody has spoken and before the agent has answered is queued
  // behind the turn rather than read.
  it('is working from the moment somebody sends until the agent answers', () => {
    expect(
      agentIsWorking({ task: ongoing, workspace: gateway, messages: [fromAgent(), fromHuman()] })
    ).toBe(true)
  })

  // The gateway flushes a usage footer when the prompt resolves — "the last
  // usage snapshot of the turn" — so that, and not a reply, is the end of one.
  it('is waiting once the turn has been footed', () => {
    expect(
      agentIsWorking({ task: ongoing, workspace: gateway, messages: [fromHuman(), usageFooter()] })
    ).toBe(false)
  })

  // The bug in the obvious version. The gateway's own instructions tell agents
  // to report progress with `reply` every few steps, so a reply arriving is
  // usually the agent talking *while* it works. Unlocking on one hands the
  // composer back mid-turn and queues whatever is typed next.
  it('is still working when the agent replies in the middle of a turn', () => {
    const messages = [fromHuman('h1'), usageFooter('u1'), fromHuman('h2'), fromAgent('progress')]

    expect(agentIsWorking({ task: ongoing, workspace: gateway, messages })).toBe(true)
  })

  // An agent that publishes no usage at all would otherwise lock the composer
  // for good. Worse than the footer, but the old behaviour rather than a dead
  // end.
  it('falls back to a reply when the agent has never sent a footer', () => {
    expect(
      agentIsWorking({ task: ongoing, workspace: gateway, messages: [fromHuman(), fromAgent()] })
    ).toBe(false)
  })

  // The bug: on a task's first turn there is no footer yet, so an agent's
  // progress reply released the composer. Its next message went to the server,
  // waited there behind the running turn, and a Stop skipped it. Where every
  // agent attached ends its turns with a footer, a reply never ends one.
  it('is still working after a first-turn reply where every agent ends its turns with a footer', () => {
    const native = { ...gateway, agentEndsTurns: true }

    expect(agentIsWorking({ task: ongoing, workspace: native, messages: [fromAgent('progress')] })).toBe(true)
    expect(agentIsWorking({ task: ongoing, workspace: native, messages: [fromHuman(), fromAgent('progress')] })).toBe(true)
    expect(agentIsWorking({ task: ongoing, workspace: native, messages: [fromHuman(), fromAgent('progress'), usageFooter()] })).toBe(false)
  })

  // Pressing stop makes the prompt resolve, which flushes the footer — so the
  // composer comes back without anything else having to happen.
  it('is waiting again after a stopped turn is footed', () => {
    const stopNote = { id: 'n', sender: 'agent', text: 'The agent was stopped.' }
    const messages = [fromHuman(), stopNote, usageFooter()]

    expect(agentIsWorking({ task: ongoing, workspace: gateway, messages })).toBe(false)
  })

  // A task that has just been started has been handed to the agent and has
  // heard nothing back — which is working, not waiting.
  it('is working when the agent has not said anything yet', () => {
    expect(agentIsWorking({ task: ongoing, workspace: gateway, messages: [] })).toBe(true)
    expect(agentIsWorking({ task: ongoing, workspace: gateway })).toBe(true)
  })

  // Slack is a person sending a message into the task, and it queues behind a
  // turn exactly as the composer does.
  it('counts a message from Slack as somebody speaking', () => {
    const slack = { id: 's1', sender: 'slack', text: 'any update?' }

    expect(agentIsWorking({ task: ongoing, workspace: gateway, messages: [fromAgent(), slack] })).toBe(true)
  })

  // The countdown bubble is a message that has not gone anywhere yet, so it
  // cannot be what makes the agent busy — and if it were, sending with a delay
  // configured would lock the composer against its own pending message.
  it('ignores a message that has not been sent yet', () => {
    const pending = { ...fromHuman('p1'), _pending: true }

    expect(agentIsWorking({ task: ongoing, workspace: gateway, messages: [fromAgent(), pending] })).toBe(false)
  })

  // These arrive *during* a turn. Reading one as the end of it would hand the
  // composer back at the exact moment the agent is standing still waiting for
  // an answer, and the message would queue behind the rest of the turn.
  it('is still working while the agent is asking for something', () => {
    const permission = {
      id: 'p',
      sender: 'agent',
      metadata: { type: 'permission_request', status: 'pending' },
    }
    const elicitation = { id: 'e', sender: 'agent', metadata: { type: 'elicitation_request' } }

    expect(
      agentIsWorking({ task: ongoing, workspace: gateway, messages: [fromHuman(), permission] })
    ).toBe(true)
    expect(
      agentIsWorking({ task: ongoing, workspace: gateway, messages: [fromHuman(), elicitation] })
    ).toBe(true)
  })

  // A plan or a thought is the trace of a turn in progress, not the end of one.
  it('is still working while telemetry other than the footer arrives', () => {
    const plan = { id: 't', sender: 'agent', metadata: { type: 'agent_plan' } }
    const thought = { id: 'th', sender: 'agent', metadata: { type: 'agent_thought' } }
    const notice = { id: 'n', sender: 'agent', text: 'MCP server unavailable', metadata: { type: 'agent_notice', severity: 'warning' } }

    expect(agentIsWorking({ task: ongoing, workspace: gateway, messages: [fromHuman(), plan] })).toBe(true)
    expect(agentIsWorking({ task: ongoing, workspace: gateway, messages: [fromHuman(), thought] })).toBe(true)
    expect(agentIsWorking({ task: ongoing, workspace: gateway, messages: [fromHuman(), notice] })).toBe(true)
  })

  // Claude Code speaking MCP directly cannot be stopped and does not queue like
  // this. Taking its Send away would leave no way to say anything at all.
  it('is never working for an agent that cannot be stopped', () => {
    const plain = { agentSupportsStop: false, agentConnected: true }

    expect(agentIsWorking({ task: ongoing, workspace: plain, messages: [fromHuman()] })).toBe(false)
    expect(agentIsWorking({ task: ongoing, workspace: null, messages: [fromHuman()] })).toBe(false)
    expect(agentIsWorking({ task: ongoing, messages: [fromHuman()] })).toBe(false)
  })

  // `ongoing` is the only status in which an agent has the task. Treating the
  // others as working would lock the composer on a task nobody is acting on.
  it('is not working on a task no agent is holding', () => {
    for (const status of ['notstarted', 'pending', 'completed', 'blocked', 'rejected', 'cron', undefined]) {
      expect(
        agentIsWorking({ task: { status, assignee: 'agent' }, workspace: gateway, messages: [fromHuman()] })
      ).toBe(false)
    }
    expect(agentIsWorking({ workspace: gateway, messages: [fromHuman()] })).toBe(false)
  })

  // A task assigned to a person has no agent turn to be in the middle of.
  it('is not working on a task assigned to a human', () => {
    expect(
      agentIsWorking({
        task: { status: 'ongoing', assignee: 'human' },
        workspace: gateway,
        messages: [fromHuman()],
      })
    ).toBe(false)
  })

  it('reads the newest exchange, not the first', () => {
    const messages = [fromHuman('h1'), usageFooter('u1'), fromHuman('h2'), usageFooter('u2'), fromHuman('h3')]

    expect(agentIsWorking({ task: ongoing, workspace: gateway, messages })).toBe(true)
    expect(agentIsWorking({ task: ongoing, workspace: gateway, messages: messages.slice(0, 4) })).toBe(false)
  })

  // The server keeps one footer per task and rewrites it in place, so on a
  // follow-up turn the footer sits above the person's newer message. Its
  // reportedAt is what says the rewrite came after them.
  it('is waiting once the task\'s one footer is revised after the follow-up', () => {
    const messages = [
      { ...fromHuman('h1'), createdAt: '2026-10-12T10:00:00Z' },
      { ...usageFooter('u1'), createdAt: '2026-10-12T10:00:05Z', metadata: { type: 'agent_usage', reportedAt: '2026-10-12T10:01:09.5Z' } },
      { ...fromHuman('h2'), createdAt: '2026-10-12T10:01:00Z' },
    ]
    expect(agentIsWorking({ task: ongoing, workspace: gateway, messages })).toBe(false)
  })

  it('is still working when the footer was revised before the follow-up', () => {
    const messages = [
      { ...fromHuman('h1'), createdAt: '2026-10-12T10:00:00Z' },
      { ...usageFooter('u1'), createdAt: '2026-10-12T10:00:05Z', metadata: { type: 'agent_usage', reportedAt: '2026-10-12T10:00:50Z' } },
      { ...fromHuman('h2'), createdAt: '2026-10-12T10:01:00Z' },
    ]
    expect(agentIsWorking({ task: ongoing, workspace: gateway, messages })).toBe(true)
  })

  it('falls back to the footer\'s position when reportedAt cannot be read', () => {
    const messages = [
      { ...fromHuman('h1'), createdAt: '2026-10-12T10:00:00Z' },
      { ...usageFooter('u1'), createdAt: '2026-10-12T10:00:05Z', metadata: { type: 'agent_usage', reportedAt: 'soon' } },
      { ...fromHuman('h2'), createdAt: '2026-10-12T10:01:00Z' },
    ]
    expect(agentIsWorking({ task: ongoing, workspace: gateway, messages })).toBe(true)

    // A footer from a server older than reportedAt has none at all.
    const unstamped = messages.map((m) => (m.id === 'u1' ? { ...m, metadata: { type: 'agent_usage' } } : m))
    expect(agentIsWorking({ task: ongoing, workspace: gateway, messages: unstamped })).toBe(true)
    expect(agentIsWorking({ task: ongoing, workspace: gateway, messages: [...unstamped, usageFooter('u2')] })).toBe(false)
  })

  // The bug: a stop pressed before the agent reported any usage has no footer
  // to flush, only the gateway's note on why the turn ended — and an agent
  // that has footed earlier turns no longer counts a plain reply as the end.
  // The composer stayed locked and the queue was never sent.
  it('is waiting once the gateway says the turn ended early, footer or not', () => {
    const notes = [
      '⚠️ The turn was cancelled before the agent finished.',
      '⚠️ The agent refused to continue this turn.',
      '⚠️ The agent stopped mid-turn: it ran out of output tokens.',
      '⚠️ The agent stopped mid-turn: it reached its limit on model requests for a single turn.',
      '⚠️ The agent stopped for a reason this gateway does not recognise: other.',
    ]
    for (const text of notes) {
      const messages = [fromHuman('h1'), usageFooter('u1'), fromHuman('h2'), { id: 'n', sender: 'agent', text }]

      expect(agentIsWorking({ task: ongoing, workspace: gateway, messages })).toBe(false)
    }
  })

  // Only the gateway's own note, word for word. An agent saying it was
  // cancelled in a progress reply, or a telemetry message carrying the text,
  // is still mid-turn.
  it('is still working when something only looks like a stop note', () => {
    const lookalikes = [
      { id: 'q', sender: 'agent', text: 'The turn was cancelled before the agent finished.' },
      { id: 'r', sender: 'agent', text: 'Note: ⚠️ The turn was cancelled before the agent finished.' },
      { id: 's', sender: 'human', text: '⚠️ The turn was cancelled before the agent finished.' },
      { id: 't', sender: 'agent', text: '⚠️ The turn was cancelled before the agent finished.', metadata: { type: 'agent_thought' } },
      { id: 'u', sender: 'agent' },
    ]
    for (const note of lookalikes) {
      const messages = [fromHuman('h1'), usageFooter('u1'), fromHuman('h2'), note]

      expect(agentIsWorking({ task: ongoing, workspace: gateway, messages })).toBe(true)
    }
  })

  it('survives a messages list that is not one', () => {
    expect(agentIsWorking({ task: ongoing, workspace: gateway, messages: null })).toBe(true)
    expect(agentIsWorking()).toBe(false)
  })

  // The bug: a turn nobody sent a message for (the task handed over twice,
  // a status check, a cut turn carried on) left the composer idle, and a
  // message sent then waited on the server behind it, unseen by the agent.
  // The engine marks every turn's start on the footer; its end clears it.
  describe('a turn the footer marks as started', () => {
    const native = { ...gateway, agentEndsTurns: true }
    const ended = (id, reportedAt) => ({ id, sender: 'agent', metadata: { type: 'agent_usage', reportedAt } })
    const marked = (id, reportedAt, turnStartedAt) => ({ id, sender: 'agent', metadata: { type: 'agent_usage', reportedAt, turnStartedAt } })
    const spoke = { id: 'h1', sender: 'human', text: 'hi', createdAt: '2026-12-19T17:00:00Z' }

    it('is working though nobody spoke since the last turn ended', () => {
      const messages = [spoke, marked('u1', '2026-12-19T17:01:00Z', '2026-12-19T17:02:00Z')]

      expect(agentIsWorking({ task: ongoing, workspace: native, messages })).toBe(true)
      expect(agentIsBusy({ task: ongoing, workspace: native, messages })).toBe(true)
    })

    it('is working from a mark on a footer the turn has not yet reported on', () => {
      expect(agentIsWorking({ task: ongoing, workspace: native, messages: [marked('u1', undefined, '2026-12-19T17:02:00Z'), fromAgent()] })).toBe(true)
    })

    it('has ended once the footer is reported after the mark, or the mark is cleared', () => {
      const after = [spoke, marked('u1', '2026-12-19T17:03:00Z', '2026-12-19T17:02:00Z')]
      const cleared = [spoke, marked('u1', '2026-12-19T17:03:00Z', null)]
      const garbled = [spoke, marked('u1', '2026-12-19T17:03:00Z', 'not a time')]

      for (const messages of [after, cleared, garbled]) {
        expect(agentIsWorking({ task: ongoing, workspace: native, messages })).toBe(false)
      }
    })

    // A mark whose turn never ended (the server killed mid-turn, an agent
    // that cannot carry on) must not hold the composer with no agent there.
    it('is ignored while no agent is connected', () => {
      const messages = [spoke, marked('u1', '2026-12-19T17:01:00Z', '2026-12-19T17:02:00Z')]

      expect(agentIsWorking({ task: ongoing, workspace: { ...native, agentConnected: false }, messages })).toBe(false)
    })

    // A server restart starts a footer of its own: the one before it may
    // have been left marked, and says nothing of now.
    it('reads only the latest footer', () => {
      const messages = [spoke, marked('u1', undefined, '2026-12-19T17:02:00Z'), ended('u2', '2026-12-19T17:05:00Z')]

      expect(agentIsWorking({ task: ongoing, workspace: native, messages })).toBe(false)
    })
  })
})

describe('what the composer says', () => {
  // A Send that does not send has to say where the message went, or the box
  // reads as broken: it takes the text and nothing visibly happens.
  it('says the agent is working and that the message will be queued', () => {
    expect(workingPlaceholder()).toMatch(/working/i)
    expect(workingPlaceholder()).toMatch(/queued/i)
  })
})

describe('agentIsBusy', () => {
  const direct = { agentSupportsStop: false, agentConnected: true }

  it('follows the turn rules where the agent can be stopped', () => {
    expect(agentIsBusy({ task: ongoing, workspace: gateway, messages: [fromHuman()] })).toBe(true)
    expect(agentIsBusy({ task: ongoing, workspace: gateway, messages: [fromHuman(), usageFooter()] })).toBe(false)
  })

  it('is false with nobody connected', () => {
    const away = { ...direct, agentConnected: false }
    expect(agentIsBusy({ task: ongoing, workspace: away, messages: [fromHuman()] })).toBe(false)
    expect(agentIsBusy({ task: ongoing, workspace: { ...gateway, agentConnected: false }, messages: [fromHuman()] })).toBe(false)
    expect(agentIsBusy()).toBe(false)
  })

  it('is true for a connected agent that has not answered yet', () => {
    expect(agentIsBusy({ task: ongoing, workspace: direct, messages: [fromHuman()] })).toBe(true)
    expect(agentIsBusy({ task: ongoing, workspace: direct, messages: [] })).toBe(true)
    expect(agentIsBusy({ task: ongoing, workspace: direct })).toBe(true)
    expect(agentIsBusy({ task: ongoing, workspace: gateway })).toBe(true)
  })

  // Agents report progress with `reply` while they work, and say they are done
  // by moving the task out of ongoing, so a message from one does not end it.
  it('stays busy when the agent sends a message while the task is ongoing', () => {
    expect(agentIsBusy({ task: ongoing, workspace: direct, messages: [fromHuman(), fromAgent()] })).toBe(true)
    expect(agentIsBusy({ task: ongoing, workspace: direct, messages: [fromHuman(), usageFooter()] })).toBe(true)
    expect(agentIsBusy({ task: ongoing, workspace: gateway, messages: [fromHuman(), fromAgent()] })).toBe(true)
  })

  // Unlike agentIsWorking, which unlocks the composer on a reply from an agent
  // that never sends a footer, the sign of life stays.
  it('does not take a reply for the end of a turn on a gateway that sends no footers', () => {
    const messages = [fromHuman(), fromAgent()]
    expect(agentIsWorking({ task: ongoing, workspace: gateway, messages })).toBe(false)
    expect(agentIsBusy({ task: ongoing, workspace: gateway, messages })).toBe(true)
  })

  // #1350: an agent that reports no usage (a local model) answered, and the
  // working banner stayed on. The native engine ends every turn with a
  // footer, empty when there is no usage, and that is what clears it.
  it('ends at an empty footer from an agent that reports no usage', () => {
    const empty = { id: 'u1', sender: 'agent', text: '', metadata: { type: 'agent_usage', text: '' } }
    const messages = [fromHuman(), fromAgent(), empty]
    expect(agentIsBusy({ task: ongoing, workspace: gateway, messages })).toBe(false)
    expect(agentIsWorking({ task: ongoing, workspace: gateway, messages })).toBe(false)
  })

  it('ends at the native engine\'s plainer notes too', () => {
    for (const text of [
      '⚠️ The agent hit an error: model overloaded',
      '⚠️ The agent stopped: its process exited.',
      '⚠️ The agent stopped early: tea_break.',
      '⚠️ The agent declined to continue.',
    ]) {
      const note = { id: 'n1', sender: 'agent', text }
      expect(agentIsBusy({ task: ongoing, workspace: gateway, messages: [fromHuman(), note] })).toBe(false)
    }
  })

  it('ends at a turn\'s stop-reason note where the agent can be stopped', () => {
    const note = { id: 'n1', sender: 'agent', text: '⚠️ The turn was cancelled before the agent finished.' }
    expect(agentIsBusy({ task: ongoing, workspace: gateway, messages: [fromHuman(), fromAgent(), note] })).toBe(false)
  })

  it('is false for a task that is not the agent\'s to work on', () => {
    expect(agentIsBusy({ task: { status: 'ongoing', assignee: 'human' }, workspace: direct, messages: [fromHuman()] })).toBe(false)
    expect(agentIsBusy({ task: { status: 'completed', assignee: 'agent' }, workspace: direct, messages: [fromHuman()] })).toBe(false)
  })
})

describe('turnStartedAt', () => {
  it('is when the last person spoke', () => {
    const messages = [
      { sender: 'human', createdAt: '2026-10-11T10:00:00Z' },
      { sender: 'agent', createdAt: '2026-10-11T10:01:00Z' },
      { sender: 'slack', createdAt: '2026-10-11T10:02:00Z' },
    ]
    expect(turnStartedAt(messages)).toBe(Date.parse('2026-10-11T10:02:00Z'))
  })

  it('is when the footer marks a turn started, if that is later than the last person spoke', () => {
    const footer = (turnStartedAt) => ({ sender: 'agent', metadata: { type: 'agent_usage', reportedAt: '2026-10-11T10:01:00Z', turnStartedAt } })
    const human = { sender: 'human', createdAt: '2026-10-11T10:00:00Z' }

    expect(turnStartedAt([human, footer('2026-10-11T10:05:00Z')])).toBe(Date.parse('2026-10-11T10:05:00Z'))
    expect(turnStartedAt([footer('2026-10-11T10:05:00Z')])).toBe(Date.parse('2026-10-11T10:05:00Z'))
    expect(turnStartedAt([footer('2026-10-11T10:05:00Z'), { sender: 'human', createdAt: '2026-10-11T10:06:00Z' }])).toBe(Date.parse('2026-10-11T10:06:00Z'))
  })

  it('is null when nobody has spoken', () => {
    expect(turnStartedAt([{ sender: 'agent', createdAt: '2026-10-11T10:00:00Z' }])).toBeNull()
    expect(turnStartedAt([{ sender: 'human' }])).toBeNull()
    expect(turnStartedAt()).toBeNull()
  })
})

describe('formatElapsed', () => {
  it('reads seconds, minutes and hours', () => {
    expect(formatElapsed(7400)).toBe('7s')
    expect(formatElapsed(65000)).toBe('1m 05s')
    expect(formatElapsed(3720000)).toBe('1h 02m')
    expect(formatElapsed(-5)).toBe('0s')
  })
})

describe('workDurations', () => {
  const at = (sender, id, time, extra = {}) => ({ id, sender, createdAt: `2026-10-11T10:${time}Z`, ...extra })

  it('measures each agent message from the person message it answers', () => {
    const messages = [
      at('human', 'h1', '00:00'),
      at('agent', 'a1', '00:07'),
      at('agent', 'a2', '01:05'),
      at('human', 'h2', '02:00'),
      at('agent', 'a3', '02:30'),
    ]
    expect(workDurations(messages)).toEqual({ a1: '7s', a2: '1m 05s', a3: '30s' })
  })

  it('skips telemetry, sub-second replies, and messages with nothing to answer', () => {
    const messages = [
      at('agent', 'first', '00:00'),
      at('human', 'h1', '00:10'),
      at('agent', 'u1', '00:20', { metadata: { type: 'agent_usage' } }),
      at('agent', 'quick', '00:10'),
      { id: 'undated', sender: 'agent' },
      { id: 'h2', sender: 'human' },
      at('agent', 'orphan', '00:40'),
    ]
    expect(workDurations(messages)).toEqual({})
  })

  it('is empty for no messages', () => {
    expect(workDurations()).toEqual({})
  })
})

describe('activitySince', () => {
  const at = (sender, id, time, extra = {}) => ({ id, sender, createdAt: `2026-10-11T10:${time}Z`, ...extra })

  it('starts at the turn, and moves to the agent\'s latest message', () => {
    expect(activitySince([at('human', 'h', '00:00')])).toBe(Date.parse('2026-10-11T10:00:00Z'))
    expect(activitySince([at('human', 'h', '00:00'), at('agent', 'a', '01:00')])).toBe(Date.parse('2026-10-11T10:01:00Z'))
  })

  it('ignores telemetry and undated messages, and keeps the turn start if later', () => {
    const messages = [
      at('agent', 'a', '00:00'),
      at('human', 'h', '02:00'),
      at('agent', 'u', '03:00', { metadata: { type: 'agent_usage' } }),
    ]
    expect(activitySince(messages)).toBe(Date.parse('2026-10-11T10:02:00Z'))
    expect(activitySince([{ id: 'x', sender: 'agent' }])).toBeNull()
    expect(activitySince([at('agent', 'a', '01:00')])).toBe(Date.parse('2026-10-11T10:01:00Z'))
    expect(activitySince()).toBeNull()
  })
})

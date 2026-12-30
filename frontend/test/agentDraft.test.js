// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest'
import { nextTick, ref } from 'vue'

import {
  DRAFT_ID, applyDraftFrame, draftBlocks, draftBytes, draftEnded, draftReplacedBy, useAgentDraft, withDraft,
} from '../src/composables/useAgentDraft'

const whole = (text, extra = {}) => ({ turn: 7, offset: 0, text, full: true, thought: '', ...extra })
const delta = (offset, text, extra = {}) => ({ turn: 7, offset, text, full: false, thought: '', ...extra })

describe('applyDraftFrame', () => {
  it('starts from a whole frame and adds what follows it, counting bytes as the server does', () => {
    let draft = applyDraftFrame(null, whole('héllo', { thought: 'Reading.' }))
    expect(draft).toEqual({ turn: 7, text: 'héllo', bytes: 6, thought: 'Reading.' })
    draft = applyDraftFrame(draft, delta(6, ' wörld', { thought: 'Writing.' }))
    expect(draft).toEqual({ turn: 7, text: 'héllo wörld', bytes: 13, thought: 'Writing.' })
  })

  it('keeps the text when a frame was missed, and the next whole one heals it', () => {
    let draft = applyDraftFrame(null, whole('Hello'))
    draft = applyDraftFrame(draft, delta(9, 'lost', { thought: 'Still.' }))
    expect(draft).toEqual({ turn: 7, text: 'Hello', bytes: 5, thought: 'Still.' })
    draft = applyDraftFrame(draft, delta(9, 'lost'))
    expect(draft.thought).toBe('')
    draft = applyDraftFrame(draft, whole('Hello, again'))
    expect(draft.text).toBe('Hello, again')
  })

  it('ignores another turn\'s frame until its whole one, and a delta with nothing before it', () => {
    const draft = applyDraftFrame(null, whole('Hello'))
    expect(applyDraftFrame(draft, { ...delta(5, '!'), turn: 8 })).toBe(draft)
    expect(applyDraftFrame(null, delta(0, 'mid'))).toBe(null)
  })

  it('ends when the turn is done', () => {
    expect(applyDraftFrame(applyDraftFrame(null, whole('Hi')), { done: true })).toBe(null)
  })

  it('reads a frame with no reasoning line as none', () => {
    expect(applyDraftFrame(null, { turn: 1, text: 'x', full: true }).thought).toBe('')
    expect(applyDraftFrame({ turn: 1, text: 'x', bytes: 1, thought: 'a' }, { turn: 1, offset: 1, text: 'y' }).thought).toBe('')
  })

  it('counts UTF-8 bytes', () => {
    expect(draftBytes('aé😀')).toBe(7)
  })
})

describe('draftBlocks', () => {
  it('cuts where a blank line ends a block for certain', () => {
    expect(draftBlocks('# Title\n\nOne\ntwo\n\n\nThree\n\n---')).toEqual(['# Title', 'One\ntwo', 'Three', '---'])
  })

  it('keeps a list whole, loose items and continuations too, as the stored message reads it', () => {
    const list = '- step\n\n  detail\n\n- next\n\n1) one\n\n[ref]: https://example.com'
    expect(draftBlocks(`Intro\n\n${list}\n\nAfter`)).toEqual([`Intro\n\n${list}`, 'After'])
  })

  it('keeps a fenced block whole, blank lines and all, up to its own closing fence', () => {
    const text = 'Before\n\n```js\nconst a = 1\n\n~~~\n\nconst b = 2\n```\n\nAfter'
    expect(draftBlocks(text)).toEqual(['Before', '```js\nconst a = 1\n\n~~~\n\nconst b = 2\n```', 'After'])
  })

  it('keeps a fence still open as the last block', () => {
    expect(draftBlocks('Text\n\n~~~~\ncode\n\nmore')).toEqual(['Text', '~~~~\ncode\n\nmore'])
  })

  it('makes no block of nothing', () => {
    expect(draftBlocks('')).toEqual([])
    expect(draftBlocks('\n\n')).toEqual([])
    expect(draftBlocks('\n\nText')).toEqual(['Text'])
  })
})

describe('draftReplacedBy', () => {
  const turn = Date.parse('2026-12-03T09:00:00Z')
  const draft = { turn, text: 'The fix is in.  ' }
  const agent = (id, text, createdAt = '2026-12-03T09:00:10Z') => ({ id, sender: 'agent', text, createdAt })

  it('finds the agent\'s message since the draft began that starts with it', () => {
    const messages = [
      agent('old', 'The fix is in. Earlier turn.', '2026-12-03T08:00:00Z'),
      { id: 'h', sender: 'human', text: 'The fix is in.', createdAt: '2026-12-03T09:00:05Z' },
      agent('progress', 'Working on it'),
      agent('reply', '  The fix is in. Tests pass.'),
    ]
    expect(draftReplacedBy(draft, messages)).toBe('reply')
    expect(draftReplacedBy(draft, messages.slice(0, 3))).toBe(null)
  })

  it('counts a message stored to the second, and one with no text as empty', () => {
    expect(draftReplacedBy(draft, [agent('a', 'The fix is in.', '2026-12-03T08:59:59.500Z')])).toBe('a')
    expect(draftReplacedBy(draft, [{ id: 'card', sender: 'agent', createdAt: '2026-12-03T09:00:10Z' }])).toBe(null)
  })

  it('stands for nothing while the draft has no text, which any message starts with', () => {
    expect(draftReplacedBy({ turn, text: '  ' }, [agent('a', 'Anything')])).toBe(null)
  })
})

describe('draftEnded', () => {
  const footer = (reportedAt) => ({ id: 'u', sender: 'agent', text: '', metadata: { type: 'agent_usage', reportedAt } })
  const draft = { turn: Date.parse('2026-12-03T09:00:00Z') }

  it('ends at a footer reported since the draft began, and not at an older one', () => {
    expect(draftEnded(draft, [footer('2026-12-03T08:59:59Z')])).toBe(false)
    expect(draftEnded(draft, [footer('2026-12-03T09:00:30Z')])).toBe(true)
  })

  it('does not end at anything else: a reply, or a footer with no time', () => {
    expect(draftEnded(draft, [{ id: 'a', sender: 'agent', text: 'Done.' }, footer(undefined)])).toBe(false)
  })
})

describe('withDraft', () => {
  const said = [{ id: 'h1', sender: 'human' }, { id: 'a1', sender: 'agent' }]
  const draft = { text: 'Writing' }

  it('puts the draft after what was said', () => {
    expect(withDraft(said, draft).map((m) => m.id)).toEqual(['h1', 'a1', DRAFT_ID])
    expect(withDraft(said, draft)[2]).toEqual({ id: DRAFT_ID, sender: 'agent', _draft: true, text: 'Writing' })
  })

  it('puts it before what is still waiting to be sent, where its reply will land', () => {
    const waiting = [...said, { id: 'p', _pending: true }, { id: 'q', _queued: true }]
    expect(withDraft(waiting, draft).map((m) => m.id)).toEqual(['h1', 'a1', DRAFT_ID, 'p', 'q'])
    expect(withDraft([{ id: 'q', _queued: true }], draft).map((m) => m.id)).toEqual([DRAFT_ID, 'q'])
  })

  it('is the thread itself without a draft', () => {
    expect(withDraft(said, null)).toBe(said)
  })
})

describe('useAgentDraft', () => {
  function setup() {
    const taskId = ref('t1')
    let handler
    const { draft, seed, asked } = useAgentDraft(taskId, (fn) => { handler = fn })
    const send = (type, payload) => handler({ type, payload })
    return { taskId, draft, seed, asked, send }
  }

  it('follows the task\'s frames and nothing else', () => {
    const { draft, send } = setup()
    send('agent.draft', { taskId: 't1', ...whole('Hi') })
    send('agent.draft', { taskId: 't2', ...whole('Elsewhere') })
    send('task.updated', { taskId: 't1', ...whole('Not a draft') })
    send('agent.draft', { taskId: 't1', ...delta(2, '!') })
    expect(draft.value.text).toBe('Hi!')
    send('agent.draft', { taskId: 't1', done: true })
    expect(draft.value).toBe(null)
  })

  it('starts from the task read, and from nothing on another task', async () => {
    const { taskId, draft, seed } = setup()
    seed({ turn: 7, text: 'So far', thought: 'Reading.' })
    expect(draft.value).toEqual({ turn: 7, text: 'So far', bytes: 6, thought: 'Reading.' })
    taskId.value = 't2'
    await nextTick()
    expect(draft.value).toBe(null)
    seed({ turn: 8, text: 'x' })
    expect(draft.value.thought).toBe('')
    seed(undefined)
    expect(draft.value).toBe(null)
  })

  it('is not put back by a read sent before its last frames', () => {
    const { draft, seed, asked, send } = setup()
    seed({ turn: 7, text: 'So' })
    asked()
    seed({ turn: 7, text: 'So far' }, { kept: true })
    expect(draft.value.text).toBe('So far')
    send('agent.draft', { taskId: 't1', turn: 7, offset: 6, text: ' good' })
    seed({ turn: 7, text: 'So far' }, { kept: true })
    expect(draft.value.text).toBe('So far good')
    asked()
    send('agent.draft', { taskId: 't1', done: true })
    seed({ turn: 7, text: 'So far good' }, { kept: true })
    expect(draft.value).toBe(null)
  })
})

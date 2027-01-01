// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** A task's pick of model and effort, as the API is sent it. */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createTask, updateScheduledTask } from '../src/api'

describe('the API', () => {
  afterEach(() => vi.unstubAllGlobals())

  /** Answers every call, and records the bodies sent. */
  function serve(body) {
    const seen = []
    vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
      seen.push(JSON.parse(init.body))
      return Promise.resolve(new Response(JSON.stringify(body), { status: 200 }))
    }))
    return seen
  }

  it('sends a task\'s pick as its chosen agent, model and effort, and none without one', async () => {
    const seen = serve({ task: { id: 't1' } })
    await createTask('w1', 'T', 'b', 'agent', [], 'notstarted', '', false, '', '', false, '', { agent: 'codex-acp', model: 'gpt-5-mini', effort: 'high', mode: 'plan' })
    await createTask('w1', 'T', 'b')
    await updateScheduledTask('w1', 't1', 'T', 'b', 'agent', '0 9 * * *', false, false, { agent: 'codex-acp' })
    await updateScheduledTask('w1', 't1', 'T', 'b', 'agent', '0 9 * * *', false)
    expect(seen[0].task).toMatchObject({ chosenAgent: 'codex-acp', chosenModel: 'gpt-5-mini', chosenEffort: 'high', chosenMode: 'plan' })
    expect(seen[1].task).not.toHaveProperty('chosenAgent')
    expect(seen[2].task).toMatchObject({ chosenAgent: 'codex-acp', chosenModel: '', chosenEffort: '', chosenMode: '' })
    expect(seen[3].task).not.toHaveProperty('chosenAgent')
  })

  it('sends only the fields named as changed, and says so, a dropped pick as empty', async () => {
    const seen = serve({ task: { id: 't1' } })
    await updateScheduledTask('w1', 't1', 'T', 'b', 'agent', '0 9 * * *', false, false, null, ['title', 'choice'])
    await updateScheduledTask('w1', 't1', 'T', 'b', 'agent', '', false, false, { agent: 'codex-acp' }, ['cronSchedule', 'choice'])
    expect(seen).toEqual([
      { keepOmitted: true, task: { title: 'T', chosenAgent: '', chosenModel: '', chosenEffort: '', chosenMode: '' } },
      { keepOmitted: true, task: { cronSchedule: '', chosenAgent: 'codex-acp', chosenModel: '', chosenEffort: '', chosenMode: '' } },
    ])
  })
})

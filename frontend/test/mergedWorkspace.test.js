// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import { routes } from '../src/app'
import { getWorkspace } from '../src/api'
import { onMergedWorkspace, openMerged } from '../src/utils/mergedWorkspace'

afterEach(() => {
  onMergedWorkspace(null)
  vi.unstubAllGlobals()
})

const answers = (workspace) => vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ workspace }), { status: 200 })))

async function at(path) {
  const router = createRouter({ history: createMemoryHistory('/app'), routes })
  router.push(path)
  await router.isReady()
  const location = { replace: vi.fn() }
  return { location, open: openMerged(router, location) }
}

describe('a link to a workspace that was merged into another', () => {
  it('opens the same page of the other', async () => {
    const { location, open } = await at('/workspaces/old/tasks/t1?from=mail#m2')
    const done = vi.fn()
    open('old', 'new').then(done)
    await Promise.resolve()
    expect(location.replace).toHaveBeenCalledWith('/app/workspaces/new/tasks/t1?from=mail#m2')
    expect(done).not.toHaveBeenCalled()
  })

  it('leaves a page that is of no such workspace', async () => {
    const { location, open } = await at('/workspaces/w1')
    expect(open('old', 'new')).toBeUndefined()
    expect(location.replace).not.toHaveBeenCalled()
  })

  it('is told of by the read, only when another id is answered', async () => {
    const open = vi.fn()
    onMergedWorkspace(open)
    answers({ id: 'w1' })
    await getWorkspace('w1')
    answers(null)
    await getWorkspace('w1')
    expect(open).not.toHaveBeenCalled()
    answers({ id: 'new' })
    expect((await getWorkspace('old')).workspace.id).toBe('new')
    expect(open).toHaveBeenCalledWith('old', 'new')
  })
})

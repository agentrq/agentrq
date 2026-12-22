// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The app's router runs each shell part's guards (shellParts.js): a part
 * with none of its own is passed over.
 */

import { describe, it, expect, vi } from 'vitest'
import { createMemoryHistory } from 'vue-router'

vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchUser: vi.fn(async () => ({ id: 'u1', addons: [] })),
  fetchMachines: vi.fn(async () => ({ machines: [{ id: 'm1' }] })),
}))

const { addShellParts } = await import('../src/shellParts')
const { createAgentRQApp } = await import('../src/app')

describe('the shell parts\' guards', () => {
  it('runs a part\'s guards, and passes over a part with none', async () => {
    const visited = vi.fn()
    const landing = vi.fn((to) => (to.path === '/workflows' ? '/events' : undefined))
    addShellParts([{ name: 'bare' }, { name: 'seen', visited, landing }])
    const { router } = createAgentRQApp({ history: createMemoryHistory() })
    await router.push('/settings')
    expect(router.currentRoute.value.path).toBe('/settings')
    expect(visited).toHaveBeenCalledWith(expect.objectContaining({ path: '/settings' }))
    // A page it sends elsewhere is never visited.
    await router.push('/workflows')
    expect(router.currentRoute.value.path).toBe('/events')
    expect(visited.mock.calls.map(([to]) => to.path)).toEqual(['/settings', '/events'])
  })
})

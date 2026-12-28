// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** An address no page answers says so, and offers the way back. */

import { describe, it, expect, vi } from 'vitest'
import { createApp, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { routes } from '../src/app'
import { whileOn } from '../src/addOnRegistry'

async function shown(path) {
  const router = createRouter({ history: createMemoryHistory(), routes })
  router.push(path)
  await router.isReady()
  const el = document.createElement('div')
  const app = createApp({ render: () => h(RouterView) })
  app.use(router)
  app.mount(el)
  return { el, app, router }
}

describe('an unknown address', () => {
  it.each(['/no/such/page', '/nowhere', '/workspaces/w1/nothing-here'])('says at %s that the page does not exist', async (path) => {
    const { el, app, router } = await shown(path)
    expect(router.currentRoute.value.meta.notFound).toBe(true)
    await vi.waitFor(() => expect(el.textContent).toContain('This page does not exist'))
    expect(el.querySelector('[data-test=not-found] a').getAttribute('href')).toBe('/')
    app.unmount()
  })

  it('names the tab so, and not after the section its address starts with', async () => {
    const { router, app } = await shown('/kanban/nothing-here')
    await vi.waitFor(() => expect(document.title).toBe('Page not found | AgentRQ'))
    document.title = 'Kanban | AgentRQ'
    await router.push('/events/a/b')
    await vi.waitFor(() => expect(document.title).toBe('Page not found | AgentRQ'))
    app.unmount()
  })

  it('is what a page of an add-on that is off draws too', async () => {
    const off = await whileOn('boards', async () => ({ name: 'Boards' }), async () => false)()
    expect(off.name).toBe('NotFoundView')
  })
})

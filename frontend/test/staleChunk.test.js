// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'

import { isStaleChunkError, reloadOnce, reloadOnStaleChunk } from '../src/utils/staleChunk'

function memoryStorage() {
  const m = new Map()
  return {
    getItem: (k) => (m.has(k) ? m.get(k) : null),
    setItem: (k, v) => m.set(k, String(v)),
    removeItem: (k) => m.delete(k),
  }
}

const Page = { render: () => null }

// What a production build wraps every lazy import in: Vite's preload helper,
// which offers each failure as a cancellable `vite:preloadError` on window and
// resolves to nothing when it is cancelled.
function vitePreload(baseModule, deps = []) {
  function handlePreloadError(err) {
    const e = new Event('vite:preloadError', { cancelable: true })
    e.payload = err
    window.dispatchEvent(e)
    if (!e.defaultPrevented) throw err
  }
  return Promise.allSettled(deps.map((d) => d())).then((res) => {
    for (const item of res) if (item.status === 'rejected') handlePreloadError(item.reason)
    return baseModule().catch(handlePreloadError)
  })
}

describe('isStaleChunkError', () => {
  it.each([
    'error loading dynamically imported module: https://app.agentrq.com/assets/ScheduledTaskInstancesView-CZc2nIf3.js',
    'Failed to fetch dynamically imported module: https://x/assets/a.js',
    'Importing a module script failed.',
    'Unable to preload CSS for /assets/a.css',
  ])('knows %s', (message) => {
    expect(isStaleChunkError(new TypeError(message))).toBe(true)
  })

  it('leaves other errors alone', () => {
    expect(isStaleChunkError(new TypeError('x is undefined'))).toBe(false)
    expect(isStaleChunkError(undefined)).toBe(false)
  })
})

describe('reloadOnce', () => {
  it('loads an address once, then leaves it to fail', () => {
    const storage = memoryStorage()
    const location = { assign: vi.fn() }
    expect(reloadOnce('/a', { storage, location })).toBe(true)
    expect(reloadOnce('/a', { storage, location })).toBe(false)
    expect(location.assign).toHaveBeenCalledTimes(1)
  })

  it('still reloads when storage throws', () => {
    const broken = { getItem() { throw new Error('denied') }, setItem() { throw new Error('denied') } }
    const location = { assign: vi.fn() }
    expect(reloadOnce('/a', { storage: broken, location })).toBe(true)
    expect(location.assign).toHaveBeenCalledWith('/a')
  })
})

describe('reloadOnStaleChunk', () => {
  let storage, location, router

  beforeEach(async () => {
    storage = memoryStorage()
    location = { assign: vi.fn(), href: 'https://app.test/workspaces/w' }
    router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/', component: Page },
        { path: '/ok', component: Page },
        { path: '/gone/:id', component: () => Promise.reject(new TypeError('error loading dynamically imported module: https://app.test/assets/Gone-abc.js')) },
        { path: '/broken', component: () => Promise.reject(new TypeError('x is undefined')) },
        { path: '/built/:id', component: () => vitePreload(() => Promise.reject(new TypeError('error loading dynamically imported module: https://app.test/assets/Built-abc.js'))) },
        { path: '/styled', component: () => vitePreload(() => Promise.resolve({ default: Page }), [() => Promise.reject(new Error('Unable to preload CSS for /assets/Styled-abc.css'))]) },
      ],
    })
    reloadOnStaleChunk(router, { storage, location })
    await router.push('/')
  })

  it('loads the page it was going to from the server', async () => {
    await router.push('/gone/1?tab=a').catch(() => {})
    expect(location.assign).toHaveBeenCalledWith('/gone/1?tab=a')
  })

  it('does not reload twice for the same page', async () => {
    await router.push('/gone/1').catch(() => {})
    await router.push('/gone/1').catch(() => {})
    expect(location.assign).toHaveBeenCalledTimes(1)
  })

  it('reloads again once a page has loaded in between', async () => {
    await router.push('/gone/1').catch(() => {})
    await router.push('/ok')
    await router.push('/gone/1').catch(() => {})
    expect(location.assign).toHaveBeenCalledTimes(2)
  })

  it('does not reload for an error that is not a missing file', async () => {
    await router.push('/broken').catch(() => {})
    expect(location.assign).not.toHaveBeenCalled()
  })

  it("lets a built page's missing file reach the router, and loads that page", async () => {
    const err = await router.push('/built/1').catch((e) => e)
    expect(String(err)).toMatch(/error loading dynamically imported module/)
    expect(String(err)).not.toMatch(/Couldn't resolve component/)
    expect(location.assign).toHaveBeenCalledWith('/built/1')
  })

  it("loads the page it was going to when Vite can't preload its CSS", async () => {
    await router.push('/styled').catch(() => {})
    expect(location.assign).toHaveBeenCalledWith('/styled')
  })
})

describe('isReloadingForStaleChunk', () => {
  const missing = new TypeError('error loading dynamically imported module: https://app.test/assets/Gone-abc.js')

  // A fresh copy of the module: whether a reload is under way is the tab's state.
  async function fresh() {
    vi.resetModules()
    return import('../src/utils/staleChunk')
  }

  it('is false until the tab reloads', async () => {
    const { isReloadingForStaleChunk } = await fresh()
    expect(isReloadingForStaleChunk(missing)).toBe(false)
  })

  it('is true for a missing file once the tab is reloading, and only for one', async () => {
    const { isReloadingForStaleChunk, reloadOnce } = await fresh()
    reloadOnce('/a', { storage: memoryStorage(), location: { assign: vi.fn() } })
    expect(isReloadingForStaleChunk(missing)).toBe(true)
    expect(isReloadingForStaleChunk(new TypeError('x is undefined'))).toBe(false)
  })

  it("covers the rejection a click handler's navigation hands on, but not a second failure", async () => {
    const { isReloadingForStaleChunk, reloadOnStaleChunk } = await fresh()
    const storage = memoryStorage()
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/', component: Page },
        { path: '/gone', component: () => Promise.reject(missing) },
      ],
    })
    reloadOnStaleChunk(router, { storage, location: { assign: vi.fn() } })
    await router.push('/')
    // This tab is the reload, and the page failed to load its file again.
    storage.setItem('agentrq:staleChunkReload', '/gone')

    const second = await router.push('/gone').catch((e) => e)
    expect(isReloadingForStaleChunk(second)).toBe(false)
  })

  it('covers the rejection of the navigation that started the reload', async () => {
    const { isReloadingForStaleChunk, reloadOnStaleChunk } = await fresh()
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/', component: Page },
        { path: '/gone', component: () => Promise.reject(missing) },
      ],
    })
    reloadOnStaleChunk(router, { storage: memoryStorage(), location: { assign: vi.fn() } })
    await router.push('/')

    const err = await router.push('/gone').catch((e) => e)
    expect(isReloadingForStaleChunk(err)).toBe(true)
  })
})

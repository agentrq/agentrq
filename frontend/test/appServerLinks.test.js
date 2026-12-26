// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * In the desktop app a full link to a page of the server opens in the app, not
 * beside it, where there is no session and the sign-in page shows.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia } from 'pinia'
import { usePlatformStore } from '../src/stores/platformStore'

const route = vi.hoisted(() => ({ params: { id: 'w1' }, path: '/workspaces/w1', fullPath: '/workspaces/w1', query: {}, meta: {}, matched: [] }))
// Pages of the app, and an add-on's: anything else matches no route.
const router = vi.hoisted(() => ({ push: vi.fn(), resolve: (to) => ({ matched: /^\/(pano|teams)\//.test(to) ? [{}] : [], meta: {} }), replace: () => {}, afterEach: () => {}, beforeEach: () => {}, currentRoute: { value: route }, options: { history: { location: '/' } } }))
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => router,
  RouterView: { render: () => null },
  RouterLink: { render: () => null },
}))
vi.mock('../src/useEventBus', async () => {
  const { ref } = await import('vue')
  return { useEventBus: () => ({ connect() {}, disconnect() {}, isConnected: ref(false), events: ref([]), onEvent() {} }) }
})
// The panel's own guest needs the shell; here it only has to be asked.
const sidePanel = vi.hoisted(() => ({ state: { open: false, full: false }, open: vi.fn(), toggle() {} }))
vi.mock('../src/composables/useSidePanel', async (importOriginal) => ({ ...(await importOriginal()), useSidePanel: () => sidePanel }))
vi.mock('../src/api', async (importOriginal) => {
  const real = await importOriginal()
  return Object.fromEntries(Object.entries(real).map(([name, value]) => [name, typeof value === 'function' ? vi.fn(async () => null) : value]))
})

const { default: App } = await import('../src/App.vue')
const api = await import('../src/api')

let app, el
afterEach(() => {
  app?.unmount()
  el?.remove()
  router.push.mockClear()
  api.serverOrigin.mockClear()
  sidePanel.open.mockClear()
})

async function mount(platform, origin) {
  api.serverOrigin.mockImplementation(origin)
  const pinia = createPinia()
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(App) })
  app.use(pinia)
  usePlatformStore(pinia).setPlatform(platform)
  app.component('RouterView', { render: () => null })
  app.component('RouterLink', { render: () => null })
  app.directive('click-outside', {})
  app.config.globalProperties.$route = route
  app.config.globalProperties.$router = router
  app.mount(el)
  await nextTick()
  await nextTick()
}

/** A link in rendered message content, clicked; whether the click was taken. */
function clickMessageLink(href, attrs = '') {
  const body = document.createElement('div')
  body.className = 'md-body'
  body.innerHTML = `<a href="${href}" ${attrs}>doc</a>`
  el.querySelector('#app').appendChild(body)
  const event = new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 })
  body.querySelector('a').dispatchEvent(event)
  return event.defaultPrevented
}

describe('a full link to the server in the desktop app', () => {
  it('opens its Pano doc in the app', async () => {
    await mount('desktop', async () => 'https://app.agentrq.com')
    expect(clickMessageLink('https://app.agentrq.com/pano/abc')).toBe(true)
    expect(router.push).toHaveBeenCalledWith('/pano/abc')
  })

  it('opens an add-on\'s page, such as a team\'s project, in the app', async () => {
    await mount('desktop', async () => 'https://app.agentrq.com')
    expect(clickMessageLink('https://app.agentrq.com/teams/tm1/projects/p1?tab=issues')).toBe(true)
    expect(router.push).toHaveBeenCalledWith('/teams/tm1/projects/p1?tab=issues')
    expect(sidePanel.open).not.toHaveBeenCalled()
  })

  it('opens it beside the app, as before, while the server\'s address is unknown', async () => {
    await mount('desktop', async () => { throw new Error('no shell') })
    expect(clickMessageLink('https://app.agentrq.com/pano/abc')).toBe(true)
    expect(router.push).not.toHaveBeenCalled()
    expect(sidePanel.open).toHaveBeenCalledWith('https://app.agentrq.com/pano/abc')
  })

  it('opens another server\'s Pano beside the app', async () => {
    await mount('desktop', async () => 'https://app.agentrq.com')
    expect(clickMessageLink('https://agentrq.example.org/pano/abc')).toBe(true)
    expect(router.push).not.toHaveBeenCalled()
    expect(sidePanel.open).toHaveBeenCalledWith('https://agentrq.example.org/pano/abc')
  })

  it('leaves the browser build to follow the link itself', async () => {
    await mount('web', async () => 'https://app.agentrq.com')
    expect(clickMessageLink('https://app.agentrq.com/pano/abc')).toBe(false)
    expect(router.push).not.toHaveBeenCalled()
    expect(api.serverOrigin).not.toHaveBeenCalled()
  })
})

describe('bare text an add-on linked', () => {
  for (const platform of ['web', 'desktop']) {
    it(`opens its page in the app, in the ${platform} build`, async () => {
      await mount(platform, async () => 'https://app.agentrq.com')
      expect(clickMessageLink('/teams/tm1/issues/ENG-42', 'data-app-link')).toBe(true)
      expect(router.push).toHaveBeenCalledWith('/teams/tm1/issues/ENG-42')
      expect(sidePanel.open).not.toHaveBeenCalled()
    })
  }
})

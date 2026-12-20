// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An add-on's config block on the operator's config page (addOnFixture.js's
 * adminConfig): listed under Features, its help, its settings in sections.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'

vi.mock('vue-router', () => ({
  useRouter: () => ({ replace: vi.fn(), push: vi.fn() }),
  useRoute: () => ({ path: '/admin/config', query: {} }),
}))
vi.mock('../addons/index.js', async () => ({ default: [(await import('./addOnFixture.js')).boards] }))

import AdminConfigView from '../src/views/AdminConfigView.vue'
import { CONFIG_HELP } from '../src/utils/adminConfigHelp'

const CONFIGS = '/admin/v1/configurations'
const RouterLink = { props: ['to'], setup: (props, { slots }) => () => h('a', { href: props.to }, slots.default?.()) }

function serve(replies) {
  const seen = []
  vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
    seen.push({ url, init })
    const [body, status] = replies[`${init.method || 'GET'} ${url}`]?.shift() ?? [{ error: { message: 'not found' } }, 404]
    return Promise.resolve(new Response(body === undefined ? null : JSON.stringify(body), { status }))
  }))
  return seen
}

const settle = () => new Promise((r) => setTimeout(r, 0))
const apps = []
afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
})

async function mount() {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render: () => h(AdminConfigView) })
  app.component('RouterLink', RouterLink)
  app.mount(el)
  apps.push(app)
  await settle()
  await nextTick()
  return el
}

const q = (el, t) => el.querySelector(`[data-test="${t}"]`)
const qa = (el, t) => [...el.querySelectorAll(`[data-test="${t}"]`)]
async function type(input, value) {
  input.value = value
  input.dispatchEvent(new Event('input'))
  await nextTick()
}

describe('an add-on\'s config block', () => {
  const boards = { enabled: true, maxFuture: 1, maxPerTeam: 10, maxCardsPerBoard: 500, maxListsPerBoard: 20 }

  it('reads its help first', () => {
    // Before core's own, as core's team code's is (an add-on's too, built in).
    const keys = Object.keys(CONFIG_HELP)
    expect(keys.indexOf('boards')).toBeLessThan(keys.indexOf('license'))
    expect(keys.indexOf('teams')).toBeLessThan(keys.indexOf('license'))
    expect(CONFIG_HELP['boards.maxPerTeam']).toBe('The most boards one team may have. 0 is no cap.')
  })

  it('is under Features, its switch first, then what no section names, then its sections', async () => {
    const seen = serve({
      [`GET ${CONFIGS}`]: [[{ configurations: [{ key: 'teams', value: {} }, { key: 'boards', value: boards, addon: true }] }, 200]],
      [`PUT ${CONFIGS}/boards`]: [[{ key: 'boards', value: { ...boards, enabled: false, maxPerTeam: 0 } }, 200]],
    })
    const el = await mount()
    expect(qa(el, 'settings-group-name').map((g) => g.textContent.trim())).toEqual(['Features'])
    expect([...el.querySelectorAll('[role="tab"]')].map((t) => t.textContent.trim())).toEqual(['Teams', 'Boards'])
    q(el, 'config-tab-boards').click()
    await nextTick()
    expect(q(el, 'config-block-help').textContent).toContain('Boards for teams.')
    const ids = [...q(el, 'config-panel').querySelectorAll('[data-test^="config-boards."]')].map((e) => e.dataset.test.slice('config-boards.'.length))
    expect(ids).toEqual(['enabled', 'maxFuture', 'maxPerTeam', 'maxCardsPerBoard', 'maxListsPerBoard'])
    const sections = qa(el, 'config-section')
    expect(sections.map((s) => s.querySelector('legend').textContent.trim())).toEqual(['Per team', 'Per board'])
    expect(sections.map((s) => s.querySelectorAll('input').length)).toEqual([1, 2])
    expect(sections[1].textContent).toContain('What one board may hold.')
    expect(q(el, 'config-sections-off')).toBeNull()

    // Off, its settings stay editable and say when they apply.
    q(el, 'config-boards.enabled').click()
    await nextTick()
    expect(q(el, 'config-sections-off').textContent).toBe('Boards are off. These limits apply again once they are turned on.')
    expect(sections[0].querySelector('div').className).toContain('opacity-60')
    await type(q(el, 'config-boards.maxPerTeam'), '0')
    q(el, 'config-save').click()
    await settle()
    expect(JSON.parse(seen.at(-1).init.body)).toEqual({ value: { ...boards, enabled: false, maxPerTeam: 0 } })
  })

  it('shows no sections when the block has none of their settings', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [{ key: 'boards', value: { enabled: false }, addon: true }] }, 200]] })
    const el = await mount()
    expect(qa(el, 'config-section')).toEqual([])
    expect(q(el, 'config-sections-off')).toBeNull()
  })
})

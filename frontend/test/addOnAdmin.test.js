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
import { boards as fixture } from './addOnFixture.js'
import { CONFIG_HELP } from '../src/utils/adminConfigHelp'
import { giveReason } from './configReason'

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

describe('an add-on an env var turned on', () => {
  const value = { enabled: false, maxPerTeam: 10 }
  const addon = { name: 'boards', enabledEnv: 'AGENTRQ_BOARDS_ENABLED' }

  it('is shown on, by the variable, and its switch can\'t be changed', async () => {
    const seen = serve({
      [`GET ${CONFIGS}`]: [[{ configurations: [{ key: 'boards', value, addon }] }, 200]],
      [`PUT ${CONFIGS}/boards`]: [[{ key: 'boards', value: { ...value, maxPerTeam: 5 }, addon }, 200]],
    })
    const el = await mount()
    const enabled = () => q(el, 'config-boards.enabled')
    expect([enabled().getAttribute('aria-checked'), enabled().disabled]).toEqual(['true', true])
    expect(q(el, 'config-by-env').textContent).toBe('Set by AGENTRQ_BOARDS_ENABLED')
    expect(enabled().getAttribute('aria-describedby').split(' ').at(-1)).toBe(q(el, 'config-by-env').id)
    expect(q(el, 'config-addon-env').textContent).toContain('Turned on by AGENTRQ_BOARDS_ENABLED in the server\'s environment')
    expect(q(el, 'config-addon-env').textContent).toContain('Without the variable it is off')
    // On, so its settings apply now.
    expect(q(el, 'config-sections-off')).toBeNull()
    enabled().click()
    await nextTick()
    expect(q(el, 'config-save').disabled).toBe(true)

    // Any other setting is saved, beside enabled as it is stored.
    await type(q(el, 'config-boards.maxPerTeam'), '5')
    q(el, 'config-save').click()
    await giveReason()
    await settle()
    expect(JSON.parse(seen.at(-1).init.body).value).toEqual({ enabled: false, maxPerTeam: 5 })
    expect(enabled().getAttribute('aria-checked')).toBe('true')
  })

  it('reads the switch\'s help out too, where it has one', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [{ key: 'smtp', value: { enabled: false }, addon }] }, 200]] })
    const el = await mount()
    const described = q(el, 'config-smtp.enabled').getAttribute('aria-describedby').split(' ')
    expect(described.map((id) => el.querySelector(`[id="${id}"]`).textContent)).toEqual([CONFIG_HELP['smtp.enabled'], 'Set by AGENTRQ_BOARDS_ENABLED'])
  })

  it('says it stays on without the variable when it is saved on', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [{ key: 'boards', value: { enabled: true }, addon }] }, 200]] })
    expect(q(await mount(), 'config-addon-env').textContent).toContain('Without the variable it is on')
  })

  it('is nothing the page says of one an admin turns on', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [{ key: 'boards', value, addon: { name: 'boards' } }] }, 200]] })
    const el = await mount()
    expect([q(el, 'config-addon-env'), q(el, 'config-by-env'), q(el, 'config-addon-off')]).toEqual([null, null, null])
    expect(q(el, 'config-boards.enabled').disabled).toBe(false)
  })
})

describe('an add-on the server could not run', () => {
  it('says why', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [{ key: 'boards', value: { enabled: true }, addon: { name: 'boards', offReason: 'the server runs as agplv3: not licensed' } }] }, 200]] })
    const text = q(await mount(), 'config-addon-off').textContent
    expect(text).toContain('This add-on is not running.')
    expect(text).toContain('could not run: the server runs as agplv3: not licensed. The server tries it again')
  })
})

describe('an add-on\'s config block', () => {
  const boards = { enabled: true, maxFuture: 1, maxPerTeam: 10, maxCardsPerBoard: 500, maxListsPerBoard: 20 }

  it('reads its help first', () => {
    // Before core's own.
    const keys = Object.keys(CONFIG_HELP)
    expect(keys.indexOf('boards')).toBeLessThan(keys.indexOf('license'))
    expect(CONFIG_HELP['boards.maxPerTeam']).toBe('The most boards one team may have. 0 is no cap.')
  })

  it('is under Features, its switch first, then what no section names, then its sections', async () => {
    const seen = serve({
      [`GET ${CONFIGS}`]: [[{ configurations: [{ key: 'skills', value: {} }, { key: 'boards', value: boards, addon: true }] }, 200]],
      [`PUT ${CONFIGS}/boards`]: [[{ key: 'boards', value: { ...boards, enabled: false, maxPerTeam: 0 } }, 200]],
    })
    const el = await mount()
    expect(qa(el, 'settings-group-name').map((g) => g.textContent.trim())).toEqual(['Features', 'Versions'])
    expect([...el.querySelectorAll('[role="tab"]')].map((t) => t.textContent.trim())).toEqual(['Skills', 'Boards', 'History'])
    q(el, 'config-tab-boards').click()
    await nextTick()
    expect(q(el, 'panel-help').textContent).toContain('Boards for teams.')
    const ids = [...q(el, 'config-panel').querySelectorAll('[data-test^="config-boards."]')].map((e) => e.dataset.test.slice('config-boards.'.length))
    expect(ids).toEqual(['enabled', 'maxFuture', 'maxPerTeam', 'maxCardsPerBoard', 'maxListsPerBoard'])
    const sections = qa(el, 'config-section')
    expect(sections.map((s) => s.querySelector('legend').textContent.trim())).toEqual(['Per team', 'Per board'])
    expect(sections.map((s) => s.querySelectorAll('input').length)).toEqual([1, 2])
    expect(sections[1].textContent).toContain('What one board may hold.')
    expect(q(el, 'config-sections-off')).toBeNull()

    // The search says the section too.
    await type(q(el, 'list-search'), 'boards.maxPerTeam')
    expect(qa(el, 'config-result').map((r) => r.children[1].textContent)).toEqual(['Boards, Per team'])
    await type(q(el, 'list-search'), '')

    // Off, its settings stay editable and say when they apply.
    q(el, 'config-boards.enabled').click()
    await nextTick()
    expect(q(el, 'config-sections-off').textContent).toBe('Boards are off. These limits apply again once they are turned on.')
    expect(sections[0].className).toContain('opacity-60')
    await type(q(el, 'config-boards.maxPerTeam'), '0')
    q(el, 'config-save').click()
    await giveReason()
    await settle()
    expect(JSON.parse(seen.at(-1).init.body)).toEqual({ value: { ...boards, enabled: false, maxPerTeam: 0 }, reason: 'why' })
  })

  it('shows no sections when the block has none of their settings', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [{ key: 'boards', value: { enabled: false }, addon: true }] }, 200]] })
    const el = await mount()
    expect(qa(el, 'config-section')).toEqual([])
    expect(q(el, 'config-sections-off')).toBeNull()
  })
})

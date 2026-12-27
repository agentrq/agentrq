// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** The regions on the admin pages: the setup's second step, and the config tab. */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'

const replace = vi.fn()
const route = reactive({ path: '/admin/setup', query: { step: 'regions' } })
vi.mock('vue-router', () => ({ useRouter: () => ({ replace, push: vi.fn() }), useRoute: () => route }))

import { useToasts } from '../src/composables/useToasts'
import AdminConfigView from '../src/views/AdminConfigView.vue'
import AdminSetupView from '../src/views/AdminSetupView.vue'
import { giveReason, reasonPart } from './configReason'

const CONFIGS = '/admin/v1/configurations'
const US = { id: 'us', name: 'United States' }
const EU = { id: 'eu', name: 'Europe' }

let seen
/** Serves the stored blocks, and answers a save with each reply in turn. */
function serve({ list = [], env = { current: 'us', home: false }, edition = 'agplv3', saves = [] } = {}) {
  seen = []
  vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
    const json = (body, status = 200) => Promise.resolve(new Response(JSON.stringify(body), { status }))
    if (url === CONFIGS) return json({ configurations: [{ key: 'license', value: { edition, key: '' } }, { key: 'regions', value: { list }, env }] })
    if (url === '/admin/v1/license') return json({ status: 'notNeeded' })
    if (init.method !== 'PUT') return json({}, 404)
    seen.push({ url, body: JSON.parse(init.body) })
    return json(...saves.shift())
  }))
}

const settle = async () => {
  await new Promise((r) => setTimeout(r, 0))
  await nextTick()
}
const apps = []
const q = (el, t) => el.querySelector(`[data-test="${t}"]`)
const type = async (el, value) => {
  el.value = value
  el.dispatchEvent(new Event('input'))
  await nextTick()
}
const click = async (el) => {
  el.click()
  await settle()
}

async function mount(component) {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render: () => h(component) })
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', { href: p.to }, slots.default?.()) })
  app.mount(el)
  apps.push(app)
  await settle()
  return el
}

const toasts = () => useToasts().toasts.value.map((t) => t.message)

afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  replace.mockClear()
  route.query = { step: 'regions' }
  useToasts().toasts.value = []
})

describe('the regions step of the setup', () => {
  it('comes after the license, whatever the address says', async () => {
    serve({ edition: '' })
    const el = await mount(AdminSetupView)
    expect(q(el, 'setup-step').textContent).toBe('Setup · step 1 of 2')
    expect(q(el, 'license-panel')).not.toBeNull()
  })

  it('adds the own region first, then others, and saves them', async () => {
    serve({ saves: [[{ error: { message: 'regions.list[1].id: "mcp" is reserved: choose another id' } }, 422], [{ key: 'regions', value: {} }]] })
    const el = await mount(AdminSetupView)
    expect(q(el, 'region-own').textContent).toContain('This server is in region us.')
    // The page's one list: its heading would say Regions a second time.
    expect(q(el, 'config-list').querySelector('legend').textContent).toContain('Regions')
    expect(q(el, 'config-list').querySelector('legend').className).toBe('sr-only')
    expect(q(el, 'setup-skip').textContent.trim()).toBe('Skip')
    expect(q(el, 'setup-save').disabled).toBe(true)

    await click(q(el, 'config-list-add'))
    expect(q(el, 'config-regions.list.0.id').value).toBe('us')
    await type(q(el, 'config-regions.list.0.name'), 'United States')
    await click(q(el, 'config-list-add'))
    expect(q(el, 'config-regions.list.1.id').value).toBe('')
    await type(q(el, 'config-regions.list.1.id'), 'mcp')
    await type(q(el, 'config-regions.list.1.name'), 'Europe')

    await click(q(el, 'setup-save'))
    await giveReason()
    expect(q(el, 'setup-regions-error').textContent).toContain('"mcp" is reserved')
    expect(replace).not.toHaveBeenCalled()

    // In the bar, which is always in view, until the list is edited.
    expect(q(el, 'sticky-actions').contains(q(el, 'setup-regions-error'))).toBe(true)
    await type(q(el, 'config-regions.list.1.id'), 'eu')
    expect(q(el, 'setup-regions-error')).toBeNull()
    await click(q(el, 'setup-save'))
    await giveReason()
    expect(seen[1]).toEqual({ url: `${CONFIGS}/regions`, body: { value: { list: [US, EU] }, reason: 'why' } })
    expect(toasts()).toEqual(['Saved the regions. They take effect when the server restarts.'])
    expect(replace).toHaveBeenCalledWith('/admin/hooks')
  })

  it('opens the region a save was refused for, and goes to its field', async () => {
    serve({ list: [US, EU], saves: [[{ error: { message: 'regions.list[1].name: "" is not valid: it must be set' } }, 422], [{ error: { message: 'the config was changed meanwhile' } }, 409], [{ error: { message: 'regions.list: two of them are the same' } }, 422]] })
    const el = await mount(AdminSetupView)
    await type(q(el, 'config-regions.list.1.name'), '')
    q(el, 'config-regions.list.1.name').dispatchEvent(new Event('change'))
    await click(q(el, 'setup-save'))
    await giveReason()
    await settle()
    expect([...el.querySelectorAll('[data-test="settings-entry-toggle"]')].map((b) => b.getAttribute('aria-expanded'))).toEqual(['false', 'true'])
    expect(q(el, 'setup-regions-error').textContent).toBe('eu, Name: it must be set.')
    expect(q(el, 'field-error').textContent).toBe('It must be set.')
    expect(document.activeElement).toBe(q(el, 'config-regions.list.1.name'))
    expect(el.querySelectorAll('[role=alert]'), 'said aloud once').toHaveLength(1)

    // One that names no setting marks none.
    await click(q(el, 'setup-save'))
    await giveReason()
    await settle()
    expect(q(el, 'setup-regions-error').textContent).toBe('the config was changed meanwhile')
    expect(q(el, 'setup-regions-error').getAttribute('role')).toBe('alert')
    expect(q(el, 'field-error')).toBeNull()

    // Nor one of the whole list, which has no field.
    await click(q(el, 'setup-save'))
    await giveReason()
    await settle()
    expect(q(el, 'setup-regions-error').textContent).toBe('List: two of them are the same.')
    expect(q(el, 'field-error')).toBeNull()
  })

  it('cannot save a list without the own region, and says so', async () => {
    serve({ list: [US, EU], env: { current: 'us', home: true } })
    const el = await mount(AdminSetupView)
    expect(q(el, 'region-own').textContent).toContain('the home region')
    expect(q(el, 'region-missing')).toBeNull()
    await click(q(el, 'config-list-remove'))
    expect(q(el, 'region-missing').textContent).toContain('Add a region with the id us')
    expect(q(el, 'setup-save').disabled).toBe(true)
    // Listing none is no regions, which is fine.
    await click(q(el, 'config-list-remove'))
    expect(q(el, 'region-missing')).toBeNull()
    expect(q(el, 'setup-save').disabled).toBe(false)
  })

  it('saves nothing when no reason is given', async () => {
    serve({ list: [US] })
    const el = await mount(AdminSetupView)
    await type(q(el, 'config-regions.list.0.name'), 'USA')
    await click(q(el, 'setup-save'))
    await click(reasonPart('cancel'))
    expect(reasonPart('modal')).toBeNull()
    expect(seen).toEqual([])
  })

  it('skips without saving', async () => {
    serve()
    const el = await mount(AdminSetupView)
    await click(q(el, 'config-list-add'))
    await click(q(el, 'setup-skip'))
    expect(seen).toEqual([])
    expect(replace).toHaveBeenCalledWith('/admin/hooks')
  })

  it('signs in again once the session has ended', async () => {
    serve({ list: [US], saves: [[{}, 401]] })
    const el = await mount(AdminSetupView)
    await type(q(el, 'config-regions.list.0.name'), 'USA')
    await click(q(el, 'setup-save'))
    await giveReason()
    expect(replace).toHaveBeenCalledWith('/admin/login')
    expect(toasts()).toEqual([])
  })
})

describe('the regions tab of the config page', () => {
  const open = async () => {
    const el = await mount(AdminConfigView)
    await click(el.querySelector('#config-tab-regions'))
    return el
  }

  it('edits the list, under General, and refuses one without the own region', async () => {
    serve({ list: [US, EU], saves: [[{ key: 'regions', value: { list: [EU, US] }, env: { current: 'us', home: false } }]] })
    const el = await open()
    expect(q(el, 'panel-help').textContent).toContain('Separate deployments')
    expect(q(el, 'config-save').disabled).toBe(true)
    await click(q(el, 'config-list-remove'))
    expect(q(el, 'config-save').disabled).toBe(true)
    expect(q(el, 'region-missing')).not.toBeNull()
    await click(q(el, 'config-list-add'))
    await type(q(el, 'config-regions.list.1.name'), 'United States')
    expect(q(el, 'region-missing')).toBeNull()
    await click(q(el, 'config-save'))
    await giveReason()
    expect(seen[0].body).toEqual({ value: { list: [EU, US] }, reason: 'why' })
    expect(toasts()).toEqual(['Saved Regions. It takes effect when the server restarts.'])
    expect(q(el, 'region-own').textContent).toContain('us')
  })

  it('says how to use regions on a server told of none, with nothing to save', async () => {
    serve({ env: { current: '', home: false } })
    const el = await open()
    expect(q(el, 'region-own').textContent).toContain('set AGENTRQ_REGION')
    expect(q(el, 'config-save')).toBeNull()
    expect(q(el, 'config-list-add')).toBeNull()

    // Nothing to go to but the tab.
    q(el, 'list-search').value = 'regions'
    q(el, 'list-search').dispatchEvent(new Event('input'))
    await nextTick()
    expect([...el.querySelectorAll('[data-test="config-result"]')].map((r) => r.children[2].textContent)).toEqual(['regions'])
  })
})

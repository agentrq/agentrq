// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The config's history on the admin pages: the calls behind it, the dialog
 * that asks why the config changes, and the tab that rolls a version back.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'

const replace = vi.fn()
vi.mock('vue-router', () => ({
  useRouter: () => ({ replace, push: vi.fn() }),
  useRoute: () => ({ path: '/admin/config', query: {} }),
}))

const RouterLink = { props: ['to'], setup: (props, { slots }) => () => h('a', { href: props.to }, slots.default?.()) }

import { fetchAdminConfigurationHistories, rollbackAdminConfiguration } from '../src/api'
import { useToasts } from '../src/composables/useToasts'
import AdminConfigView from '../src/views/AdminConfigView.vue'
import AdminSetupView from '../src/views/AdminSetupView.vue'
import AdminLicensePanel from '../src/components/AdminLicensePanel.vue'
import { CANCEL_BUTTON, PRIMARY_BUTTON } from '../src/utils/formStyles'
import { expectButtonRow } from './buttonRow'
import { giveReason, reasonPart } from './configReason'

const CONFIGS = '/admin/v1/configurations'
const HISTORIES = '/admin/v1/configuration-histories'
const ADMINS = '/admin/v1/admins'

const configurations = [{ key: 'app', value: { port: 1 } }, { key: 'smtp', value: { host: 'mail' } }]
const history = {
  currentVersion: 4,
  histories: [
    { version: 3, overriddenAt: '2026-12-24T06:00:00Z', overriddenBy: '00000000001', overrideReason: 'new relay' },
    { version: 2, overriddenAt: '2026-12-23T06:00:00Z', overriddenBy: '0o7udHIWRkH', overrideReason: '[ROLLBACK] mail is down' },
    { version: 1, overriddenAt: '2026-12-22T06:00:00Z', overriddenBy: '0gone', overrideReason: 'first' },
  ],
}
const admins = { admins: [{ id: '0o7udHIWRkH', email: 'ada@example.com' }] }

// Answers each call with the next reply for its method and path, the last one
// again once they run out.
function serve(replies) {
  const seen = []
  vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
    const key = `${init.method || 'GET'} ${url}`
    if (init.method) seen.push({ url, body: JSON.parse(init.body) })
    const list = replies[key] ?? [[{ error: { message: 'not found' } }, 404]]
    const [body, status = 200] = list.length > 1 ? list.shift() : list[0]
    return Promise.resolve(new Response(status === 204 ? null : JSON.stringify(body), { status }))
  }))
  return seen
}

const settle = async () => { await new Promise((r) => setTimeout(r, 0)); await nextTick() }
const apps = []
const q = (el, t) => el.querySelector(`[data-test="${t}"]`)
const qa = (el, t) => [...el.querySelectorAll(`[data-test="${t}"]`)]
const text = (n) => n.textContent.replace(/\s+/g, ' ').trim()
const toasts = () => useToasts().toasts.value.map((t) => t.message)

async function mount(component = AdminConfigView, props = {}) {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render: () => h(component, props) })
  app.component('RouterLink', RouterLink)
  app.mount(el)
  apps.push(app)
  await settle()
  return el
}

async function click(node) {
  node.click()
  await settle()
}

async function type(input, value) {
  input.value = value
  input.dispatchEvent(new Event('input'))
  await nextTick()
}

async function openHistory(replies) {
  const seen = serve({ [`GET ${CONFIGS}`]: [[{ configurations }]], [`GET ${HISTORIES}`]: [[history]], [`GET ${ADMINS}`]: [[admins]], ...replies })
  const el = await mount()
  await click(q(el, 'config-tab-history'))
  return { el, seen }
}

afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  replace.mockClear()
  useToasts().toasts.value = []
})

describe('the config history calls', () => {
  it('reads the versions, and is null once signed out', async () => {
    serve({ [`GET ${HISTORIES}`]: [[history], [{}, 401], [null, 500]] })
    expect(await fetchAdminConfigurationHistories()).toEqual(history)
    expect(await fetchAdminConfigurationHistories()).toBeNull()
    await expect(fetchAdminConfigurationHistories()).rejects.toThrow('Failed to fetch the history')
  })

  it('rolls a version back, and is false once signed out', async () => {
    const seen = serve({ [`POST ${HISTORIES}/3/rollback`]: [[null, 204], [{}, 401], [null, 500]] })
    expect(await rollbackAdminConfiguration(3, 'why')).toBe(true)
    expect(seen).toEqual([{ url: `${HISTORIES}/3/rollback`, body: { reason: 'why' } }])
    expect(await rollbackAdminConfiguration(3, 'why')).toBe(false)
    await expect(rollbackAdminConfiguration(3, 'why')).rejects.toThrow('Failed to roll back the config')
  })
})

describe('the reason dialog', () => {
  const SMTP = `PUT ${CONFIGS}/smtp`
  async function editSmtp(replies) {
    const seen = serve({ [`GET ${CONFIGS}`]: [[{ configurations }]], ...replies })
    const el = await mount()
    await click(q(el, 'config-tab-smtp'))
    await type(q(el, 'config-smtp.host'), 'mail2')
    await click(q(el, 'config-save'))
    return { el, seen }
  }

  it('comes before a save, which waits for a reason', async () => {
    const { seen } = await editSmtp({ [SMTP]: [[{ key: 'smtp', value: { host: 'mail2' } }]] })
    const modal = reasonPart('modal')
    expect(text(modal.querySelector('h3'))).toBe('Save SMTP')
    expect(document.activeElement).toBe(reasonPart())
    expect(reasonPart().maxLength).toBe(255)
    expectButtonRow(q(modal, 'modal-actions'), { labels: ['Cancel', 'Save'], primary: PRIMARY_BUTTON, cancel: CANCEL_BUTTON })
    expect(reasonPart('confirm').disabled).toBe(true)
    await type(reasonPart(), '   ')
    expect(reasonPart('confirm').disabled).toBe(true)
    modal.querySelector('form').dispatchEvent(new Event('submit'))
    await settle()
    expect(seen).toEqual([])

    await giveReason('new relay')
    expect(seen).toEqual([{ url: `${CONFIGS}/smtp`, body: { value: { host: 'mail2' }, reason: 'new relay' } }])
    expect(reasonPart('modal')).toBeNull()
  })

  it('saves nothing when closed, and starts empty again', async () => {
    const { el, seen } = await editSmtp({})
    await type(reasonPart(), 'new')
    expect(text(reasonPart('count'))).toBe('3/255')
    await click(reasonPart('cancel'))
    expect(reasonPart('modal')).toBeNull()
    await click(q(el, 'config-save'))
    expect(reasonPart().value).toBe('')
    await click(q(reasonPart('modal'), 'modal-close'))
    expect(reasonPart('modal')).toBeNull()
    expect(seen).toEqual([])
    expect(q(el, 'config-smtp.host').value).toBe('mail2')
  })

  it('keeps the reason through a save that is refused', async () => {
    const { el } = await editSmtp({ [SMTP]: [[{ error: { message: 'smtp.host: unknown' } }, 422], [{ key: 'smtp', value: { host: 'mail2' } }]] })
    await giveReason('new relay')
    expect(q(el, 'wrong-fields').textContent.trim()).toBe('Check: Host')
    await click(q(el, 'config-save'))
    expect(reasonPart().value).toBe('new relay')
    await click(reasonPart('confirm'))
    // Saved, the next change needs its own.
    await type(q(el, 'config-smtp.host'), 'mail3')
    await click(q(el, 'config-save'))
    expect(reasonPart().value).toBe('')
  })

  it('does not carry a refused reason to another tab', async () => {
    const { el } = await editSmtp({ [SMTP]: [[{ error: { message: 'smtp.host: unknown' } }, 422]] })
    await giveReason('new relay')
    await click(q(el, 'config-tab-app'))
    await type(q(el, 'config-app.port'), '2')
    await click(q(el, 'config-save'))
    expect(reasonPart().value).toBe('')
  })

  it('is asked by the license panel and the setup too', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [] }]], 'GET /admin/v1/license': [[{ status: 'notNeeded' }]] })
    for (const component of [AdminLicensePanel, AdminSetupView]) {
      const el = await mount(component, { block: { edition: '' } })
      await click(q(el, 'license-save'))
      expect(text(reasonPart('modal').querySelector('h3'))).toBe('Save the license')
      await type(reasonPart(), 'x')
      await click(reasonPart('cancel'))
      await click(q(el, 'license-save'))
      expect(reasonPart().value).toBe('')
      await click(reasonPart('cancel'))
    }
  })
})

describe('the History tab', () => {
  it('lists the versions, with who replaced each and why', async () => {
    const { el } = await openHistory()
    expect(text(q(el, 'config-version-current'))).toBe('Version 4Current')
    const rows = qa(el, 'config-version').map(text)
    expect(rows).toHaveLength(3)
    expect(rows[0]).toMatch(/^Version 3Replaced .*2026.* by Superadminnew relayRoll back$/)
    expect(rows[1]).toContain('by ada@example.com[ROLLBACK] mail is down')
    // An admin the list no longer names is shown by id.
    expect(rows[2]).toContain('by 0gonefirst')
    expect(q(el, 'config-save')).toBeNull()
    expect(q(el, 'setting-name'), 'no setting').toBeNull()
    expect(q(el, 'panel-help').textContent).toContain('the last 25 versions')
  })

  it('names admins by id when they cannot be read', async () => {
    const { el } = await openHistory({ [`GET ${ADMINS}`]: [[null, 500]] })
    expect(text(qa(el, 'config-version')[1])).toContain('by 0o7udHIWRkH')
  })

  it('rolls back for a reason, then shows the config and the versions as they are now', async () => {
    const after = { currentVersion: 5, histories: [{ version: 4, overriddenAt: '2026-12-24T07:00:00Z', overriddenBy: '00000000001', overrideReason: '[ROLLBACK] oops' }, ...history.histories] }
    const { el, seen } = await openHistory({
      [`GET ${CONFIGS}`]: [[{ configurations }], [{ configurations: [{ key: 'app', value: { port: 9 } }] }]],
      [`GET ${HISTORIES}`]: [[history], [after]],
      [`POST ${HISTORIES}/2/rollback`]: [[null, 204]],
      'GET /admin/v1/license': [[{ status: 'otherServer', reason: 'it names another server' }], [{ status: 'ok' }]],
    })
    expect(q(el, 'admin-license-banner')).not.toBeNull()
    await click(qa(el, 'config-rollback')[1])
    expect(text(reasonPart('modal').querySelector('h3'))).toBe('Roll back to version 2')
    expect(reasonPart().maxLength).toBe(244)
    expect(q(document, 'config-rollback-unsaved')).toBeNull()
    await click(reasonPart('cancel'))
    expect(seen).toEqual([])

    await click(qa(el, 'config-rollback')[1])
    await giveReason('oops')
    await settle()
    expect(seen).toEqual([{ url: `${HISTORIES}/2/rollback`, body: { reason: 'oops' } }])
    expect(text(q(el, 'config-version-current'))).toBe('Version 5Current')
    expect(q(el, 'admin-license-banner'), 'the license as it is now').toBeNull()
    expect(qa(el, 'config-version')).toHaveLength(4)
    expect(toasts()).toEqual(['Rolled back to version 2. It takes effect when the server restarts.'])
    expect(q(el, 'config-tab-history').getAttribute('aria-selected')).toBe('true')
    await click(q(el, 'config-tab-app'))
    expect(q(el, 'config-app.port').value).toBe('9')
  })

  it('takes away what was said of a save that lost to another one, as all is read again', async () => {
    const { el } = await openHistory({
      [`GET ${CONFIGS}`]: [[{ configurations }], [{ configurations: [{ key: 'app', value: { port: 9 } }] }]],
      [`GET ${HISTORIES}`]: [[history], [history]],
      [`PUT ${CONFIGS}/app`]: [[{ error: { message: 'the config was changed meanwhile' } }, 422]],
      [`POST ${HISTORIES}/2/rollback`]: [[null, 204]],
    })
    await click(q(el, 'config-tab-app'))
    await type(q(el, 'config-app.port'), '2')
    await click(q(el, 'config-save'))
    await giveReason()
    expect(q(el, 'config-conflict')).not.toBeNull()
    await click(q(el, 'config-tab-history'))
    await click(qa(el, 'config-rollback')[1])
    await giveReason()
    await settle()
    await click(q(el, 'config-tab-app'))
    expect(q(el, 'config-app.port').value).toBe('9')
    expect(q(el, 'config-conflict')).toBeNull()
  })

  it('warns of unsaved changes it would drop', async () => {
    const { el } = await openHistory()
    await click(q(el, 'config-tab-app'))
    await type(q(el, 'config-app.port'), '2')
    await click(q(el, 'config-tab-history'))
    await click(q(el, 'config-rollback'))
    expect(q(document, 'config-rollback-unsaved').textContent).toContain('unsaved changes')
  })

  it("shows a refused rollback in the server's words", async () => {
    const { el } = await openHistory({ [`POST ${HISTORIES}/3/rollback`]: [[{ error: { message: 'the config in use is already the same' } }, 422]] })
    await click(q(el, 'config-rollback'))
    await giveReason()
    expect(q(el, 'config-history-error').textContent).toBe('the config in use is already the same')
    expect(q(el, 'config-rollback').disabled).toBe(false)
    expect(toasts()).toEqual([])
  })

  it('says so when the versions cannot be read', async () => {
    const { el } = await openHistory({ [`GET ${HISTORIES}`]: [[null, 500]] })
    expect(q(el, 'config-history-error').textContent).toBe('Failed to fetch the history')
    expect(q(el, 'config-version-current')).toBeNull()
  })

  it('goes to sign-in once the session has ended', async () => {
    await openHistory({ [`GET ${HISTORIES}`]: [[{}, 401]] })
    expect(replace).toHaveBeenCalledWith('/admin/login')
    replace.mockClear()
    const { el } = await openHistory({ [`POST ${HISTORIES}/3/rollback`]: [[{}, 401]] })
    await click(q(el, 'config-rollback'))
    await giveReason()
    expect(replace).toHaveBeenCalledWith('/admin/login')
  })
})

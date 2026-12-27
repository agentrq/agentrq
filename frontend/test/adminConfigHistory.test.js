// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The config's history on the admin pages: the calls behind it, the reason a
 * change may be given, and the tab that rolls a version back.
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

const configurations = [{ key: 'app', value: { port: 1 } }, { key: 'smtp', value: { host: 'mail', port: 25 } }]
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

describe('the reason beside Save', () => {
  const SMTP = `PUT ${CONFIGS}/smtp`
  const saved = [{ key: 'smtp', value: { host: 'mail2', port: 25 } }]
  async function editSmtp(replies) {
    const seen = serve({ [`GET ${CONFIGS}`]: [[{ configurations }]], ...replies })
    const el = await mount()
    await click(q(el, 'config-tab-smtp'))
    expect(q(el, 'config-reason'), 'nothing to save yet').toBeNull()
    await type(q(el, 'config-smtp.host'), 'mail2')
    return { el, seen }
  }

  it('is not needed: Save saves at once', async () => {
    const { el, seen } = await editSmtp({ [SMTP]: [saved] })
    await click(q(el, 'config-save'))
    expect(seen).toEqual([{ url: `${CONFIGS}/smtp`, body: { value: { host: 'mail2', port: 25 } } }])
    expect(reasonPart('modal')).toBeNull()
    expect(q(el, 'config-reason')).toBeNull()
    expect(toasts()).toEqual(['Saved SMTP. It takes effect when the server restarts.'])
  })

  it('goes with the save when given, and is empty for the next change', async () => {
    const { el, seen } = await editSmtp({ [SMTP]: [saved] })
    const field = q(el, 'config-reason')
    expect(field.maxLength).toBe(255)
    expect(field.getAttribute('aria-label')).toBe('Reason for the change, optional')
    expect(field.closest('[data-test="sticky-actions"]')).toBe(q(el, 'config-save').parentElement)
    await type(field, 'new relay')
    await click(q(el, 'config-save'))
    expect(seen[0].body.reason).toBe('new relay')
    await type(q(el, 'config-smtp.host'), 'mail3')
    expect(q(el, 'config-reason').value).toBe('')
  })

  it('stays through a save that is refused, and goes with Cancel', async () => {
    const { el, seen } = await editSmtp({ [SMTP]: [[{ error: { message: 'smtp.host: unknown' } }, 422]] })
    await type(q(el, 'config-reason'), 'new relay')
    await click(q(el, 'config-save'))
    expect(q(el, 'wrong-fields').textContent.trim()).toBe('Check: Host')
    expect(q(el, 'config-reason').value).toBe('new relay')
    await click(q(el, 'config-reset'))
    expect(q(el, 'config-reason')).toBeNull()
    await type(q(el, 'config-smtp.host'), 'mail2')
    expect(q(el, 'config-reason').value).toBe('')
    expect(seen).toHaveLength(1)
  })

  it('goes with an edit put back by hand', async () => {
    const { el, seen } = await editSmtp({ [SMTP]: [saved] })
    await type(q(el, 'config-reason'), 'new relay')
    await type(q(el, 'config-smtp.host'), 'mail')
    expect(q(el, 'config-reason')).toBeNull()
    q(el, 'config-smtp.port').focus()
    await type(q(el, 'config-smtp.host'), 'mail2')
    expect(q(el, 'config-reason').value).toBe('')
    await click(q(el, 'config-save'))
    expect(seen[0].body).toEqual({ value: { host: 'mail2', port: 25 } })
  })

  it('stays while a setting is typed again, and goes with its tab left so', async () => {
    const { el } = await editSmtp({})
    const host = q(el, 'config-smtp.host')
    host.focus()
    await type(q(el, 'config-reason'), 'new relay')
    await type(host, 'mail')
    // Another window, and back.
    host.dispatchEvent(new FocusEvent('focusin', { bubbles: true }))
    await type(host, 'mail3')
    expect(q(el, 'config-reason').value).toBe('new relay')
    await type(host, 'mail')
    await click(q(el, 'config-tab-app'))
    await click(q(el, 'config-tab-smtp'))
    await type(q(el, 'config-smtp.host'), 'mail3')
    expect(q(el, 'config-reason').value).toBe('')
  })

  it('stays with the edits of its own tab', async () => {
    const { el, seen } = await editSmtp({ [`PUT ${CONFIGS}/app`]: [[{ key: 'app', value: { port: 2 } }]] })
    await type(q(el, 'config-reason'), 'new relay')
    await click(q(el, 'config-tab-app'))
    await type(q(el, 'config-app.port'), '2')
    expect(q(el, 'config-reason').value).toBe('')
    await click(q(el, 'config-save'))
    expect(seen[0].body).toEqual({ value: { port: 2 } })
    await click(q(el, 'config-tab-smtp'))
    expect(q(el, 'config-reason').value).toBe('new relay')
  })

  it('goes with a rollback, as the edits do', async () => {
    const { el } = await editSmtp({ [`GET ${HISTORIES}`]: [[history]], [`GET ${ADMINS}`]: [[admins]], [`POST ${HISTORIES}/3/rollback`]: [[null, 204]] })
    await type(q(el, 'config-reason'), 'new relay')
    await click(q(el, 'config-tab-history'))
    await click(q(el, 'config-rollback'))
    await giveReason()
    await settle()
    await click(q(el, 'config-tab-smtp'))
    await type(q(el, 'config-smtp.host'), 'mail2')
    expect(q(el, 'config-reason').value).toBe('')
  })

  it('brings back a setting the taller bar covers, and moves no other', async () => {
    const scrolled = vi.fn()
    Element.prototype.scrollIntoView = scrolled
    const at = { INPUT: 90, DIV: 100 }
    const rect = vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function () { return { top: at[this.tagName], bottom: at[this.tagName] + 40 } })
    try {
      const { el } = await editSmtp({})
      const host = q(el, 'config-smtp.host')
      expect(scrolled, 'nothing is typed in').not.toHaveBeenCalled()
      const again = async () => {
        await click(q(el, 'config-reset'))
        host.focus()
        await type(host, 'mail2')
      }
      await again()
      expect(scrolled.mock.contexts).toEqual([host])
      at.INPUT = 20
      await again()
      expect(scrolled).toHaveBeenCalledTimes(1)
      // Nor the tab that opens a form with edits.
      at.BUTTON = 90
      await click(q(el, 'config-tab-app'))
      q(el, 'config-tab-smtp').focus()
      await click(q(el, 'config-tab-smtp'))
      expect(q(el, 'config-reason')).not.toBeNull()
      expect(scrolled).toHaveBeenCalledTimes(1)
    } finally {
      rect.mockRestore()
      delete Element.prototype.scrollIntoView
    }
  })

  it('is on the license tab once the license changes, and not in the setup', async () => {
    const LICENSE = `PUT ${CONFIGS}/license`
    const refused = [{ error: { message: 'license.key: unknown' } }, 422]
    const seen = serve({ [`GET ${CONFIGS}`]: [[{ configurations: [] }]], 'GET /admin/v1/license': [[{ status: 'notNeeded' }]], [LICENSE]: [refused, [{ key: 'license', value: { edition: 'commercial', key: '••••' } }]] })
    const el = await mount(AdminLicensePanel, { block: { edition: 'agplv3', key: '' } })
    const change = async () => {
      q(el, 'license-edition-commercial').querySelector('input').click()
      await nextTick()
      await type(q(el, 'license-key'), 'k')
    }
    expect(q(el, 'config-reason')).toBeNull()
    await change()
    await type(q(el, 'config-reason'), 'we bought one')
    // Typed again, the key is as stored for a moment.
    q(el, 'license-edition-agplv3').querySelector('input').click()
    await change()
    expect(q(el, 'config-reason').value).toBe('we bought one')
    q(el, 'license-edition-agplv3').querySelector('input').click()
    await nextTick()
    q(el, 'license-edition-agplv3').querySelector('input').focus()
    await change()
    expect(q(el, 'config-reason').value, 'put back by hand').toBe('')
    await type(q(el, 'config-reason'), 'we bought one')
    await click(q(el, 'license-cancel'))
    await change()
    expect(q(el, 'config-reason').value).toBe('')
    await type(q(el, 'config-reason'), 'we bought one')
    await click(q(el, 'license-save'))
    expect(q(el, 'config-reason').value).toBe('we bought one')
    await click(q(el, 'license-save'))
    expect(seen.map((s) => s.body.reason)).toEqual(['we bought one', 'we bought one'])
    expect(q(el, 'config-reason')).toBeNull()

    const setup = await mount(AdminSetupView)
    setup.querySelector('[data-test="license-edition-commercial"] input').click()
    await nextTick()
    expect(q(setup, 'config-reason')).toBeNull()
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

  it('says plainly where no reason was given', async () => {
    const [first, second, third] = history.histories
    const { el } = await openHistory({ [`GET ${HISTORIES}`]: [[{ currentVersion: 4, histories: [{ ...first, overrideReason: '' }, { ...second, overrideReason: '[ROLLBACK]' }, third] }]] })
    const rows = qa(el, 'config-version').map(text)
    expect(rows[0]).toContain('by SuperadminNo reason given')
    expect(rows[1]).toContain('by ada@example.com[ROLLBACK] No reason given')
    expect(rows[2]).not.toContain('No reason')
  })

  it('rolls back without a reason', async () => {
    const { el, seen } = await openHistory({ [`POST ${HISTORIES}/3/rollback`]: [[null, 204]] })
    await click(q(el, 'config-rollback'))
    expect(text(reasonPart('modal').querySelector('label'))).toBe('Reason (optional)')
    await type(reasonPart(), 'oops')
    expect(text(reasonPart('count'))).toBe('4/244')
    await giveReason('')
    expect(seen).toEqual([{ url: `${HISTORIES}/3/rollback`, body: {} }])
  })

  it('keeps the reason of a refused rollback for the same version alone', async () => {
    const { el, seen } = await openHistory({ [`POST ${HISTORIES}/3/rollback`]: [[{ error: { message: 'busy' } }, 422], [null, 204]] })
    const [three, two] = qa(el, 'config-rollback')
    await click(three)
    await giveReason('mail is down')
    expect(q(el, 'config-history-error').textContent).toBe('busy')
    await click(three)
    expect(reasonPart().value).toBe('mail is down')
    await click(reasonPart('cancel'))
    await click(three)
    expect(reasonPart().value, 'closed').toBe('')
    await giveReason('mail is down')
    expect(seen.map((s) => s.body.reason)).toEqual(['mail is down', 'mail is down'])
    await click(qa(el, 'config-rollback')[0])
    expect(reasonPart().value, 'rolled back').toBe('')
    await click(reasonPart('cancel'))
    expect(two.isConnected).toBe(true)
  })

  it('does not carry a refused reason to another version', async () => {
    const { el } = await openHistory({ [`POST ${HISTORIES}/3/rollback`]: [[{ error: { message: 'busy' } }, 422]] })
    await click(qa(el, 'config-rollback')[0])
    await giveReason('mail is down')
    await click(qa(el, 'config-rollback')[1])
    expect(reasonPart().value).toBe('')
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
    expect(document.activeElement).toBe(reasonPart())
    expectButtonRow(q(reasonPart('modal'), 'modal-actions'), { labels: ['Cancel', 'Roll back'], primary: PRIMARY_BUTTON, cancel: CANCEL_BUTTON })
    expect(q(document, 'config-rollback-unsaved')).toBeNull()
    await click(reasonPart('cancel'))
    await click(qa(el, 'config-rollback')[1])
    await click(q(reasonPart('modal'), 'modal-close'))
    expect(reasonPart('modal')).toBeNull()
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

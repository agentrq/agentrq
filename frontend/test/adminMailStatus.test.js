// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, nextTick } from 'vue'
import AdminMailStatus from '../src/components/AdminMailStatus.vue'

const STATUS = '/admin/v1/email'
const TEST = '/admin/v1/email/test'
const failing = { setUp: true, failingSince: '2026-01-02T03:04:00Z', lastFailedAt: '2026-01-02T05:06:00Z', reason: '554 Message rejected: <address>', testAddress: 'admin@example.com' }
const fine = { setUp: true, testAddress: 'admin@example.com' }

// serve answers each call with the next reply queued for it.
function serve(replies) {
  const seen = []
  vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
    const key = `${init.method || 'GET'} ${url}`
    seen.push({ key, body: init.body })
    const [body, status] = replies[key]?.shift() ?? [null, 500]
    return Promise.resolve(new Response(body === null ? null : JSON.stringify(body), { status }))
  }))
  return seen
}

const settle = async () => {
  for (let i = 0; i < 4; i++) await new Promise((r) => setTimeout(r, 0))
  await nextTick()
}

const apps = []
afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
})

async function mount() {
  const el = document.body.appendChild(document.createElement('div'))
  const onSignedOut = vi.fn()
  const app = createApp(AdminMailStatus, { onSignedOut })
  apps.push(app)
  app.mount(el)
  await settle()
  const find = (name) => el.querySelector(`[data-test="${name}"]`)
  return { find, text: (name) => find(name)?.textContent.trim(), onSignedOut }
}

const type = async (input, value) => {
  input.value = value
  input.dispatchEvent(new Event('input'))
  await nextTick()
}

describe('the admin email status', () => {
  it('says since when email fails and why', async () => {
    serve({ [`GET ${STATUS}`]: [[failing, 200]] })
    const { find, text } = await mount()
    expect(text('mail-failing')).toContain('The last email did not go out.')
    expect(text('mail-reason')).toBe('554 Message rejected: <address>')
    expect(find('mail-ok')).toBeNull()
    expect(find('mail-test-to')).toBeNull()
    expect(find('mail-test').disabled).toBe(false)
  })

  it('sends a test to the own address and reads the status again', async () => {
    const seen = serve({ [`GET ${STATUS}`]: [[failing, 200], [fine, 200]], [`POST ${TEST}`]: [[{ sentTo: 'admin@example.com' }, 200]] })
    const { find, text } = await mount()
    find('mail-test').click()
    await settle()
    expect(seen[1]).toEqual({ key: `POST ${TEST}`, body: '{}' })
    expect(text('mail-sent')).toBe('The mail server took the test email for admin@example.com.')
    expect(find('mail-ok')).not.toBeNull()
    expect(find('mail-failing')).toBeNull()
  })

  it("shows a refused test in the server's words", async () => {
    serve({ [`GET ${STATUS}`]: [[fine, 200], [failing, 200]], [`POST ${TEST}`]: [[{ error: { message: '554 Message rejected: <address>' } }, 422]] })
    const { find, text } = await mount()
    find('mail-test').click()
    await settle()
    expect(text('mail-send-error')).toBe('554 Message rejected: <address>')
    expect(find('mail-sent')).toBeNull()
    expect(find('mail-failing')).not.toBeNull()
  })

  it('asks the superadmin for an address', async () => {
    const seen = serve({ [`GET ${STATUS}`]: [[{ setUp: true }, 200], [{ setUp: true }, 200]], [`POST ${TEST}`]: [[{ sentTo: 'root@example.com' }, 200]] })
    const { find } = await mount()
    const input = find('mail-test-to')
    expect(find('mail-test').disabled).toBe(true)
    // Enter in an empty field sends nothing.
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }))
    await settle()
    expect(seen).toHaveLength(1)
    await type(input, ' root@example.com ')
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }))
    await settle()
    expect(seen[1]).toEqual({ key: `POST ${TEST}`, body: '{"to":"root@example.com"}' })
  })

  it('offers no test where email is not set up', async () => {
    serve({ [`GET ${STATUS}`]: [[{ setUp: false }, 200]] })
    const { find, text } = await mount()
    expect(text('mail-not-set-up')).toContain('Email is not set up')
    expect(find('mail-test')).toBeNull()
  })

  it('offers to read again after a failed read', async () => {
    serve({ [`GET ${STATUS}`]: [[null, 500], [fine, 200]] })
    const { find, text } = await mount()
    expect(text('mail-error')).toBe('Failed to read how email stands')
    find('mail-retry').click()
    await settle()
    expect(find('mail-ok')).not.toBeNull()
  })

  it('waits for a server that is restarting', async () => {
    vi.useFakeTimers()
    serve({ [`GET ${STATUS}`]: [[null, 503], [fine, 200]] })
    const el = document.body.appendChild(document.createElement('div'))
    const app = createApp(AdminMailStatus)
    apps.push(app)
    app.mount(el)
    await vi.advanceTimersByTimeAsync(0)
    expect(el.querySelector('[data-test="mail-waiting"]')).not.toBeNull()
    await vi.advanceTimersByTimeAsync(2000)
    expect(el.querySelector('[data-test="mail-ok"]')).not.toBeNull()
    expect(el.querySelector('[data-test="mail-waiting"]')).toBeNull()
    vi.useRealTimers()
  })

  it('says the admin session ended, on reading and on sending', async () => {
    serve({ [`GET ${STATUS}`]: [[{ error: 'admin session required' }, 401]] })
    const read = await mount()
    expect(read.onSignedOut).toHaveBeenCalledTimes(1)
    serve({ [`GET ${STATUS}`]: [[fine, 200]], [`POST ${TEST}`]: [[{ error: 'admin session required' }, 401]] })
    const sent = await mount()
    sent.find('mail-test').click()
    await settle()
    expect(sent.onSignedOut).toHaveBeenCalledTimes(1)
  })
})

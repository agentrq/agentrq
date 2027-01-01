// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, nextTick, reactive } from 'vue'
import AdminMailingPanel from '../src/components/AdminMailingPanel.vue'

const LIST = 'GET /admin/v1/email/mailings'
const PREVIEW = 'POST /admin/v1/email/mailings/preview'
const TEST = 'POST /admin/v1/email/mailings/test'
const SEND = 'POST /admin/v1/email/mailings/abc/send'
const STOP = 'POST /admin/v1/email/mailings/abc/stop'
const RATE = 'PUT /admin/v1/email/mailings/rate'

const running = { id: 'abc', kind: 'terms', subject: 'New terms', startedAt: '2026-01-02T03:04:00Z', recipients: 3, sent: 1, open: 2, failed: 0, unsure: 0 }
const done = { id: 'old', kind: 'security', subject: 'A fix', startedAt: '2026-01-01T03:04:00Z', stoppedAt: '2026-01-01T04:04:00Z', recipients: 1, sent: 0, open: 1, failed: 2, unsure: 1 }
const page = (over = {}) => ({ setUp: true, testAddress: 'admin@example.com', recipients: 3, perMinute: 10, mailings: [], ...over })
const shown = { subject: 'New terms', text: 'They change.\n\n-- \nfooter', html: '<p>They change.</p>' }
const tested = { id: 'abc', sentTo: 'admin@example.com', recipients: 3 }

// serve answers each call with the next reply queued for it, the last again.
function serve(replies) {
  const seen = []
  vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
    const key = `${init.method || 'GET'} ${url}`
    seen.push({ key, body: init.body && JSON.parse(init.body) })
    const queue = replies[key]
    const [body, status] = (queue?.length > 1 ? queue.shift() : queue?.[0]) ?? [null, 500]
    return Promise.resolve(new Response(body === null ? null : JSON.stringify(body), { status }))
  }))
  return seen
}

const settle = async () => {
  for (let i = 0; i < 12; i++) await Promise.resolve()
  await new Promise((r) => (vi.isFakeTimers() ? queueMicrotask(r) : setTimeout(r, 0)))
  for (let i = 0; i < 12; i++) await Promise.resolve()
  await nextTick()
}

const apps = []
afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

async function mount() {
  const el = document.body.appendChild(document.createElement('div'))
  const draft = reactive({ kind: '', subject: '', body: '' })
  const onSignedOut = vi.fn()
  const app = createApp(AdminMailingPanel, { draft, onSignedOut })
  apps.push(app)
  app.mount(el)
  await settle()
  const find = (name) => el.querySelector(`[data-test="${name}"]`)
  const all = (name) => [...el.querySelectorAll(`[data-test="${name}"]`)]
  const text = (name) => find(name)?.textContent.replace(/\s+/g, ' ').trim()
  const click = async (name) => {
    find(name).click()
    await settle()
  }
  const type = async (name, value) => {
    const input = find(name)
    input.value = value
    input.dispatchEvent(new Event(input.tagName === 'SELECT' ? 'change' : 'input'))
    await nextTick()
  }
  const write = async () => {
    await type('mailing-kind', 'terms')
    await type('mailing-subject', 'New terms')
    await type('mailing-body', 'They change.')
  }
  return { el, app, draft, find, all, text, click, type, write, onSignedOut }
}

describe('the email to all accounts', () => {
  it('sends only after a test to oneself and a confirmation with the number', async () => {
    const seen = serve({
      [LIST]: [[page(), 200], [page({ mailings: [running] }), 200]],
      [PREVIEW]: [[shown, 200]], [TEST]: [[tested, 200]], [SEND]: [[{}, 200]],
    })
    const p = await mount()
    expect(p.find('mailing-test').disabled).toBe(true)
    expect(p.find('mailing-ask')).toBeNull()
    expect(p.find('mailing-send')).toBeNull()
    await p.write()
    await p.click('mailing-test')
    expect(seen.find((c) => c.key === TEST).body).toEqual({ kind: 'terms', subject: 'New terms', body: 'They change.' })
    expect(p.text('mailing-tested')).toContain('The test went to admin@example.com. Read it, then send it. It goes to 3 accounts.')
    expect(p.find('mailing-html').getAttribute('srcdoc')).toBe(shown.html)
    expect(p.find('mailing-html').getAttribute('sandbox')).toBe('')
    expect(p.text('mailing-text')).toContain('footer')
    expect(seen.some((c) => c.key === SEND)).toBe(false)

    await p.click('mailing-ask')
    expect(p.text('mailing-confirm')).toContain('Send “New terms” to 3 accounts?')
    await p.click('mailing-cancel')
    expect(p.find('mailing-confirm')).toBeNull()
    await p.click('mailing-ask')
    await p.click('mailing-send')
    expect(seen.filter((c) => c.key === SEND)).toHaveLength(1)
    // The form is empty again, and the list shows how it goes.
    expect(p.draft).toEqual({ kind: '', subject: '', body: '' })
    expect(p.find('mailing-tested')).toBeNull()
    expect(p.text('mailing-counts')).toBe('1 sent · 2 open · 0 failed')
  })

  it('asks for a new test once the text changes', async () => {
    serve({ [LIST]: [[page(), 200]], [PREVIEW]: [[shown, 200]], [TEST]: [[tested, 200]] })
    const p = await mount()
    await p.write()
    await p.click('mailing-preview-button')
    expect(p.find('mailing-preview')).not.toBeNull()
    expect(p.find('mailing-tested')).toBeNull()
    await p.click('mailing-test')
    await p.type('mailing-body', 'Something else.')
    expect(p.find('mailing-tested')).toBeNull()
    expect(p.find('mailing-preview')).toBeNull()
  })

  it('shows the email as wide as on a computer and on a phone, and says how to mark a text', async () => {
    serve({ [LIST]: [[page(), 200]], [PREVIEW]: [[shown, 200]] })
    const p = await mount()
    for (const mark of ['## Heading', '- list item', '**bold**', '[label](https://…)']) expect(p.text('mailing-marks')).toContain(mark)
    await p.write()
    await p.click('mailing-preview-button')
    expect(p.find('mailing-html').getAttribute('width')).toBe('680')
    await p.click('mailing-phone')
    expect(p.find('mailing-html').getAttribute('width')).toBe('390')
    await p.click('mailing-computer')
    expect(p.find('mailing-html').getAttribute('width')).toBe('680')
  })

  it('shows the email with and without a name, and says who gets none', async () => {
    const withoutName = { subject: 'New terms', text: 'Hi,', html: '<p>Hi,</p>' }
    const named = { subject: 'New terms, Ada', text: 'Hi Ada,', html: '<p>Hi Ada,</p>', name: 'Ada', withoutName }
    serve({
      [LIST]: [[page(), 200]], [PREVIEW]: [[named, 200], [named, 200], [{ ...withoutName, withoutName }, 200], [shown, 200]],
      [TEST]: [[{ ...tested, withoutName: 1 }, 200], [{ ...tested, withoutName: 2 }, 200], [{ ...tested, withoutName: 0 }, 200], [tested, 200]],
    })
    const p = await mount()
    expect(p.text('mailing-name-help')).toBe('{{name}} is the recipient’s first name, in the subject too. Accounts without a clear one get the text without it: “Hi {{name}},” becomes “Hi,”.')
    await p.write()
    await p.click('mailing-test')
    expect(p.text('mailing-shown-subject')).toBe('Subject: New terms, Ada')
    expect(p.find('mailing-html').getAttribute('srcdoc')).toBe(named.html)
    expect(p.text('mailing-nameless')).toBe('1 of them gets it without a name.')
    expect(p.text('mailing-tested')).toContain('It goes to 3 accounts. 1 of them')
    await p.click('mailing-unnamed')
    expect(p.text('mailing-shown-subject')).toBe('Subject: New terms')
    expect(p.find('mailing-html').getAttribute('srcdoc')).toBe(withoutName.html)
    expect(p.text('mailing-text')).toBe('Hi,')
    expect(p.find('mailing-no-own-name')).toBeNull()

    // A new preview starts with the name again.
    await p.click('mailing-test')
    expect(p.text('mailing-text')).toBe('Hi Ada,')
    expect(p.text('mailing-nameless')).toBe('2 of them get it without a name.')

    // An admin without a name sees the only one there is, and is told so.
    await p.click('mailing-test')
    expect(p.find('mailing-unnamed')).toBeNull()
    expect(p.text('mailing-no-own-name')).toContain('no first name to show for you')
    expect(p.text('mailing-nameless')).toBe('All of them have a first name to use.')

    // A text with no name in it says none of this.
    await p.click('mailing-test')
    for (const name of ['mailing-unnamed', 'mailing-no-own-name', 'mailing-nameless']) expect(p.find(name)).toBeNull()
  })

  it('drops an answer about a text changed while it was asked', async () => {
    serve({ [LIST]: [[page(), 200]], [TEST]: [[tested, 200]] })
    const p = await mount()
    await p.write()
    p.find('mailing-test').click()
    p.draft.body = 'Changed meanwhile.'
    await settle()
    expect(p.find('mailing-tested')).toBeNull()
  })

  it('says how many news goes to where everybody gets it who has not said no', async () => {
    serve({ [LIST]: [[page({ newsRecipients: 40, newsToAll: true }), 200]], [TEST]: [[{ ...tested, recipients: 40 }, 200]] })
    const p = await mount()
    await p.write()
    await p.type('mailing-kind', 'news')
    expect(p.text('mailing-news-count')).toBe('News goes to 40 accounts: all but those who said no. Closed ones and ones that cannot sign in are left out. Each email carries an unsubscribe link.')
    await p.click('mailing-test')
    expect(p.text('mailing-ask')).toBe('Send to everyone who has not said no…')
  })

  it('sends no news while a setting is missing, and says which', async () => {
    serve({ [LIST]: [[page({ newsRecipients: 2, newsToAll: true, newsLacks: 'Set the postal address.' }), 200]], [TEST]: [[tested, 200]] })
    const p = await mount()
    expect(p.find('mailing').textContent).toContain('News about features goes to everyone who has not said no.')
    await p.write()
    expect(p.find('mailing-news-lacks')).toBeNull()
    await p.click('mailing-test')
    expect(p.find('mailing-ask').disabled).toBe(false)
    await p.type('mailing-kind', 'news')
    expect(p.text('mailing-news-lacks')).toBe('Set the postal address.')
    await p.click('mailing-test')
    expect(p.find('mailing-ask').disabled).toBe(true)
  })

  it('sends news to those who asked for it, and says how many that is', async () => {
    const seen = serve({
      [LIST]: [[page({ newsRecipients: 2 }), 200]], [PREVIEW]: [[shown, 200]],
      [TEST]: [[{ ...tested, recipients: 2 }, 200]], [SEND]: [[{}, 200]],
    })
    const p = await mount()
    expect(p.find('mailing-news-count')).toBeNull()
    await p.write()
    await p.type('mailing-kind', 'news')
    expect(p.text('mailing-news-count')).toBe('2 accounts asked for news. Closed ones and ones that cannot sign in are left out. Each email carries an unsubscribe link.')
    await p.click('mailing-test')
    expect(seen.find((c) => c.key === TEST).body.kind).toBe('news')
    expect(p.text('mailing-ask')).toBe('Send to subscribers…')
    await p.click('mailing-ask')
    expect(p.text('mailing-confirm')).toContain('to 2 accounts?')
  })

  it('says how many of a finished mailing were left out', async () => {
    serve({ [LIST]: [[page({ mailings: [{ ...running, recipients: 5, sent: 3, open: 0 }] }), 200]] })
    const p = await mount()
    expect(p.text('mailing-counts')).toBe('3 sent · 0 open · 0 failed · 2 left out')
  })

  it('takes an address for an admin who has none', async () => {
    const seen = serve({ [LIST]: [[page({ testAddress: undefined, recipients: 1 }), 200]], [PREVIEW]: [[shown, 200]], [TEST]: [[{ ...tested, sentTo: 'me@example.org', recipients: 1 }, 200]] })
    const p = await mount()
    await p.write()
    expect(p.find('mailing-test').disabled).toBe(true)
    await p.type('mailing-to', ' me@example.org ')
    await p.click('mailing-test')
    expect(seen.find((c) => c.key === TEST).body.to).toBe('me@example.org')
    expect(p.text('mailing-tested')).toContain('It goes to 1 account.')
  })

  it('offers nothing to send where email is off or there is nobody', async () => {
    serve({ [LIST]: [[page({ setUp: false }), 200]] })
    const p = await mount()
    expect(p.text('mailing-not-set-up')).toContain('Email is not set up')
    expect(p.find('mailing-subject')).toBeNull()
    expect(p.find('mailing-rate')).toBeNull()
    serve({ [LIST]: [[page(), 200]], [PREVIEW]: [[shown, 200]], [TEST]: [[{ ...tested, recipients: 0 }, 200]] })
    const q = await mount()
    await q.write()
    await q.click('mailing-test')
    expect(q.find('mailing-ask').disabled).toBe(true)
  })

  it('says why the server refused', async () => {
    serve({ [LIST]: [[page(), 200]], [TEST]: [[{ error: { message: 'The test email did not go out: 550 no', code: 422 } }, 422]] })
    const p = await mount()
    await p.write()
    await p.click('mailing-test')
    expect(p.text('mailing-error')).toContain('The test email did not go out: 550 no')
    expect(p.find('mailing-tested')).toBeNull()
  })

  it('shows unclear and stopped ones, stops a running one and sets the rate', async () => {
    const seen = serve({
      [LIST]: [[page({ mailings: [running, done] }), 200], [page({ perMinute: 30, mailings: [running, done] }), 200], [page({ perMinute: 30, mailings: [{ ...running, stoppedAt: '2026-01-02T03:05:00Z' }, done] }), 200]],
      [STOP]: [[{}, 200]], [RATE]: [[{}, 200]],
    })
    const p = await mount()
    expect(p.all('mailing-counts')[1].textContent.replace(/\s+/g, ' ').trim()).toBe('0 sent · 1 not sent · 2 failed · 1 unclear')
    expect(p.text('mailing-unsure')).toContain('They are not sent again.')
    expect(p.all('mailing-stop')).toHaveLength(1)
    expect(p.find('mailing-rate-save').disabled).toBe(true)
    await p.type('mailing-rate', '30')
    await p.click('mailing-rate-save')
    expect(seen.find((c) => c.key === RATE).body).toEqual({ perMinute: 30 })
    await p.click('mailing-stop')
    expect(seen.some((c) => c.key === STOP)).toBe(true)
    expect(p.find('mailing-stop')).toBeNull()
  })

  it('reads the counts again while one goes out, past a failed read, and stops with the page', async () => {
    vi.useFakeTimers()
    const seen = serve({ [LIST]: [[page({ mailings: [running] }), 200], [null, 500], [page({ mailings: [{ ...running, sent: 3, open: 0 }] }), 200]] })
    const p = await mount()
    await vi.advanceTimersByTimeAsync(5000)
    await settle()
    expect(p.text('mailing-counts')).toBe('1 sent · 2 open · 0 failed')
    await vi.advanceTimersByTimeAsync(5000)
    await settle()
    expect(p.text('mailing-counts')).toBe('3 sent · 0 open · 0 failed')
    const reads = seen.length
    await vi.advanceTimersByTimeAsync(60000)
    expect(seen).toHaveLength(reads)
  })

  it('leaves no timer behind', async () => {
    vi.useFakeTimers()
    const seen = serve({ [LIST]: [[page({ mailings: [running] }), 200]] })
    const p = await mount()
    apps.pop().unmount()
    await vi.advanceTimersByTimeAsync(60000)
    expect(seen).toHaveLength(1)
    expect(p.onSignedOut).not.toHaveBeenCalled()
  })

  it('says it is signed out, on any call', async () => {
    serve({ [LIST]: [[{}, 401]] })
    expect((await mount()).onSignedOut).toHaveBeenCalled()
    serve({ [LIST]: [[page({ mailings: [running] }), 200]], [STOP]: [[{}, 401]] })
    const p = await mount()
    await p.click('mailing-stop')
    expect(p.onSignedOut).toHaveBeenCalled()
    vi.useFakeTimers()
    serve({ [LIST]: [[page({ mailings: [running] }), 200], [{}, 401]] })
    const q = await mount()
    await vi.advanceTimersByTimeAsync(5000)
    await settle()
    expect(q.onSignedOut).toHaveBeenCalled()
  })

  it('offers to read again where it could not', async () => {
    serve({ [LIST]: [[{ error: { message: 'no database', code: 400 } }, 400], [page(), 200]] })
    const p = await mount()
    expect(p.text('mailing-load-error')).toContain('no database')
    await p.click('mailing-retry')
    expect(p.find('mailing-subject')).not.toBeNull()
  })

  it('asks once however often it is pressed, and keeps what a refused call left', async () => {
    const seen = serve({
      [LIST]: [[page({ mailings: [running] }), 200]], [PREVIEW]: [[shown, 200]], [TEST]: [[tested, 200]],
      [SEND]: [[{ error: { message: 'already started', code: 422 } }, 422]],
      [STOP]: [[{ error: { message: 'no database', code: 500 } }, 500]],
      [RATE]: [[{ error: { message: 'at most 600', code: 422 } }, 422]],
    })
    const p = await mount()
    await p.write()
    // Twice before the answer: one request.
    p.find('mailing-preview-button').dispatchEvent(new Event('click'))
    p.find('mailing-preview-button').dispatchEvent(new Event('click'))
    await settle()
    expect(seen.filter((c) => c.key === PREVIEW)).toHaveLength(1)

    await p.click('mailing-test')
    await p.click('mailing-ask')
    await p.click('mailing-send')
    expect(p.text('mailing-error')).toContain('already started')
    expect(p.draft.body).toBe('They change.')
    const reads = () => seen.filter((c) => c.key === LIST).length
    const before = reads()
    await p.click('mailing-stop')
    expect(p.text('mailing-error')).toContain('no database')
    await p.type('mailing-rate', '900')
    p.find('mailing-rate').dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
    await settle()
    expect(p.text('mailing-error')).toContain('at most 600')
    expect(reads()).toBe(before)
  })

  it('keeps Enter from saving the config around it, and says it waits for a server that is away', async () => {
    serve({ [LIST]: [[page({ testAddress: undefined }), 200]] })
    const p = await mount()
    for (const name of ['mailing-subject', 'mailing-to']) {
      const enter = new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true })
      p.find(name).dispatchEvent(enter)
      expect(enter.defaultPrevented).toBe(true)
    }
    vi.useFakeTimers()
    vi.stubGlobal('fetch', vi.fn(() => Promise.reject(new TypeError('Failed to fetch'))))
    const q = await mount()
    await vi.advanceTimersByTimeAsync(2000)
    await settle()
    expect(q.find('mailing-waiting')).not.toBeNull()
  })

  it('shows what the server started even where the answer to it failed', async () => {
    serve({ [LIST]: [[page(), 200], [page({ mailings: [running] }), 200]], [PREVIEW]: [[shown, 200]], [TEST]: [[tested, 200]], [SEND]: [[null, 504]] })
    const p = await mount()
    await p.write()
    await p.click('mailing-test')
    await p.click('mailing-ask')
    await p.click('mailing-send')
    expect(p.find('mailing-error')).not.toBeNull()
    expect(p.find('mailing-stop')).not.toBeNull()
  })

  it('keeps reading a stopped one while an email is still on its way', async () => {
    vi.useFakeTimers()
    const stopped = { ...running, stoppedAt: '2026-01-02T03:05:00Z', open: 1, sending: 1 }
    serve({ [LIST]: [[page({ mailings: [stopped] }), 200], [page({ mailings: [{ ...stopped, sent: 2, sending: 0 }] }), 200]] })
    const p = await mount()
    expect(p.text('mailing-counts')).toBe('1 sent · 1 on the way · 1 not sent · 0 failed')
    expect(p.find('mailing-stop')).toBeNull()
    await vi.advanceTimersByTimeAsync(5000)
    await settle()
    expect(p.text('mailing-counts')).toBe('2 sent · 1 not sent · 0 failed')
  })

  it('never puts an old rate back: an untouched field follows, and only a changed one is sent', async () => {
    vi.useFakeTimers()
    const seen = serve({ [LIST]: [[page({ mailings: [running] }), 200], [page({ perMinute: 2, mailings: [running] }), 200]] })
    const p = await mount()
    const enter = async () => {
      p.find('mailing-rate').dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
      await settle()
    }
    await enter()
    await vi.advanceTimersByTimeAsync(5000)
    await settle()
    expect(p.find('mailing-rate').value).toBe('2')
    expect(p.find('mailing-rate-save').disabled).toBe(true)
    await enter()
    expect(seen.some((c) => c.key === RATE)).toBe(false)
    // One being typed is left as it is.
    await p.type('mailing-rate', '40')
    await vi.advanceTimersByTimeAsync(5000)
    await settle()
    expect(p.find('mailing-rate').value).toBe('40')
  })
})

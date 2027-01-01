// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Import data on the settings page: a file is checked, shown for approval,
 * imported behind the page, and how it ended is said there.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia } from 'pinia'

import { getAccountImport, importAccountData, IMPORT_TOO_LARGE } from '../src/api'
import ImportData from '../src/components/ImportData.vue'
import { useToasts } from '../src/composables/useToasts'

const none = { workspaces: 0, tasks: 0, messages: 0, memories: 0, presets: 0, panoDocs: 0, settings: 0, events: 0, triggers: 0, workflows: 0, skills: 0, activeTriggers: [], activeSteps: [], addOns: [], schedules: [], unchanged: 0, skipped: [] }
const json = (status, body, headers) => new Response(typeof body === 'string' ? body : JSON.stringify(body), { status, headers })

let calls
let answers // by "METHOD /path?query": a list, the last answering every later call
let app
beforeEach(() => {
  vi.useFakeTimers({ now: new Date('2026-12-29T12:00:00Z'), toFake: ['setTimeout', 'clearTimeout', 'Date'] })
  calls = []
  answers = { 'GET /account/import': [[200, { import: null }]], 'GET /workspaces': [[200, { workspaces: [] }]] }
  vi.stubGlobal('fetch', vi.fn(async (url, init = {}) => {
    const call = `${init.method || 'GET'} ${String(url).replace('/api/v1', '')}`
    calls.push({ call, body: init.body, type: init.headers?.['Content-Type'] })
    const list = answers[call]
    if (!list) throw new Error(`unexpected ${call}`)
    return json(...(list.length > 1 ? list.shift() : list[0]))
  }))
})
afterEach(() => {
  app?.unmount()
  app = null
  document.body.innerHTML = ''
  useToasts().toasts.value = []
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

// A response's body is read outside the faked timers.
const settle = async (ms = 0) => {
  await vi.advanceTimersByTimeAsync(ms)
  for (let i = 0; i < 10; i++) await new Promise((r) => setImmediate(r))
}
async function mount() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(ImportData) })
  app.use(createPinia())
  app.mount(el)
  await settle()
  const q = (t) => el.querySelector(`[data-test=${t}]`)
  const text = (t) => q(t)?.textContent.replace(/\s+/g, ' ').trim()
  const pick = async (file) => {
    const input = q('import-file')
    Object.defineProperty(input, 'files', { value: file ? [file] : [], configurable: true })
    Object.defineProperty(input, 'value', { value: '', writable: true, configurable: true })
    input.dispatchEvent(new Event('change'))
    await settle()
  }
  const click = async (t) => {
    q(t).click()
    await settle()
  }
  return { el, q, text, pick, click }
}
const file = () => new File(['gz'], 'agentrq-export.json.gz')
const toasts = () => useToasts().toasts.value.map((t) => t.message ?? t.text ?? JSON.stringify(t))

describe('Import data', () => {
  it('says what another account on this server has, first when no task or doc comes in', async () => {
    const heldBack = 'Left out, as they are in another account on this server: 2 tasks. Then import this file again.'
    const checked = (counts) => [200, { import: { status: 'checked', counts: { ...none, ...counts }, reasons: [], notes: [], approval: '' } }]
    answers['POST /account/import'] = [checked({ workspaces: 1, heldBack, skipped: ['a'] }), checked({ tasks: 1, heldBack }), checked({ tasks: 1 })]
    const { q, text, pick, click } = await mount()
    expect(text('import-one-account')).toBe('Tasks and Pano docs can be in only one account on this server. If you imported them into another account here, delete that account first.')
    await pick(file())
    expect(text('import-held')).toBe(`No task or Pano doc of this file comes in. ${heldBack}`)
    expect(q('import-plan').firstElementChild).toBe(q('import-held'))
    expect(text('import-skipped')).toContain('only what is in another account can be imported later')
    await click('import-cancel')
    await pick(file())
    expect(text('import-held')).toBe(heldBack)
    expect(q('import-counts').nextElementSibling).toBe(q('import-held'))
    await click('import-cancel')
    await pick(file())
    expect(q('import-held')).toBeNull()
  })

  it('says it again once the import is done', async () => {
    answers['GET /account/import'] = [[200, { import: { id: 'a', status: 'done', finishedAt: new Date().toISOString(), counts: { ...none, workspaces: 1, heldBack: 'Left out: 2 tasks.' }, reasons: [] } }]]
    const { text } = await mount()
    expect(text('import-status')).toMatch(/is done: 1 workspace\. Left out: 2 tasks\.$/)
  })

  it('says which files follow and which do not, and imports a file for them alone', async () => {
    const plan = (files) => [200, { import: { status: 'checked', counts: { ...none, files }, reasons: [], notes: [], approval: '' } }]
    answers['POST /account/import'] = [plan({ fetch: 1200, from: ['a.example.com', 'b.example.com'], left: ['2 files at <b>x</b>.example, not allowed'] }), plan({ fetch: 1, from: ['a.example.com'], left: [] }), plan({ fetch: 0, from: [], left: [] })]
    const { q, text, pick, click } = await mount()
    await pick(file())
    expect(text('import-counts')).toBe('1,200 files fetched afterwards')
    expect(text('import-files-fetch')).toBe('1,200 files follow once the import is done. This server fetches them from a.example.com and b.example.com.')
    expect(text('import-files-left')).toBe('These do not come along:2 files at <b>x</b>.example, not allowed')
    expect(q('import-files-stop')).toBeNull()
    await click('import-cancel')
    await pick(file())
    expect(text('import-files-fetch')).toBe('1 file follows once the import is done. This server fetches it from a.example.com.')
    expect(q('import-files-left')).toBeNull()
    await click('import-cancel')
    await pick(file())
    expect(q('import-files')).toBeNull()
  })

  it('counts the files as they come, and says what did not', async () => {
    const at = (files) => [200, { import: { id: 'a', status: 'done', finishedAt: new Date().toISOString(), counts: { ...none, tasks: 1, files: { fetch: 5, from: ['a.example.com'], left: [] } }, files, reasons: [] } }]
    answers['GET /account/import'] = [at({ waiting: 4, in: 1, missing: [] }), at({ waiting: 0, in: 2, missing: [{ host: 'a.example.com', why: 'they are no longer there', files: 3, names: ['<i>x</i>.png', 'y.png'] }] })]
    const { q, text } = await mount()
    expect(text('import-files-now')).toBe('1 of 5 files are here. The rest is being fetched, which may take hours. You can leave this page.')
    expect(q('import-files-again')).toBeNull()
    await settle(15000)
    expect(text('import-files-now')).toBe('2 of 5 files are here.')
    expect(text('import-files-missing')).toBe('3 files at a.example.com did not come, as they are no longer there:<i>x</i>.pngy.pngand 1 more')
    expect(q('import-files-again')).not.toBeNull()
    expect(q('import-files-stop')).toBeNull()
    const read = calls.length
    await settle(60000)
    expect(calls.length).toBe(read)
  })

  it('goes on counting after a poll that failed, and shows an earlier import\'s files beside one that failed', async () => {
    const at = (files) => [200, { import: { id: 'b', status: 'failed', finishedAt: new Date().toISOString(), counts: null, files, reasons: ['no'] } }]
    answers['GET /account/import'] = [at({ waiting: 4, in: 1, missing: [] }), [500, {}], at({ waiting: 0, in: 5, missing: [] })]
    const { q, text } = await mount()
    expect(text('import-reasons')).toContain('brought nothing in')
    expect(text('import-files-now')).toContain('1 of 5 files are here.')
    expect(q('import-files-stop')).not.toBeNull()
    await settle(15000)
    expect(text('import-files-now')).toContain('1 of 5 files are here.')
    await settle(15000)
    expect(text('import-files-now')).toBe('5 of 5 files are here.')
  })

  it('drops a poll sent before the person started an import or stopped its files', async () => {
    const files = { fetch: 1, from: ['a.example.com'], left: [] }
    const at = (waiting) => ({ import: { id: 'a', status: 'done', finishedAt: new Date().toISOString(), counts: { ...none, files }, files: { waiting, in: 1, missing: [] }, reasons: [] } })
    answers['GET /account/import'] = [[200, at(1)]]
    answers['POST /account/import/files/stop'] = [[200, at(0)]]
    const { q, text } = await mount()
    const real = globalThis.fetch
    let late
    vi.stubGlobal('fetch', vi.fn((url, init = {}) => (init.method ? real(url, init) : new Promise((r) => { late = () => r(json(200, at(1))) }))))
    await settle(15000)
    q('import-files-stop').click()
    await settle()
    expect(text('import-files-now')).toBe('1 of 1 file is here.')
    late()
    await settle()
    expect(q('import-files-stop')).toBeNull()
  })

  it('stops the files', async () => {
    const at = (files) => ({ import: { id: 'a', status: 'done', finishedAt: new Date().toISOString(), counts: { ...none, files: { fetch: 1, from: ['a.example.com'], left: [] } }, files, reasons: [] } })
    answers['GET /account/import'] = [[200, at({ waiting: 1, in: 0, missing: [] })]]
    answers['POST /account/import/files/stop'] = [[500, {}], [200, at({ waiting: 0, in: 0, missing: [{ host: 'a.example.com', why: 'you stopped it', files: 1, names: ['x.png'] }] })]]
    const { q, text, click } = await mount()
    await click('import-files-stop')
    expect(toasts()).toEqual(['Failed to stop fetching the files'])
    expect(q('import-files-stop').disabled).toBe(false)
    await click('import-files-stop')
    expect(text('import-files-missing')).toBe('1 file at a.example.com did not come, as you stopped it:x.png')
    expect(q('import-files-stop')).toBeNull()
  })

  it('checks a file, imports it once approved, and says how it ended', async () => {
    const counts = {
      ...none, workspaces: 1, tasks: 1200, memories: 2, unchanged: 1, skipped: ['task "x" is left out'], schedules: ['Daily'], events: 2, triggers: 1, skills: 1, activeTriggers: ['Test it, on event deployed in Site'], addOns: [{ label: 'Teams', count: 3 }, { label: 'Hooks', count: 0 }],
    }
    answers['POST /account/import'] = [[200, { import: { status: 'checked', counts, reasons: [], notes: ['Others wait.'], approval: 'a+b' } }]]
    answers['POST /account/import?confirm=true&approval=a%2Bb'] = [[202, { import: { id: 'a', status: 'queued', counts: null, reasons: [] } }]]
    const { q, text, pick, click } = await mount()
    const opened = vi.spyOn(q('import-file'), 'click').mockImplementation(() => {})
    await click('import-data')
    expect(opened).toHaveBeenCalled()

    await pick(null)
    expect(calls.filter((c) => c.call.startsWith('POST'))).toEqual([])
    const f = file()
    await pick(f)
    expect(calls.at(-1)).toEqual({ call: 'POST /account/import', body: f, type: 'application/gzip' })
    expect([...q('import-counts').children].map((li) => li.textContent)).toEqual(['1 workspace', '1,200 tasks', '2 memories', '2 events', '1 trigger', '1 skill', 'Teams: 3'])
    expect(text('import-unchanged')).toContain('1 record older')
    expect(text('import-skipped')).toContain('task "x" is left out')
    expect(text('import-skipped')).toContain('cannot be imported later')
    expect(text('import-schedules')).toContain('Daily')
    expect(text('import-triggers')).toContain('Test it, on event deployed in Site')
    expect(text('import-note')).toBe('Others wait.')

    await click('import-cancel')
    expect(q('import-plan')).toBeNull()
    await pick(f)
    answers['GET /account/import'] = [
      [200, { import: { id: 'a', status: 'running', counts: null, reasons: [] } }],
      [200, { import: { id: 'a', status: 'done', finishedAt: '2026-12-29T12:00:06Z', counts, reasons: [] } }],
    ]
    await click('import-confirm')
    expect(calls.at(-1)).toMatchObject({ call: 'POST /account/import?confirm=true&approval=a%2Bb', body: f })
    expect(q('import-plan')).toBeNull()
    expect(text('import-status')).toContain('If the server restarts meanwhile, it goes on by itself, after up to 5 minutes.')
    expect(q('import-data').disabled).toBe(true)
    await settle(3000)
    expect(text('import-status')).toContain('under way')
    await settle(3000)
    expect(text('import-status')).toMatch(/^Your import of Dec 29.* is done: 1 workspace, 1,200 tasks, 2 memories, 2 events, 1 trigger, 1 skill, and Teams: 3\.$/)
    expect(q('import-data').disabled).toBe(false)
    // The sidebar shows what came in, and nobody asks any more.
    expect(calls.at(-1).call).toBe('GET /workspaces')
    const asked = calls.length
    await settle(60_000)
    expect(calls.length).toBe(asked)
  })

  it('shows what it completes of what an older file brought in', async () => {
    const plans = [
      { completedTasks: ['"Weekly", in "Site", starts workflow "release"'], completedTaskTexts: ['publish\u200b it'], completedWorkspaces: ['"Site": notifications'] },
      { completedTasks: ['a', 'b'], completedTaskTexts: ['', ''], completedWorkspaces: ['c', 'd'] },
    ]
    answers['POST /account/import'] = plans.map((p) => [200, { import: { status: 'checked', counts: { ...none, ...p }, reasons: [], notes: [], approval: 'a' } }])
    const { q, text, pick } = await mount()
    await pick(file())
    expect([...q('import-counts').children].map((li) => li.textContent)).toEqual(['what 1 task here starts when done', 'settings of 1 workspace here'])
    expect(text('import-completed-tasks')).toContain('"Weekly", in "Site", starts workflow "release"')
    expect(text('import-completed-workspaces')).toContain('"Site": notifications')
    expect(text('import-read')).toContain('Open each')
    const details = q('import-completed-tasks').querySelector('details')
    details.open = true
    details.dispatchEvent(new Event('toggle'))
    await settle()
    expect(details.querySelector('pre').textContent).toBe('publish[U+200B] it')
    await pick(file())
    expect([...q('import-counts').children].map((li) => li.textContent)).toEqual(['what 2 tasks here start when done', 'settings of 2 workspaces here'])
  })

  it('opens the text of what runs here, as text, with nothing unseen in it', async () => {
    const counts = {
      ...none, activeSteps: ['Tell, of release'], activeStepTexts: ['tell them'], schedules: ['Daily\u{E0041}', 'Silent'], scheduleTimes: ['0 9 * * *, in "Site"', '0 8 * * *, in "Site"'], scheduleTexts: ['# Look\r\n<img src=x onerror="x()">\u200b\u{E0041} ok \u2764\uFE0F', ''],
      activeTriggers: ['Test it'], activeTriggerTexts: ['a\u202Eb'],
    }
    answers['POST /account/import'] = [[200, { import: { status: 'checked', counts, reasons: [], notes: [] } }]]
    const { el, q, text, pick } = await mount()
    await pick(file())
    expect(text('import-read')).toContain('Open each')
    expect(q('import-text')).toBeNull()
    expect(text('import-steps')).toContain('Tell, of release')
    expect(text('import-schedules')).toContain('Daily[U+E0041] (0 9 * * *, in "Site")')
    const [daily, silent, trigger, step] = q('import-plan').querySelectorAll('details')
    const toggle = async (details, open) => {
      details.open = open
      details.dispatchEvent(new Event('toggle'))
      await settle()
    }
    await toggle(daily, true)
    expect(daily.querySelector('pre').textContent).toBe('# Look\n<img src=x onerror="x()">[U+200B][U+E0041] ok \u2764\uFE0F')
    expect(el.querySelector('img')).toBeNull()
    await toggle(silent, true)
    expect(silent.querySelector('pre').textContent).toBe('It has no text.')
    await toggle(trigger, true)
    expect(trigger.querySelector('pre').textContent).toBe('a[U+202E]b')
    await toggle(step, true)
    expect(step.querySelector('pre').textContent).toBe('tell them')
    await toggle(trigger, false)
    expect(trigger.querySelector('pre')).toBeNull()
  })

  it('names every text agents may read, and reads a long one from the file', async () => {
    const agentTexts = [
      { kind: 'note', title: 'Site\u200b', text: 'Always <b>do</b>\u202E this' },
      { kind: 'memory', title: 'Site: memory.md', text: null },
      { kind: 'memory', title: 'Site: empty.md', text: '' },
      ...Array.from({ length: 150 }, (_, i) => ({ kind: 'skill', title: `ship: ${i}.md`, text: 'x' })),
      { kind: 'later', title: 'New kind', text: 'y' },
    ]
    answers['POST /account/import'] = [[200, { import: { status: 'checked', counts: { ...none, tasks: 2, agentTexts }, reasons: [], notes: [], approval: 'a+b' } }]]
    const long = 'POST /account/import?text=1&approval=a%2Bb'
    answers[long] = [[200, { text: '# long\u200b' }]]
    const { q, text, pick } = await mount()
    const f = file()
    await pick(f)
    const toggle = async (details, open = true) => {
      details.open = open
      details.dispatchEvent(new Event('toggle'))
      await settle()
    }
    const items = (kind) => [...q(`import-texts-${kind}`).querySelectorAll('li details')]
    expect(text('import-agent-texts')).toContain('What a workspace has its agent do after each task (1)')
    expect(text('import-agent-texts')).toContain('Files of skills (150)')
    expect(text('import-texts')).toBe('later (1)')
    expect(text('import-tasks-note')).toBe('Tasks come in with all their messages. Finished ones stay finished and open ones come in blocked, so no agent starts one because of this import. Your agents can still look up any of them and read it: import only a file that you, or somebody you trust, exported.')
    expect(text('import-read')).toContain('Open each')
    expect(items('note')).toEqual([])

    await toggle(q('import-texts-note'))
    const [note] = items('note')
    expect(note.querySelector('summary').textContent).toBe('Site[U+200B]')
    await toggle(note)
    expect(note.querySelector('pre').textContent).toBe('Always <b>do</b>[U+202E] this')

    await toggle(q('import-texts-memory'))
    const [memory, empty] = items('memory')
    await toggle(empty)
    expect(empty.querySelector('pre').textContent).toBe('It has no text.')
    let refuse
    fetch.mockImplementationOnce(() => new Promise((answer) => { refuse = () => answer(json(503, { error: { message: 'The server is busy' } })) }))
    await toggle(memory)
    expect(memory.textContent).toContain('Reading it from your file')
    await toggle(memory) // asked for once
    refuse()
    await settle()
    expect(memory.querySelector('[role=alert]').textContent).toContain('The server is busy')
    await toggle(memory, false)
    await toggle(memory)
    expect(memory.querySelector('pre').textContent).toBe('# long[U+200B]')
    await toggle(memory, false)
    await toggle(memory)
    const asked = calls.filter((c) => c.call === long)
    expect(asked).toHaveLength(1)
    expect(asked[0].body).toBe(f)

    await toggle(q('import-texts-skill'))
    expect(items('skill')).toHaveLength(100)
    q('import-texts-more').click()
    await settle()
    expect(items('skill')).toHaveLength(150)
    expect(q('import-texts-more')).toBeNull()
  })

  it('reads one text at a time, and imports once none is being read', async () => {
    const agentTexts = ['a', 'b', 'c'].map((title) => ({ kind: 'memory', title, text: null }))
    answers['POST /account/import'] = [[200, { import: { status: 'checked', counts: { ...none, tasks: 1, schedules: ['Daily'], agentTexts }, reasons: [], notes: [], approval: 'x' } }]]
    answers['POST /account/import?confirm=true&approval=x'] = [[202, { import: { id: 'j', status: 'queued', counts: null, reasons: [] } }]]
    answers['POST /account/import?text=1&approval=x'] = [[200, { text: 'two' }]]
    const { q, text, pick, click } = await mount()
    await pick(file())
    expect(text('import-tasks-note')).toContain('so, but for the scheduled tasks above, no agent starts one')
    const open = async (el) => {
      el.open = true
      el.dispatchEvent(new Event('toggle'))
      await settle()
    }
    await open(q('import-texts-memory'))
    const [a, b, c] = q('import-texts-memory').querySelectorAll('li details')
    let answer
    const slow = () => fetch.mockImplementationOnce(() => new Promise((r) => { answer = (body) => r(json(200, body)) }))
    slow()
    await open(a)
    await open(b)
    expect(calls.filter((x) => x.call.includes('text='))).toEqual([])
    answer({ text: 'one' })
    await settle()
    expect(a.querySelector('pre').textContent).toBe('one')
    expect(b.querySelector('pre').textContent).toBe('two')

    for (const el of [a, b]) el.open = false
    slow()
    answers['POST /account/import?text=2&approval=x'] = [[200, { text: 'three' }]]
    // c is being read as the person approves: that waits, and keeps the plan.
    await open(c)
    await click('import-confirm')
    expect(calls.some((x) => x.call.includes('confirm'))).toBe(false)
    expect(q('import-plan')).not.toBeNull()
    answer({ text: 'three' })
    await settle()
    expect(calls.at(-1).call).toContain('confirm=true')
    expect(text('import-status')).toContain('under way')
  })

  it('reads no text of a file that was put away meanwhile', async () => {
    const agentTexts = ['a', 'b'].map((title) => ({ kind: 'memory', title, text: null }))
    answers['POST /account/import'] = [[200, { import: { status: 'checked', counts: { ...none, agentTexts }, reasons: [], notes: [], approval: 'x' } }]]
    const { q, pick, click } = await mount()
    await pick(file())
    const open = async (el) => {
      el.open = true
      el.dispatchEvent(new Event('toggle'))
      await settle()
    }
    await open(q('import-texts-memory'))
    const [a, b] = q('import-texts-memory').querySelectorAll('li details')
    let answer
    fetch.mockImplementationOnce(() => new Promise((r) => { answer = () => r(json(200, { text: 'one' })) }))
    await open(a)
    await open(b)
    await click('import-cancel')
    answer()
    await settle()
    expect(calls.some((x) => x.call.includes('text='))).toBe(false)
  })

  it('says when a file brings in nothing', async () => {
    answers['POST /account/import'] = [[200, { import: { status: 'checked', counts: none, reasons: [], notes: [] } }]]
    answers['GET /account/import'] = [[200, { import: { status: 'done', finishedAt: '2026-12-29T11:00:00Z', counts: none, reasons: [], notes: [] } }]]
    const { q, text, pick } = await mount()
    expect(text('import-status')).toContain('nothing was new')
    await pick(file())
    expect(text('import-plan')).toContain('brings in nothing new')
    expect(q('import-skipped')).toBeNull()
    expect(q('import-triggers')).toBeNull()
    expect(q('import-note')).toBeNull()
    expect(q('import-status')).toBeNull()
  })

  it('shows every reason a file is refused for, until the next one', async () => {
    answers['POST /account/import'] = [
      [422, { error: { message: 'no: a (and 1 more)', code: 422, reasons: ['a', 'b'] } }],
      [200, { import: { status: 'checked', counts: none, reasons: [], notes: [] } }],
    ]
    const { q, text, pick } = await mount()
    await pick(file())
    expect(text('import-reasons')).toBe('This file cannot be imported.ab')
    await pick(file())
    expect(q('import-reasons')).toBeNull()
    expect(q('import-plan')).not.toBeNull()
  })

  it('says any other refusal as the server does, and when to try again', async () => {
    answers['POST /account/import'] = [
      [429, { error: { message: 'You can import 2 times a day', code: 429, retryAt: '2026-12-29T13:00:00Z' } }],
      [409, { error: { message: 'Another import is running', code: 409 } }],
    ]
    const { pick } = await mount()
    await pick(file())
    expect(toasts().join()).toMatch(/You can import 2 times a day\. Try again after \w{3},? \d{2}:\d{2}/)
    await pick(file())
    expect(toasts().join()).toContain('Another import is running')
  })

  it('sends no file that is too large', async () => {
    const { pick } = await mount()
    await pick({ size: 16 * 1024 * 1024 + 1 })
    expect(document.querySelector('[data-test="import-reasons"]').textContent).toContain(IMPORT_TOO_LARGE)
    expect(calls.filter((c) => c.call.startsWith('POST'))).toEqual([])
  })

  it('asks for the limit again before it refuses a file, as it may be raised', async () => {
    answers['GET /account/import'] = [[200, { import: null }], [200, { import: null, maxBytes: 64 * 1024 * 1024 }]]
    answers['POST /account/import'] = [[409, { error: { message: 'Another import is running', code: 409 } }]]
    const { q, pick } = await mount()
    await pick({ size: 33 * 1024 * 1024 })
    expect(q('import-reasons')).toBeNull()
    expect(calls.at(-1).call).toBe('POST /account/import')
  })

  it('stays with the limit it has when it cannot ask again', async () => {
    answers['GET /account/import'] = [[200, { import: null }], [500, {}]]
    const { text, pick } = await mount()
    await pick({ size: 33 * 1024 * 1024 })
    expect(text('import-reasons')).toContain(IMPORT_TOO_LARGE)
  })

  it('has the server refuse a file while it has not said its limit', async () => {
    answers['GET /account/import'] = [[403, { error: { message: 'no', code: 403 } }]]
    answers['POST /account/import'] = [[413, { error: { message: 'It takes up to 64 MB', code: 413 } }]]
    const { text, pick } = await mount()
    expect(text('import-rules')).not.toContain('Imports take')
    await pick({ size: 65 * 1024 * 1024 })
    expect(text('import-reasons')).toContain('It takes up to 64 MB')
  })

  it('goes by the most this server takes', async () => {
    answers['GET /account/import'] = [[200, { import: null, maxBytes: 64 * 1024 * 1024 }]]
    answers['POST /account/import'] = [[422, { error: { message: 'It unpacks to too much', code: 422 } }]]
    const { pick } = await mount()
    expect(document.querySelector('[data-test="import-rules"]').textContent).toContain('up to 64 MB')
    await pick({ size: 33 * 1024 * 1024 })
    // It says what to do, so it stays.
    expect(document.querySelector('[data-test="import-reasons"]').textContent).toContain('It unpacks to too much')
    expect(toasts()).toHaveLength(0)
  })

  it('keeps the plan away when the approval is refused', async () => {
    answers['POST /account/import'] = [[200, { import: { status: 'checked', counts: none, reasons: [], notes: [] } }]]
    answers['POST /account/import?confirm=true&approval='] = [[422, { error: { message: 'x', reasons: ['too late'] } }]]
    const { q, text, pick, click } = await mount()
    await pick(file())
    await click('import-confirm')
    expect(q('import-plan')).toBeNull()
    expect(text('import-reasons')).toContain('too late')
  })

  it('says why the last one brought nothing in, for a week', async () => {
    const failed = (reasons, finishedAt = '2026-12-28T11:00:00Z') => [[200, { import: { status: 'failed', finishedAt, counts: null, reasons } }]]
    answers['GET /account/import'] = failed(['the account is closed'])
    let page = await mount()
    expect(page.text('import-reasons')).toMatch(/^Your import of Dec 28.* brought nothing in\.the account is closed$/)
    app.unmount()
    answers['GET /account/import'] = failed([])
    page = await mount()
    expect(page.text('import-reasons')).toContain('It failed on our side')
    app.unmount()
    answers['GET /account/import'] = failed([], '2026-12-01T11:00:00Z')
    page = await mount()
    expect(page.q('import-reasons')).toBeNull()
  })

  it('is not there on a server without it, and is for one who may not read the last', async () => {
    answers['GET /account/import'] = [[404, 'Not Found']]
    expect((await mount()).q('import')).toBeNull()
    app.unmount()
    answers['GET /account/import'] = [[403, { error: { message: 'no' } }]]
    expect((await mount()).q('import')).not.toBeNull()
  })

  it('stops asking once the page is left', async () => {
    answers['GET /account/import'] = [[200, { import: { status: 'running', counts: null, reasons: [] } }]]
    await mount()
    app.unmount()
    app = null
    const asked = calls.length
    await settle(60_000)
    expect(calls.length).toBe(asked)
  })
})

describe('the import API', () => {
  it('has words of its own for an answer that has none', async () => {
    answers['POST /account/import'] = [[413, '<html>'], [500, '<html>']]
    await expect(importAccountData(file())).rejects.toMatchObject({ message: IMPORT_TOO_LARGE, status: 413, reasons: [] })
    await expect(importAccountData(file())).rejects.toMatchObject({ message: 'Failed to import your data', status: 500 })
    answers['GET /account/import'] = [[500, '']]
    await expect(getAccountImport()).rejects.toMatchObject({ message: 'Failed to read your import', status: 500 })
  })
})

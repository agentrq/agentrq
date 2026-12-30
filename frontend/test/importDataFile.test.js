// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The parts that export and import an account's data, given an add-on's own
 * kind of file and the thing it is of.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, reactive } from 'vue'
import { createPinia } from 'pinia'

import ExportData from '../src/components/ExportData.vue'
import { forgetUser } from '../src/api'
import ImportData from '../src/components/ImportData.vue'
import { useToasts } from '../src/composables/useToasts'
import { ACTION_ROW, ACTION_ROW_BUTTON } from '../src/utils/formStyles'

const counts = {
  workspaces: 0, tasks: 0, messages: 0, memories: 0, presets: 0, panoDocs: 0, settings: 0, events: 0, triggers: 0, workflows: 0, skills: 0,
  activeTriggers: [], activeSteps: [], schedules: [], unchanged: 0, skipped: [], addOns: [{ label: 'Projects', count: 2 }],
  shown: [{ label: 'People', items: ['Ada', 'Grace\u202e'] }],
  agentTexts: [{ kind: 'Mission', title: 'Core', text: '<b>Do it</b>' }, { kind: 'Mission', title: 'Long', text: null }, { kind: 'Notes', title: 'Core', text: 'Be kind' }],
}
const checked = { status: 'checked', counts, reasons: [], notes: ['One writer.'], addOnNotes: [{ text: 'Its skills are not in it.', link: '/skills', linkText: 'Skills' }, { text: 'Plain.' }], approval: 'a/b' }

let calls
let answers
let app
beforeEach(() => {
  vi.useFakeTimers({ now: new Date('2026-12-30T12:00:00Z'), toFake: ['setTimeout', 'clearTimeout', 'Date'] })
  calls = []
  forgetUser()
  answers = { 'GET /auth/user': [[200, { id: 'u1' }]], 'GET /data/team/import?of=t1': [[200, { import: null }]], 'GET /workspaces': [[200, { workspaces: [] }]] }
  vi.stubGlobal('fetch', vi.fn(async (url, init = {}) => {
    const call = `${init.method || 'GET'} ${String(url).replace('/api/v1', '')}`
    calls.push(call)
    const list = answers[call]
    if (!list) throw new Error(`unexpected ${call}`)
    const [status, body, headers] = list.length > 1 ? list.shift() : list[0]
    return new Response(typeof body === 'string' ? body : JSON.stringify(body), { status, headers })
  }))
})
afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
  useToasts().toasts.value = []
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  vi.useRealTimers()
})

const settle = async (ms = 0) => {
  await vi.advanceTimersByTimeAsync(ms)
  for (let i = 0; i < 10; i++) await new Promise((r) => setImmediate(r))
}
async function mount(component, props, slots) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(component, props, slots) })
  app.use(createPinia())
  app.component('RouterLink', { props: ['to'], render() { return h('a', { href: this.to }, this.$slots.default()) } })
  app.mount(el)
  await settle()
  const q = (t) => el.querySelector(`[data-test=${t}]`)
  return { el, q, all: (t) => [...el.querySelectorAll(`[data-test=${t}]`)] }
}
const open = async (details) => {
  details.open = true
  details.dispatchEvent(new Event('toggle'))
  await settle()
}
const words = (e) => e.textContent.replace(/\s+/g, ' ').trim()

describe('importing a file of an add-on\'s own', () => {
  it('may be imported again for what it leaves out', async () => {
    answers['POST /data/team/import?of=t1'] = [[200, { import: { ...checked, counts: { ...counts, unchanged: 3, skipped: ['skill x is left out'] } } }]]
    const { q } = await mount(ImportData, { kind: 'team', of: 't1' })
    Object.defineProperty(q('import-file'), 'files', { value: [new File(['gz'], 't.json.gz')] })
    q('import-file').dispatchEvent(new Event('change'))
    await settle()
    expect(q('import-one-account')).toBeNull()
    expect(words(q('import-unchanged'))).toBe('Left as they are: 3 records already in the team.')
    expect(words(q('import-skipped'))).toBe('Left out:skill x is left out')
  })

  it('checks it, shows everything it brings in, and imports it into the thing', async () => {
    answers['POST /data/team/import?of=t1'] = [[200, { import: checked }]]
    answers['POST /data/team/import?of=t1&confirm=true&approval=a%2Fb'] = [[202, { import: { id: 'j1', status: 'queued', counts: null, reasons: [] } }]]
    const ended = vi.fn()
    const { q, all } = await mount(ImportData, { kind: 'team', of: 't1', label: 'Import a team', onEnded: ended }, { default: () => 'Bring in a team.' })
    expect(words(q('import-rules'))).toBe('Bring in a team.')
    expect(words(q('import-data'))).toBe('Import a team')

    Object.defineProperty(q('import-file'), 'files', { value: [new File(['gz'], 't.json.gz')], configurable: true })
    q('import-file').dispatchEvent(new Event('change'))
    await settle()
    expect(words(q('import-counts'))).toBe('Projects: 2')
    expect(words(q('import-shown'))).toBe('People:AdaGrace[U+202E]')
    expect(words(q('import-note'))).toBe('One writer.')
    expect(words(q('import-add-on-notes'))).toBe('Its skills are not in it. SkillsPlain.')
    expect(q('import-add-on-notes').querySelectorAll('a')).toHaveLength(1)
    expect(q('import-add-on-notes').querySelector('a').getAttribute('href')).toBe('/skills')

    const [mission, notes] = all('import-texts')
    expect(words(mission)).toBe('Mission (2)')
    expect(words(notes)).toBe('Notes (1)')
    await open(mission)
    const [core, long] = mission.querySelectorAll('li details')
    answers['POST /data/team/import?of=t1&text=1&approval=a%2Fb'] = [[200, { text: 'All of it' }]]
    await open(core)
    await open(long)
    expect(core.querySelector('pre').textContent).toBe('<b>Do it</b>')
    expect(long.querySelector('pre').textContent).toBe('All of it')

    answers['GET /data/team/import?of=t1'] = [[200, { import: { id: 'j1', status: 'done', finishedAt: '2026-12-30T12:00:00Z', counts, reasons: [] } }]]
    q('import-confirm').click()
    await settle()
    expect(ended).not.toHaveBeenCalled()
    await settle(3000)
    expect(words(q('import-status'))).toContain('is done: Projects: 2.')
    expect(ended).toHaveBeenCalledWith(expect.objectContaining({ id: 'j1' }))
  })

  it('shows a hundred names at a time', async () => {
    answers['GET /data/team/import'] = [[200, { import: null }]]
    answers['POST /data/team/import'] = [[200, { import: { ...checked, counts: { ...counts, agentTexts: Array.from({ length: 150 }, (_, i) => ({ kind: 'Mission', title: `m${i}`, text: 'x' })) } } }]]
    const { q, el } = await mount(ImportData, { kind: 'team' })
    Object.defineProperty(q('import-file'), 'files', { value: [new File(['gz'], 't.json.gz')] })
    q('import-file').dispatchEvent(new Event('change'))
    await settle()
    await open(q('import-texts'))
    expect(el.querySelectorAll('[data-test=import-texts] li details')).toHaveLength(100)
    q('import-texts-more').click()
    await settle()
    expect(el.querySelectorAll('[data-test=import-texts] li details')).toHaveLength(150)
    expect(q('import-texts-more')).toBeNull()
  })
})

describe('going on to another thing on the same page', () => {
  const pick = async (q) => {
    Object.defineProperty(q('import-file'), 'files', { value: [new File(['gz'], 't.json.gz')], configurable: true })
    q('import-file').dispatchEvent(new Event('change'))
  }

  it('drops the plan of the one before, and what is still answered about it', async () => {
    answers['GET /data/team/import?of=t2'] = [[200, { import: null }]]
    answers['POST /data/team/import?of=t1'] = [[200, { import: checked }]]
    const props = reactive({ kind: 'team', of: 't1' })
    const { q } = await mount(ImportData, props)
    await pick(q)
    await settle()
    expect(q('import-plan')).not.toBeNull()
    props.of = 't2'
    await settle()
    expect(q('import-plan')).toBeNull()
    expect(calls.at(-1)).toBe('GET /data/team/import?of=t2')

    // A check, a read and a refusal under way as it goes on.
    props.of = 't1'
    await settle()
    await pick(q)
    props.of = 't2'
    await settle()
    expect(q('import-plan')).toBeNull()
    props.of = 't1'
    await settle()
    answers['POST /data/team/import?of=t1'] = [[422, { error: { message: 'no', reasons: ['bad'] } }]]
    await pick(q)
    props.of = 't2'
    await settle()
    expect(q('import-reasons')).toBeNull()
    answers['GET /data/team/import?of=t1'] = [[200, { import: { id: 'j', status: 'failed', finishedAt: '2026-12-30T12:00:00Z', counts: null, reasons: ['old'] } }]]
    props.of = 't1'
    await Promise.resolve()
    props.of = 't2'
    await settle()
    expect(q('import-reasons')).toBeNull()
    answers['GET /data/team/import?of=t1'] = [[404, { error: { message: 'gone' } }]]
    props.of = 't1'
    await Promise.resolve()
    props.of = 't2'
    await settle()
    expect(q('import-data')).not.toBeNull()
  })

  it('sends nothing to the next one that was picked for the one before', async () => {
    answers['GET /data/team/import?of=t2'] = [[200, { import: null }]]
    answers['POST /data/team/import?of=t1'] = [[200, { import: checked }]]
    const props = reactive({ kind: 'team', of: 't1' })
    const { q } = await mount(ImportData, props)
    await pick(q)
    await settle()
    await pick(q)
    props.of = 't2'
    q('import-data')?.click()
    await settle()
    expect(calls.filter((c) => c.startsWith('POST') && c.includes('t2'))).toEqual([])
  })

  it('drops the notes of the export before', async () => {
    vi.stubGlobal('URL', Object.assign(URL, { createObjectURL: () => 'blob:team', revokeObjectURL: () => {} }))
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    answers['GET /data/team/export?of=t1'] = [[200, 'gz', { 'X-Agentrq-Export-Notes': '[{"text":"Two skills are missing."}]' }]]
    const props = reactive({ kind: 'team', of: 't1' })
    const { q } = await mount(ExportData, props)
    q('export-data').click()
    await settle()
    expect(q('export-notes')).not.toBeNull()
    props.of = 't2'
    await settle()
    expect(q('export-notes')).toBeNull()
    props.of = 't1'
    await settle()
    q('export-data').click()
    props.of = 't2'
    await settle()
    expect(q('export-notes')).toBeNull()
  })
})

describe('exporting a file of an add-on\'s own', () => {
  it('downloads it, and says what the server says of it', async () => {
    vi.stubGlobal('URL', Object.assign(URL, { createObjectURL: () => 'blob:team', revokeObjectURL: () => {} }))
    const saved = []
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function click() { saved.push(this.download) })
    answers['GET /data/team/export?of=t1'] = [[200, 'gz', { 'X-Agentrq-Export-Notes': '[{"text":"Two skills are missing.","link":"/skills","linkText":"Skills"}]' }], [200, 'gz']]
    const { q } = await mount(ExportData, { kind: 'team', of: 't1', label: 'Export this team' })
    expect(words(q('export-data'))).toBe('Export this team')
    q('export-data').click()
    await settle()
    expect(saved).toEqual(['agentrq-team.json.gz'])
    expect(words(q('export-notes'))).toBe('Two skills are missing. Skills')
    q('export-data').click()
    await settle()
    expect(q('export-notes')).toBeNull()
  })

  it('is no button where the admin switched this kind off', async () => {
    answers['GET /auth/user'] = [[200, { id: 'u1', exportsOff: ['team'] }]]
    const props = reactive({ kind: 'team', of: 't1' })
    const { q } = await mount(ExportData, props)
    expect(q('export-data')).toBeNull()
    expect(words(q('export-off'))).toBe('The admin of this server has switched this export off. Ask them if you need your data.')
    props.kind = 'project'
    await settle()
    expect(q('export-off')).toBeNull()
    expect(q('export-data')).not.toBeNull()
  })
})

describe('where the buttons are', () => {
  const buttons = (e) => [...e.querySelectorAll('button')].map((b) => b.dataset.test)
  const classes = (e) => [...e.classList]

  it('puts the export button on one row with what is said of it, at the right', async () => {
    const { q } = await mount(ExportData, { kind: 'team', of: 't1' }, { default: () => h('p', 'All of it.') })
    expect(classes(q('export-row'))).toEqual(expect.arrayContaining(ACTION_ROW.split(' ')))
    expect(words(q('export-row'))).toBe('All of it. Export my data')
    expect(classes(q('export-row').lastElementChild)).toEqual(expect.arrayContaining(ACTION_ROW_BUTTON.split(' ')))
  })

  it('keeps the export button at the right with nothing said beside it', async () => {
    const { q } = await mount(ExportData, { kind: 'team', of: 't1' })
    expect(q('export-row').children).toHaveLength(1)
    expect(classes(q('export-data'))).toContain('sm:ml-auto')
  })

  it('still says what the file is where the export is switched off', async () => {
    answers['GET /auth/user'] = [[200, { id: 'u1', exportsOff: ['team'] }]]
    const { q } = await mount(ExportData, { kind: 'team', of: 't1' }, { default: () => h('p', 'All of it.') })
    expect(words(q('export-row'))).toBe('All of it.')
    expect(q('export-off')).not.toBeNull()
  })

  it('puts the import button on one row with its rules, and Cancel before Import at the right', async () => {
    answers['POST /data/team/import?of=t1'] = [[200, { import: checked }]]
    const { q } = await mount(ImportData, { kind: 'team', of: 't1' })
    expect(classes(q('import-row'))).toEqual(expect.arrayContaining(ACTION_ROW.split(' ')))
    expect(q('import-row').lastElementChild).toBe(q('import-data'))
    expect(classes(q('import-data'))).toEqual(expect.arrayContaining(ACTION_ROW_BUTTON.split(' ')))

    Object.defineProperty(q('import-file'), 'files', { value: [new File(['gz'], 't.json.gz')] })
    q('import-file').dispatchEvent(new Event('change'))
    await settle()
    expect(q('import-data')).toBeNull()
    expect(buttons(q('import-actions'))).toEqual(['import-cancel', 'import-confirm'])
    expect(classes(q('import-actions'))).toContain('justify-end')
  })
})

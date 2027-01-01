// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The lists and callback addresses an add-on describes in its own adminConfig,
 * drawn on the operator's config page from that description alone.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'

vi.mock('vue-router', () => ({
  useRouter: () => ({ replace: vi.fn(), push: vi.fn() }),
  useRoute: () => ({ path: '/admin/config', query: {} }),
}))
// Declared by the mock, which runs before the page is imported.
const { mirrors } = vi.hoisted(() => ({
  mirrors: {
    name: 'mirrors',
    adminConfig: {
      titles: { mirrors: 'Mirroring' },
      order: { mirrors: ['zone', 'hub'], 'mirrors.nested.auth': ['user', 'apiKey'] },
      lists: {
        'mirrors.sources': {
          noun: 'source',
          label: 'Mirrored sources',
          title: 'label',
          secrets: ['password'],
          fields: { id: '', label: '', host: '', password: '', paths: ['main'], iconUrl: '' },
        },
        'mirrors.nested': { noun: 'gate', fields: { id: '', name: '', auth: { apiKey: '' } } },
        'mirrors.nested.headers': { noun: 'header', fields: { id: '', token: '' } },
      },
      callbacks: {
        'mirrors.sources': [
          { path: '/api/v1/mirrors/{id}/done', hint: 'Register this at the source.', signIn: true },
          { path: '/mirrors/{id}/events', hint: 'Where the source posts.', label: 'Events URL' },
        ],
        'mirrors.hub': [{ path: '/mirrors/hub', hint: 'Register this at the hub.' }],
        'mirrors.feeds': [{ path: '/feeds/{shard}?token={token}&k={password}', hint: 'h' }],
      },
      help: { 'mirrors.sources': 'The places mirrored.', 'mirrors.sources.host': 'Its host name.' },
    },
  },
}))
vi.mock('../addons/index.js', () => ({ default: [mirrors] }))

import AdminConfigView from '../src/views/AdminConfigView.vue'

const CONFIGS = '/admin/v1/configurations'
const MASK = '••••••••'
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

async function mount(View) {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render: () => h(View) })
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
async function click(button) {
  button.click()
  await nextTick()
}

const source = (id, more = {}) => ({ id, label: id.toUpperCase(), host: `${id}.example`, password: MASK, paths: ['main'], iconUrl: '', ...more })

/** The page with the mirrors block holding value, and what saving it sends. */
async function open(value, View = AdminConfigView) {
  const block = { key: 'mirrors', value, addon: { name: 'mirrors' } }
  const seen = serve({
    [`GET ${CONFIGS}`]: [[{
      configurations: [
        { key: 'app', value: { baseUrl: '' }, appUrl: 'https://app.example', signInUrls: ['https://app.example', 'https://us.app.example'] },
        block,
      ],
    }, 200]],
    [`PUT ${CONFIGS}/mirrors`]: [[block, 200]],
  })
  const el = await mount(View)
  await click(q(el, 'config-tab-mirrors'))
  return {
    el,
    // What the server answers a save with.
    answer: (value) => { block.value = value },
    async save() {
      q(el, 'config-save').click()
      await settle()
      return JSON.parse(seen.find((s) => s.init.method === 'PUT').init.body).value
    },
  }
}

const field = (el, path) => q(el, `config-mirrors.${path}`)

/** The page with the mirrors block holding sources, after a save refused for message. */
async function refusedFor(sources, message) {
  const block = { key: 'mirrors', value: { sources }, addon: { name: 'mirrors' } }
  serve({
    [`GET ${CONFIGS}`]: [[{ configurations: [block] }, 200]],
    [`PUT ${CONFIGS}/mirrors`]: [[{ error: { message, code: 422 } }, 422]],
  })
  const el = await mount(AdminConfigView)
  await click(q(el, 'config-tab-mirrors'))
  // Something to save, not the field refused.
  await type(field(el, 'sources.0.label'), 'changed')
  q(el, 'config-save').click()
  await settle()
  await nextTick()
  return el
}
const marked = (el) => [...el.querySelectorAll('[aria-invalid="true"]')].map((i) => i.dataset.test)
const addresses = (el) => qa(el, 'config-callback-url').map((u) => [u.querySelector('p').textContent, u.querySelector('code').textContent, u.querySelector('button').disabled])

describe('a list an add-on describes', () => {
  it("shows a stored entry's fields in the order described, one it does not name last", async () => {
    // As the server sends them: by name.
    const { el } = await open({ sources: [{ extra: 'x', host: 'h', iconUrl: '', id: 'one', label: 'One', password: MASK, paths: [] }] })
    const ids = [...q(el, 'config-list-item').querySelectorAll('input[id]')].map((i) => i.id.split('.').at(-1))
    expect(ids).toEqual(['id', 'label', 'host', 'password', 'paths', 'iconUrl', 'extra'])
  })

  it('goes to the first field of an entry just added, and says a long name in full', async () => {
    const { el } = await open({ sources: [source('one')] })
    expect(q(el, 'config-list-item').querySelector('[data-test="settings-entry-name"]').title).toBe('ONE')
    await click(q(el, 'config-list-add'))
    await nextTick()
    expect(document.activeElement).toBe(field(el, 'sources.1.id'))
  })

  it('stands in a block the add-on names, its settings in the order the add-on gives, those with a heading last', async () => {
    const { el } = await open({ sources: [], enabled: true, area: 'a', hub: { key: 'h' }, zone: 'z' })
    const all = [...q(el, 'config-panel').querySelectorAll('legend, label')].map((e) => e.textContent.trim())
    expect(all).toEqual(['Enabled', 'Zone', 'Area', 'Hub', 'Key', 'Mirrored sources'])
    expect(q(el, 'config-tab-mirrors').textContent.trim()).toBe('Mirroring')
    expect(q(el, 'config-panel').querySelector('h2').textContent).toBe('Mirroring')
  })

  const lines = (el) => qa(el, 'settings-entry-toggle').map((b) => [b.textContent.trim(), b.getAttribute('aria-expanded')])
  const shut = (el) => qa(el, 'config-list-item').map((e) => document.getElementById(e.querySelector('button').getAttribute('aria-controls')).style.display === 'none')

  it('is one line an entry, opened in place, each on its own', async () => {
    const { el } = await open({ sources: [source('one'), source('two', { label: 'two' })] })
    // The id at the end of the line, unless that is its name.
    expect(lines(el)).toEqual([['ONEone', 'false'], ['two', 'false']])
    expect(shut(el)).toEqual([true, true])
    await click(qa(el, 'settings-entry-toggle')[1])
    await click(qa(el, 'settings-entry-toggle')[0])
    expect(shut(el)).toEqual([false, false])
    await click(qa(el, 'settings-entry-toggle')[1])
    expect(shut(el)).toEqual([false, true])
  })

  it('is told by its id without a name, and closed though it has neither', async () => {
    const { el } = await open({ nested: [{ id: 'g', name: '' }, { name: 'No id' }, { name: '' }] })
    expect(lines(el)).toEqual([['g', 'false'], ['No id', 'false'], ['New gate', 'false']])
    expect(qa(el, 'config-list-remove').map((b) => b.getAttribute('aria-label'))).toEqual(['Remove gate g', 'Remove gate No id', 'Remove gate'])
  })

  it('opens a new entry, which stays open once it is saved', async () => {
    const { el, save, answer } = await open({ sources: [source('one')] })
    await click(q(el, 'config-list-add'))
    expect(lines(el)).toEqual([['ONEone', 'false'], ['New source', 'true']])
    await type(field(el, 'sources.1.id'), 'two')
    await type(field(el, 'sources.1.label'), 'Two')
    answer({ sources: [source('one'), source('two')] })
    await save()
    expect(q(el, 'config-save').disabled).toBe(true)
    expect(lines(el).map(([, o]) => o)).toEqual(['false', 'true'])
  })

  it('opens the entry a save was refused for, and no other', async () => {
    const same = ['one', 'two'].map((id) => source(id, { host: '' }))
    const el = await refusedFor(same, 'mirrors.sources[1].host: "" is not valid: it must be set')
    expect(shut(el)).toEqual([true, false])
    expect(document.activeElement).toBe(field(el, 'sources.1.host'))
  })

  it('opens it on the way back when another tab was open as the refusal came', async () => {
    const blocks = [
      { key: 'mirrors', value: { sources: [source('one'), source('two')] }, addon: { name: 'mirrors' } },
      { key: 'smtp', value: { host: 'h' } },
    ]
    serve({
      [`GET ${CONFIGS}`]: [[{ configurations: blocks }, 200]],
      [`PUT ${CONFIGS}/mirrors`]: [[{ error: { message: 'mirrors.sources[1].host: it must be set', code: 422 } }, 422]],
    })
    const el = await mount(AdminConfigView)
    await click(q(el, 'config-tab-mirrors'))
    await type(field(el, 'sources.0.label'), 'changed')
    const answered = fetch
    let answer
    // Only the save waits: the SMTP tab reads how email stands.
    vi.stubGlobal('fetch', vi.fn((...call) => call[1]?.method !== 'PUT' ? answered(...call) : new Promise((done) => { answer = () => done(answered(...call)) })))
    await click(q(el, 'config-save'))
    await click(q(el, 'config-tab-smtp'))
    answer()
    await settle()
    expect(q(el, 'config-error').textContent).toContain('TWO, Host: it must be set.')
    await click(q(el, 'config-tab-mirrors'))
    expect(shut(el)).toEqual([true, false])
    expect(marked(el)).toEqual(['config-mirrors.sources.1.host'])
  })

  it.each([
    ['', { sources: [source('one'), source('two')] }, 'sources.1.iconUrl'],
    [', in a group of it too', { nested: [{ id: 'f', name: 'F' }, { id: 'g', name: 'G', auth: { iconUrl: '' } }] }, 'nested.1.auth.iconUrl'],
  ])('opens an entry closed while its icon was uploading when that fails%s', async (_, value, path) => {
    const { el } = await open(value)
    let refuse
    vi.stubGlobal('fetch', vi.fn(() => new Promise((_, no) => { refuse = no })))
    const input = q(el, `config-upload-mirrors.${path}`).querySelector('input')
    Object.defineProperty(input, 'files', { value: [new File(['x'], 'a.png', { type: 'image/png' })] })
    input.dispatchEvent(new Event('change'))
    await nextTick()
    expect(shut(el)).toEqual([true, true])
    refuse(new Error('the icon must be a PNG'))
    await settle()
    expect(shut(el)).toEqual([true, false])
    expect(q(el, 'config-upload-error').textContent).toBe('the icon must be a PNG')
  })

  it('keeps the mark of a refused save on its own entry, however the list changes', async () => {
    const same = ['one', 'two', 'three'].map((id) => source(id, { host: '' }))
    const el = await refusedFor(same, 'mirrors.sources[1].host: "" is not valid: it must be set')
    expect(q(el, 'wrong-fields').textContent.trim()).toBe('Check: TWO, Host')
    // The link opens the entry it is in.
    await click(qa(el, 'settings-entry-toggle')[1])
    expect(shut(el)).toEqual([true, true, true])
    await click(q(el, 'wrong-fields').querySelector('a'))
    await nextTick()
    expect(shut(el)).toEqual([true, false, true])
    expect(document.activeElement).toBe(field(el, 'sources.1.host'))
    expect(marked(el)).toEqual(['config-mirrors.sources.1.host'])

    // An entry before it goes: the mark moves up with its own.
    await click(qa(el, 'config-list-remove')[0])
    expect(marked(el)).toEqual(['config-mirrors.sources.0.host'])
    expect(q(el, 'wrong-fields').querySelector('a').getAttribute('href')).toBe('#config-input-mirrors.sources.0.host')
    expect(field(el, 'sources.0.host').closest('[data-test="config-list-item"]').querySelector('[data-test="settings-entry-name"]').textContent).toBe('TWO')

    // Its own entry goes: the next one, with the same value, is not marked.
    await click(qa(el, 'config-list-remove')[0])
    expect(marked(el)).toEqual([])
    expect(q(el, 'field-error')).toBeNull()
    expect(q(el, 'wrong-fields')).toBeNull()
  })

  it('says at the top why a save was refused for the whole list', async () => {
    const el = await refusedFor([source('one')], 'mirrors.sources: two of them are the same')
    expect(q(el, 'config-error').textContent.trim()).toMatch(/^Mirroring, .*: two of them are the same\.$/)
    expect(q(el, 'wrong-fields')).toBeNull()
  })

  it('says a wrong number in an entry by the entry it is in', async () => {
    const { el } = await open({ sources: [source('one', { size: 3 }), 'plain'] })
    await type(field(el, 'sources.0.size'), 'x')
    await click(q(el, 'config-save'))
    expect(q(el, 'wrong-fields').textContent.trim()).toBe('Check: ONE, Size')
  })

  it('finds a list and the settings in its entries, and opens the entry', async () => {
    const { el } = await open({ sources: [source('one', { host: 'x' }), { id: '', host: '' }, 'plain'], nested: [] })
    const find = async (text) => {
      await type(q(el, 'list-search'), text)
      return qa(el, 'config-result').map((r) => [...r.children].map((c) => c.textContent))
    }
    expect((await find('mirrors.sources host')).map((r) => [r[0], r[1]])).toEqual([['Host', 'Mirroring, ONE'], ['Host', 'Mirroring, New source']])
    expect(shut(el)[0]).toBe(true)
    await click(qa(el, 'config-result')[0])
    await nextTick()
    expect(shut(el)[0]).toBe(false)
    expect(document.activeElement).toBe(field(el, 'sources.0.host'))

    // A list with no name of its own has its key's.
    expect((await find('mirrors.nested')).map((r) => r[0])).toEqual(['Nested'])

    // The list itself is gone to by its heading.
    const list = q(el, 'config-list')
    list.scrollIntoView = vi.fn()
    const all = await find('mirrors.sources')
    await click(qa(el, 'config-result')[all.findIndex((r) => r[2] === 'mirrors.sources')])
    await nextTick()
    expect(document.activeElement).toBe(list)
    expect(list.scrollIntoView).toHaveBeenCalledWith({ block: 'start' })
  })

  it.each([
    ['marks the entry that was refused, though its list changed while the save ran', 0, ['config-mirrors.sources.0.host']],
    ['only says it once the entry is gone', 1, []],
  ])('%s', async (_, gone, marks) => {
    const block = { key: 'mirrors', value: { sources: ['one', 'two', 'three'].map((id) => source(id, { host: '' })) }, addon: { name: 'mirrors' } }
    serve({
      [`GET ${CONFIGS}`]: [[{ configurations: [block] }, 200]],
      [`PUT ${CONFIGS}/mirrors`]: [[{ error: { message: 'mirrors.sources[1].host: it must be set', code: 422 } }, 422]],
    })
    const el = await mount(AdminConfigView)
    await click(q(el, 'config-tab-mirrors'))
    await type(field(el, 'sources.2.label'), 'changed')
    const answered = fetch
    let answer
    vi.stubGlobal('fetch', vi.fn((...call) => new Promise((done) => { answer = () => done(answered(...call)) })))
    await click(q(el, 'config-save'))
    await click(qa(el, 'config-list-remove')[gone])
    answer()
    await settle()
    await nextTick()
    // Said at the field while there is one, and at the top otherwise.
    expect(q(el, marks.length ? 'wrong-fields' : 'config-error').textContent.trim()).toBe(marks.length ? 'Check: TWO, Host' : 'Mirroring, TWO, Host: it must be set.')
    expect(marked(el)).toEqual(marks)
    if (marks.length) expect(document.activeElement).toBe(field(el, 'sources.0.host'))
  })

  it('orders a group inside a list entry as the add-on says, by a path with no positions', async () => {
    const { el } = await open({ nested: [{ id: 'g', name: 'G', auth: { apiKey: '', extra: '', user: '' } }] })
    const ids = [...q(el, 'config-group').querySelectorAll('input[id]')].map((i) => i.id.split('.').at(-1))
    expect(ids).toEqual(['user', 'apiKey', 'extra'])
  })

  // jsdom lays nothing out: the hidden input of an upload is absolute, and is
  // held by the panel that scrolls, not by the page.
  it("keeps an upload's hidden input inside the panel that scrolls", async () => {
    const { el } = await open({ sources: [source('one')] })
    const panel = q(el, 'config-panel')
    expect(panel.querySelector('input[type="file"].sr-only')).not.toBeNull()
    expect([...panel.classList]).toEqual(expect.arrayContaining(['relative', 'overflow-y-auto']))
  })

  it('is edited block by block, each named by its title field and its secret hidden', async () => {
    const { el, save } = await open({ sources: [source('one')] })
    const list = q(el, 'config-list')
    expect(list.querySelector('legend').textContent).toContain('Mirrored sources')
    expect(q(list, 'setting-help').textContent).toBe('The places mirrored.')
    expect(q(el, 'config-list-item').querySelector('[data-test="settings-entry-name"]').textContent).toBe('ONE')
    expect(q(el, 'config-list-remove').getAttribute('aria-label')).toBe('Remove source ONE')
    expect(field(el, 'sources.0.password').type).toBe('password')
    expect(field(el, 'sources.0.password').placeholder).toContain('Set.')
    expect(field(el, 'sources.0.password').value).toBe('')
    expect(field(el, 'sources.0.password').type).toBe('password')
    expect(q(el, 'config-upload-mirrors.sources.0.iconUrl')).not.toBeNull()
    expect(q(el, 'config-list-item').textContent).toContain('Its host name.')

    await click(q(el, 'config-list-add'))
    expect(qa(el, 'config-list-item')[1].querySelector('[data-test="settings-entry-name"]').textContent).toBe('New source')
    expect(qa(el, 'config-list-remove')[1].getAttribute('aria-label')).toBe('Remove source')
    // A new one has every field, in the order described.
    const ids = [...qa(el, 'config-list-item')[1].querySelectorAll('input[id]')].map((i) => i.id.split('.').at(-1))
    expect(ids).toEqual(['id', 'label', 'host', 'password', 'paths', 'iconUrl'])
    await type(field(el, 'sources.1.paths'), 'main, next')
    await click(q(el, 'config-list-add'))
    // Each of them is a copy: none shares a list with another or the description.
    expect(field(el, 'sources.2.paths').value).toBe('main')
    expect(mirrors.adminConfig.lists['mirrors.sources'].fields.paths).toEqual(['main'])
    await click(qa(el, 'config-list-remove')[2])

    expect((await save()).sources).toEqual([source('one'), { id: '', label: '', host: '', password: '', paths: ['main', 'next'], iconUrl: '' }])
  })

  it('still opens a list holding what is no block, saved by hand', async () => {
    const warned = vi.spyOn(console, 'warn')
    await open({ sources: [source('one'), 'plain'] })
    expect(warned.mock.calls.map(([m]) => m).filter((m) => m.includes('Duplicate keys'))).toEqual([])
    warned.mockRestore()
    apps.splice(0).forEach((app) => app.unmount())
    document.body.innerHTML = ''
    const { el } = await open({ sources: ['plain', source('one')] })
    expect(qa(el, 'config-list-item')).toHaveLength(2)
    await click(qa(el, 'config-list-remove')[0])
    expect(q(el, 'config-list-item').querySelector('[data-test="settings-entry-name"]').textContent).toBe('ONE')
  })

  it('shows each entry\'s callback addresses, filled from its fields', async () => {
    const { el } = await open({ sources: [source('one')] })
    const hint = 'Add this one too: this region also signs people in at this address, where desktop apps and browser extensions start.'
    expect(addresses(el)).toEqual([
      ['Callback URL', 'https://app.example/api/v1/mirrors/one/done', false],
      ['Callback URL at us.app.example', 'https://us.app.example/api/v1/mirrors/one/done', false],
      ['Events URL', 'https://app.example/mirrors/one/events', false],
    ])
    expect(el.textContent).toContain('Register this at the source.')
    expect(el.textContent).toContain(hint)
    // Until the entry has what the path names, it can't be copied.
    await type(field(el, 'sources.0.id'), '')
    expect(addresses(el).map(([, url, disabled]) => [url.split('.example')[1], disabled])).toEqual([
      ['/api/v1/mirrors/<id>/done', true], ['/api/v1/mirrors/<id>/done', true], ['/mirrors/<id>/events', true],
    ])
  })

  it('fills a number in, zero too, and never a secret, set or typed', async () => {
    const { el } = await open({ feeds: { shard: 0, token: MASK, password: '' } })
    await type(field(el, 'feeds.password'), 'typed')
    expect(addresses(el).map(([, url, disabled]) => [url, disabled]))
      .toEqual([['https://app.example/feeds/0?token=<token>&k=<password>', true]])
  })

  it('never fills in a secret written as a number', async () => {
    const { el } = await open({ feeds: { shard: 1, token: 7, password: 8 } })
    expect(addresses(el).map(([, url]) => url)).toEqual(['https://app.example/feeds/1?token=<token>&k=<password>'])
  })

  it('shows a group\'s callback address', async () => {
    const { el } = await open({ hub: { clientId: 'c', clientSecret: MASK } })
    expect(addresses(el)).toEqual([['Callback URL', 'https://app.example/mirrors/hub', false]])
  })
})

describe('a sign-in address an add-on\'s list shows', () => {
  it('is at the web app\'s own where the server names none', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [{ key: 'mirrors', value: { sources: [source('one')] }, addon: { name: 'mirrors' } }] }, 200]] })
    const el = await mount(AdminConfigView)
    await click(q(el, 'config-tab-mirrors'))
    expect(addresses(el).map(([label, url]) => [label, url])).toContainEqual(['Callback URL', `${window.location.origin}/api/v1/mirrors/one/done`])
  })

  it('follows a save that changes where sign-ins finish', async () => {
    const block = { key: 'mirrors', value: { sources: [source('one')] }, addon: { name: 'mirrors' } }
    serve({
      [`GET ${CONFIGS}`]: [[{ configurations: [{ ...block, appUrl: 'https://app.example', signInUrls: ['https://app.example'] }] }, 200]],
      [`PUT ${CONFIGS}/mirrors`]: [[{ ...block, appUrl: 'https://app.example', signInUrls: ['https://app.example', 'https://other.example'] }, 200]],
    })
    const el = await mount(AdminConfigView)
    await click(q(el, 'config-tab-mirrors'))
    expect(addresses(el)).toHaveLength(2)
    await type(field(el, 'sources.0.label'), 'Uno')
    q(el, 'config-save').click()
    await settle()
    await nextTick()
    expect(addresses(el).map(([, url]) => url)).toContain('https://other.example/api/v1/mirrors/one/done')
  })
})

describe('an icon in an add-on\'s list', () => {
  it('is uploaded into the entry, or says why not', async () => {
    const { el } = await open({ sources: [source('one')] })
    const replies = [
      [{ url: 'https://cdn.example/login-icons/abc' }, 201],
      [{ error: { message: 'the icon must be a PNG', code: 422 } }, 422],
      [{ error: 'admin session required' }, 401],
    ]
    serve({ 'POST /admin/v1/login-icons': replies })
    expect(q(el, 'config-icon-preview')).toBeNull()
    const input = q(el, 'config-upload-mirrors.sources.0.iconUrl').querySelector('input[type=file]')
    const pick = async (files) => {
      Object.defineProperty(input, 'files', { value: files, configurable: true })
      input.dispatchEvent(new Event('change'))
      await settle()
      await nextTick()
    }

    await pick([])
    expect(field(el, 'sources.0.iconUrl').value).toBe('')

    await pick([new File(['png'], 'i.png', { type: 'image/png' })])
    expect(field(el, 'sources.0.iconUrl').value).toBe('https://cdn.example/login-icons/abc')
    expect(q(el, 'config-icon-preview').getAttribute('src')).toBe('https://cdn.example/login-icons/abc')
    expect(q(el, 'config-upload-error')).toBeNull()

    await pick([new File(['x'], 'i.svg', { type: 'image/svg+xml' })])
    expect(q(el, 'config-upload-error').textContent).toBe('the icon must be a PNG')

    await pick([new File(['x'], 'i.png', { type: 'image/png' })])
    expect(q(el, 'config-upload-error').textContent).toBe('The admin session has ended. Sign in again to upload.')
    expect(field(el, 'sources.0.iconUrl').value).toBe('https://cdn.example/login-icons/abc')
  })
})

describe('the secret of an entry in an add-on\'s list', () => {
  const two = () => ({ sources: [source('one'), source('two')] })

  it('stays with the entry that has its id, whatever else changes', async () => {
    const { el, save } = await open(two())
    await type(field(el, 'sources.1.label'), 'Second')
    await click(qa(el, 'config-list-remove')[0])
    expect((await save()).sources).toEqual([source('two', { label: 'Second' })])
  })

  it('is not taken over by one renamed to a removed entry\'s id', async () => {
    const { el, save } = await open(two())
    await click(qa(el, 'config-list-remove')[0])
    await type(field(el, 'sources.0.id'), 'one')
    expect(field(el, 'sources.0.password').placeholder).toBe('')
    expect(q(el, 'config-remove-mirrors.sources.0.password')).toBeNull()
    expect((await save()).sources).toEqual([source('two', { id: 'one', password: '' })])
  })

  it('comes back once the id is its own again', async () => {
    const { el, save } = await open(two())
    await type(field(el, 'sources.0.id'), 'on')
    expect(field(el, 'sources.0.password').placeholder).toBe('')
    await type(field(el, 'sources.0.id'), 'one')
    expect(field(el, 'sources.0.password').placeholder).toContain('Set.')
    await type(field(el, 'sources.0.label'), 'x')
    expect((await save()).sources[0].password).toBe(MASK)
  })

  it('typed anew stays typed under another id, and emptied is none there', async () => {
    const { el, save } = await open(two())
    await type(field(el, 'sources.0.password'), 'fresh')
    await type(field(el, 'sources.0.id'), 'uno')
    expect(field(el, 'sources.0.password').value).toBe('fresh')
    await type(field(el, 'sources.1.id'), 'dos')
    await type(field(el, 'sources.1.password'), 'typed')
    await type(field(el, 'sources.1.password'), '')
    expect((await save()).sources.map((s) => s.password)).toEqual(['fresh', ''])
  })

  it('is never given to a new entry that takes its id', async () => {
    const { el, save } = await open({ sources: [source('one')] })
    await click(q(el, 'config-list-remove'))
    await click(q(el, 'config-list-add'))
    await type(field(el, 'sources.0.id'), 'one')
    await type(field(el, 'sources.0.password'), 'x')
    await type(field(el, 'sources.0.password'), '')
    expect((await save()).sources[0].password).toBe('')
  })

  it('in a list of the entry follows the entry\'s id too', async () => {
    const gate = (id) => ({ id, name: id, headers: [{ id: 'h', token: MASK }] })
    const { el, save } = await open({ nested: [gate('one'), gate('two')] })
    await click(el.querySelector('[aria-label="Remove gate one"]'))
    await type(field(el, 'nested.0.id'), 'one')
    expect(field(el, 'nested.0.headers.0.token').placeholder).toBe('')
    expect((await save()).nested).toEqual([{ id: 'one', name: 'two', headers: [{ id: 'h', token: '' }] }])
  })

  it('is sent empty by a renamed entry that has no such setting, which the server would fill', async () => {
    const bare = { id: 'bare', label: 'Bare' }
    const { el, save } = await open({ sources: [bare, source('one')] })
    await click(qa(el, 'config-list-remove')[1])
    await type(field(el, 'sources.0.id'), 'one')
    expect((await save()).sources).toEqual([{ id: 'one', label: 'Bare', password: '' }])
  })

  it('is sent empty in a group the renamed entry has not, which the server would fill', async () => {
    const gates = [{ id: 'bare', name: 'Bare' }, { id: 'one', name: 'One', auth: { apiKey: MASK, host: 'h' } }]
    const { el, save } = await open({ nested: gates })
    await click(qa(el, 'config-list-remove')[1])
    await type(field(el, 'nested.0.id'), 'one')
    expect((await save()).nested).toEqual([{ id: 'one', name: 'Bare', auth: { apiKey: '' } }])
  })

  it('keeps what a renamed entry\'s group holds beside an empty secret', async () => {
    const gates = [{ id: 'g', name: 'G', auth: { host: 'g.example' } }, { id: 'one', name: 'One', auth: { apiKey: MASK } }]
    const { el, save } = await open({ nested: gates })
    await click(qa(el, 'config-list-remove')[1])
    await type(field(el, 'nested.0.id'), 'one')
    expect((await save()).nested).toEqual([{ id: 'one', name: 'G', auth: { host: 'g.example', apiKey: '' } }])
  })

  it('is sent empty in the lists of a renamed entry, whose entries the server would fill', async () => {
    const gates = [
      { id: 'bare', name: 'Bare', headers: [{ id: 'h' }, 'text'] },
      { id: 'one', name: 'One', headers: [{ id: 'h', token: MASK }] },
      { id: 'two', name: 'Two', headers: [{ id: 'i', auth: { apiKey: MASK } }] },
    ]
    const { el, save } = await open({ nested: gates })
    await click(el.querySelector('[aria-label="Remove gate Two"]'))
    await click(el.querySelector('[aria-label="Remove gate One"]'))
    await type(field(el, 'nested.0.id'), 'one')
    expect((await save()).nested).toEqual([{ id: 'one', name: 'Bare', headers: [{ id: 'h', token: '', auth: { apiKey: '' } }, 'text'] }])
  })

  it('is not given as a list or a group an entry never had a secret in', async () => {
    const gates = [
      { id: 'bare', name: 'Bare', auth: 'none' },
      { id: 'one', name: 'One', auth: { apiKey: MASK }, headers: [{ id: 'h', token: MASK }], more: { list: [{ token: MASK }] }, plain: [{ id: 'p' }] },
      { id: 'two', name: 'Two', auth: { apiKey: MASK } },
    ]
    const { el, save } = await open({ nested: gates })
    await click(el.querySelector('[aria-label="Remove gate Two"]'))
    await click(el.querySelector('[aria-label="Remove gate One"]'))
    await type(field(el, 'nested.0.id'), 'one')
    expect((await save()).nested).toEqual([{ id: 'one', name: 'Bare', auth: 'none' }])
  })

  it('is not taken by an entry stored without an id that is given one', async () => {
    const { el, save } = await open({ sources: [source('', { label: 'bare' }), source('one')] })
    await click(qa(el, 'config-list-remove')[1])
    await type(field(el, 'sources.0.id'), 'one')
    expect((await save()).sources[0].password).toBe('')
  })

  it('emptied under another id is still there once the id is back', async () => {
    const { el, save } = await open(two())
    await type(field(el, 'sources.0.id'), 'uno')
    await type(field(el, 'sources.0.password'), 'x')
    await type(field(el, 'sources.0.password'), '')
    await type(field(el, 'sources.0.id'), 'one')
    await type(field(el, 'sources.0.label'), 'x')
    expect((await save()).sources[0].password).toBe(MASK)
  })

  it('is typed into the group of a new entry', async () => {
    const { el, save } = await open({ nested: [] })
    await click(q(el, 'config-list-add'))
    expect(field(el, 'nested.0.auth.apiKey').placeholder).toBe('')
    await type(field(el, 'nested.0.auth.apiKey'), 'k')
    expect((await save()).nested).toEqual([{ id: '', name: '', auth: { apiKey: 'k' } }])
  })

  it('in a group of the entry follows the id too', async () => {
    const gate = { id: 'g', name: 'G', auth: { apiKey: MASK } }
    const { el, save } = await open({ nested: [gate] })
    await type(field(el, 'nested.0.id'), 'h')
    expect((await save()).nested).toEqual([{ ...gate, id: 'h', auth: { apiKey: '' } }])
  })

  it('leaves focus on the entry now in its place, or on Add, when removed', async () => {
    const { el } = await open(two())
    await click(qa(el, 'config-list-remove')[0])
    expect(document.activeElement.textContent).toContain('TWO')
    expect(document.activeElement.getAttribute('aria-expanded')).toBe('false')
    await click(qa(el, 'config-list-remove')[0])
    expect(document.activeElement).toBe(q(el, 'config-list-add'))
  })

  it('stays hidden when the entry before it, shown, is removed', async () => {
    const { el } = await open(two())
    await type(field(el, 'sources.1.password'), 'typed')
    await type(field(el, 'sources.0.password'), 'shown')
    await click(q(el, 'config-reveal-mirrors.sources.0.password'))
    await click(qa(el, 'config-list-remove')[0])
    expect([field(el, 'sources.0.password').value, field(el, 'sources.0.password').type]).toEqual(['typed', 'password'])
  })

  it('keeps an icon uploading for an entry that is saved before it is up', async () => {
    let done
    const value = { sources: [source('one')] }
    const block = { key: 'mirrors', value, addon: { name: 'mirrors' } }
    const { el, save } = await open(value)
    const sent = fetch.getMockImplementation()
    fetch.mockImplementation((url, init) => (url.includes('icon') ? new Promise((r) => { done = r }) : sent(url, init)))
    const input = q(el, 'config-upload-mirrors.sources.0.iconUrl').querySelector('input')
    Object.defineProperty(input, 'files', { value: [new File(['x'], 'i.png')] })
    input.dispatchEvent(new Event('change'))
    await type(field(el, 'sources.0.label'), 'x')
    await save()
    await nextTick()
    expect(field(el, 'sources.0.label').value).toBe(block.value.sources[0].label)
    done(new Response(JSON.stringify({ url: '/storage/i.png' }), { status: 200 }))
    await settle()
    await nextTick()
    expect(field(el, 'sources.0.iconUrl').value).toBe('/storage/i.png')
  })

  it('and an icon uploading go with their entry, not its place', async () => {
    let done
    const { el } = await open(two())
    vi.stubGlobal('fetch', vi.fn(() => new Promise((r) => { done = r })))
    const input = q(el, 'config-upload-mirrors.sources.1.iconUrl').querySelector('input')
    Object.defineProperty(input, 'files', { value: [new File(['x'], 'i.png')] })
    input.dispatchEvent(new Event('change'))
    await click(qa(el, 'config-list-remove')[0])
    done(new Response(JSON.stringify({ url: '/storage/i.png' }), { status: 200 }))
    await settle()
    await nextTick()
    expect(field(el, 'sources.0.iconUrl').value).toBe('/storage/i.png')
  })
})

describe('a list an add-on describes wrongly', () => {
  const described = mirrors.adminConfig
  const said = []
  /** The page as an app built with that description loads it. */
  async function load(description, value) {
    mirrors.adminConfig = description
    vi.spyOn(console, 'error').mockImplementation((m) => said.push(m))
    vi.resetModules()
    return open(value, (await import('../src/views/AdminConfigView.vue')).default)
  }
  afterEach(() => {
    mirrors.adminConfig = described
    said.length = 0
    vi.restoreAllMocks()
  })

  it('still adds an entry when it names no fields', async () => {
    const { el } = await load({ lists: { 'mirrors.none': { noun: 'none' } } }, { none: [] })
    await click(q(el, 'config-list-add'))
    expect(qa(el, 'config-list-item')).toHaveLength(1)
  })

  it('leaves the page working, whatever is wrong with it', async () => {
    const { el, save } = await load({
      lists: {
        'mirrors.nothing': null,
        'mirrors.text': 'a list',
        'mirrors.sources': { noun: 'source', fields: 'id', secrets: 'password' },
      },
      callbacks: { 'mirrors.sources': { path: '/a' }, 'mirrors.hub': [null, { hint: 'no path' }, { path: '/hub', hint: 'h' }] },
    }, { sources: [{ id: 'one', password: MASK }], hub: { name: '' } })
    expect(field(el, 'sources.0.password').type).toBe('password')
    expect(addresses(el)).toEqual([['Callback URL', 'https://app.example/hub', false]])
    await click(q(el, 'config-list-add'))
    await type(field(el, 'hub.name'), 'H')
    expect((await save()).sources).toEqual([{ id: 'one', password: MASK }, {}])
    expect(said).toEqual([
      "adminConfig.lists['mirrors.nothing']: is not a description",
      "adminConfig.lists['mirrors.text']: is not a description",
      "adminConfig.lists['mirrors.sources']: names no fields",
      "adminConfig.lists['mirrors.sources']: secrets is not a list",
      "adminConfig.callbacks['mirrors.sources']: not a list of addresses, each with a path",
      "adminConfig.callbacks['mirrors.hub']: not a list of addresses, each with a path",
    ])
  })

  it('is said once, in the console', async () => {
    const said = vi.spyOn(console, 'error').mockImplementation(() => {})
    const lists = mirrors.adminConfig.lists
    mirrors.adminConfig.lists = {
      'mirrors.bad': { noun: 'bad', secrets: ['passphrase'], fields: { name: '' } },
      'mirrors.deep': { noun: 'deep', fields: { name: '', auth: { apiKey: '' } } },
      'mirrors.many': { noun: 'many', fields: { name: '', tokens: [] } },
      'mirrors.none': { noun: 'none' },
    }
    try {
      vi.resetModules()
      await import('../src/components/AdminConfigFields.vue')
      expect(said.mock.calls.map(([m]) => m)).toEqual([
        "adminConfig.lists['mirrors.bad']: the server masks a secret by its name, and sends passphrase as it is",
        "adminConfig.lists['mirrors.bad']: the server keeps a secret by its entry's id, which the fields do not name",
        "adminConfig.lists['mirrors.deep']: the server keeps a secret by its entry's id, which the fields do not name",
        "adminConfig.lists['mirrors.many']: the server keeps a secret by its entry's id, which the fields do not name",
        "adminConfig.lists['mirrors.none']: names no fields",
      ])
    } finally {
      mirrors.adminConfig.lists = lists
      said.mockRestore()
    }
  })
})

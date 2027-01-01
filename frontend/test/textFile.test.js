// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** A text file shown as a page: which files count, and how each kind is drawn. */
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { MAX_PREVIEW_BYTES, textFileKind } from '../src/composables/useAttachmentDownload'
import TextFile from '../src/components/TextFile.vue'

describe('textFileKind', () => {
  it.each([
    [{ mimeType: 'text/markdown' }, 'markdown'],
    [{ mimeType: ' Text/X-Markdown; charset=utf-8' }, 'markdown'],
    [{ mimeType: '', filename: 'plan.MD' }, 'markdown'],
    [{ mimeType: 'application/octet-stream', filename: 'plan.markdown' }, 'markdown'],
    [{ mimeType: 'text/plain', filename: 'plan.md' }, 'markdown'],
    [{ mimeType: 'text/csv' }, 'csv'],
    [{ mimeType: 'text/csv; charset=utf-8', filename: 'owners.txt' }, 'csv'],
    [{ mimeType: 'text/plain', filename: 'owners.csv' }, 'csv'],
    [{ filename: 'owners.CSV' }, 'csv'],
    [{ mimeType: 'application/vnd.ms-excel', filename: 'owners.csv' }, 'csv'],
    [{ mimeType: 'application/vnd.ms-excel', filename: 'owners.xls' }, ''],
    [{ mimeType: 'text/plain', filename: 'plan.txt' }, 'text'],
    [{ mimeType: 'text/plain; charset=utf-8' }, 'text'],
    [{ mimeType: 'application/octet-stream', filename: 'plan.TXT' }, 'text'],
    [{ mimeType: 'text/plain', filename: 'server.log' }, 'text'],
    [{ mimeType: 'text/plain', filename: 'plan.unknown' }, 'text'],
    [{ mimeType: 'application/json' }, 'json'],
    [{ mimeType: 'text/plain', filename: 'package.JSON' }, 'json'],
    [{ mimeType: 'application/ld+json' }, 'code'],
    [{ mimeType: 'application/x-yaml', filename: 'a' }, 'code'],
    [{ mimeType: 'application/x-sh' }, 'code'],
    [{ mimeType: 'text/x-python; charset=utf-8' }, 'code'],
    [{ filename: 'deploy.yml' }, 'code'],
    [{ filename: 'deploy.yaml' }, 'code'],
    [{ mimeType: 'text/plain', filename: 'run.py' }, 'code'],
    [{ mimeType: 'application/octet-stream', filename: 'run.sh' }, 'code'],
    [{ mimeType: 'application/octet-stream', filename: 'main.go' }, 'code'],
    [{ mimeType: 'video/mp2t', filename: 'main.ts' }, 'code'],
    [{ mimeType: 'video/mp2t', filename: 'clip.m2ts' }, ''],
    [{ filename: 'Dockerfile' }, 'code'],
    [{ filename: 'Dockerfile.dev' }, 'code'],
    [{ filename: '.env.local' }, 'code'],
    [{ filename: '.gitignore' }, 'code'],
    [{ filename: 'gopher' }, ''],
    [{ mimeType: 'text/html', filename: 'a.html' }, ''],
    [{ mimeType: 'text/rtf', filename: 'a.rtf' }, ''],
    [{ mimeType: 'image/svg+xml', filename: 'a.svg' }, ''],
    [{ mimeType: 'application/zip', filename: 'a.zip' }, ''],
    [{ mimeType: 'application/octet-stream', filename: 'plan.bin' }, ''],
    [{ mimeType: 'image/png', filename: 'plan.md' }, ''],
    [{ mimeType: 'constructor', filename: 'plan.bin' }, ''],
    [{}, ''],
    [null, ''],
  ])('%o is %s', (att, want) => expect(textFileKind(att)).toBe(want))
})

describe('TextFile', () => {
  let app
  let el
  let refusals
  const mount = (answer, kind = 'markdown') => {
    refusals = 0
    vi.stubGlobal('fetch', vi.fn(answer))
    el = document.createElement('div')
    document.body.append(el)
    app = createApp({ render: () => h(TextFile, { src: '/api/v1/file', kind, onTooLarge: () => { refusals++ } }) })
    app.mount(el)
  }
  const page = () => el.querySelector('[data-test=text-file]')
  const body = () => el.querySelector('.md-body')
  const source = () => el.querySelector('[data-test=text-source]')
  const pick = async (name) => {
    el.querySelector(`[data-test=text-view-${name}] input`).click()
    await nextTick()
  }
  afterEach(() => {
    app.unmount()
    el.remove()
    vi.unstubAllGlobals()
  })

  it('is busy until the file is read, then draws it', async () => {
    mount(() => Promise.resolve(new Response('# Plan\n\n- one\n- two')))
    expect(page().getAttribute('aria-busy')).toBe('true')
    await vi.waitFor(() => expect(body()).not.toBeNull())
    expect(page().getAttribute('aria-busy')).toBe('false')
    expect(body().querySelector('h1').textContent).toBe('Plan')
    expect(body().querySelectorAll('li')).toHaveLength(2)
  })

  it('joins lines wrapped by hand, as a file means them', async () => {
    mount(() => Promise.resolve(new Response('wrapped\nby hand')))
    await vi.waitFor(() => expect(body()).not.toBeNull())
    expect(body().querySelector('br')).toBeNull()
  })

  it('switches to the file as it was written, and back', async () => {
    const written = '# Plan\n\n<b>one</b>\nand **two**\n'
    mount(() => Promise.resolve(new Response(written)))
    await vi.waitFor(() => expect(body()).not.toBeNull())
    expect(source()).toBeNull()
    page().scrollTop = 40

    await pick('source')
    expect(source().textContent).toBe(written)
    expect(source().children).toHaveLength(0)
    expect(body()).toBeNull()
    expect(page().scrollTop).toBe(0)

    await pick('preview')
    expect(source()).toBeNull()
    expect(body().querySelector('h1').textContent).toBe('Plan')
    expect(fetch).toHaveBeenCalledTimes(1)
  })

  it('runs no markup of the file', async () => {
    mount(() => Promise.resolve(new Response('<img src=x onerror=alert(1)>\n\n[go](javascript:alert(1))')))
    await vi.waitFor(() => expect(body()).not.toBeNull())
    expect(body().querySelector('img, a')).toBeNull()
  })

  it('shows plain text as it was written, with nothing to switch', async () => {
    const written = 'wrapped\n  by <b>hand</b>\n# not a heading\n'
    mount(() => Promise.resolve(new Response(written)), 'text')
    await vi.waitFor(() => expect(source()?.textContent).toBe(written))
    expect(source().children).toHaveLength(0)
    expect(el.querySelector('input')).toBeNull()
  })

  it('draws a CSV file as a table, and as it was written', async () => {
    const written = 'Name,Note\nAda,"one, <b>two</b>\nthree"\n'
    mount(() => Promise.resolve(new Response(written)), 'csv')
    await vi.waitFor(() => expect(el.querySelector('table')).not.toBeNull())
    const cells = (tag) => [...el.querySelectorAll(tag)].map((cell) => cell.textContent)
    expect(cells('th')).toEqual(['Name', 'Note'])
    expect(cells('td')).toEqual(['Ada', 'one, <b>two</b>\nthree'])
    expect(el.querySelector('[data-test=text-view-source]').textContent.trim()).toBe('CSV')

    await pick('source')
    expect(source().textContent).toBe(written)
    expect(el.querySelector('table')).toBeNull()
  })

  it('draws no table for an empty CSV file', async () => {
    mount(() => Promise.resolve(new Response('')), 'csv')
    await vi.waitFor(() => expect(page().getAttribute('aria-busy')).toBe('false'))
    expect(el.querySelector('.md-table')).toBeNull()
  })

  const code = () => el.querySelector('[data-test=text-code] > code')
  const gutter = () => el.querySelector('.rich-gutter').textContent

  it('numbers the lines of code, and shows it as it was written', async () => {
    const written = 'jobs:\r\n  test: <b>go</b>\r\n'
    mount(() => Promise.resolve(new Response(written)), 'code')
    await vi.waitFor(() => expect(code()?.textContent).toBe('jobs:\n  test: <b>go</b>'))
    expect(code().children).toHaveLength(0)
    expect(gutter()).toBe('1\n2')
    expect(el.querySelector('[data-test=text-view-source]').textContent.trim()).toBe('Raw')

    await pick('source')
    expect(source().textContent).toBe(written)
    expect(code()).toBeNull()
  })

  it('indents JSON, and shows it as it was written', async () => {
    const written = '{"id":12345678901234567890}'
    mount(() => Promise.resolve(new Response(written)), 'json')
    await vi.waitFor(() => expect(code()?.textContent).toBe('{\n  "id": 12345678901234567890\n}'))
    expect(gutter()).toBe('1\n2\n3')
    await pick('source')
    expect(source().textContent).toBe(written)
  })

  it.each(['text', 'csv', 'json', 'code'])('refuses a %s file at the limit, not one under it', async (kind) => {
    mount(() => Promise.resolve(new Response('x'.repeat(MAX_PREVIEW_BYTES))), kind)
    await vi.waitFor(() => expect(refusals).toBe(1))
    expect(page().getAttribute('aria-busy')).toBe('true')
    app.unmount()
    el.remove()
    mount(() => Promise.resolve(new Response('x'.repeat(MAX_PREVIEW_BYTES - 1))), kind)
    await vi.waitFor(() => expect(page().getAttribute('aria-busy')).toBe('false'))
    expect(refusals).toBe(0)
  })

  it('shows a markdown file of any size', async () => {
    mount(() => Promise.resolve(new Response('x'.repeat(MAX_PREVIEW_BYTES))))
    await vi.waitFor(() => expect(body()).not.toBeNull())
    expect(refusals).toBe(0)
  })

  it.each([
    ['refused', () => Promise.resolve(new Response('', { status: 500 }))],
    ['offline', () => Promise.reject(new Error('offline'))],
  ])('says so when it cannot be read: %s', async (_, answer) => {
    mount(answer)
    await vi.waitFor(() => expect(el.querySelector('[role=alert]')?.textContent).toBe('Could not load this file.'))
    expect(page()).toBeNull()
  })
})

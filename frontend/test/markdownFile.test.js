// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** A markdown file shown as a page: which files count, and how one is drawn. */
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { isMarkdownFile } from '../src/composables/useAttachmentDownload'
import MarkdownFile from '../src/components/MarkdownFile.vue'

describe('isMarkdownFile', () => {
  it.each([
    [{ mimeType: 'text/markdown' }, true],
    [{ mimeType: ' Text/X-Markdown; charset=utf-8' }, true],
    [{ mimeType: '', filename: 'plan.MD' }, true],
    [{ mimeType: 'application/octet-stream', filename: 'plan.markdown' }, true],
    [{ mimeType: 'text/plain', filename: 'plan.md' }, true],
    [{ mimeType: 'text/plain', filename: 'plan.txt' }, false],
    [{ mimeType: 'image/png', filename: 'plan.md' }, false],
    [{}, false],
    [null, false],
  ])('%o is %s', (att, want) => expect(isMarkdownFile(att)).toBe(want))
})

describe('MarkdownFile', () => {
  let app
  let el
  const mount = (answer) => {
    vi.stubGlobal('fetch', vi.fn(answer))
    el = document.createElement('div')
    document.body.append(el)
    app = createApp({ render: () => h(MarkdownFile, { src: '/api/v1/file' }) })
    app.mount(el)
  }
  const page = () => el.querySelector('[data-test=markdown-file]')
  const body = () => el.querySelector('.md-body')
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
    const pick = async (name) => {
      el.querySelector(`[data-test=markdown-view-${name}] input`).click()
      await nextTick()
    }
    const source = () => el.querySelector('[data-test=markdown-source]')
    expect(source()).toBeNull()
    page().scrollTop = 40

    await pick('markdown')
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

  it.each([
    ['refused', () => Promise.resolve(new Response('', { status: 500 }))],
    ['offline', () => Promise.reject(new Error('offline'))],
  ])('says so when it cannot be read: %s', async (_, answer) => {
    mount(answer)
    await vi.waitFor(() => expect(el.querySelector('[role=alert]')?.textContent).toBe('Could not load this file.'))
    expect(page()).toBeNull()
  })
})

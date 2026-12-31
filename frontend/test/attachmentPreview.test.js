// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The attachment preview the task page and the scheduled task page share:
 * what it draws for each kind of file, and its Download, Copy link and close.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, ref, nextTick } from 'vue'
import { createPinia } from 'pinia'

vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/workspaces/ws1/tasks/t1/instances', params: { id: 'ws1', taskId: 't1' } }),
}))

const recordTelemetry = vi.fn()
vi.mock('../src/api', async (importOriginal) => ({
  ...await importOriginal(),
  recordTelemetry: (...a) => recordTelemetry(...a),
}))

const downloadAttachment = vi.fn(() => Promise.resolve(true))
vi.mock('../src/composables/useAttachmentDownload', async (importOriginal) => ({
  ...await importOriginal(),
  downloadAttachment: (...a) => downloadAttachment(...a),
}))

const { default: AttachmentPreview } = await import('../src/components/AttachmentPreview.vue')
const { useToasts } = await import('../src/composables/useToasts')
const { usePlatformStore } = await import('../src/stores/platformStore')

const SRC = '/api/v1/workspaces/ws1/tasks/t1/attachments/a1'
const LINK = 'https://agentrq.example/storage/a1'
const file = (mimeType, extra = {}) => ({ id: 'a1', filename: 'f.bin', mimeType, ...extra })

let app
let el
let pinia
let closed
const attachment = ref(null)
const publicLink = ref('')

function mount(att, link = LINK) {
  attachment.value = att
  publicLink.value = link
  closed = 0
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({
    render: () => h(AttachmentPreview, {
      attachment: attachment.value, src: SRC, publicLink: publicLink.value,
      onClose: () => { closed++; attachment.value = null },
    }),
  })
  pinia = createPinia()
  app.use(pinia)
  app.mount(el)
}

const button = (label) => el.querySelector(`[aria-label="${label}"]`)
const escape = () => {
  const e = new KeyboardEvent('keydown', { key: 'Escape', cancelable: true })
  window.dispatchEvent(e)
  return e
}

beforeEach(() => {
  downloadAttachment.mockClear()
  recordTelemetry.mockClear()
  useToasts().toasts.value.splice(0)
})

afterEach(() => {
  vi.useRealTimers()
  app?.unmount()
  el?.remove()
  delete window.agentrq
})

describe('what it draws', () => {
  it('draws nothing without an attachment, and leaves Escape to others', () => {
    mount(null)
    expect(el.innerHTML).toBe('<!--v-if-->')
    expect(escape().defaultPrevented).toBe(false)
    expect(closed).toBe(0)
  })

  it('shows an image from the signed-in route', () => {
    mount(file('image/png'))
    expect(el.querySelector('img').getAttribute('src')).toBe(SRC)
  })

  it.each([
    ['video/mp4', 'video'],
    ['audio/mpeg', 'audio'],
    ['application/pdf', 'iframe'],
  ])('plays a %s in a <%s>', (mime, tag) => {
    mount(file(mime))
    expect(el.querySelector(tag).getAttribute('src')).toBe(SRC)
  })

  it.each([['voice.m4a', 'audio'], ['clip.mp4', 'video'], ['report.pdf', 'iframe'], ['photo.png', 'img']])('knows %s, sent without a type, by its name', (filename, tag) => {
    mount(file('application/octet-stream', { filename }))
    expect(el.querySelector(tag).getAttribute('src')).toBe(SRC)
  })

  it('shows an HTML file in the sandbox, never at its own address', () => {
    vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
    mount(file('text/html', { filename: 'report.html' }))
    expect(fetch).toHaveBeenCalledWith(SRC)
    const frame = el.querySelector('iframe')
    expect(frame.getAttribute('src')).toBe('/drawers/html.html')
    expect(frame.getAttribute('sandbox')).toBe('allow-scripts')
    vi.unstubAllGlobals()
  })

  it('shows a markdown file as a page, filling the window', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(new Response('# Report\n\n| a |\n|---|\n| 1 |'))))
    mount(file('text/markdown', { filename: 'report.md' }))
    await vi.waitFor(() => expect(el.querySelector('.md-body h1')?.textContent).toBe('Report'))
    expect(el.querySelector('.md-body table')).not.toBeNull()
    expect([...el.querySelector('[data-test=text-file]').parentElement.classList]).toEqual(expect.arrayContaining(['w-full', 'h-full']))
    vi.unstubAllGlobals()
  })

  it('shows a CSV file as a table, and a text file as written', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(new Response('a,b\n1,2'))))
    mount(file('text/csv', { filename: 'owners.csv' }))
    await vi.waitFor(() => expect(el.querySelectorAll('.md-table td')).toHaveLength(2))
    app.unmount()
    el.remove()
    mount(file('text/plain', { filename: 'notes.txt' }))
    await vi.waitFor(() => expect(el.querySelector('[data-test=text-source]')?.textContent).toBe('a,b\n1,2'))
    vi.unstubAllGlobals()
  })

  it('shows a TypeScript file as code, though it is sent as a video', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(new Response('let a = 1'))))
    mount(file('video/mp2t', { filename: 'main.ts' }))
    await vi.waitFor(() => expect(el.querySelector('[data-test=text-code] > code')?.textContent).toBe('let a = 1'))
    expect(el.querySelector('video')).toBeNull()
    vi.unstubAllGlobals()
  })

  it('only names a text file too large to show, and shows the next one', async () => {
    let text = 'x'.repeat(64 * 1024)
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(new Response(text))))
    mount(file('text/plain', { filename: 'long.txt' }))
    await vi.waitFor(() => expect(el.querySelector('p.break-all')?.textContent).toBe('long.txt'))
    expect(el.querySelector('[data-test=text-file]')).toBeNull()
    text = 'short'
    attachment.value = file('text/plain', { id: 'a2', filename: 'short.txt' })
    await vi.waitFor(() => expect(el.querySelector('[data-test=text-source]')?.textContent).toBe('short'))
    vi.unstubAllGlobals()
  })

  it('names any other file, with its type', () => {
    mount(file('application/zip', { filename: 'owners.zip' }))
    expect(el.querySelector('p.break-all').textContent).toBe('owners.zip')
    expect(el.textContent).toContain('application/zip')
  })

  it('offers Open in browser and Copy link only for a public link', () => {
    mount(file('application/zip'), '')
    expect(button('Download').getAttribute('href')).toBe(SRC)
    expect(button('Download').hasAttribute('target')).toBe(false)
    expect(button('Open in browser')).toBeNull()
    expect(button('Copy link')).toBeNull()
  })

  it('opens the public link in a new tab', () => {
    mount(file('application/zip'))
    expect(button('Download').getAttribute('href')).toBe(LINK)
    expect(button('Download').getAttribute('target')).toBe('_blank')
    expect(button('Open in browser').getAttribute('href')).toBe(LINK)
  })
})

describe('a file gone from storage', () => {
  const message = () => el.querySelector('[role=alert]')?.textContent
  const answers = (status) => {
    const fetch = vi.fn(() => Promise.resolve({ ok: status === 200, status }))
    vi.stubGlobal('fetch', fetch)
    return fetch
  }
  afterEach(() => vi.unstubAllGlobals())

  it.each([
    ['image/png', 'img'],
    ['video/mp4', 'video'],
    ['audio/mpeg', 'audio'],
  ])('is said in place of a %s that fails to load', async (mime, tag) => {
    const fetch = answers(404)
    mount(file(mime))
    el.querySelector(tag).dispatchEvent(new Event('error'))
    await vi.waitFor(() => expect(message()).toBe('File no longer available'))
    expect(el.querySelector(tag)).toBeNull()
    expect(fetch).toHaveBeenCalledWith(SRC, { method: 'HEAD' })
  })

  it.each([['video/x-msvideo', 'video'], ['audio/x-ms-wma', 'audio']])('is not said of a %s this browser cannot play, which is named', async (mime, tag) => {
    answers(200)
    mount(file(mime, { filename: 'old.bin' }))
    el.querySelector(tag).dispatchEvent(new Event('error'))
    await vi.waitFor(() => expect(el.querySelector('p.break-all')?.textContent).toBe('old.bin'))
    expect(message()).toBeUndefined()
    attachment.value = file('video/mp4', { id: 'a2' })
    await nextTick()
    expect(el.querySelector('video')).not.toBeNull()
  })

  it('leaves the next file alone when one that cannot play was closed meanwhile', async () => {
    let finish
    vi.stubGlobal('fetch', vi.fn(() => new Promise((resolve) => { finish = resolve })))
    mount(file('video/mp4'))
    el.querySelector('video').dispatchEvent(new Event('error'))
    attachment.value = file('video/mp4', { id: 'a2' })
    await nextTick()
    finish({ ok: true, status: 200 })
    await new Promise((r) => setTimeout(r, 0))
    expect(el.querySelector('video')).not.toBeNull()
  })

  it('is not said of a file that is there and does not load', async () => {
    const fetch = answers(200)
    mount(file('image/png'))
    el.querySelector('img').dispatchEvent(new Event('error'))
    await vi.waitFor(() => expect(fetch).toHaveBeenCalled())
    await nextTick()
    expect(el.querySelector('img')).not.toBeNull()
    expect(message()).toBeUndefined()
  })

  it.each([['application/pdf'], ['text/html'], ['text/markdown'], ['text/csv'], ['text/plain']])('is said on opening a %s', async (mime) => {
    const fetch = answers(404)
    mount(file(mime))
    await vi.waitFor(() => expect(message()).toBe('File no longer available'))
    expect(el.querySelector('iframe')).toBeNull()
    expect(fetch).toHaveBeenCalledWith(SRC, { method: 'HEAD' })
  })

  it('is said when a download finds it so, and not of the next file', async () => {
    downloadAttachment.mockImplementationOnce(() => Promise.resolve(null))
    mount(file('application/zip'))
    button('Download').click()
    await vi.waitFor(() => expect(message()).toBe('File no longer available'))
    attachment.value = file('image/png', { id: 'a2' })
    await nextTick()
    expect(message()).toBeUndefined()
    expect(el.querySelector('img')).not.toBeNull()
  })

  it('is not said of a file opened while the gone one was downloading', async () => {
    let finish
    downloadAttachment.mockImplementationOnce(() => new Promise((resolve) => { finish = resolve }))
    mount(file('application/zip'))
    button('Download').click()
    attachment.value = file('image/png', { id: 'a2' })
    await nextTick()
    finish(null)
    await vi.waitFor(() => expect(button('Download').getAttribute('aria-busy')).toBe('false'))
    expect(message()).toBeUndefined()
    expect(el.querySelector('img')).not.toBeNull()
  })

  it('is not said when the server cannot be asked', async () => {
    const fetch = vi.fn(() => Promise.reject(new Error('offline')))
    vi.stubGlobal('fetch', fetch)
    mount(file('application/pdf'))
    await vi.waitFor(() => expect(fetch).toHaveBeenCalled())
    await nextTick()
    expect(el.querySelector('iframe')).not.toBeNull()
  })
})

describe('full screen', () => {
  const panel = () => el.querySelector('[data-test=preview-panel]')

  it.each([
    ['image/png', 'img'],
    ['video/mp4', 'video'],
    ['application/pdf', 'iframe'],
    ['text/html', 'iframe'],
  ])('fills the window with a %s', (mime, tag) => {
    vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
    mount(file(mime))
    expect(panel().classList.contains('inset-0')).toBe(true)
    expect([...el.querySelector(tag).classList]).toEqual(expect.arrayContaining(['w-full', 'h-full']))
    vi.unstubAllGlobals()
  })

  it('keeps clear of the Mac app title bar', async () => {
    mount(file('image/png'))
    expect(panel().classList.contains('pt-10')).toBe(false)
    usePlatformStore(pinia).setPlatform('desktop', 'darwin')
    await nextTick()
    expect(panel().classList.contains('pt-10')).toBe(true)
  })
})

describe('Download', () => {
  it('saves from the signed-in route, falling back to the public link', () => {
    const att = file('application/zip')
    mount(att)
    button('Download').click()
    expect(downloadAttachment).toHaveBeenCalledWith(att, { source: SRC, fallback: LINK })
  })

  it('falls back to the signed-in route when there is no public link', () => {
    const att = file('application/zip')
    mount(att, '')
    button('Download').click()
    expect(downloadAttachment).toHaveBeenCalledWith(att, { source: SRC, fallback: SRC })
  })

  it('says it is downloading until the file is saved, and ignores clicks meanwhile', async () => {
    let finish
    downloadAttachment.mockImplementationOnce(() => new Promise((resolve) => { finish = resolve }))
    mount(file('application/zip'))
    const link = button('Download')
    expect(link.getAttribute('aria-busy')).toBe('false')

    link.click()
    await nextTick()
    expect(link.getAttribute('aria-busy')).toBe('true')
    expect(link.getAttribute('title')).toBe('Downloading…')
    expect(link.textContent.trim()).toBe('Downloading…')
    expect(link.classList.contains('cursor-wait')).toBe(true)
    expect(link.querySelector('svg').classList.contains('animate-spin')).toBe(true)

    link.click()
    expect(downloadAttachment).toHaveBeenCalledTimes(1)

    finish(true)
    await vi.waitFor(() => expect(link.getAttribute('aria-busy')).toBe('false'))
    expect(link.textContent.trim()).toBe('Download')
    expect(link.querySelector('svg').classList.contains('animate-spin')).toBe(false)
  })

  it('lets the button go again when saving throws', async () => {
    downloadAttachment.mockImplementationOnce(() => Promise.reject(new Error('no')))
    mount(file('application/zip'))
    const errors = []
    app.config.errorHandler = (e) => errors.push(e)
    button('Download').click()
    await vi.waitFor(() => expect(errors).toHaveLength(1))
    expect(button('Download').getAttribute('aria-busy')).toBe('false')
    button('Download').click()
    expect(downloadAttachment).toHaveBeenCalledTimes(2)
  })
})

describe('Copy link', () => {
  it('copies the public link, counts it, and says Copied for a moment', async () => {
    vi.useFakeTimers()
    const writeText = vi.fn(() => Promise.resolve())
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    mount(file('application/zip'))
    button('Copy link').click()
    await vi.advanceTimersByTimeAsync(0)
    expect(writeText).toHaveBeenCalledWith(LINK)
    expect(recordTelemetry).toHaveBeenCalledWith('ui_copy_link', 'ws1')
    expect(button('Copied')).not.toBeNull()
    await vi.advanceTimersByTimeAsync(1500)
    expect(button('Copy link')).not.toBeNull()
  })

  it('uses the desktop shell clipboard when there is one', async () => {
    const write = vi.fn(() => Promise.resolve())
    window.agentrq = { clipboard: { write } }
    mount(file('application/zip'))
    button('Copy link').click()
    await nextTick(); await nextTick()
    expect(write).toHaveBeenCalledWith(LINK)
  })

  it('keeps the tick on a newer copy when an older one expires', async () => {
    vi.useFakeTimers()
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: () => Promise.resolve() }, configurable: true })
    mount(file('application/zip'))
    button('Copy link').click()
    await vi.advanceTimersByTimeAsync(1000)
    attachment.value = file('application/zip', { id: 'a2' })
    await nextTick()
    button('Copy link').click()
    await vi.advanceTimersByTimeAsync(600)
    expect(button('Copied')).not.toBeNull()
  })

  it('says so when the clipboard refuses, and counts nothing', async () => {
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: () => Promise.reject(new Error('no focus')) }, configurable: true })
    mount(file('application/zip'))
    button('Copy link').click()
    await new Promise((r) => setTimeout(r, 0))
    expect(useToasts().toasts.value.at(-1).message).toBe('Could not copy to the clipboard.')
    expect(recordTelemetry).not.toHaveBeenCalled()
    expect(button('Copy link')).not.toBeNull()
  })
})

describe('closing', () => {
  it('closes on Escape, taking the key', async () => {
    mount(file('application/zip'))
    expect(escape().defaultPrevented).toBe(true)
    expect(closed).toBe(1)
  })

  it('closes from its button', () => {
    mount(file('application/zip'))
    button('Close').click()
    expect(closed).toBe(1)
  })
})

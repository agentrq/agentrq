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

  it('shows an HTML file in the sandbox, never at its own address', () => {
    vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
    mount(file('text/html', { filename: 'report.html' }))
    expect(fetch).toHaveBeenCalledWith(SRC)
    const frame = el.querySelector('iframe')
    expect(frame.getAttribute('src')).toBe('/drawers/html.html')
    expect(frame.getAttribute('sandbox')).toBe('allow-scripts')
    vi.unstubAllGlobals()
  })

  it('names any other file, with its type', () => {
    mount(file('text/csv', { filename: 'owners.csv' }))
    expect(el.querySelector('p.break-all').textContent).toBe('owners.csv')
    expect(el.textContent).toContain('text/csv')
  })

  it('offers Open in browser and Copy link only for a public link', () => {
    mount(file('text/csv'), '')
    expect(button('Download').getAttribute('href')).toBe(SRC)
    expect(button('Download').hasAttribute('target')).toBe(false)
    expect(button('Open in browser')).toBeNull()
    expect(button('Copy link')).toBeNull()
  })

  it('opens the public link in a new tab', () => {
    mount(file('text/csv'))
    expect(button('Download').getAttribute('href')).toBe(LINK)
    expect(button('Download').getAttribute('target')).toBe('_blank')
    expect(button('Open in browser').getAttribute('href')).toBe(LINK)
  })
})

describe('full screen', () => {
  const panel = () => el.querySelector('[data-test=preview-panel]')
  beforeEach(() => vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {}))))
  afterEach(() => vi.unstubAllGlobals())

  it.each([
    ['image/png', 'img'],
    ['video/mp4', 'video'],
    ['application/pdf', 'iframe'],
    ['text/html', 'iframe'],
  ])('enlarges a %s in place, counts it, and Escape goes back before it closes', async (mime, tag) => {
    mount(file(mime))
    const media = el.querySelector(tag)
    expect(media.classList.contains('h-full')).toBe(false)
    button('Full screen').click()
    await nextTick()
    expect(el.querySelector(tag), 'the same element, so nothing loads again').toBe(media)
    expect(media.classList.contains('h-full')).toBe(true)
    expect(panel().classList.contains('h-full')).toBe(true)
    expect(button('Close')).toBeNull()
    expect(recordTelemetry).toHaveBeenCalledWith('ui_attachment_full_screen', 'ws1')

    expect(escape().defaultPrevented).toBe(true)
    await nextTick()
    expect(closed).toBe(0)
    expect(media.classList.contains('h-full')).toBe(false)
    expect(recordTelemetry).toHaveBeenCalledTimes(1)
    escape()
    expect(closed).toBe(1)
  })

  it('goes back from its button, and starts the next file at the normal size', async () => {
    mount(file('image/png'))
    button('Full screen').click()
    await nextTick()
    button('Exit full screen').click()
    await nextTick()
    button('Full screen').click()
    await nextTick()
    attachment.value = file('image/png', { id: 'a2' })
    await nextTick()
    await nextTick()
    expect(button('Full screen')).not.toBeNull()
    button('Close').click()
    expect(closed).toBe(1)
  })

  it('keeps clear of the Mac app title bar', async () => {
    mount(file('image/png'))
    usePlatformStore(pinia).setPlatform('desktop', 'darwin')
    button('Full screen').click()
    await nextTick()
    expect(panel().classList.contains('pt-10')).toBe(true)
  })

  describe('on a phone', () => {
    const size = { width: window.innerWidth, height: window.innerHeight }
    const turn = (width, height) => Object.assign(window, { innerWidth: width, innerHeight: height })
    afterEach(() => turn(size.width, size.height))

    it.each([[390, 844], [844, 390]])('opens in full screen at %i by %i, uncounted, and its button closes it', (width, height) => {
      turn(width, height)
      mount(file('text/html'))
      expect(panel().classList.contains('h-full')).toBe(true)
      expect(button('Full screen')).toBeNull()
      expect(button('Exit full screen')).toBeNull()
      expect(recordTelemetry).not.toHaveBeenCalled()
      button('Close').click()
      expect(closed).toBe(1)
    })

    it('closes on Escape at once', () => {
      turn(390, 844)
      mount(file('image/png'))
      escape()
      expect(closed).toBe(1)
    })

    it('keeps a file with nothing to enlarge in its box', () => {
      turn(390, 844)
      mount(file('text/csv'))
      expect(panel().classList.contains('h-full')).toBe(false)
      expect(button('Close')).not.toBeNull()
    })
  })

  it('is not offered for a file with nothing to enlarge', () => {
    mount(file('audio/mpeg'))
    expect(button('Full screen')).toBeNull()
    app.unmount()
    mount(file(undefined))
    expect(button('Full screen')).toBeNull()
  })
})

describe('Download', () => {
  it('saves from the signed-in route, falling back to the public link', () => {
    const att = file('text/csv')
    mount(att)
    button('Download').click()
    expect(downloadAttachment).toHaveBeenCalledWith(att, { source: SRC, fallback: LINK })
  })

  it('falls back to the signed-in route when there is no public link', () => {
    const att = file('text/csv')
    mount(att, '')
    button('Download').click()
    expect(downloadAttachment).toHaveBeenCalledWith(att, { source: SRC, fallback: SRC })
  })

  it('says it is downloading until the file is saved, and ignores clicks meanwhile', async () => {
    let finish
    downloadAttachment.mockImplementationOnce(() => new Promise((resolve) => { finish = resolve }))
    mount(file('text/csv'))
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
    mount(file('text/csv'))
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
    mount(file('text/csv'))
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
    mount(file('text/csv'))
    button('Copy link').click()
    await nextTick(); await nextTick()
    expect(write).toHaveBeenCalledWith(LINK)
  })

  it('keeps the tick on a newer copy when an older one expires', async () => {
    vi.useFakeTimers()
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: () => Promise.resolve() }, configurable: true })
    mount(file('text/csv'))
    button('Copy link').click()
    await vi.advanceTimersByTimeAsync(1000)
    attachment.value = file('text/csv', { id: 'a2' })
    await nextTick()
    button('Copy link').click()
    await vi.advanceTimersByTimeAsync(600)
    expect(button('Copied')).not.toBeNull()
  })

  it('says so when the clipboard refuses, and counts nothing', async () => {
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: () => Promise.reject(new Error('no focus')) }, configurable: true })
    mount(file('text/csv'))
    button('Copy link').click()
    await new Promise((r) => setTimeout(r, 0))
    expect(useToasts().toasts.value.at(-1).message).toBe('Could not copy to the clipboard.')
    expect(recordTelemetry).not.toHaveBeenCalled()
    expect(button('Copy link')).not.toBeNull()
  })
})

describe('closing', () => {
  it('closes on Escape, taking the key', async () => {
    mount(file('text/csv'))
    expect(escape().defaultPrevented).toBe(true)
    expect(closed).toBe(1)
  })

  it('closes from the backdrop and the close button', async () => {
    mount(file('text/csv'))
    el.querySelector('.backdrop-blur-sm').click()
    expect(closed).toBe(1)
    attachment.value = file('text/csv')
    await nextTick()
    el.querySelector('button.rounded-full').click()
    expect(closed).toBe(2)
  })
})

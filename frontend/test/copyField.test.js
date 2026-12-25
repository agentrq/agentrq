// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * One line to copy, with its copy button inside the box: on its own, and in
 * the machines page's add-a-machine panel, where each command uses it.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, ref } from 'vue'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: {}, hash: '' }),
  useRouter: () => ({ push: vi.fn() }),
}))
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent() {} }),
}))
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchMachines: () => Promise.resolve({ machines: [] }),
  createEnrolmentCode: () => Promise.resolve({ code: 'ABCD-EFGH' }),
  serverOrigin: () => Promise.resolve('https://agentrq.example'),
}))

const { default: CopyField } = await import('../src/components/CopyField.vue')
const { default: MachinesView } = await import('../src/views/MachinesView.vue')
const { useToasts } = await import('../src/composables/useToasts')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))

let app
async function mount(render) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render })
  app.mount(el)
  await settle()
  return el
}

beforeEach(() => {
  vi.unstubAllGlobals()
  delete window.agentrq
})
afterEach(() => {
  app?.unmount()
  app = null
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  delete window.agentrq
})

describe('CopyField', () => {
  it('shows the line in a read-only box and copies it from the button inside', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
    const el = await mount(() =>
      h(CopyField, { value: 'agentrqd enrol', label: 'Command', inputTest: 'line', buttonTest: 'copy' }),
    )
    const input = el.querySelector('[data-test=line]')
    expect(input.value).toBe('agentrqd enrol')
    expect(input.readOnly).toBe(true)
    expect(input.getAttribute('aria-label')).toBe('Command')
    const button = el.querySelector('[data-test=copy]')
    expect(button.getAttribute('aria-label')).toBe('Copy')
    button.click()
    await settle()
    expect(writeText).toHaveBeenCalledWith('agentrqd enrol')
    expect(button.getAttribute('aria-label')).toBe('Copied')
    expect(button.dataset.copied).toBe('true')
  })

  it('says Copied for a moment, counted from the last copy', async () => {
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText: vi.fn().mockResolvedValue(undefined) } })
    const el = await mount(() => h(CopyField, { value: 'x' }))
    const button = el.querySelector('button')
    const label = () => button.getAttribute('aria-label')
    vi.useFakeTimers()
    try {
      button.click()
      await vi.advanceTimersByTimeAsync(1000)
      expect(label()).toBe('Copied')
      button.click()
      await vi.advanceTimersByTimeAsync(1000)
      expect(label()).toBe('Copied')
      await vi.advanceTimersByTimeAsync(500)
      expect(label()).toBe('Copy')
    } finally {
      vi.useRealTimers()
    }
  })

  it('copies through the desktop bridge when there is one', async () => {
    const write = vi.fn().mockResolvedValue(undefined)
    window.agentrq = { clipboard: { write } }
    const el = await mount(() => h(CopyField, { value: 'x' }))
    el.querySelector('button').click()
    await settle()
    expect(write).toHaveBeenCalledWith('x')
  })

  it('stays uncopied, and selects the line on focus to copy by hand, when the clipboard refuses', async () => {
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText: vi.fn().mockRejectedValue(new Error('denied')) } })
    const el = await mount(() => h(CopyField, { value: 'x', copyLabel: 'Copy command' }))
    const button = el.querySelector('button')
    button.click()
    await settle()
    expect(button.getAttribute('aria-label')).toBe('Copy command')
    const input = el.querySelector('input')
    input.select = vi.fn()
    input.dispatchEvent(new Event('focus'))
    expect(input.select).toHaveBeenCalled()
  })

  // A line somebody reads whole before running wraps instead of running off
  // the box's edge; it copies the same.
  it('wraps the whole line when asked to, and copies it the same', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
    const el = await mount(() => h(CopyField, { value: 'agentrqd enroll --npm-registry https://r', label: 'Enrol', wrap: true }))
    expect(el.querySelector('input')).toBeNull()
    const box = el.querySelector('code[role=textbox]')
    expect(box.textContent).toBe('agentrqd enroll --npm-registry https://r')
    expect(box.getAttribute('aria-label')).toBe('Enrol')
    expect(box.className).toContain('whitespace-pre-wrap')
    expect(el.querySelector('button').className).toContain('top-px')
    el.querySelector('button').click()
    await settle()
    expect(writeText).toHaveBeenCalledWith('agentrqd enroll --npm-registry https://r')
  })

  it('goes back to uncopied when the line changes', async () => {
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText: vi.fn().mockResolvedValue(undefined) } })
    const value = ref('one')
    const el = await mount(() => h(CopyField, { value: value.value }))
    const button = el.querySelector('button')
    button.click()
    await settle()
    expect(button.getAttribute('aria-label')).toBe('Copied')
    value.value = 'two'
    await settle()
    expect(button.getAttribute('aria-label')).toBe('Copy')
  })
})

describe('MachinesView: the add-a-machine commands', () => {
  it('puts each command in its own box with a copy button inside, which says it copied with no toast', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal('navigator', { ...navigator, userAgent: 'Linux', clipboard: { writeText } })
    const el = await mount(() => h(MachinesView))
    // Wrapped, so a command is read whole, its registry addresses included.
    const inputs = [...el.querySelectorAll('code[role=textbox][aria-readonly=true]')]
    expect(inputs.map((i) => i.getAttribute('aria-label'))).toEqual(['Install it', 'Enrol this machine', 'After a restart'])
    expect(inputs[2].textContent).toBe('agentrqd serve')
    expect(inputs[0].textContent).toContain('install-agentrqd.sh')
    expect(inputs[1].textContent).toContain('ABCD-EFGH')
    expect(inputs[1].textContent).toMatch(/ --npm-registry https:\/\/registry\.npmjs\.org --pypi-index https:\/\/pypi\.org\/simple$/)
    expect(el.textContent).toContain('Behind a private registry? Replace the npm and PyPI addresses with yours before you run it.')
    const buttons = el.querySelectorAll('button[aria-label="Copy command"]')
    expect(buttons).toHaveLength(3)
    buttons[1].click()
    await settle()
    expect(writeText).toHaveBeenCalledWith(inputs[1].textContent)
    expect([...buttons].map((b) => b.getAttribute('aria-label'))).toEqual(['Copy command', 'Copied', 'Copy command'])
    expect(useToasts().toasts.value).toEqual([])
  })

  it("picks the platform with the app's segmented pills, opening on the browser's own OS", async () => {
    vi.stubGlobal('navigator', { ...navigator, userAgent: 'Macintosh; Intel Mac OS X' })
    const el = await mount(() => h(MachinesView))
    const group = el.querySelector('[role=radiogroup][aria-label=Platform]')
    const radios = [...group.querySelectorAll('input[type=radio]')]
    expect(radios.map((r) => r.closest('label').textContent.trim())).toEqual(['Linux', 'macOS', 'Windows'])
    expect(radios.map((r) => r.checked)).toEqual([false, true, false])
    expect(el.querySelector('code[role=textbox]').textContent).toContain('install-agentrqd.sh')
    el.querySelector('[data-test=platform-windows] input').click()
    await settle()
    expect(el.querySelector('code[role=textbox]').textContent).toMatch(/^irm .* \| iex$/)
  })
})

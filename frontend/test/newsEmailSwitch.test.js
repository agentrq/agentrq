// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The switch for news emails: it shows what the account saved, off until
 * turned on, moves only once saved, and says why when it could not be.
 */

import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp } from 'vue'

const fetchAccountSettings = vi.fn()
const updateAccountSettings = vi.fn()
const notifyError = vi.fn()
vi.mock('../src/api', () => ({
  fetchAccountSettings: (...a) => fetchAccountSettings(...a),
  updateAccountSettings: (...a) => updateAccountSettings(...a),
}))
vi.mock('../src/composables/useToasts', () => ({ useToasts: () => ({ notifyError }) }))

const { default: NewsEmailSwitch } = await import('../src/components/NewsEmailSwitch.vue')

const settle = () => new Promise((r) => setTimeout(r, 10))
const answer = (news) => ({ settings: { display: { timeFormat: 'browser' }, email: { news } } })
let app

async function mount(props) {
  const el = document.body.appendChild(document.createElement('div'))
  app = createApp(NewsEmailSwitch, props)
  app.mount(el)
  await settle()
  return { el, toggle: () => el.querySelector('[role=switch]') }
}

afterEach(() => {
  app.unmount()
  document.body.innerHTML = ''
  vi.resetAllMocks()
  vi.useRealTimers()
})

describe('NewsEmailSwitch', () => {
  it('shows what was saved, and saves a turn of it', async () => {
    fetchAccountSettings.mockResolvedValue(answer('off'))
    updateAccountSettings.mockResolvedValueOnce(answer('on')).mockResolvedValueOnce(answer('off'))
    const { toggle } = await mount()
    expect(toggle().getAttribute('aria-checked')).toBe('false')
    toggle().click()
    await settle()
    expect(updateAccountSettings).toHaveBeenLastCalledWith({ email: { news: 'on' } })
    expect(toggle().getAttribute('aria-checked')).toBe('true')
    toggle().click()
    await settle()
    expect(updateAccountSettings).toHaveBeenLastCalledWith({ email: { news: 'off' } })
    expect(toggle().getAttribute('aria-checked')).toBe('false')
  })

  it('says that it is on until turned off, where the server sends to all', async () => {
    fetchAccountSettings.mockResolvedValue({ ...answer('on'), newsToAll: true })
    const { el, toggle } = await mount()
    expect(toggle().getAttribute('aria-checked')).toBe('true')
    expect(el.textContent).toContain('News, tips and questions about AgentRQ')
    expect(el.textContent).toContain('On until you turn it off.')
    expect(el.textContent).not.toContain('Off unless')
  })

  it('shows to a closed account only where its team writes to it too', async () => {
    fetchAccountSettings.mockResolvedValue({ ...answer('off'), newsToAll: true })
    updateAccountSettings.mockResolvedValue({ ...answer('on'), newsToAll: true })
    const { toggle } = await mount({ closed: true })
    toggle().click()
    await settle()
    expect(toggle().getAttribute('aria-checked')).toBe('true')
    app.unmount()
    fetchAccountSettings.mockResolvedValue(answer('off'))
    expect((await mount({ closed: true })).toggle()).toBeNull()
  })

  it('stays where it was when the save is refused', async () => {
    fetchAccountSettings.mockResolvedValue(answer('off'))
    updateAccountSettings.mockRejectedValue(new Error('refused'))
    const { toggle } = await mount()
    toggle().click()
    await settle()
    expect(toggle().getAttribute('aria-checked')).toBe('false')
    expect(notifyError).toHaveBeenCalledWith('refused')
  })

  it('reads again once a server that was away is back', async () => {
    vi.useFakeTimers()
    fetchAccountSettings.mockRejectedValueOnce(Object.assign(new Error('restarting'), { status: 503 })).mockResolvedValue(answer('on'))
    const el = document.body.appendChild(document.createElement('div'))
    app = createApp(NewsEmailSwitch)
    app.mount(el)
    await vi.advanceTimersByTimeAsync(0)
    expect(el.textContent).toContain('The server is not available right now.')
    await vi.advanceTimersByTimeAsync(60000)
    expect(el.querySelector('[role=switch]').getAttribute('aria-checked')).toBe('true')
    expect(el.textContent).not.toContain('not available')
  })

  it('cannot be turned before it is read, or when that failed', async () => {
    fetchAccountSettings.mockRejectedValue(new Error('no'))
    const { el, toggle } = await mount()
    expect(toggle().disabled).toBe(true)
    expect(el.textContent).toContain('Could not read this setting.')
  })
})

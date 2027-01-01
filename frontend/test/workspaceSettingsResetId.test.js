// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Resetting a workspace's id from its Danger Zone: the card says when it is
 * needed and that a running agent stops, the dialog asks first, and a reset
 * lands on the new id's workspace page, where its agent is started again.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, reactive } from 'vue'
import { createPinia } from 'pinia'

// The page listens for changes made elsewhere; jsdom has no stream to open.
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent() {} }),
}))

const route = reactive({ params: { id: 'w1' }, query: { tab: 'danger' } })
const push = vi.fn()
const replace = vi.fn()
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push, replace }) }))

const WORKSPACE = { id: 'w1', name: 'ops', workingDirectory: '/srv/ops' }
const resetWorkspaceId = vi.fn()
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  getWorkspace: () => Promise.resolve({ workspace: { ...WORKSPACE } }),
  getWorkspaceToken: () => Promise.resolve({ token: 't' }),
  fetchWorkspaces: () => Promise.resolve({ workspaces: [WORKSPACE] }),
  fetchMachines: () => Promise.resolve({ machines: [] }),
  resetWorkspaceId: (...a) => resetWorkspaceId(...a),
}))

const { default: WorkspaceSettingsView } = await import('../src/views/WorkspaceSettingsView.vue')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')
const { useToasts } = await import('../src/composables/useToasts')

const settle = () => new Promise((r) => setTimeout(r, 30))
const text = (n) => (n?.textContent ?? '').replace(/\s+/g, ' ').trim()
let app

async function mount() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const pinia = createPinia()
  app = createApp({ render: () => h(WorkspaceSettingsView) })
  app.use(pinia)
  useWorkspaceStore(pinia).workspaces = [{ ...WORKSPACE }]
  app.component('RouterLink', {
    props: ['to'],
    setup: (p, { slots }) => () => h('a', { href: String(p.to) }, slots.default?.()),
  })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  return el
}

const dialog = () => [...document.body.querySelectorAll('h3')].find((n) => text(n) === 'Reset Workspace ID')?.closest('div.fixed')
const button = (root, label) => [...root.querySelectorAll('button')].find((b) => text(b) === label)
const toasts = () => useToasts().toasts.value.map((t) => `${t.type}: ${t.message}`)

beforeEach(() => {
  document.body.innerHTML = ''
  localStorage.clear()
  vi.clearAllMocks()
  route.params.id = 'w1'
  useToasts().toasts.value.splice(0)
})
afterEach(() => app?.unmount())

describe('resetting a workspace id', () => {
  it('says it is only for a compromised MCP token, and that a running agent stops', async () => {
    const el = await mount()
    const card = el.querySelector('[data-test=reset-id-card]')
    expect(text(card.querySelector('h4'))).toBe('Reset Workspace ID')
    expect(text(card)).toMatch(/Only needed if this workspace's MCP token has been compromised\./)
    expect(text(card)).toMatch(/revokes every token issued for the old one\.\s*A running agent stops working until you start it again\./)
  })

  it('asks first, and leaves the workspace alone when cancelled', async () => {
    const el = await mount()
    button(el.querySelector('[data-test=reset-id-card]'), 'Reset ID').click()
    await settle()
    expect(text(dialog())).toMatch(/Give 'ops' a new ID\? Do this only if its MCP token has been compromised\. Every token issued for it is revoked/)
    button(dialog(), 'Cancel').click()
    await settle()
    expect(resetWorkspaceId).not.toHaveBeenCalled()
  })

  it('lands on the new id\'s workspace page, where its agent is started again', async () => {
    resetWorkspaceId.mockResolvedValue({ id: 'w2' })
    const el = await mount()
    button(el.querySelector('[data-test=reset-id-card]'), 'Reset ID').click()
    await settle()
    button(dialog(), 'Reset ID').click()
    await settle()
    expect(resetWorkspaceId).toHaveBeenCalledWith('w1', { skipUncopiedFiles: false })
    expect(replace).toHaveBeenCalledWith('/workspaces/w2')
    expect(toasts()).toContain('success: Workspace ID reset. Start its agent again.')
  })

  it('says why when the reset fails, and stays put', async () => {
    resetWorkspaceId.mockRejectedValue(new Error('not found'))
    const el = await mount()
    button(el.querySelector('[data-test=reset-id-card]'), 'Reset ID').click()
    await settle()
    button(dialog(), 'Reset ID').click()
    await settle()
    expect(replace).not.toHaveBeenCalled()
    expect(toasts()).toContain("error: Reset of 'ops' failed: not found")
  })

  const refused = () => Object.assign(new Error('some attached files could not be copied to a new ID'), { status: 409 })
  const anyway = () => [...document.body.querySelectorAll('h3')].find((n) => text(n) === 'Some Files Could Not Be Copied')?.closest('div.fixed')
  const reset = async (el) => {
    button(el.querySelector('[data-test=reset-id-card]'), 'Reset ID').click()
    await settle()
    button(dialog(), 'Reset ID').click()
    await settle()
  }

  it('offers to reset without the files that could not be copied', async () => {
    resetWorkspaceId.mockRejectedValueOnce(refused()).mockResolvedValue({ id: 'w2' })
    const el = await mount()
    await reset(el)
    expect(text(anyway())).toMatch(/Nothing was changed.*Resetting anyway revokes every MCP token and leaves those files out/)
    button(anyway(), 'Reset anyway').click()
    await settle()
    expect(resetWorkspaceId).toHaveBeenLastCalledWith('w1', { skipUncopiedFiles: true })
    expect(replace).toHaveBeenCalledWith('/workspaces/w2')
  })

  it('leaves the workspace alone when that is declined', async () => {
    resetWorkspaceId.mockRejectedValue(refused())
    const el = await mount()
    await reset(el)
    button(anyway(), 'Cancel').click()
    await settle()
    expect(anyway()).toBeUndefined()
    expect(resetWorkspaceId).toHaveBeenCalledTimes(1)
  })

  it('does not offer it on another workspace the page moved to meanwhile', async () => {
    let refuse
    resetWorkspaceId.mockReturnValue(new Promise((_, reject) => { refuse = reject }))
    const el = await mount()
    await reset(el)
    route.params.id = 'w3'
    await settle()
    refuse(refused())
    await settle()
    expect(anyway()).toBeUndefined()
    expect(toasts()).toEqual(["error: Reset of 'ops' failed: some attached files could not be copied to a new ID"])
    route.params.id = 'w1'
    await settle()
    expect(anyway()).toBeUndefined()
  })

  it('waits for the answer, and leaves the page where it has moved to', async () => {
    let answer
    resetWorkspaceId.mockReturnValue(new Promise((resolve) => { answer = resolve }))
    const el = await mount()
    const card = el.querySelector('[data-test=reset-id-card]')
    await reset(el)
    expect(button(card, 'Resetting…').disabled).toBe(true)
    route.params.id = 'w3'
    await settle()
    expect(button(el.querySelector('[data-test=reset-id-card]'), 'Reset ID').disabled).toBe(false)
    answer({ id: 'w2' })
    await settle()
    expect(replace).not.toHaveBeenCalled()
    expect(toasts()).toContain('success: Workspace ID reset. Start its agent again.')
  })

  it('says why when the reset without them fails too', async () => {
    resetWorkspaceId.mockRejectedValue(refused())
    const el = await mount()
    await reset(el)
    button(anyway(), 'Reset anyway').click()
    await settle()
    expect(anyway()).toBeUndefined()
    expect(toasts()).toContain("error: Reset of 'ops' failed: some attached files could not be copied to a new ID")
  })
})

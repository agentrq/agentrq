// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A workspace's settings page says when its agent gets a team workspace's
 * mission or self-learning strategy in place of its own, and copies it in.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia } from 'pinia'

const route = { params: { id: 'w1' }, query: {} }
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: vi.fn() }) }))

const WORKSPACE = { id: 'w1', name: 'api', description: 'Own mission.', selfLearningLoopNote: 'Own note.', notificationSettings: {} }
let loaded = WORKSPACE
const saved = vi.hoisted(() => [])
vi.mock('../../../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  // Teams is on: its notices are drawn.
  fetchUser: () => Promise.resolve({ id: 'me', addons: ['teams'] }),
  getWorkspace: () => Promise.resolve({ workspace: { ...loaded } }),
  updateWorkspace: (id, payload) => { saved.push(payload); return Promise.resolve({ workspace: { ...WORKSPACE, ...payload } }) },
  getWorkspaceToken: () => Promise.resolve({ token: 't' }),
  fetchWorkspaces: () => Promise.resolve({ workspaces: [WORKSPACE] }),
  fetchMachines: () => Promise.resolve({ machines: [] }),
  fetchTaskCounts: () => Promise.resolve({}),
}))

const { default: WorkspaceSettingsView } = await import('../../../src/views/WorkspaceSettingsView.vue')
const { useWorkspaceStore } = await import('../../../src/stores/workspaceStore')

const settle = () => new Promise((r) => setTimeout(r, 30))
const text = (n) => (n?.textContent ?? '').replace(/\s+/g, ' ').trim()
let app

async function mount(workspace) {
  loaded = workspace
  const el = document.createElement('div')
  document.body.appendChild(el)
  const pinia = createPinia()
  app = createApp({ render: () => h(WorkspaceSettingsView) })
  app.use(pinia)
  useWorkspaceStore(pinia).workspaces = [{ ...WORKSPACE }]
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', { href: String(p.to) }, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  return el
}

beforeEach(() => {
  document.body.innerHTML = ''
  localStorage.clear()
})
afterEach(() => app?.unmount())

describe('a workspace shared into a team workspace', () => {
  it('says nothing when its agent gets its own texts', async () => {
    const el = await mount(WORKSPACE)
    expect(el.querySelector('[data-test=team-mission-in-use]')).toBe(null)
    expect(el.querySelector('[data-test=team-note-in-use]')).toBe(null)
  })

  it('edits its own mission and strategy in the shared fields', async () => {
    const el = await mount(WORKSPACE)
    expect(el.textContent).toContain('Start from a template')
    for (const [sel, value] of [['#workspaceMission', 'New mission.'], ['#selfLearningNote', 'New note.']]) {
      const field = el.querySelector(sel)
      field.value = value
      field.dispatchEvent(new Event('input'))
    }
    await settle()
    saved.length = 0
    el.querySelector('form').dispatchEvent(new Event('submit', { cancelable: true }))
    await settle()
    expect(saved.at(-1)).toMatchObject({ description: 'New mission.', selfLearningLoopNote: 'New note.' })
  })

  it('says whose mission and strategy its agent gets, and copies each in', async () => {
    const el = await mount({ ...WORKSPACE, teamTexts: [{ teamName: 'core', name: 'api', mission: 'Team mission.', selfLearningLoopNote: 'Team note.', missionInUse: true, selfLearningLoopNoteInUse: true }] })
    expect(text(el.querySelector('[data-test=team-mission-in-use]'))).toBe('Its agent gets the mission of api in core instead. Copy it here')
    expect(text(el.querySelector('[data-test=team-note-in-use]'))).toBe('Its agent gets the self-learning strategy of api in core instead. Copy it here')
    el.querySelector('[data-test=copy-team-mission]').click()
    el.querySelector('[data-test=copy-team-note]').click()
    await settle()
    expect(el.querySelector('#workspaceMission').value).toBe('Team mission.')
    expect(el.querySelector('#selfLearningNote').value).toBe('Team note.')

    // Saving answers no team texts: the notices stay.
    el.querySelector('form').dispatchEvent(new Event('submit', { cancelable: true }))
    await settle()
    expect(el.querySelector('[data-test=team-mission-in-use]')).not.toBe(null)
  })
})

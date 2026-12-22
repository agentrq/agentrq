// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The parts a page mode's pages share with core's own: whose task it is
 * (OwnerAvatar), the switcher between lists and board (TaskViewSwitcher),
 * and the skills import (SkillImportForm). The mode here is no add-on's.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'

vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  getGitHubConnection: vi.fn(async () => ({ enabled: false })),
  getGitLabConnection: vi.fn(async () => ({ host: 'gitlab.com', enabled: false })),
}))

const { addPageModes } = await import('../src/pageModes')
const { useTaskView } = await import('../src/composables/useTaskView')
const { default: OwnerAvatar } = await import('../src/components/OwnerAvatar.vue')
const { default: TaskViewSwitcher } = await import('../src/components/TaskViewSwitcher.vue')
const { default: SkillImportForm } = await import('../src/components/SkillImportForm.vue')

const ROOM = /^\/rooms\/([^/]+)(?=\/|$)/
addPageModes([{
  name: 'rooms',
  prefix: '/rooms/:roomId',
  keyOf: (path) => ROOM.exec(path)?.[1] || '',
  strip: (path) => path.replace(ROOM, '') || '/',
  to: (to, key) => ({ ...to, path: `/rooms/${key}${to.path}` }),
  hiddenViews: ['pending'],
}])

let app, router
const $$ = (sel) => [...document.querySelectorAll(sel)]
const flush = async () => {
  for (let i = 0; i < 4; i += 1) {
    await new Promise((resolve) => setTimeout(resolve, 0))
    await nextTick()
  }
}
async function mount(render, path = '/') {
  router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:rest(.*)*', component: { render: () => null } }] })
  await router.push(path)
  const el = document.createElement('div')
  document.body.append(el)
  app = createApp({ render })
  app.use(createPinia())
  app.use(router)
  app.mount(el)
  await flush()
}
const click = async (el) => { el.click(); await flush() }

beforeEach(() => localStorage.clear())
afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
})

describe('an owner\'s avatar', () => {
  it('is a picture, or an initial, with the name when labelled', async () => {
    await mount(() => h('div', [
      h(OwnerAvatar, { owner: { name: 'Alice', picture: 'https://example.com/a.png' }, label: true, size: 'md' }),
      h(OwnerAvatar, { owner: { email: 'zed@x.com' }, label: true }),
      h(OwnerAvatar, {}),
      h(OwnerAvatar, { owner: { name: 'Bob' }, size: 'xs' }),
    ]))
    const all = $$('[data-test=owner-avatar]')
    expect(all.map((a) => a.textContent.trim())).toEqual(['Alice', 'Zzed@x.com', '?', 'B'])
    expect(all.map((a) => a.title)).toEqual(['Alice', 'zed@x.com', '', 'Bob'])
    expect(all[0].querySelector('img').src).toBe('https://example.com/a.png')
    const circle = (a) => a.firstElementChild.className
    expect(circle(all[0])).toMatch(/\bw-6 h-6\b.*\bring-1\b/)
    expect(circle(all[1])).toMatch(/\bw-4 h-4\b.*\bring-1\b/)
    expect(circle(all[3])).toMatch(/\bw-3\.5 h-3\.5\b/)
    expect(circle(all[3])).not.toMatch(/\bring-1\b/)
  })
})

describe('the task view switcher', () => {
  const buttons = () => $$('[data-test=task-view-switcher] button').map((b) => b.getAttribute('aria-label'))
  const pressed = () => $$('[data-test=task-view-switcher] [aria-pressed=true]').map((b) => b.getAttribute('aria-label'))
  const view = (id) => $$(`[data-test=task-view-${id}]`)[0]
  const at = () => router.currentRoute.value.fullPath

  it('stays in a page mode, keeping its filters, and offers only the views the mode has', async () => {
    await mount(() => h(TaskViewSwitcher), '/rooms/r1/tasks/ongoing?member=u1&workspace=&other=x')
    expect(buttons()).toEqual(['Active', 'Not Started', 'Ongoing', 'Completed', 'Kanban board'])
    expect(pressed()).toEqual(['Ongoing'])
    await click(view('kanban'))
    expect(at()).toBe('/rooms/r1/kanban?member=u1')
    expect(pressed()).toEqual(['Kanban board'])
    expect(useTaskView().prefersBoard.value).toBe(true)
    await click(view('active'))
    expect(at()).toBe('/rooms/r1/tasks/active?member=u1')
    expect(useTaskView().prefersBoard.value).toBe(false)
  })

  it('offers every view out of one, and presses none on another page', async () => {
    await mount(() => h(TaskViewSwitcher), '/pano')
    expect(buttons()).toEqual(['Active', 'Not Started', 'Pending on Me', 'Ongoing', 'Completed', 'Kanban board'])
    expect(pressed()).toEqual([])
    view('pending').dispatchEvent(new Event('mouseenter'))
    view('pending').dispatchEvent(new Event('mouseleave'))
  })

  it('switches a workspace\'s own lists and board, keeping its query', async () => {
    await mount(() => h(TaskViewSwitcher, { workspaceId: 'w1' }), '/workspaces/w1?x=1')
    expect(pressed()).toEqual(['Active'])
    await click(view('completed'))
    expect(at()).toBe('/workspaces/w1?x=1&filter=completed')
    expect(pressed()).toEqual(['Completed'])
    await click(view('kanban'))
    expect(at()).toBe('/workspaces/w1/board')
    await router.push('/workspaces/w1/board/chat/t1')
    await flush()
    expect(pressed()).toEqual(['Kanban board'])
  })
})

describe('the skills import', () => {
  it.each([
    ['no commit, and what it skipped', { sourceRepo: 'a/b', imported: [{ name: 'tdd' }], skipped: [{ path: 'x/y', reason: 'too big' }, { name: 'z', reason: 'taken' }] }, 'Imported 1 skill from a/b. Skipped (2)x/y — too bigz — taken'],
    ['nothing at all', undefined, 'Imported 0 skills from .'],
  ])('reports an import whose answer names %s', async (_what, answer, said) => {
    const run = vi.fn(async () => answer)
    await mount(() => h(SkillImportForm, { run }))
    const input = document.querySelector('form input')
    input.value = 'https://github.com/obra/superpowers'
    input.dispatchEvent(new Event('input'))
    await flush()
    document.querySelector('form').dispatchEvent(new Event('submit', { cancelable: true }))
    await flush()
    expect(run).toHaveBeenCalledOnce()
    expect(document.querySelector('[data-test=skill-import-report]').textContent.replace(/\s+/g, ' ').trim()).toBe(said)
  })
})

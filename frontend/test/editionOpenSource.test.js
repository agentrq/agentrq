// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The open-source edition: core with the empty registry (src/openSource.js),
 * as its build resolves `@edition`. Every slot src/edition.js names is empty,
 * and nothing the commercial edition adds shows: no team page, nav entry,
 * issue key, admin block, shortcut, trigger target or WebMCP tool, and no
 * word of them either.
 */

import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'
import { createApp, defineComponent, h, nextTick, ref } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createMemoryHistory } from 'vue-router'

vi.mock('@edition', () => import('../src/openSource.js'))

import * as edition from '../src/edition'
import { routes } from '../src/app'
import { createToolCatalogue } from '../src/webmcp/tools'
import { SHORTCUTS, SHORTCUT_SCOPES } from '../src/composables/useKeyboardShortcuts'
import { switchTarget } from '../src/composables/useTeamMode'
import { CONFIG_HELP } from '../src/utils/adminConfigHelp'
import { useTeamStore, rememberTeam } from '../src/stores/teamStore'
import TeamSidebar from '../src/components/TeamSidebar.vue'
import TeamModeBar from '../src/components/TeamModeBar.vue'
import ShortcutsHelp from '../src/components/ShortcutsHelp.vue'
import TriggerTargetPicker from '../src/components/TriggerTargetPicker.vue'
import EventTriggerForm from '../src/components/EventTriggerForm.vue'
import EventDetailView from '../src/views/EventDetailView.vue'

const API = '/api/v1'
const settle = () => new Promise((r) => setTimeout(r, 0))
async function flush() {
  for (let i = 0; i < 8; i++) await settle()
  await nextTick()
}

let apps = []
async function mount(component, { props = {}, path = '/' } = {}) {
  const el = document.createElement('div')
  document.body.append(el)
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/events/:id', component: { render: () => null } },
    { path: '/:rest(.*)*', component: { render: () => null } },
  ] })
  await router.push(path)
  await router.isReady()
  const pinia = createPinia()
  setActivePinia(pinia)
  const app = createApp(defineComponent({ render: () => h(component, props) })).use(pinia).use(router)
  app.component('RouterLink', { props: ['to'], setup: (p, { slots, attrs }) => () => h('a', { ...attrs, href: String(p.to) }, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  apps.push(app)
  await flush()
  return { el, router }
}

const q = (el, test) => el.querySelector(`[data-test="${test}"]`)
const qa = (el, test) => [...el.querySelectorAll(`[data-test="${test}"]`)]
const words = (el) => el.textContent.replace(/\s+/g, ' ').trim()

// Answers each `METHOD url` with its body, everything else 404; returns what was asked.
function serve(replies) {
  const seen = []
  vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
    const key = `${init.method || 'GET'} ${url}`
    seen.push(key)
    const [body, status] = replies[key] ?? [{ error: { message: 'not found' } }, 404]
    return Promise.resolve(new Response(JSON.stringify(body), { status }))
  }))
  return seen
}

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
})

afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
})

describe('the open-source registry', () => {
  it('fills every slot with its empty value', () => {
    expect(edition.EDITION).toBe('open-source')
    expect(edition.editionApi).toEqual({})
    expect(edition.teamPages).toEqual([])
    expect(edition.teamSections).toEqual([])
    expect(edition.teamSettingsParts).toEqual([])
    expect(edition.editionAddOns).toEqual([])
    expect(edition.adminConfig).toEqual({ features: [], sections: {}, help: {} })
    expect(edition.shortcutGroups).toEqual([])
    expect(edition.triggerTargets).toBeNull()
    expect(edition.teamSectionAt('/projects')).toBeNull()
  })

  it('adds nothing to the WebMCP catalogue, and ends its sentences', () => {
    const webmcp = edition.editionWebMCP({})
    expect(webmcp.teamReads({})).toEqual({})
    expect(webmcp.teamWrites({})).toEqual({})
    expect(webmcp.tools({})).toEqual([])
    expect(webmcp).toMatchObject({ teamPages: [], teamReadsText: '', teamWritesText: '', triggerCreateText: '.', triggerUpdateText: '', triggerTasksText: '' })
  })

  it('reads a registry it is given, slot by slot', () => {
    const team = { pattern: /^\/x$/, landing: '/x' }
    const slots = edition.slotsOf({ edition: 'x', teamSections: [team], adminConfig: { features: ['x'] }, webmcp: () => ({ teamPages: ['x'] }) })
    expect(slots.teamSections).toEqual([team])
    expect(edition.slotsOf({ addOns: [{ name: 'paid' }] }).addOns).toEqual([{ name: 'paid' }])
    expect(slots.adminConfig).toEqual({ features: ['x'], sections: {}, help: {} })
    expect(slots.webmcp({}).teamPages).toEqual(['x'])
    expect(slots.webmcp({}).tools()).toEqual([])
  })
})

describe('a team in the open-source edition', () => {
  it('has no Projects pages: their URL matches only what any unknown page does', () => {
    const router = createRouter({ history: createMemoryHistory(), routes })
    const paths = router.getRoutes().map((r) => r.path)
    expect(paths.filter((p) => /projects|issues/.test(p))).toEqual([])
    for (const path of ['/teams/t1/projects', '/teams/t1/projects/p1', '/teams/t1/issues/PLT-1']) {
      expect(router.resolve(path).matched.map((r) => r.path)).toEqual(router.resolve('/teams/t1/nowhere').matched.map((r) => r.path))
    }
  })

  it('shows no Projects in the sidebar', async () => {
    serve({ [`GET ${API}/teams/tm1/workspaces`]: [{ workspaces: [] }, 200] })
    const { el } = await mount(TeamSidebar, { path: '/teams/tm1/tasks/active' })
    useTeamStore().teams = [{ id: 'tm1', name: 'Core', version: 1, projectsEnabled: true }]
    await flush()
    expect(qa(el, 'team-sidebar').length).toBe(1)
    expect([...el.querySelectorAll('[data-test=team-sidebar] > a')].map(words)).toEqual(['Tasks', 'Pano'])
  })

  it('keeps the bar read-only on what would be a Projects page, as on any other', async () => {
    rememberTeam('tm1')
    const { el } = await mount(TeamModeBar, { path: '/teams/tm1/projects', props: { name: 'Core' } })
    expect(words(q(el, 'team-bar-read-only'))).toBe('(read-only)')
  })

  it('switches teams from such a page as from any page the other team lacks', () => {
    const route = (path) => ({ path, params: {}, query: {} })
    expect(switchTarget(route('/teams/tm1/projects'), 'tm2')).toEqual(switchTarget(route('/teams/tm1/nowhere'), 'tm2'))
  })
})

describe('the rest of the app in the open-source edition', () => {
  it('lists only the core shortcuts, under their own headings', async () => {
    expect(SHORTCUT_SCOPES).toEqual(['global', 'task'])
    expect(SHORTCUTS.map((s) => s.id)).not.toContain('new-project')
    const { el } = await mount(ShortcutsHelp, { props: { show: true } })
    expect([...document.body.querySelectorAll('[data-test=shortcuts-help] h4')].map(words)).toEqual(['Anywhere', 'In a task'])
    expect(el).toBeTruthy()
  })

  it('knows no projects block on the admin pages', () => {
    expect(Object.keys(CONFIG_HELP).filter((k) => k.startsWith('projects'))).toEqual([])
  })
})

describe('WebMCP in the open-source edition', () => {
  const catalogue = createToolCatalogue({ api: {}, navigate: vi.fn(), currentPage: () => ({}) })
  const find = (name) => catalogue.find((t) => t.name === name)

  it('offers no project or issue tool, and no team action for them', () => {
    expect(catalogue.map((t) => t.name).filter((n) => /Project|Issue/.test(n))).toEqual([])
    expect(find('readTeams').inputSchema.properties.action.enum).not.toContain('projects')
    expect(Object.keys(find('readTeams').inputSchema.properties)).not.toContain('cursor')
    expect(find('readTeams').inputSchema.properties.status.description).toBe('Comma-separated task statuses to keep, e.g. "ongoing,blocked".')
    expect(find('readTeams').description).toMatch(/self-learning note\)\.$/)
    expect(find('manageTeam').inputSchema.properties.action.enum).not.toContain('setIssueKey')
    expect(find('manageTeam').description).toContain('action: rename (name), delete, removeMember')
    expect(Object.keys(find('manageTeam').inputSchema.properties)).not.toContain('issueKey')
  })

  it('names only the Pano among a team\'s pages with an id', () => {
    expect(find('navigate').description).toContain(',settings,pano[/<id>]}')
    expect(find('navigate').description).not.toMatch(/projects|issues/)
  })

  it('creates a task from an event, and nothing else', () => {
    expect(find('createEventTrigger').description).toMatch(/^Add a trigger, so publishing this event creates a task in a workspace\. In the body/)
    for (const name of ['createEventTrigger', 'updateEventTrigger']) {
      expect(Object.keys(find(name).inputSchema.properties)).not.toContain('projectId')
    }
    expect(find('createEventTrigger').inputSchema.properties.title.description).toBe('Task title, which may use {{EVENT_SUBJECT}}; nothing else is substituted.')
    expect(find('createEventTrigger').inputSchema.properties.body.description).toBe('Task body, which may use {{EVENT_PAYLOAD}} and {{EVENT_FAQ}}.')
    expect(find('updateEventTrigger').description).toBe('Change what a trigger creates, and where: workspaceId for a task.')
    expect(find('listEventTasks').description).toBe('Tasks that were spawned by an event.')
  })
})

describe('an event\'s triggers in the open-source edition', () => {
  const workspaces = Array.from({ length: 9 }, (_, i) => ({ id: `w${i}`, name: `ws ${i}` }))

  it('offers workspaces only, and says so', async () => {
    const value = ref('')
    const Host = { setup: () => () => h(TriggerTargetPicker, { modelValue: value.value, 'onUpdate:modelValue': (v) => { value.value = v }, workspaces }) }
    const { el } = await mount(Host)
    expect(words(q(el, 'trigger-target-label'))).toBe('Select a workspace…')
    q(el, 'trigger-target').click()
    await flush()
    expect(q(el, 'trigger-target-search').getAttribute('placeholder')).toBe('Search workspaces')
    expect(q(el, 'trigger-target-search').getAttribute('aria-label')).toBe('Search workspaces')
    expect(el.querySelector('[role=listbox]').getAttribute('aria-label')).toBe('Workspaces')
    expect(qa(el, 'trigger-target-group')).toHaveLength(1)
  })

  it('says there is no workspace yet, when there is none', async () => {
    const { el } = await mount(TriggerTargetPicker)
    q(el, 'trigger-target').click()
    await flush()
    expect(words(q(el, 'trigger-target-empty'))).toBe('No workspaces yet')
  })

  it('asks for the workspace that gets a task, in words about tasks only', async () => {
    const onSubmit = vi.fn()
    const { el } = await mount(EventTriggerForm, { props: { workspaces, onSubmit, onCancel: vi.fn() } })
    expect(words(el)).toContain('Each time this event fires, a task is created in the workspace you pick.')
    expect(words(el)).toContain('It gets a task each time.')
    // A hook's subject, such as "Jira issue ABC-1234", is the only issue it names.
    expect(words(el).replaceAll('Jira issue', '')).not.toMatch(/project|issue/i)
    q(el, 'trigger-submit').click()
    await flush()
    expect(words(el)).toContain('Pick the workspace that gets it.')
    expect(onSubmit).not.toHaveBeenCalled()
  })

  it('lists no trigger into a project and no issue on the event\'s page, and reads no team for them', async () => {
    const E = `${API}/events/ev1`
    const seen = serve({
      [`GET ${API}/workspaces`]: [{ workspaces }, 200],
      [`GET ${E}`]: [{ event: { id: 'ev1', name: 'card_declined', payloadGuidelines: '' } }, 200],
      [`GET ${E}/triggers`]: [{ eventTriggers: [
        { id: 'r1', eventId: 'ev1', title: 'Triage it', projectId: 'p1' },
        { id: 'r2', eventId: 'ev1', title: 'Task', workspaceId: 'w1', assignee: 'agent' },
      ] }, 200],
      [`GET ${E}/tasks`]: [{ tasks: [], issues: [{ id: 'i1', identifier: 'PAY-7', title: 'Card declined', status: 'notstarted', projectName: 'Checkout', createdAt: '' }] }, 200],
      [`GET ${API}/events`]: [{ events: [] }, 200],
    })
    const { el } = await mount(EventDetailView, { path: '/events/ev1' })
    q(el, 'event-tab-triggers').querySelector('input').click()
    await flush()
    expect(words(el)).toContain('Each one creates a task in a workspace when this event fires.')
    expect(qa(el, 'trigger-row').map(words)).toEqual([expect.stringContaining('Task')])
    expect(q(el, 'trigger-project')).toBeNull()
    q(el, 'event-tab-runs').querySelector('input').click()
    await flush()
    expect(qa(el, 'event-issue')).toEqual([])
    expect(words(el)).toContain('No tasks yet')
    expect(seen.filter((s) => s.includes('/teams'))).toEqual([])
  })
})

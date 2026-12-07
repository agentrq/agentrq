// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'

// One stream, whose handlers and connection the test drives.
const stream = vi.hoisted(() => ({ handlers: [], connect: null, disconnect: null, isConnected: null }))
vi.mock('../src/useEventBus', async () => {
  const { ref } = await import('vue')
  return {
    useEventBus: (id, opts) => {
      stream.id = id
      stream.opts = opts
      stream.isConnected = ref(false)
      return {
        connect: stream.connect, disconnect: stream.disconnect, isConnected: stream.isConnected,
        onEvent: (fn) => { stream.handlers.push(fn); return () => {} },
      }
    },
  }
})

import {
  ACTIVE_STATUSES, CHANGED_ELSEWHERE, KEY_PATTERN, PROJECT_GROUP_ORDER, capReached, groupProjects, limitOf, inFilter,
  linkItems, loadAllProjects, overdue, projectProblem, suggestKey, typedKey, useProjectEvents, workspaceCandidates,
  workspaceGroups,
} from '../src/composables/useProjects'

describe('the issue key', () => {
  it('is suggested from the name: initials, then the last word\'s consonants, its vowels, then X', () => {
    expect(suggestKey('Platform')).toBe('PLT')
    expect(suggestKey('Agent Core')).toBe('ACR')
    expect(suggestKey('Desktop App Team')).toBe('DAT')
    expect(suggestKey('Io')).toBe('IOX')
    expect(suggestKey('ai')).toBe('AIX')
    expect(suggestKey('')).toBe('XXX')
    expect(suggestKey()).toBe('XXX')
    expect(suggestKey('42 & !')).toBe('XXX')
  })

  it('keeps three capital letters of what is typed', () => {
    expect(typedKey('pl-t9x')).toBe('PLT')
    expect(typedKey()).toBe('')
    expect(KEY_PATTERN.test('PLT')).toBe(true)
    expect(KEY_PATTERN.test('PL')).toBe(false)
  })
})

describe('the list', () => {
  const p = (name, status, extra = {}) => ({ id: name, name, status, ...extra })
  const projects = [p('Ops', 'ongoing'), p('Docs', 'backlog'), p('Done', 'completed'), p('Old', 'archived'), p('Ship it', 'blocked'), p('No', 'rejected')]

  it('shows archived projects only under Archived, and finished ones only under All', () => {
    expect(inFilter(p('a', 'archived'), 'archived')).toBe(true)
    expect(inFilter(p('a', 'ongoing'), 'archived')).toBe(false)
    expect(inFilter(p('a', 'archived'), 'all')).toBe(false)
    expect(inFilter(p('a', 'completed'), 'all')).toBe(true)
    expect(inFilter(p('a', 'completed'), 'active')).toBe(false)
    for (const s of ACTIVE_STATUSES) expect(inFilter(p('a', s), 'active')).toBe(true)
  })

  it('groups by status, most alive first, and searches names ignoring case', () => {
    expect(groupProjects(projects).map((g) => g.status)).toEqual(['ongoing', 'blocked', 'backlog'])
    expect(groupProjects(projects, 'all').map((g) => g.status)).toEqual(['ongoing', 'blocked', 'backlog', 'completed', 'rejected'])
    expect(groupProjects(projects, 'archived')).toEqual([{ status: 'archived', projects: [projects[3]] }])
    expect(groupProjects(projects, 'all', '  DO ')).toEqual([
      { status: 'backlog', projects: [projects[1]] }, { status: 'completed', projects: [projects[2]] },
    ])
    expect(groupProjects()).toEqual([])
  })

  it('reds a past target only while the project is being worked on', () => {
    const now = new Date('2026-12-07T12:00:00')
    expect(overdue(p('a', 'ongoing', { targetDate: '2026-12-01' }), now)).toBe(true)
    expect(overdue(p('a', 'ongoing', { targetDate: '2027-01-01' }), now)).toBe(false)
    expect(overdue(p('a', 'completed', { targetDate: '2026-12-01' }), now)).toBe(false)
    expect(overdue(null, now)).toBe(false)
    expect(overdue(p('a', 'ongoing', { targetDate: '2000-01-01' }))).toBe(true)
  })

  it('says which cap is reached, if any', () => {
    expect(capReached({ maxProjects: 8, projectCount: 8, maxActiveProjects: 20, activeProjectCount: 8 })).toBe('projects')
    expect(capReached({ maxProjects: 8, projectCount: 3, maxActiveProjects: 3, activeProjectCount: 3 })).toBe('active')
    expect(capReached({ maxProjects: 8, projectCount: 3, maxActiveProjects: 3, activeProjectCount: 2 })).toBe('')
    expect(capReached({ maxProjects: 0, projectCount: 3, maxActiveProjects: 0, activeProjectCount: 3 })).toBe('')
    expect(capReached()).toBe('')
  })

  it('names a cap in the right number, as the server does', () => {
    expect(limitOf(1, 'active projects')).toBe('1 active project')
    expect(limitOf(2, 'projects')).toBe('2 projects')
    expect(limitOf(0, 'projects')).toBe('0 projects')
  })

  it('reads every page, naming every status, since the API reads `all` as no filter', async () => {
    const pages = [
      { projects: [p('a', 'ongoing')], caps: { maxProjects: 8 }, nextCursor: 'c1' },
      { nextCursor: '' },
    ]
    const api = { searchProjects: vi.fn(async () => pages.shift()) }
    expect(await loadAllProjects(api, 't1')).toEqual({ projects: [p('a', 'ongoing')], caps: { maxProjects: 8 } })
    expect(api.searchProjects.mock.calls).toEqual([
      ['t1', { status: PROJECT_GROUP_ORDER.join(','), limit: 50, cursor: '' }],
      ['t1', { status: PROJECT_GROUP_ORDER.join(','), limit: 50, cursor: 'c1' }],
    ])
    expect(api.searchProjects.mock.calls[0][1].status).not.toContain('all')
  })
})

describe('a refused change', () => {
  it('names a lost version, else the server\'s words with a capital', () => {
    expect(projectProblem({ status: 409, conflict: true })).toBe(CHANGED_ELSEWHERE)
    expect(projectProblem({ status: 409, message: 'that key is taken' })).toBe('That key is taken')
    expect(projectProblem({ status: 429, message: 'this team has reached its limit of 8 projects' })).toBe('This team has reached its limit of 8 projects')
    expect(projectProblem(null)).toBe('Something went wrong')
  })
})

describe('a project\'s links and workspaces', () => {
  it('draws a Pano doc by its id and anything else by its URL', () => {
    const by = { userId: 'u1' }
    expect(linkItems([
      { id: 'l1', docId: 'd1', title: 'Plan', addedBy: by },
      { id: 'l2', url: 'https://x.test', title: 'X', addedBy: by },
    ])).toEqual([
      { id: 'l1', kind: 'pano', targetId: 'd1', title: 'Plan', addedBy: by },
      { id: 'l2', kind: 'url', url: 'https://x.test', title: 'X', addedBy: by },
    ])
    expect(linkItems()).toEqual([])
  })

  it('keeps who found a link in a task\'s reply, and the task, and nothing of the kind for one added by hand', () => {
    const by = { userId: 'u1' }
    expect(linkItems([
      { id: 'l1', url: 'https://x.test', title: 'X', addedBy: by, source: 'auto', agent: 'codex', workspace: 'api', fromTaskTitle: 'Fix it' },
      { id: 'l2', docId: 'd1', title: 'Plan', addedBy: by, source: 'auto' },
      { id: 'l3', url: 'https://y.test', title: 'Y', addedBy: by, source: 'manual', agent: 'codex' },
    ])).toEqual([
      { id: 'l1', kind: 'url', url: 'https://x.test', title: 'X', addedBy: by, found: true, agent: 'codex', workspace: 'api', fromTask: 'Fix it' },
      { id: 'l2', kind: 'pano', targetId: 'd1', title: 'Plan', addedBy: by, found: true, agent: '', workspace: '', fromTask: '' },
      { id: 'l3', kind: 'url', url: 'https://y.test', title: 'Y', addedBy: by },
    ])
  })

  it('puts each team workspace on one row, with each owner once, by name', () => {
    const ada = { userId: 'a' }
    const bea = { userId: 'b' }
    const groups = workspaceGroups([
      { workspaceId: 'w1', teamWorkspaceId: 't1', sharedName: 'web', owner: ada },
      { workspaceId: 'w2', teamWorkspaceId: 't1', sharedName: 'web', owner: bea },
      { workspaceId: 'w3', teamWorkspaceId: 't1', sharedName: 'web', owner: ada },
      { workspaceId: 'w4', sharedName: 'api', owner: bea },
      { workspaceId: 'w5', name: 'cli', owner: ada },
    ])
    expect(groups.map((g) => [g.name, g.owners.map((o) => o.userId), g.workspaces.length])).toEqual([
      ['api', ['b'], 1], ['cli', ['a'], 1], ['web', ['a', 'b'], 3],
    ])
    expect(workspaceGroups([{ workspaceId: 'w6', name: 'solo' }])[0].owners).toEqual([undefined])
    expect(workspaceGroups()).toEqual([])
  })

  it('offers only my workspaces whose tasks the team sees, no fork, none already on it', () => {
    const mine = { userId: 7 }
    const all = [
      { id: 'w1', owner: mine, tasks: true },
      { id: 'w2', owner: mine, tasks: false },
      { id: 'w3', owner: mine, tasks: true, forkOfId: 'w1' },
      { id: 'w4', owner: { userId: 8 }, tasks: true },
      { id: 'w5', owner: mine, tasks: true },
      { id: 'w6', tasks: true },
    ]
    expect(workspaceCandidates(all, '7', [{ workspaceId: 'w5' }]).map((w) => w.id)).toEqual(['w1'])
    expect(workspaceCandidates()).toEqual([])
  })
})

describe('live updates', () => {
  beforeEach(() => {
    stream.handlers = []
    stream.connect = vi.fn(() => { stream.isConnected.value = true })
    stream.disconnect = vi.fn()
  })

  const host = (setup) => {
    const app = createApp({ setup() { setup(); return () => h('div') } })
    app.mount(document.createElement('div'))
    return app
  }
  const send = (ev) => stream.handlers.forEach((fn) => fn(ev))

  it('reloads on a change to one of the team\'s projects, on the account stream, unbuffered', async () => {
    const reload = vi.fn()
    const w = host(() => useProjectEvents(() => 't1', reload))
    await nextTick()
    expect(stream.id).toBe('')
    expect(stream.opts).toEqual({ buffer: false })
    expect(stream.connect).toHaveBeenCalled()
    // The first open is the page's own read: no reload for it.
    expect(reload).not.toHaveBeenCalled()

    send({ type: 'team.project.created', teamId: 't1', payload: { id: 'p1' } })
    expect(reload).toHaveBeenCalledWith(expect.objectContaining({ type: 'project.created' }))
    reload.mockClear()
    send({ type: 'team.project.updated', teamId: 't2', payload: { id: 'p1' } })
    send({ type: 'team.updated', teamId: 't1' })
    send({ type: 'task.created' })
    expect(reload).not.toHaveBeenCalled()

    // A drop and a reconnect: what was missed is read again.
    stream.isConnected.value = false
    await nextTick()
    stream.isConnected.value = true
    await nextTick()
    expect(reload).toHaveBeenCalledWith(null)

    w.unmount()
    expect(stream.disconnect).toHaveBeenCalled()
  })

  it('keeps only its project\'s changes when given one', async () => {
    const reload = vi.fn()
    host(() => useProjectEvents(() => 't1', reload, { projectId: () => 'p1' }))
    await nextTick()
    send({ type: 'team.project.updated', teamId: 't1', payload: { id: 'p2' } })
    expect(reload).not.toHaveBeenCalled()
    send({ type: 'team.project.updated', teamId: 't1', payload: { id: 'p1' } })
    send({ type: 'team.project.updated', teamId: 't1' })
    expect(reload).toHaveBeenCalledTimes(2)
  })
})

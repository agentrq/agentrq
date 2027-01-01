// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'
import { createApp, h, reactive } from 'vue'

const serverOrigin = vi.fn()
const fetchUser = vi.fn()
vi.mock('../src/api', () => ({ serverOrigin: (...args) => serverOrigin(...args), fetchUser: () => fetchUser() }))
// addOnFixture.js's "boards", whose board pages the panel lists with the issues while it is on.
vi.mock('../addons/index.js', async () => ({ default: [(await import('./addOnFixture.js')).boards] }))

const { default: TaskLinksPanel } = await import('../src/components/TaskLinksPanel.vue')
const { panelLinkFromEvent } = await import('../src/composables/useMarkdownLinks')

const settle = () => new Promise((resolve) => setTimeout(resolve, 0))
const mounted = []

function mount(task, { taskId = 't1', pinned = false, panoDocs, ...linked } = {}) {
  const state = reactive({ task, panoDocs, linked, followed: 0 })
  const el = document.createElement('div')
  document.body.appendChild(el)
  const app = createApp({
    render: () => h(TaskLinksPanel, { task: state.task, taskId, pinned, panoDocs: state.panoDocs, ...state.linked, onFollow: () => state.followed++ }),
  })
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', { 'data-to': p.to }, slots.default?.()) })
  app.directive('click-outside', {})
  mounted.push(app)
  app.mount(el)
  const q = (id) => el.querySelector(`[data-testid="${id}"]`)
  return { el, state, q }
}

beforeEach(() => {
  serverOrigin.mockReset()
  serverOrigin.mockResolvedValue(window.location.origin)
  fetchUser.mockReset()
  fetchUser.mockResolvedValue({ addons: [] })
})

afterEach(() => {
  while (mounted.length) mounted.pop().unmount()
  document.body.innerHTML = ''
})

const task = {
  body: 'Fixes https://github.com/agentrq/agentrq/pull/1099',
  messages: [{ text: '[Roadmap](/pano/d1), [Login](/workspaces/w1/tasks/t2), https://example.com/docs' }],
}

describe('TaskLinksPanel', () => {
  it('hides itself when the task has no links', async () => {
    const { el } = mount({ body: 'nothing to see', messages: [] })
    await settle()
    expect(el.querySelector('[data-testid="task-links"]')).toBeNull()
  })

  it('shows a one-line bar with the count and the labels', async () => {
    const { q } = mount(task)
    await settle()
    expect(q('task-links-count').textContent.trim()).toBe('4')
    expect(q('task-links-summary').textContent).toBe('· agentrq#1099 · Roadmap · Login · docs')
    expect(q('task-links').hasAttribute('data-pinned')).toBe(false)
    expect(q('task-links-body')).toBeNull()
    expect(q('task-links-toggle').textContent).toContain('Links')
    expect(q('task-links-toggle').hasAttribute('title')).toBe(false)
  })

  it('opens to the links by group, routing in-app links and opening the rest in a new tab', async () => {
    const { q, state } = mount(task)
    await settle()
    q('task-links-toggle').click()
    await settle()
    expect(q('task-links-toggle').getAttribute('aria-expanded')).toBe('true')
    expect(state.followed).toBe(0)

    const pr = q('task-links-pr').querySelector('a')
    expect(pr.textContent.trim()).toBe('#1099agentrq')
    expect(pr.getAttribute('href')).toBe('https://github.com/agentrq/agentrq/pull/1099')
    expect(pr.getAttribute('target')).toBe('_blank')
    expect(pr.querySelector('[data-testid="task-links-github"]')).not.toBeNull()
    expect(q('task-links-pano').querySelector('a').getAttribute('data-to')).toBe('/pano/d1')
    expect(q('task-links-task').querySelector('a').getAttribute('data-to')).toBe('/workspaces/w1/tasks/t2')
    const external = q('task-links-external').querySelector('a')
    expect(external.getAttribute('href')).toBe('https://example.com/docs')
    expect(external.getAttribute('rel')).toBe('noopener noreferrer')
    expect(external.querySelector('[data-testid="task-links-title"]').textContent).toBe('docs')
    expect(external.querySelector('[data-testid="task-links-site"]').textContent).toBe('example.com')

    for (const kind of ['pr', 'pano', 'task', 'external']) q(`task-links-${kind}`).querySelector('a').click()
    expect(state.followed).toBe(4)

    q('task-links-toggle').click()
    await settle()
    expect(q('task-links-body')).toBeNull()
  })

  it('pinned, starts open as a note listing the links one under another, and folds to its icon and count', async () => {
    const { q, el } = mount(task, { pinned: true })
    await settle()
    expect(q('task-links').getAttribute('data-pinned')).toBe('true')
    expect(q('task-links-toggle').getAttribute('aria-expanded')).toBe('true')
    expect(q('task-links-summary')).toBeNull()
    expect(q('task-links-pr').querySelector('ul').className).toContain('flex-col')
    expect(el.querySelectorAll('[data-testid="task-links-body"] li')).toHaveLength(4)
    expect(q('task-links').className).toContain('w-52')
    expect(q('task-links-toggle').textContent).toContain('Links')
    q('task-links-toggle').click()
    await settle()
    expect(q('task-links-body')).toBeNull()
    expect(q('task-links-count').textContent.trim()).toBe('4')
    expect(q('task-links').className).not.toContain('w-52')
    expect(q('task-links-toggle').textContent.trim()).toBe('4')
    expect(q('task-links-toggle').getAttribute('title')).toBe('Links')
    expect(q('task-links-toggle').querySelectorAll('svg')).toHaveLength(1)
  })

  it('opens its web links in the desktop side panel, as a message\'s own links do', async () => {
    const { q } = mount(task, { pinned: true })
    await settle()
    const opened = []
    const listen = (event) => opened.push(panelLinkFromEvent(event))
    document.addEventListener('click', listen)
    try {
      for (const kind of ['pr', 'external']) q(`task-links-${kind}`).querySelector('a').click()
    } finally {
      document.removeEventListener('click', listen)
    }
    expect(opened).toEqual(['https://github.com/agentrq/agentrq/pull/1099', 'https://example.com/docs'])
  })

  it('names an external link by its title, the site beside it, and only once for a site\'s root', async () => {
    const { q } = mount({ messages: [{ text: '[Pricing plans](https://www.example.com/p?id=7) and https://example.org/' }] }, { pinned: true })
    await settle()
    const [titled, root] = q('task-links-external').querySelectorAll('a')
    expect(titled.textContent.trim()).toBe('Pricing plansexample.com')
    expect(titled.getAttribute('title')).toBe('https://www.example.com/p?id=7')
    expect(root.textContent.trim()).toBe('example.org')
    expect(root.querySelector('[data-testid="task-links-site"]')).toBeNull()
  })

  it('shows an issue as a short GitHub chip, like a pull request', async () => {
    const { q, state } = mount({ body: 'Closes https://github.com/agentrq/agentrq/issues/1447', messages: [] })
    await settle()
    expect(q('task-links-summary').textContent).toBe('· agentrq#1447')
    q('task-links-toggle').click()
    await settle()
    const issue = q('task-links-issue').querySelector('a')
    expect(issue.textContent.trim()).toBe('#1447agentrq')
    expect(issue.getAttribute('href')).toBe('https://github.com/agentrq/agentrq/issues/1447')
    expect(issue.getAttribute('target')).toBe('_blank')
    expect(issue.querySelector('[data-testid="task-links-github"]')).not.toBeNull()
    issue.click()
    expect(state.followed).toBe(1)
  })

  it('lists an add-on\'s page that is on with the issues, routed in the app', async () => {
    fetchUser.mockResolvedValue({ addons: ['boards'] })
    const { q, state } = mount({ body: `See [Crash on save](${window.location.origin}/teams/tm1/boards/B-42) and https://github.com/agentrq/agentrq/issues/1447`, messages: [] })
    await settle()
    expect(q('task-links-summary').textContent).toBe('· Crash on save · agentrq#1447')
    q('task-links-toggle').click()
    await settle()
    const [board, issue] = q('task-links-issue').querySelectorAll('a')
    expect(board.getAttribute('data-to')).toBe('/teams/tm1/boards/B-42')
    // Like the GitHub issue beside it: the mark, the key, then its title muted and cut first.
    expect(board.querySelector('[data-testid="task-links-agentrq"]')).not.toBeNull()
    expect(issue.querySelector('[data-testid="task-links-github"]')).not.toBeNull()
    expect(board.querySelector('[data-testid="task-links-code"]').textContent).toBe('B-42')
    const name = board.querySelector('[data-testid="task-links-name"]')
    expect(name.textContent).toBe('Crash on save')
    expect(name.className).toContain('truncate')
    expect(name.className).toContain('text-gray-400')
    expect(board.querySelector('[data-testid="task-links-title"]')).toBeNull()
    board.click()
    expect(state.followed).toBe(1)
  })

  it('shows a marked page with no title by its key alone, and one by an opaque id by its title', async () => {
    fetchUser.mockResolvedValue({ addons: ['boards'] })
    const { q, state } = mount({ body: `${window.location.origin}/teams/tm1/boards/B-7`, messages: [] })
    await settle()
    q('task-links-toggle').click()
    await settle()
    const chip = q('task-links-issue').querySelector('a')
    expect(chip.querySelector('[data-testid="task-links-code"]').textContent).toBe('B-7')
    expect(chip.querySelector('[data-testid="task-links-name"]')).toBeNull()
    expect(chip.textContent.trim()).toBe('B-7')
    // An opaque id says nothing, so the title leads, cut when long.
    state.task = { body: `[Website](${window.location.origin}/teams/tm1/lanes/0kP3aRt7Qwz)`, messages: [] }
    await settle()
    const lane = q('task-links-project').querySelector('a')
    expect(lane.querySelector('[data-testid="task-links-agentrq"]')).not.toBeNull()
    expect(lane.querySelector('[data-testid="task-links-code"]')).toBeNull()
    expect(lane.querySelector('[data-testid="task-links-title"]').textContent).toBe('Website')
    expect(lane.querySelector('[data-testid="task-links-title"]').className).toContain('truncate')
  })

  it('titles a marked issue first mentioned by its bare URL from a later titled link', async () => {
    fetchUser.mockResolvedValue({ addons: ['boards'] })
    const url = `${window.location.origin}/teams/tm1/boards/B-7`
    const { q } = mount({ body: url, messages: [{ text: `[Login fails](${url})` }] })
    await settle()
    q('task-links-toggle').click()
    await settle()
    const chips = q('task-links-issue').querySelectorAll('a')
    expect(chips).toHaveLength(1)
    expect(chips[0].querySelector('[data-testid="task-links-code"]').textContent).toBe('B-7')
    expect(chips[0].querySelector('[data-testid="task-links-name"]').textContent).toBe('Login fails')
  })

  it('titles a marked project first mentioned by its bare URL from a later titled link', async () => {
    fetchUser.mockResolvedValue({ addons: ['boards'] })
    const url = `${window.location.origin}/teams/tm1/lanes/0kP3aRt7Qwz`
    const { q } = mount({ body: url, messages: [{ text: `[Website](${url})` }] })
    await settle()
    q('task-links-toggle').click()
    await settle()
    const chips = q('task-links-project').querySelectorAll('a')
    expect(chips).toHaveLength(1)
    expect(chips[0].querySelector('[data-testid="task-links-code"]')).toBeNull()
    expect(chips[0].querySelector('[data-testid="task-links-title"]').textContent).toBe('Website')
  })

  it('redraws an add-on\'s page once the add-on has read its name', async () => {
    fetchUser.mockResolvedValue({ addons: ['boards'] })
    const names = reactive({})
    const { boards } = await import('./addOnFixture.js')
    const lane = boards.linkPaths[1]
    lane.name = (m) => names[m[2]] || ''
    try {
      const { q } = mount({ body: `${window.location.origin}/teams/tm1/lanes/0kP3aRt7Qwz`, messages: [] })
      await settle()
      q('task-links-toggle').click()
      await settle()
      const chip = q('task-links-project').querySelector('a')
      expect(chip.querySelector('[data-testid="task-links-code"]').textContent).toBe('0kP3aRt7Qwz')
      names['0kP3aRt7Qwz'] = 'Website'
      await settle()
      // A title cut short is read on hover.
      expect(chip.getAttribute('title')).toBe('Website')
      expect(chip.querySelector('[data-testid="task-links-code"]')).toBeNull()
      expect(chip.querySelector('[data-testid="task-links-title"]').textContent).toBe('Website')
    } finally {
      delete lane.name
    }
  })

  it('lists an add-on\'s page as any other while the add-on is off', async () => {
    const { q } = mount({ body: `${window.location.origin}/teams/tm1/boards/B-42`, messages: [] })
    await settle()
    expect(q('task-links-issue')).toBeNull()
    expect(q('task-links-summary').textContent).toBe('· B 42')
  })

  it('shows an Actions run as a short GitHub chip, like a pull request', async () => {
    const { q, state } = mount({ body: 'CI: https://github.com/agentrq/agentrq/actions/runs/19734520384/job/56', messages: [] })
    await settle()
    expect(q('task-links-summary').textContent).toBe('· agentrq#19734520384')
    q('task-links-toggle').click()
    await settle()
    const run = q('task-links-run').querySelector('a')
    expect(run.textContent.trim()).toBe('#19734520384agentrq')
    expect(run.getAttribute('href')).toBe('https://github.com/agentrq/agentrq/actions/runs/19734520384/job/56')
    expect(run.getAttribute('target')).toBe('_blank')
    expect(run.querySelector('[data-testid="task-links-github"]')).not.toBeNull()
    expect(q('task-links-run').textContent).toContain('Actions')
    run.click()
    expect(state.followed).toBe(1)
  })

  it('shows a GitLab merge request, issue and pipeline with the GitLab mark, a merge request as !number', async () => {
    const { q } = mount({ body: 'https://gitlab.com/a/proj/-/merge_requests/12 https://gitlab.com/a/proj/-/issues/3 https://gitlab.com/a/proj/-/pipelines/45', messages: [] })
    await settle()
    expect(q('task-links-summary').textContent).toBe('· proj!12 · proj#3 · proj#45')
    q('task-links-toggle').click()
    await settle()
    for (const [kind, text] of [['pr', '!12proj'], ['issue', '#3proj'], ['run', '#45proj']]) {
      const chip = q(`task-links-${kind}`).querySelector('a')
      expect(chip.textContent.trim()).toBe(text)
      expect(chip.getAttribute('target')).toBe('_blank')
      expect(chip.querySelector('[data-testid="task-links-gitlab"]')).not.toBeNull()
      expect(chip.querySelector('[data-testid="task-links-github"]')).toBeNull()
    }
  })

  it('shows Jira, Linear and Sentry issues and a Slack message with their marks, opening in a new tab', async () => {
    const { q, state } = mount({
      body: '[Login fails](https://acme.atlassian.net/browse/ENG-42) https://linear.app/acme/issue/ENG-7/fix-redirect https://acme.sentry.io/issues/4821/ https://acme.slack.com/archives/C1/p2',
      messages: [],
    })
    await settle()
    expect(q('task-links-summary').textContent).toBe('· Login fails · ENG-7 · 4821 · acme message')
    q('task-links-toggle').click()
    await settle()
    const issues = [...q('task-links-issue').querySelectorAll('a')]
    expect(issues.map((a) => a.textContent.trim())).toEqual(['ENG-42Login fails', 'ENG-7fix redirect', '4821acme'])
    for (const [chip, mark] of [[issues[0], 'jira'], [issues[1], 'linear'], [issues[2], 'sentry']]) {
      expect(chip.querySelector(`[data-testid="task-links-${mark}"] path`).getAttribute('d')).toBeTruthy()
      expect(chip.getAttribute('target')).toBe('_blank')
    }
    expect(issues[0].getAttribute('href')).toBe('https://acme.atlassian.net/browse/ENG-42')
    const slack = q('task-links-external').querySelector('a')
    expect(slack.querySelector('[data-testid="task-links-slack"]')).not.toBeNull()
    expect(slack.querySelector('[data-testid="task-links-code"]')).toBeNull()
    expect(slack.querySelector('[data-testid="task-links-title"]').textContent).toBe('acme message')
    expect(slack.getAttribute('href')).toBe('https://acme.slack.com/archives/C1/p2')
    slack.click()
    expect(state.followed).toBe(1)
  })

  it('shows the number first and the repository on the right, cutting only a long repository name', async () => {
    const { q } = mount({ body: 'https://github.com/agentrq/a-very-long-repository-name/pull/12', messages: [] })
    await settle()
    expect(q('task-links-summary').textContent).toBe('· a-very-long-repository-name#12')
    q('task-links-toggle').click()
    await settle()
    const number = q('task-links-pr').querySelector('[data-testid="task-links-number"]')
    expect(number.textContent).toBe('#12')
    expect(number.className).toContain('shrink-0')
    const repo = number.nextElementSibling
    expect(repo.getAttribute('data-testid')).toBe('task-links-repo')
    expect(repo.textContent).toBe('a-very-long-repository-name')
    expect(repo.className).toContain('truncate')
    expect(repo.className).toContain('ml-auto')
    // Centred on the icon by the glyphs, not the font's line box; the name keeps room for its descenders.
    expect(number.parentElement.className).toContain('[&>span]:[text-box:trim-both_cap_alphabetic]')
    expect(repo.className).toContain('py-1 -my-1')
  })

  it('lists the Pano docs linked to the task, though the conversation never names them', async () => {
    const { q, el, state } = mount({ body: 'nothing to see', messages: [] }, { panoDocs: [{ id: 'd5', title: 'Release plan' }] })
    await settle()
    expect(q('task-links-summary').textContent).toBe('· Release plan')
    q('task-links-toggle').click()
    await settle()
    expect(q('task-links-pano').querySelector('a').getAttribute('data-to')).toBe('/pano/d5')
    state.panoDocs = []
    await settle()
    expect(el.querySelector('[data-testid="task-links"]')).toBeNull()
  })

  it('counts links to the server as in-app ones in the desktop app, whose page origin is app://', async () => {
    serverOrigin.mockResolvedValue('https://app.agentrq.com')
    const { q } = mount({ body: 'https://app.agentrq.com/pano/d9' })
    await settle()
    expect(q('task-links-summary').textContent).toBe('· d9')
    q('task-links-toggle').click()
    await settle()
    expect(q('task-links-pano')).not.toBeNull()
  })

  it('keeps the page origin when the server address cannot be had', async () => {
    serverOrigin.mockRejectedValue(new Error('bridge disconnected'))
    const { q } = mount({ body: '[Roadmap](/pano/d1)' })
    await settle()
    q('task-links-toggle').click()
    await settle()
    expect(q('task-links-pano')).not.toBeNull()
  })

  it('lists the linked tasks first, counted once though the conversation links one too', async () => {
    const blockedBy = [{ id: 't2', workspaceId: 'w1', title: 'Login', status: 'ongoing' }]
    const blocks = [{ id: 't3', workspaceId: 'w1', title: 'Post', status: 'notstarted' }]
    const { q, state } = mount({ ...task, status: 'ongoing' }, { blockedBy, blocks })
    await settle()
    expect(q('task-links-count').textContent.trim()).toBe('5')
    expect(q('task-links-summary').textContent).toBe('· Needs 1 · Needed by 1 · agentrq#1099 · Roadmap · docs')
    q('task-links-toggle').click()
    await settle()
    expect(q('task-links-task')).toBeNull()
    expect([...q('task-links-body').children].map((g) => g.dataset.test || g.dataset.testid)).toEqual(['task-blocked-by', 'task-blocks', 'task-links-pr', 'task-links-pano', 'task-links-external'])
    q('task-links-body').querySelector('[data-test="blocker-chip"] a').click()
    expect(state.followed).toBe(1)
  })

  it('pinned with nothing to list, is folded to its icon until there is something, and then stays open', async () => {
    const { q, state } = mount({ status: 'notstarted' }, { pinned: true })
    await settle()
    expect(q('task-links-body')).toBeNull()
    expect(q('task-links-toggle').textContent.trim()).toBe('')
    expect(q('task-links-toggle').getAttribute('title')).toBe('Links')
    state.linked = { blockedBy: [{ id: 't2', workspaceId: 'w1', title: 'Login', status: 'ongoing' }] }
    await settle()
    expect(q('task-links-body')).not.toBeNull()
    // Taking the last one away leaves the place to add another.
    state.linked = { blockedBy: [] }
    await settle()
    expect(q('task-links-body')).not.toBeNull()
  })

  it('is there with no links while the task may still be made to wait, unless it is only read', async () => {
    const { q, el, state } = mount({ status: 'notstarted' })
    await settle()
    expect(q('task-links-count')).toBeNull()
    expect(q('task-links-summary').textContent).toBe('· None yet')
    q('task-links-toggle').click()
    await settle()
    expect(el.querySelector('[data-test="blocker-add"]')).not.toBeNull()
    state.linked = { readOnly: true }
    await settle()
    expect(q('task-links')).toBeNull()
  })
})

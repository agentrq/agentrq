// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest'
import { LINK_ICON, LINK_MARKS, classifyLink, groupLinks, linksInText, pathTitle, taskLinks } from '../src/composables/useTaskLinks'
import { GITHUB_MARK } from '../src/utils/githubConnect'
import { boards } from './addOnFixture'

const origin = 'https://app.agentrq.com'

describe('linksInText', () => {
  it('reads markdown links and bare URLs, but not URLs inside code', () => {
    const text = 'See https://github.com/a/b/pull/12. Also [the doc](/pano/d1) and `https://example.com/code`.'
    expect(linksInText(text)).toEqual([
      { href: 'https://github.com/a/b/pull/12', text: 'https://github.com/a/b/pull/12' },
      { href: '/pano/d1', text: 'the doc' },
    ])
  })

  it('returns nothing for empty text', () => {
    expect(linksInText('')).toEqual([])
    expect(linksInText(undefined)).toEqual([])
  })
})

describe('classifyLink', () => {
  it('recognises a GitHub pull request, and its files tab', () => {
    expect(classifyLink({ href: 'https://github.com/agentrq/agentrq/pull/1099/files' }, origin)).toEqual({
      kind: 'pr', key: 'agentrq/agentrq#1099', href: 'https://github.com/agentrq/agentrq/pull/1099/files', mark: 'github', owner: 'agentrq', repo: 'agentrq', sigil: '#', number: '1099', label: 'agentrq#1099',
    })
    expect(classifyLink({ href: 'https://www.github.com/a/b/pull/7' }, origin).kind).toBe('pr')
  })

  it('recognises a GitHub issue, and a comment on it', () => {
    expect(classifyLink({ href: 'https://github.com/agentrq/agentrq/issues/1447#issuecomment-1' }, origin)).toEqual({
      kind: 'issue', key: 'agentrq/agentrq#1447', href: 'https://github.com/agentrq/agentrq/issues/1447#issuecomment-1', mark: 'github', owner: 'agentrq', repo: 'agentrq', sigil: '#', number: '1447', label: 'agentrq#1447',
    })
  })

  it('recognises a GitHub Actions run, and a job or attempt inside it, as the run', () => {
    expect(classifyLink({ href: 'https://github.com/agentrq/agentrq/actions/runs/19734520384' }, origin)).toEqual({
      kind: 'run', key: 'agentrq/agentrq#19734520384', href: 'https://github.com/agentrq/agentrq/actions/runs/19734520384', mark: 'github', owner: 'agentrq', repo: 'agentrq', sigil: '#', number: '19734520384', label: 'agentrq#19734520384',
    })
    expect(classifyLink({ href: 'https://github.com/a/b/actions/runs/5/job/6' }, origin)).toMatchObject({ kind: 'run', key: 'a/b#5' })
    expect(classifyLink({ href: 'https://github.com/a/b/actions/runs/5/attempts/2' }, origin)).toMatchObject({ kind: 'run', key: 'a/b#5' })
  })

  it('recognises a GitLab merge request, issue and pipeline, on gitlab.com or its own host, under subgroups', () => {
    expect(classifyLink({ href: 'https://gitlab.com/gitlab-org/gitlab/-/merge_requests/123/diffs' }, origin)).toEqual({
      kind: 'pr', key: 'gitlab.com/gitlab-org/gitlab!123', href: 'https://gitlab.com/gitlab-org/gitlab/-/merge_requests/123/diffs', mark: 'gitlab', owner: 'gitlab-org', repo: 'gitlab', number: '123', sigil: '!', label: 'gitlab!123',
    })
    expect(classifyLink({ href: 'https://gitlab.com/a/b/-/issues/4#note_1' }, origin)).toMatchObject({ kind: 'issue', key: 'gitlab.com/a/b#4', mark: 'gitlab', label: 'b#4' })
    expect(classifyLink({ href: 'https://gitlab.com/a/b/-/work_items/5' }, origin)).toMatchObject({ kind: 'issue', label: 'b#5' })
    expect(classifyLink({ href: 'https://git.example.com/group/sub/proj/-/pipelines/678' }, origin)).toMatchObject({
      kind: 'run', key: 'git.example.com/group/sub/proj#678', owner: 'group/sub', repo: 'proj', number: '678', label: 'proj#678',
    })
  })

  it('treats any other GitLab page, and a job, as external', () => {
    expect(classifyLink({ href: 'https://gitlab.com/a/b/-/merge_requests' }, origin).kind).toBe('external')
    expect(classifyLink({ href: 'https://gitlab.com/a/b/-/issues/new' }, origin).kind).toBe('external')
    expect(classifyLink({ href: 'https://gitlab.com/a/b/-/jobs/9' }, origin).kind).toBe('external')
    expect(classifyLink({ href: 'https://gitlab.com/a/b' }, origin).kind).toBe('external')
  })

  it('recognises a Jira issue by its own page on any Jira, or opened in a Jira Cloud board or issue list', () => {
    expect(classifyLink({ href: 'https://acme.atlassian.net/browse/ENG-42' }, origin)).toEqual({
      kind: 'issue', key: 'jira acme.atlassian.net/ENG-42', href: 'https://acme.atlassian.net/browse/ENG-42', mark: 'jira', code: 'ENG-42', name: '', label: 'ENG-42',
    })
    expect(classifyLink({ href: 'https://jira.example.com/browse/OPS_2-7/', text: 'Disk full' }, origin)).toMatchObject({ kind: 'issue', key: 'jira jira.example.com/OPS_2-7', mark: 'jira', code: 'OPS_2-7', name: 'Disk full', label: 'Disk full' })
    expect(classifyLink({ href: 'https://jira.example.com/jira/browse/OPS-8' }, origin)).toMatchObject({ mark: 'jira', code: 'OPS-8' })
    expect(classifyLink({ href: 'https://acme.atlassian.net/jira/software/projects/ENG/boards/1?selectedIssue=ENG-43' }, origin)).toMatchObject({ mark: 'jira', code: 'ENG-43' })
    expect(classifyLink({ href: 'https://acme.atlassian.net/jira/software/c/projects/ENG/issues/ENG-44' }, origin)).toMatchObject({ mark: 'jira', code: 'ENG-44' })
  })

  it('treats any other Jira page as external', () => {
    expect(classifyLink({ href: 'https://acme.atlassian.net/jira/software/projects/ENG/boards/1' }, origin).kind).toBe('external')
    expect(classifyLink({ href: 'https://acme.atlassian.net/jira/software/projects/ENG/boards/1?selectedIssue=nope' }, origin).kind).toBe('external')
    expect(classifyLink({ href: 'https://acme.atlassian.net/browse/eng-42' }, origin).kind).toBe('external')
    // Off Jira Cloud only an issue's own page is read as one.
    expect(classifyLink({ href: 'https://example.com/projects/ENG/issues/ENG-44' }, origin).kind).toBe('external')
    expect(classifyLink({ href: 'https://example.com/board?selectedIssue=ENG-43' }, origin).kind).toBe('external')
  })

  it('recognises a Linear issue, titled by its slug until a link gives it one', () => {
    expect(classifyLink({ href: 'https://linear.app/acme/issue/ENG-12/fix-login-redirect' }, origin)).toEqual({
      kind: 'issue', key: 'linear linear.app/ENG-12', href: 'https://linear.app/acme/issue/ENG-12/fix-login-redirect', mark: 'linear', code: 'ENG-12', name: 'fix login redirect', label: 'ENG-12',
    })
    expect(classifyLink({ href: 'https://linear.app/acme/issue/eng-13', text: 'Crash' }, origin)).toMatchObject({ mark: 'linear', code: 'ENG-13', name: 'Crash', label: 'Crash' })
    expect(classifyLink({ href: 'https://linear.app/acme/issue/ENG-14/' }, origin)).toMatchObject({ code: 'ENG-14', name: '' })
    expect(classifyLink({ href: 'https://linear.app/acme/project/website-123' }, origin).kind).toBe('external')
    expect(classifyLink({ href: 'https://example.com/acme/issue/ENG-12' }, origin).kind).toBe('external')
  })

  it('recognises a Sentry issue on sentry.io or a Sentry of its own, its organisation beside the number', () => {
    expect(classifyLink({ href: 'https://acme.sentry.io/issues/4821/?project=1' }, origin)).toEqual({
      kind: 'issue', key: 'sentry acme.sentry.io/4821', href: 'https://acme.sentry.io/issues/4821/?project=1', mark: 'sentry', code: '4821', name: 'acme', label: '4821',
    })
    expect(classifyLink({ href: 'https://sentry.io/organizations/acme/issues/4822/events/abc/' }, origin)).toMatchObject({ mark: 'sentry', code: '4822', name: 'acme' })
    expect(classifyLink({ href: 'https://sentry.example.com/organizations/ops/issues/9', text: 'TypeError in login' }, origin)).toMatchObject({ mark: 'sentry', code: '9', name: 'TypeError in login', label: 'TypeError in login' })
  })

  it('treats any other Sentry page, and an issue path elsewhere, as external', () => {
    expect(classifyLink({ href: 'https://sentry.io/issues/4821/' }, origin).kind).toBe('external')
    expect(classifyLink({ href: 'https://acme.sentry.io/issues/' }, origin).kind).toBe('external')
    expect(classifyLink({ href: 'https://acme.sentry.io/performance/' }, origin).kind).toBe('external')
    expect(classifyLink({ href: 'https://example.com/issues/4821' }, origin).kind).toBe('external')
  })

  it('marks a Slack message or channel, external still, named by its workspace', () => {
    expect(classifyLink({ href: 'https://acme.slack.com/archives/C024BE91L/p1355517523000008' }, origin)).toEqual({
      kind: 'external', key: 'slack acme.slack.com/C024BE91L/p1355517523000008', href: 'https://acme.slack.com/archives/C024BE91L/p1355517523000008', mark: 'slack', code: '', name: '', label: 'acme message',
    })
    expect(classifyLink({ href: 'https://acme.slack.com/archives/C024BE91L' }, origin)).toMatchObject({ mark: 'slack', key: 'slack acme.slack.com/C024BE91L/', label: 'acme channel' })
    expect(classifyLink({ href: 'https://acme.slack.com/archives/C024BE91L/p1?thread_ts=1.2', text: 'the outage thread' }, origin)).toMatchObject({ mark: 'slack', label: 'the outage thread' })
    expect(classifyLink({ href: 'https://app.slack.com/client/T01/C02' }, origin)).toMatchObject({ mark: 'slack', label: 'Slack channel' })
    expect(classifyLink({ href: 'https://app.slack.com/client/T01/C02/thread/C02-1712345678.123456' }, origin)).toMatchObject({ mark: 'slack', label: 'Slack message' })
    expect(classifyLink({ href: 'https://acme.slack.com/' }, origin)).toMatchObject({ kind: 'external', label: 'acme.slack.com' })
    expect(classifyLink({ href: 'https://acme.slack.com/' }, origin).mark).toBeUndefined()
    expect(classifyLink({ href: 'https://example.com/archives/C024BE91L' }, origin).mark).toBeUndefined()
  })

  it('treats any other GitHub page as external', () => {
    expect(classifyLink({ href: 'https://github.com/a/b/issues' }, origin)).toMatchObject({ kind: 'external', label: 'issues', site: 'github.com' })
    expect(classifyLink({ href: 'https://github.com/a/b/issues/new' }, origin).kind).toBe('external')
    expect(classifyLink({ href: 'https://github.com/a/b/actions' }, origin).kind).toBe('external')
    expect(classifyLink({ href: 'https://github.com/a/b/actions/workflows/ci.yml' }, origin).kind).toBe('external')
  })

  it('recognises tasks on this server, absolute or relative, in both route shapes', () => {
    expect(classifyLink({ href: `${origin}/workspaces/w1/tasks/t2`, text: 'Fix login' }, origin))
      .toEqual({ kind: 'task', key: 'w1/t2', to: '/workspaces/w1/tasks/t2', taskId: 't2', label: 'Fix login' })
    expect(classifyLink({ href: '/tasks/ongoing/w1/t3/' }, origin)).toMatchObject({ kind: 'task', key: 'w1/t3', label: 't3' })
    expect(classifyLink({ href: '/workspaces/w1/tasks/new' }, origin).kind).toBe('external')
  })

  it('recognises Pano docs on this server, but not its new or chat pages', () => {
    expect(classifyLink({ href: '/pano/d1?x=1#top', text: 'Roadmap' }, origin))
      .toEqual({ kind: 'pano', key: 'd1', to: '/pano/d1?x=1#top', label: 'Roadmap' })
    expect(classifyLink({ href: `${origin}/pano/d2`, text: `${origin}/pano/d2` }, origin)).toMatchObject({ kind: 'pano', label: 'd2' })
    expect(classifyLink({ href: '/pano/new' }, origin).kind).toBe('external')
    expect(classifyLink({ href: '/pano/chat' }, origin).kind).toBe('external')
  })

  it('reads an add-on\'s page by its path, team included, and only when one is given', () => {
    const paths = boards.linkPaths
    expect(classifyLink({ href: `${origin}/teams/tm1/boards/B-42/`, text: 'Crash on save' }, origin, paths))
      .toEqual({ kind: 'issue', key: 'tm1/B-42', to: '/teams/tm1/boards/B-42/', label: 'Crash on save', mark: 'agentrq', code: 'B-42', name: 'Crash on save' })
    expect(classifyLink({ href: '/teams/tm1/boards/B-42' }, origin, paths)).toMatchObject({ label: 'B-42', code: 'B-42', name: '' })
    // A bare key linked in a message is its own text: no title to show after it.
    expect(classifyLink({ href: '/teams/tm1/boards/B-42', text: 'B-42' }, origin, paths)).toMatchObject({ label: 'B-42', code: 'B-42', name: '' })
    // Without a mark it is named by its title alone.
    expect(classifyLink({ href: '/teams/tm1/boards/B-42', text: 'Crash' }, origin, [{ ...paths[0], mark: undefined }]))
      .toEqual({ kind: 'issue', key: 'tm1/B-42', to: '/teams/tm1/boards/B-42', label: 'Crash' })
    // Not its path, or no add-on: a page like any other.
    expect(classifyLink({ href: '/teams/tm1/boards/b-42' }, origin, paths).kind).toBe('external')
    expect(classifyLink({ href: '/boards/B-42' }, origin, paths).kind).toBe('external')
    expect(classifyLink({ href: '/teams/tm1/boards/B-42' }, origin).kind).toBe('external')
    // Another server's is not this one's page.
    expect(classifyLink({ href: 'https://other.example/teams/tm1/boards/B-42' }, origin, paths).kind).toBe('external')
  })

  it('names an add-on\'s page as the add-on knows it, before the link\'s text', () => {
    const names = { 'B-42': 'Crash on save', '0kP3aRt7Qwz': 'Website' }
    const paths = [{ ...boards.linkPaths[0], pattern: /^\/teams\/([^/]+)\/boards\/([^/]+)\/?$/, name: (m) => names[m[2]] || '' }]
    // A bare URL, a bare key and a link written otherwise all take the page's name.
    for (const text of [undefined, 'B-42', 'this issue']) {
      expect(classifyLink({ href: '/teams/tm1/boards/B-42', text }, origin, paths)).toMatchObject({ code: 'B-42', name: 'Crash on save', label: 'Crash on save' })
    }
    // An opaque id gives way to it.
    expect(classifyLink({ href: '/teams/tm1/boards/0kP3aRt7Qwz' }, origin, paths)).toMatchObject({ code: '', name: 'Website', label: 'Website' })
    // Until the add-on knows it, the link's text stands in.
    expect(classifyLink({ href: '/teams/tm1/boards/B-7', text: 'Login' }, origin, paths)).toMatchObject({ code: 'B-7', name: 'Login', label: 'Login' })
    expect(classifyLink({ href: '/teams/tm1/boards/0mQ4bSu8Rxa' }, origin, paths)).toMatchObject({ code: '0mQ4bSu8Rxa', name: '', label: '0mQ4bSu8Rxa' })
    // A name that throws is as one not known yet.
    const broken = [{ ...paths[0], name: () => { throw new Error('not loaded') } }]
    expect(classifyLink({ href: '/teams/tm1/boards/B-7', text: 'Login' }, origin, broken)).toMatchObject({ name: 'Login', label: 'Login' })
  })

  it('treats a task path on another server as external', () => {
    expect(classifyLink({ href: 'https://other.example/workspaces/w1/tasks/t2' }, origin))
      .toMatchObject({ kind: 'external', label: 't2', site: 'other.example' })
  })

  it('labels an external link by its text, or a name from its path, beside its site', () => {
    expect(classifyLink({ href: 'https://example.com/', text: '' }, origin)).toMatchObject({ label: 'example.com', site: 'example.com' })
    expect(classifyLink({ href: 'https://example.com/a', text: ' Docs ' }, origin)).toMatchObject({ label: 'Docs', site: 'example.com' })
    expect(classifyLink({ href: 'https://www.example.com/guides/prompt-caching.html?x=1#top' }, origin))
      .toMatchObject({ label: 'prompt caching', site: 'example.com' })
    expect(classifyLink({ href: 'https://example.com/a/b/', text: 'https://example.com/a/b/' }, origin).label).toBe('b')
  })
})

describe('groupLinks', () => {
  it('puts links already read in the panel\'s groups and order, each keeping its own order', () => {
    const links = [
      { kind: 'task', key: 'a' }, { kind: 'issue', key: 'b' }, { kind: 'pr', key: 'c' }, { kind: 'issue', key: 'd' },
    ]
    expect(groupLinks(links)).toEqual({
      total: 4,
      groups: [
        { kind: 'pr', label: 'Pull requests', links: [links[2]] },
        { kind: 'issue', label: 'Issues', links: [links[1], links[3]] },
        { kind: 'task', label: 'Tasks', links: [links[0]] },
      ],
    })
    expect(groupLinks([])).toEqual({ total: 0, groups: [] })
  })

  it('draws a host\'s link with its mark, any other with the chain', () => {
    expect(LINK_MARKS.github).toBe(GITHUB_MARK)
    expect(LINK_MARKS.gitlab).toMatch(/^m23\.6004/)
    expect(Object.keys(LINK_MARKS)).toEqual(['github', 'gitlab', 'agentrq', 'jira', 'linear', 'sentry', 'slack'])
    for (const path of Object.values(LINK_MARKS)) expect(path).toMatch(/^[Mm][\d.]/)
    expect(LINK_ICON).toMatch(/^M13\.828/)
  })
})

describe('pathTitle', () => {
  it('reads the last part of a path as words', () => {
    expect(pathTitle('/')).toBe('')
    expect(pathTitle('')).toBe('')
    expect(pathTitle('/docs/Getting_Started')).toBe('Getting Started')
    expect(pathTitle('/wiki/Caf%C3%A9+au+lait')).toBe('Café au lait')
    expect(pathTitle('/a/index.php')).toBe('index')
    expect(pathTitle('/a/--')).toBe('--')
    expect(pathTitle('/a/%E0%A4%A')).toBe('%E0%A4%A')
    expect(pathTitle('/blog/release-notes-2024')).toBe('release notes 2024')
    expect(pathTitle('/acme/Release-checklist-2f9c1e7d8a6b4c3d9e0f1a2b3c4d5e6f')).toBe('Release checklist')
  })

  it('names an id by the part before it', () => {
    expect(pathTitle('/issues/4821')).toBe('issues 4821')
    expect(pathTitle('/sales-orders/550e8400-e29b-41d4-a716-446655440000/')).toBe('sales orders 550e8400-e29b-41d4-a716-446655440000')
    expect(pathTitle('/commit/3c32a4589f0e1b2c')).toBe('commit 3c32a4589f0e1b2c')
    expect(pathTitle('/4821')).toBe('4821')
    expect(pathTitle('/abcdefghijklmnop')).toBe('abcdefghijklmnop')
  })

  it('skips what is not a web link, and what is not a URL at all', () => {
    expect(classifyLink({ href: 'mailto:hi@example.com' }, origin)).toBeNull()
    expect(classifyLink({ href: 'file:///tmp/plan.md' }, origin)).toBeNull()
    expect(classifyLink({ href: 'https://[bad' }, origin)).toBeNull()
  })
})

describe('taskLinks', () => {
  const kinds = (result) => result.groups.map((g) => [g.kind, g.links.map((l) => l.label)])

  it('groups the body and messages, de-duplicated, leaving out the task itself', () => {
    const task = {
      body: 'Ship https://github.com/agentrq/agentrq/pull/12 and read [Roadmap](/pano/d1).',
      messages: [
        { text: 'Opened https://github.com/agentrq/agentrq/pull/12 again, see https://example.com/x' },
        { text: `Related: [Login](${origin}/workspaces/w1/tasks/t2), this one ${origin}/workspaces/w1/tasks/t1` },
        { text: 'mailto:hi@example.com and [Roadmap again](/pano/d1)' },
        {},
      ],
    }
    const result = taskLinks(task, { origin, taskId: 't1' })
    expect(result.total).toBe(4)
    expect(kinds(result)).toEqual([
      ['pr', ['agentrq#12']],
      ['pano', ['Roadmap']],
      ['task', ['Login']],
      ['external', ['x']],
    ])
    expect(result.groups[0].label).toBe('Pull requests')
  })

  it('lists the Pano docs linked to the task first, by title, mentioned or not', () => {
    const task = { body: `Read [${origin}/pano/d2](${origin}/pano/d2) and [Roadmap](/pano/d1).` }
    const panoDocs = [{ id: 'd2', title: 'Spec' }, { id: 'd3', title: '' }, { id: 'd2', title: 'Spec again' }]
    const result = taskLinks(task, { origin, panoDocs })
    expect(kinds(result)).toEqual([['pano', ['Spec', 'd3', 'Roadmap']]])
    expect(result.groups[0].links[0]).toEqual({ kind: 'pano', key: 'd2', to: '/pano/d2', label: 'Spec' })
    expect(taskLinks({}, { origin, panoDocs: [{ id: 'd4', title: 'Plan' }] }).total).toBe(1)
  })

  it('labels pull requests and issues by repository and number, each in its own group', () => {
    const task = { body: 'https://github.com/a/front/pull/1 fixes https://github.com/a/back/issues/2 and https://github.com/a/back/issues/2' }
    const result = taskLinks(task, { origin })
    expect(kinds(result)).toEqual([['pr', ['front#1']], ['issue', ['back#2']]])
    expect(result.groups[1].label).toBe('Issues')
  })

  it('leads a marked page with its key, unless the key is an opaque id and the page has a title', () => {
    const paths = [{ kind: 'project', pattern: /^\/teams\/([^/]+)\/projects\/([^/]+)\/?$/, mark: 'agentrq' }]
    expect(classifyLink({ href: '/teams/tm1/projects/0kP3aRt7Qwz', text: 'Website' }, origin, paths)).toMatchObject({ mark: 'agentrq', code: '', label: 'Website' })
    expect(classifyLink({ href: '/teams/tm1/projects/0kP3aRt7Qwz' }, origin, paths)).toMatchObject({ code: '0kP3aRt7Qwz', name: '', label: '0kP3aRt7Qwz' })
    expect(classifyLink({ href: '/teams/tm1/projects/web', text: 'Website' }, origin, paths)).toMatchObject({ code: 'web', name: 'Website' })
  })

  it('lists an add-on\'s pages in the group it names, once each, titled by a later mention', () => {
    const task = { body: `https://github.com/a/back/issues/2 then ${origin}/teams/tm1/boards/B-7`, messages: [{ text: `[Login fails](/teams/tm1/boards/B-7/)` }] }
    const result = taskLinks(task, { origin, linkPaths: boards.linkPaths })
    expect(kinds(result)).toEqual([['issue', ['back#2', 'Login fails']]])
    expect(result.groups[0].links[1]).toMatchObject({ key: 'tm1/B-7', to: '/teams/tm1/boards/B-7' })
    expect(kinds(taskLinks(task, { origin }))).toEqual([['issue', ['back#2']], ['external', ['B 7', 'Login fails']]])
  })

  it('lists Actions runs after issues, a run and its jobs once, apart from a pull request of the same number', () => {
    const task = {
      body: 'https://github.com/a/back/actions/runs/7/job/70 failed on https://github.com/a/back/pull/7',
      messages: [{ text: 'Rerun: https://github.com/a/back/actions/runs/7 and https://github.com/a/back/issues/3' }],
    }
    const result = taskLinks(task, { origin })
    expect(kinds(result)).toEqual([['pr', ['back#7']], ['issue', ['back#3']], ['run', ['back#7']]])
    expect(result.groups[2].label).toBe('Actions')
    expect(result.groups[2].links[0].href).toBe('https://github.com/a/back/actions/runs/7/job/70')
  })

  it('groups GitLab merge requests, issues and pipelines with GitHub\'s, apart from a GitHub repository of the same name', () => {
    const task = {
      body: 'https://gitlab.com/a/back/-/merge_requests/7 and https://github.com/a/back/pull/7',
      messages: [{ text: 'https://gitlab.com/a/back/-/pipelines/9 for https://gitlab.com/a/back/-/issues/3, https://gitlab.com/a/back/-/merge_requests/7/diffs' }],
    }
    expect(kinds(taskLinks(task, { origin }))).toEqual([['pr', ['back!7', 'back#7']], ['issue', ['back#3']], ['run', ['back#9']]])
  })

  it('lists Jira, Linear and Sentry issues with the rest, and a Slack message among external links, each once', () => {
    const task = {
      body: 'https://acme.atlassian.net/browse/ENG-1 https://linear.app/acme/issue/ENG-1 https://acme.sentry.io/issues/7/',
      messages: [{ text: 'https://acme.slack.com/archives/C1/p2 [Login fails](https://acme.atlassian.net/browse/ENG-1) https://acme.slack.com/archives/C1/p2' }],
    }
    const result = taskLinks(task, { origin })
    expect(kinds(result)).toEqual([['issue', ['Login fails', 'ENG-1', '7']], ['external', ['acme message']]])
    expect(result.groups[0].links[0]).toMatchObject({ mark: 'jira', code: 'ENG-1', name: 'Login fails' })
  })

  it('names a link by the first title any mention gives it, though a bare mention came first', () => {
    const task = {
      body: `See https://example.com/guide-v2 and ${origin}/workspaces/w1/tasks/t2`,
      messages: [
        { text: '[the guide](https://example.com/guide-v2) and [Login](/workspaces/w1/tasks/t2)' },
        { text: '[old name](https://example.com/guide-v2)' },
      ],
    }
    expect(kinds(taskLinks(task, { origin }))).toEqual([['task', ['Login']], ['external', ['the guide']]])
  })

  it('reads the links in the text of an agent\'s card, and again when the card changes', () => {
    const message = {
      text: 'Shipped https://example.com/report-41',
      metadata: {
        type: 'a2ui',
        messages: [
          { createSurface: { surfaceId: 's', components: [
            { id: 'root', component: 'Column', children: ['t', 'b'] },
            { id: 't', component: 'Text', text: 'Read [the Q3 report](https://example.com/report-41)' },
            { id: 'b', component: 'Text', text: { path: '/link' } },
          ] } },
          { updateComponents: { components: [{ id: 'u', component: 'Text', text: 'and [the slides](https://example.com/s/9)' }] } },
          { updateDataModel: { path: '/link', value: '[Bound](https://example.com/bound)' } },
          null,
        ],
      },
    }
    const task = { messages: [message, { text: 'x', metadata: { messages: 'not a card' } }] }
    expect(kinds(taskLinks(task, { origin }))).toEqual([['external', ['the Q3 report', 'the slides']]])
    message.metadata = { type: 'a2ui', messages: [{ createSurface: { surfaceId: 's', components: [{ id: 't', component: 'Text', text: '[Final report](https://example.com/report-42)' }] } }] }
    expect(kinds(taskLinks(task, { origin }))).toEqual([['external', ['report 41', 'Final report']]])
  })

  it('has nothing for a task without links, or without a task', () => {
    expect(taskLinks({ body: 'no links here', messages: [] }, { origin })).toEqual({ total: 0, groups: [] })
    expect(taskLinks(null, { origin })).toEqual({ total: 0, groups: [] })
  })

  it('reads a message again only when its text changes', () => {
    const message = { text: 'https://example.com/a' }
    const first = taskLinks({ messages: [message] }, { origin }).groups[0].links[0]
    expect(taskLinks({ messages: [message] }, { origin }).groups[0].links[0]).toEqual(first)
    message.text = 'https://example.com/b https://example.com/c'
    expect(kinds(taskLinks({ messages: [message] }, { origin }))).toEqual([['external', ['b', 'c']]])
  })
})

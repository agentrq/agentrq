// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest'

import { buildTaskGroups, groupByDay, groupByNeed, groupByWorkspace, lastMessageOf, pendingOnHuman } from '../src/composables/useTaskGroups'
import { plainLine } from '../src/utils/plainLine'

const task = (props) => ({ id: Math.random().toString(36).slice(2), messages: [], ...props })
const titles = (groups) => groups.map((g) => g.title)
const titled = (groups, title) => groups.find((g) => g.title === title)

/** Orders cron tasks by a number parked on the schedule string, for legibility. */
const nextRunAt = (schedule) => new Date(Number(schedule))

describe('buildTaskGroups', () => {
  describe('the Scheduled page', () => {
    it('shows the section even when nothing is scheduled', () => {
      // The bug: the section was omitted when empty, so the page rendered an
      // entirely blank column — no heading, no count, no "none found" card,
      // while every other list page showed one.
      const groups = buildTaskGroups([task({ status: 'ongoing' })], 'scheduled', { nextRunAt })

      expect(titles(groups)).toEqual(['Scheduled'])
      expect(titled(groups, 'Scheduled').tasks).toEqual([])
    })

    it('shows the section with nothing at all in the list', () => {
      const groups = buildTaskGroups([], 'scheduled', { nextRunAt })

      expect(titles(groups)).toEqual(['Scheduled'])
    })

    it('orders what is scheduled by which fires next', () => {
      const soon = task({ status: 'cron', cronSchedule: '200' })
      const later = task({ status: 'cron', cronSchedule: '900' })

      const groups = buildTaskGroups([later, soon], 'scheduled', { nextRunAt })

      expect(titled(groups, 'Scheduled').tasks).toEqual([soon, later])
    })

    it('asks about a missed task with when it was missed', () => {
      const missed = task({ status: 'cron', cronSchedule: '900', missedAt: '100' })
      const soon = task({ status: 'cron', cronSchedule: '200' })

      const groups = buildTaskGroups([soon, missed], 'scheduled', {
        nextRunAt: (cronSchedule, missedAt) => nextRunAt(missedAt || cronSchedule),
      })

      expect(titled(groups, 'Scheduled').tasks).toEqual([missed, soon])
    })

    it('keeps the given order when it cannot tell when they run', () => {
      const a = task({ status: 'cron', cronSchedule: '900' })
      const b = task({ status: 'cron', cronSchedule: '200' })

      expect(titled(buildTaskGroups([a, b], 'scheduled'), 'Scheduled').tasks).toEqual([a, b])
    })
  })

  describe('the Active page', () => {
    it('keeps Scheduled out of the way when nothing is scheduled', () => {
      // Here it is one section among several, so an empty one is noise. This
      // is the behaviour the Scheduled page was wrongly inheriting.
      const groups = buildTaskGroups([task({ status: 'ongoing' })], 'active', { nextRunAt })

      expect(titles(groups)).toEqual(['Ongoing', 'Not Started'])
    })

    it('brings Scheduled in once something is scheduled', () => {
      const groups = buildTaskGroups([task({ status: 'cron', cronSchedule: '1' })], 'active', {
        nextRunAt,
      })

      expect(titles(groups)).toEqual(['Ongoing', 'Not Started', 'Scheduled'])
    })

    it('shows Ongoing and Not Started even when both are empty', () => {
      expect(titles(buildTaskGroups([], 'active', { nextRunAt }))).toEqual([
        'Ongoing',
        'Not Started',
      ])
    })

    it('adds Blocked only when something is blocked', () => {
      expect(titles(buildTaskGroups([], 'active'))).not.toContain('Blocked')
      expect(titles(buildTaskGroups([task({ status: 'blocked' })], 'active'))).toContain('Blocked')
    })
  })

  describe('the other pages', () => {
    it('shows Completed empty, and Rejected only when there is one', () => {
      expect(titles(buildTaskGroups([], 'completed'))).toEqual(['Completed'])
      expect(titles(buildTaskGroups([task({ status: 'rejected' })], 'completed'))).toEqual([
        'Completed',
        'Rejected',
      ])
    })

    it('shows Action Required empty', () => {
      expect(titles(buildTaskGroups([], 'pending'))).toEqual(['Action Required'])
    })

    it('shows Ongoing on its own, without Not Started', () => {
      expect(titles(buildTaskGroups([], 'ongoing'))).toEqual(['Ongoing'])
    })

    it('shows Not Started on its own, without Ongoing', () => {
      expect(titles(buildTaskGroups([], 'notstarted'))).toEqual(['Not Started'])
    })

    it('treats a missing filter as the Active page', () => {
      expect(titles(buildTaskGroups([], undefined))).toEqual(['Ongoing', 'Not Started'])
      expect(titles(buildTaskGroups([], ''))).toEqual(['Ongoing', 'Not Started'])
    })

    it('survives being handed no task list at all', () => {
      expect(titles(buildTaskGroups(null, 'scheduled'))).toEqual(['Scheduled'])
      expect(titles(buildTaskGroups(undefined, 'completed'))).toEqual(['Completed'])
    })
  })
})

describe('pendingOnHuman', () => {
  it('counts a not-started task assigned to the person', () => {
    const mine = task({ status: 'notstarted', assignee: 'human' })

    expect(pendingOnHuman([mine, task({ status: 'notstarted', assignee: 'agent' })])).toEqual([mine])
  })

  it('counts a task waiting on a permission decision', () => {
    const waiting = task({
      status: 'ongoing',
      messages: [{ metadata: { type: 'permission_request', status: 'pending' } }],
    })
    const answered = task({
      status: 'ongoing',
      messages: [{ metadata: { type: 'permission_request', status: 'approved' } }],
    })

    expect(pendingOnHuman([waiting, answered])).toEqual([waiting])
  })

  it('ignores tasks that are already finished', () => {
    // A completed task with an unanswered permission request is history, not
    // something still being asked of anyone.
    const done = task({
      status: 'completed',
      messages: [{ metadata: { type: 'permission_request', status: 'pending' } }],
    })

    expect(pendingOnHuman([done, task({ status: 'rejected', assignee: 'human' })])).toEqual([])
  })

  it('copes with a task that has no messages', () => {
    expect(pendingOnHuman([task({ status: 'ongoing', messages: undefined })])).toEqual([])
  })
})

describe('the sections of a task list', () => {
  const at = (m) => `2026-12-30T12:${String(m).padStart(2, '0')}:00Z`
  const t = (id, status, more = {}) => ({ id, status, assignee: 'agent', workspaceId: 'w1', updatedAt: at(0), ...more })
  const ids = (sections) => Object.fromEntries(sections.map((s) => [s.id, s.tasks.map((x) => x.id)]))

  it('puts each task in the one section that says what it needs, the latest word first', () => {
    const tasks = [
      t('old', 'ongoing'), t('new', 'ongoing', { lastMessage: { at: at(9) } }), t('off', 'ongoing', { workspaceId: 'w2' }), t('held', 'blocked'),
      t('asks', 'ongoing', { lastMessage: { at: at(1), asks: true } }), t('mine', 'notstarted', { assignee: 'human' }),
      t('queued', 'notstarted'), t('nightly', 'cron'), t('undated', 'ongoing', { updatedAt: undefined }),
    ]
    expect(ids(groupByNeed([{ tasks }], (x) => x.workspaceId === 'w1'))).toEqual({
      needs: ['asks', 'mine'], stuck: ['off', 'held'], ongoing: ['new', 'old', 'undated'], notstarted: ['queued'], cron: ['nightly'],
    })
    expect(ids(groupByNeed([{ tasks: [t('a', 'ongoing'), t('odd', 'unheard-of')] }]))).toEqual({ ongoing: ['a'] })
  })

  it('lists finished tasks by the day they ended, the latest first', () => {
    const now = new Date(2026, 11, 30, 12)
    const ended = (id, days, hour = 9) => t(id, 'completed', { updatedAt: new Date(2026, 11, 30 - days, hour).toISOString() })
    const tasks = [t('undated', 'completed', { updatedAt: undefined }), ended('e', 7), ended('a', 0), ended('w', 6), ended('b', 0, 10), ended('y', 1, 23)]
    expect(ids(groupByDay([{ tasks }], now))).toEqual({ today: ['b', 'a'], yesterday: ['y'], week: ['w'], earlier: ['e', 'undated'] })
    expect(groupByDay([], now)).toEqual([])
    expect(groupByDay([{ tasks: [t('x', 'completed', { updatedAt: new Date().toISOString() })] }])[0].id).toBe('today')
  })

  it('puts a fork\'s tasks under its parent, and a workspace it does not know last', () => {
    const workspaces = [{ id: 'w1', name: 'ops' }, { id: 'f1', name: 'ops-one', forkOfId: 'w1' }, { id: 'w3', name: 'empty' }]
    const groups = groupByWorkspace([{ tasks: [t('gone', 'ongoing', { workspaceId: 'x' }), t('fork', 'ongoing', { workspaceId: 'f1' }), t('own', 'ongoing', { lastMessage: { asks: true } }), t('mine', 'notstarted', { assignee: 'human' })] }], workspaces)
    expect(ids(groups)).toEqual({ w1: ['mine', 'own', 'fork'], x: ['gone'] })
    expect(groups[1].workspace).toBe(null)
    const done = [t('first', 'completed'), t('last', 'rejected', { updatedAt: at(5) })]
    expect(ids(groupByWorkspace([{ tasks: done }]))).toEqual({ w1: ['last', 'first'] })
  })

  it('reads a live task\'s last word from its messages, past what the agent reports of itself', () => {
    const m = (text, more = {}) => ({ sender: 'agent', text, createdAt: at(1), ...more })
    expect(lastMessageOf({ messages: [m('Which one? \n'), m('900 tokens', { metadata: { type: 'usage' } })] })).toEqual({ by: 'agent', text: 'Which one? \n', at: at(1), asks: true })
    expect(lastMessageOf({ messages: [m('Pick?', { metadata: { type: 'elicitation_request' } })] }).asks).toBe(false)
    expect(lastMessageOf({ messages: [m(undefined)] }).asks).toBe(false)
    expect([lastMessageOf({}), lastMessageOf({ messages: [] })]).toEqual([null, null])
    // The newest is the agent's usage: the last word the page knew stays.
    const known = { by: 'agent', text: 'On it' }
    expect(lastMessageOf({ lastMessage: known, messages: [m('900 tokens', { metadata: { type: 'usage' } })] })).toEqual(known)
  })

  it('writes markdown as one line of words', () => {
    expect(plainLine('## Done\n\n- **PR** [#12](https://x.test/12)\n```sh\nmake `it`\n```\n> ~~no~~')).toBe('Done PR #12 make it no')
    expect([plainLine(), plainLine('a_b * c')]).toEqual(['', 'a_b * c'])
  })
})

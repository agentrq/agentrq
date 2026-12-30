// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi } from 'vitest';
import { findBlockers, mayWait, repeats, waitingLabel, mayChangeLinks } from '../src/composables/useTaskBlockers';

const task = (id, over = {}) => ({ id, title: `Task ${id}`, status: 'notstarted', ...over });
const ids = (tasks) => tasks.map((t) => t.id);

describe('which tasks wait', () => {
  it('lets only a task that has not started change what it waits on', () => {
    expect(['notstarted', 'cron', 'paused', 'ongoing', 'blocked', 'completed', 'rejected'].filter((status) => mayWait({ status })))
      .toEqual(['notstarted', 'cron', 'paused']);
    expect(mayWait(null)).toBe(false);
  });

  it('tells a repeating schedule from a one-time one', () => {
    expect(repeats({ cronSchedule: '0 9 * * *' })).toBe(true);
    expect(repeats({ cronSchedule: '0 9 1 5 *' })).toBe(false);
    expect(repeats({})).toBe(false);
    expect(repeats(undefined)).toBe(false);
  });

  it('counts the tasks only while they hold it back', () => {
    expect(waitingLabel(task('a', { waitingOn: 2 }))).toBe('Waiting on 2');
    expect(waitingLabel(task('a', { waitingOn: 0 }))).toBe('');
    expect(waitingLabel(task('a'))).toBe('');
    // Started by hand, it waits no more.
    expect(waitingLabel(task('a', { waitingOn: 2, status: 'ongoing' }))).toBe('');
  });
});

describe('the tasks to offer', () => {
  const from = (over = {}) => ({ recent: [], exclude: [], searchSaved: vi.fn(async () => null), lookUp: vi.fn(async () => null), ...over });

  it('leaves out the ones ended, repeating or already chosen', async () => {
    const sources = from({
      exclude: ['mine'],
      recent: [task('mine'), task('a'), task('done', { status: 'completed' }), task('daily', { status: 'cron', cronSchedule: '0 9 * * *' }), task('once', { status: 'cron', cronSchedule: '0 9 1 5 *' })],
    });
    expect(ids(await findBlockers('', sources))).toEqual(['a', 'once']);
    expect(sources.searchSaved).not.toHaveBeenCalled();
    expect(sources.lookUp).not.toHaveBeenCalled();
  });

  it('adds what only this device knows, each once, up to the limit', async () => {
    const sources = from({ recent: [task('a'), task('b')], searchSaved: async () => [task('b'), task('c'), task('d')] });
    expect(ids(await findBlockers('task', sources))).toEqual(['a', 'b', 'c', 'd']);
    expect(ids(await findBlockers('task', sources, 3))).toEqual(['a', 'b', 'c']);
  });

  it('looks a whole ID up when nothing else has it', async () => {
    const found = from({ lookUp: vi.fn(async () => task('0oQpbQExdwI')) });
    expect(ids(await findBlockers(' 0oQpbQExdwI ', found))).toEqual(['0oQpbQExdwI']);
    expect(found.lookUp).toHaveBeenCalledWith('0oQpbQExdwI');
    expect(await findBlockers('0oQpbQExdwI', from())).toEqual([]);
  });
});

it('reads the links again for what may have changed them, and for nothing else', () => {
  const may = (type, payload) => mayChangeLinks({ type, payload }, 't', ['a']);
  expect(may('task.updated', { id: 't' })).toBe(true);
  expect(may('status.updated', { id: 'a' })).toBe(true);
  expect(may('task.deleted', { id: 'a' })).toBe(true);
  // One that waits on something may have just begun to wait on this one.
  expect(may('task.created', { id: 'z', waitingOn: 1 })).toBe(true);
  expect(may('task.updated', { id: 'z', waitingOn: 0 })).toBe(false);
  expect(may('task.updated', { id: 'z' })).toBe(false);
  expect(may('task.deleted', { id: 'z' })).toBe(false);
  expect(may('reply.received', { id: 't' })).toBe(false);
  expect(may('task.updated')).toBe(false);
  expect(may('task.deleted')).toBe(false);
});

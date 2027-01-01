// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What the sidebar says of each workspace, from the task overview: its dot, its
 * counts, the one task it is on, and how often that is read again.
 */

import { describe, it, expect, vi } from 'vitest';
import { coalesce, currentTask, indexOverview, nextOrLastTask, sidebarActivity, workspaceDot } from '../src/composables/useWorkspaceOverview';

const settle = () => new Promise((r) => setTimeout(r, 30));

describe('indexOverview', () => {
  it('is the overview by workspace, tolerating missing parts', () => {
    const index = indexOverview({ workspaces: [{ workspaceId: 'a', counts: { ongoing: 1 }, tasks: [{ id: 't' }] }, { workspaceId: 'b' }] });
    expect(index.get('a')).toEqual({ counts: { ongoing: 1 }, tasks: [{ id: 't' }] });
    expect(index.get('b')).toEqual({ counts: {}, tasks: [] });
    expect(indexOverview(undefined).size).toBe(0);
  });
});

describe('coalescing reloads', () => {
  it('runs once for a burst, then once more for what arrived during it', async () => {
    let release;
    const reload = vi.fn(() => new Promise((r) => { release = r; }));
    const run = coalesce(reload);
    const first = run();
    expect(run()).toBe(first);
    run();
    expect(reload).toHaveBeenCalledTimes(1);
    release();
    await settle();
    expect(reload).toHaveBeenCalledTimes(2);
    release();
    await first;
    run();
    expect(reload).toHaveBeenCalledTimes(3);
    release();
  });

  it('logs a failed reload and keeps going', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {});
    const run = coalesce(async () => { throw new Error('down'); });
    await run();
    expect(error).toHaveBeenCalledWith('Refreshing the workspaces overview failed:', expect.any(Error));
    error.mockRestore();
  });
});

describe('sidebarActivity', () => {
  it('marks the most urgent: waiting on the person, then blocked, then ongoing', () => {
    expect(sidebarActivity({ pending: 1, blocked: 1, ongoing: 2 })).toEqual({
      tone: 'pending',
      dot: 'bg-yellow-400 shadow-[0_0_8px_rgba(250,204,21,0.4)]',
      label: 'Waiting on you',
      queued: 0,
    });
    expect(sidebarActivity({ blocked: 1, ongoing: 1 })).toEqual({
      tone: 'blocked',
      dot: 'bg-red-500 shadow-[0_0_8px_rgba(239,68,68,0.4)]',
      label: 'Blocked',
      queued: 0,
    });
    expect(sidebarActivity({ ongoing: 1, queued: 3 }, true)).toEqual({
      tone: 'ongoing',
      dot: 'bg-green-500 shadow-[0_0_8px_rgba(34,197,94,0.4)] animate-pulse',
      label: 'Task ongoing',
      queued: 3,
    });
    expect(sidebarActivity({ ongoing: 1, queued: 3 }, false)).toEqual({
      tone: 'ongoing',
      dot: 'bg-red-500 shadow-[0_0_8px_rgba(239,68,68,0.4)] animate-pulse',
      label: 'Task ongoing',
      queued: 3,
    });
  });

  it('marks nothing without such tasks', () => {
    expect(sidebarActivity({ ongoing: 0, notstarted: 2, completed: 4 })).toEqual({ tone: null, dot: '', label: '', queued: 0 });
    expect(sidebarActivity()).toEqual({ tone: null, dot: '', label: '', queued: 0 });
  });
});

describe('workspaceDot', () => {
  it('is the activity mark when there is one', () => {
    expect(workspaceDot({ pending: 1 }, true)).toEqual({ dot: 'bg-yellow-400 shadow-[0_0_8px_rgba(250,204,21,0.4)]', label: 'Waiting on you' });
    expect(workspaceDot({ ongoing: 1 }, true)).toEqual({ dot: 'bg-green-500 shadow-[0_0_8px_rgba(34,197,94,0.4)] animate-pulse', label: 'Task ongoing' });
  });

  it('is otherwise the agent\'s state, without motion', () => {
    expect(workspaceDot({}, true)).toEqual({ dot: 'bg-green-500 dark:bg-green-400 shadow-[0_0_6px_rgba(34,197,94,0.4)]', label: 'Agent Online' });
    expect(workspaceDot(undefined, false)).toEqual({ dot: 'bg-gray-300 dark:bg-zinc-600', label: 'Agent Offline' });
  });
});

describe('currentTask', () => {
  it('is the ongoing task, else the blocked one, else none', () => {
    const [a, b, c] = ['ongoing', 'blocked', 'notstarted'].map((status) => ({ status }))
    expect(currentTask([b, a, c])).toBe(a)
    expect(currentTask([c, b])).toBe(b)
    expect(currentTask([c])).toBe(null)
    expect(currentTask()).toBe(null)
  })
})

describe('nextOrLastTask', () => {
  it('is the next not started task, else the last completed, past a rejected one, else none', () => {
    const [a, b, c, d] = ['notstarted', 'rejected', 'completed', 'completed'].map((status) => ({ status }))
    expect(nextOrLastTask([c, a, b])).toBe(a)
    expect(nextOrLastTask([b, c, d])).toBe(c)
    expect(nextOrLastTask([b])).toBe(null)
    expect(nextOrLastTask()).toBe(null)
  })
})

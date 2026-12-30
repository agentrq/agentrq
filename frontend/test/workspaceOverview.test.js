// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The workspaces page: forks under their parent's card, each card with its
 * first few Active tasks, two columns filled shortest-first, and the cards
 * kept current by the user's task events.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createApp, h, ref } from 'vue';
import { createPinia } from 'pinia';

const push = vi.fn();
vi.mock('vue-router', () => ({ useRouter: () => ({ push }), useRoute: () => ({ params: {}, query: {} }) }));

const fetchWorkspaces = vi.fn();
const fetchTaskOverview = vi.fn();
const recordTelemetry = vi.fn();
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchWorkspaces: (...args) => fetchWorkspaces(...args),
  fetchTaskOverview: (...args) => fetchTaskOverview(...args),
  recordTelemetry: (...args) => recordTelemetry(...args),
  fetchGlobalTaskStats: async () => ({}),
  fetchUserStats: async () => ({}),
}));

// One stream the tests can push events into, and see opened and closed.
const handlers = new Set();
const connected = ref(false);
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({
    connect: () => { connected.value = true; },
    disconnect: () => { connected.value = false; },
    onEvent: (fn) => { handlers.add(fn); return () => handlers.delete(fn); },
    isConnected: connected,
  }),
}));
const emit = (event) => handlers.forEach((fn) => fn(event));

import WorkspaceView from '../src/views/WorkspaceView.vue';
import WorkspaceOverviewCard from '../src/components/WorkspaceOverviewCard.vue';
import {
  OVERVIEW_TASKS,
  coalesce,
  currentTask,
  countChips,
  sidebarActivity,
  workspaceDot,
  filterWorkspaceGroups,
  groupWorkspaces,
  indexOverview,
  isFinished,
  splitIntoColumns,
  workspaceMatches,
} from '../src/composables/useWorkspaceOverview';

const settle = () => new Promise((r) => setTimeout(r, 30));

describe('grouping workspaces into cards', () => {
  const api = { id: 'a', name: 'api' };
  const docs = { id: 'd', name: 'api-docs', forkOfId: 'a' };
  const wp10 = { id: 'w', name: 'tauri-wp10', forkOfId: 'a' };
  const landing = { id: 'l', name: 'landing', description: 'The marketing SITE' };
  const orphan = { id: 'o', name: 'orphan', forkOfId: 'gone' };

  it('puts each fork under its parent, in list order', () => {
    expect(groupWorkspaces([docs, api, landing, wp10])).toEqual([
      { workspace: api, forks: [docs, wp10] },
      { workspace: landing, forks: [] },
    ]);
  });

  it('keeps a fork whose parent is not listed as a card of its own', () => {
    expect(groupWorkspaces([orphan])).toEqual([{ workspace: orphan, forks: [] }]);
  });

  it('matches a name or a description, ignoring case', () => {
    expect(workspaceMatches(landing, 'site')).toBe(true);
    expect(workspaceMatches(landing, 'LAND')).toBe(true);
    expect(workspaceMatches(api, 'site')).toBe(false);
  });

  it('keeps every card when nothing is searched', () => {
    const groups = groupWorkspaces([api, docs, landing]);
    expect(filterWorkspaceGroups(groups, '')).toEqual(groups.map((g) => ({ ...g, dimmed: false })));
  });

  it('keeps a matching parent with all its forks, and a dimmed one for the forks that match', () => {
    const groups = groupWorkspaces([api, docs, wp10, landing]);
    expect(filterWorkspaceGroups(groups, 'api')).toEqual([{ workspace: api, forks: [docs, wp10], dimmed: false }]);
    expect(filterWorkspaceGroups(groups, 'wp10')).toEqual([{ workspace: api, forks: [wp10], dimmed: true }]);
    expect(filterWorkspaceGroups(groups, 'nothing')).toEqual([]);
  });

  it('fills the shortest column first, counting a card with its forks', () => {
    const g = (id, forks = 0) => ({ workspace: { id }, forks: Array.from({ length: forks }, (_, i) => ({ id: `${id}${i}` })) });
    const cols = splitIntoColumns([g('a', 2), g('b'), g('c'), g('d'), g('e')], 2);
    expect(cols.map((c) => c.map((x) => x.workspace.id))).toEqual([['a', 'e'], ['b', 'c', 'd']]);
    expect(splitIntoColumns([g('a'), g('b')], 1)).toEqual([[g('a'), g('b')]]);
  });
});

describe('a card\'s numbers', () => {
  it('indexes the overview by workspace, tolerating missing parts', () => {
    const index = indexOverview({ workspaces: [{ workspaceId: 'a', counts: { ongoing: 1 }, tasks: [{ id: 't' }] }, { workspaceId: 'b' }] });
    expect(index.get('a')).toEqual({ counts: { ongoing: 1 }, tasks: [{ id: 't' }] });
    expect(index.get('b')).toEqual({ counts: {}, tasks: [] });
    expect(indexOverview(undefined).size).toBe(0);
  });

  it('shows the counts that are not zero, what needs the person first', () => {
    const chips = countChips({ ongoing: 2, notstarted: 0, scheduled: 1, pending: 1, completed: 9 });
    expect(chips.map((c) => [c.key, c.count, c.short])).toEqual([
      ['pending', 1, 'Action'],
      ['ongoing', 2, 'Ongoing'],
      ['scheduled', 1, 'Scheduled'],
    ]);
    expect(countChips()).toEqual([]);
  });

  it('greys only the finished', () => {
    expect(isFinished({ status: 'rejected' })).toBe(true);
    expect(isFinished({ status: 'blocked' })).toBe(false);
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

// ---- Mounted ----------------------------------------------------------------

let app;
let el;

function mountComponent(component, props = {}) {
  el = document.createElement('div');
  document.body.appendChild(el);
  app = createApp({ render: () => h(component, props) });
  app.use(createPinia());
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', {}, slots.default?.()) });
  app.directive('click-outside', {});
  app.mount(el);
  return settle();
}

const $$ = (sel) => [...el.querySelectorAll(sel)];
const text = (node) => node.textContent.replace(/\s+/g, ' ').trim();
// The template compiler drops the space between sibling tags, so a row reads
// as its parts joined.
const row = (node) => [...node.children].map(text).filter(Boolean).join(' ');
// The page opens on the Simple tab; the tasks are on the Detailed one.
const openTab = async (label) => {
  $$('label').find((b) => text(b) === label).click();
  await settle();
};
const card = (name) => $$('[data-test="workspace-card"]').find((c) => text(c.querySelector('h3')) === name);

const minutesAgo = (n) => new Date(Date.now() - n * 60000).toISOString();
const task = (id, status, extra = {}) => ({ id, workspaceId: 'a', title: `task ${id}`, status, assignee: 'agent', updatedAt: minutesAgo(5), ...extra });

beforeEach(() => {
  app?.unmount();
  el?.remove();
  app = null;
  localStorage.clear();
  handlers.clear();
  push.mockReset();
  recordTelemetry.mockReset();
  fetchWorkspaces.mockReset();
  fetchTaskOverview.mockReset();
  fetchTaskOverview.mockResolvedValue({ workspaces: [] });
});

afterEach(() => {
  app?.unmount();
  app = null;
});

describe('a workspace card', () => {
  it('shows the counts, the first tasks with their time, and no count of the rest', async () => {
    const opened = vi.fn();
    const openedTask = vi.fn();
    await mountComponent(WorkspaceOverviewCard, {
      workspace: { id: 'a', name: 'My Api', agentConnected: false },
      overview: {
        counts: { pending: 1, ongoing: 2, notstarted: 5, scheduled: 1 },
        tasks: [task('1', 'ongoing'), task('2', 'blocked'), task('3', 'notstarted'), task('4', 'cron', { cronSchedule: '0 9 * * *' }), task('5', 'completed')],
      },
      onOpen: opened,
      onOpenTask: openedTask,
    });

    expect(text(el.querySelector('h3'))).toBe('my-api');
    expect(text(el)).toContain('Agent Offline');
    expect($$('[data-test="count-chip"]').map(text)).toEqual(['1Action', '2Ongoing', '5To do', '1Scheduled']);
    const rows = $$('[data-test="preview-task"]');
    expect(rows).toHaveLength(OVERVIEW_TASKS);
    expect(row(rows[0])).toBe('task 1 5m ago');
    expect(row(rows[2])).toBe('task 3 5m ago');
    expect(el.querySelector('[data-test="more-tasks"]')).toBeNull();

    rows[1].click();
    expect(openedTask).toHaveBeenCalledWith(expect.objectContaining({ id: '2' }));
    expect(opened).not.toHaveBeenCalled();
    el.querySelector('[data-test="workspace-card"]').click();
    expect(opened).toHaveBeenCalledOnce();
  });

  it('says that a paused schedule is paused, not when it runs next', async () => {
    await mountComponent(WorkspaceOverviewCard, {
      workspace: { id: 'a', name: 'api', agentConnected: true },
      overview: { counts: { scheduled: 1 }, tasks: [task('1', 'paused', { cronSchedule: '0 9 * * *' })] },
    });
    expect(row($$('[data-test="preview-task"]')[0])).toBe('task 1 Paused');
  });

  it('on a phone shows three tasks, bare numbers and no status words', async () => {
    await mountComponent(WorkspaceOverviewCard, {
      workspace: { id: 'a', name: 'api', agentConnected: true },
      overview: { counts: { ongoing: 4 }, tasks: [task('1', 'ongoing'), task('2', 'ongoing'), task('3', 'ongoing'), task('4', 'ongoing')] },
      narrow: true,
    });
    expect($$('[data-test="count-chip"]').map(text)).toEqual(['4']);
    expect($$('[data-test="preview-task"]').map(row)).toEqual(['task 1 5m ago', 'task 2 5m ago', 'task 3 5m ago']);
    expect(text(el)).toContain('Agent Live');
  });

  it('in the simple view shows the counts but no tasks', async () => {
    await mountComponent(WorkspaceOverviewCard, {
      workspace: { id: 'a', name: 'api' },
      overview: { counts: { ongoing: 1 }, tasks: [task('1', 'ongoing')] },
      simple: true,
    });
    expect($$('[data-test="count-chip"]').map(text)).toEqual(['1Ongoing']);
    expect($$('[data-test="preview-task"]')).toHaveLength(0);
    expect(text(el)).not.toContain('No active tasks');
  });

  it('says so when a workspace has nothing active, and marks a fork', async () => {
    await mountComponent(WorkspaceOverviewCard, {
      workspace: { id: 'f', name: 'api-fork', forkOfId: 'a', forkOf: { name: 'api' } },
      dimmed: true,
    });
    expect(text(el)).toContain('No active tasks');
    expect(el.querySelector('[data-test="card-fork"]').getAttribute('title')).toBe('Fork of api');
    expect(el.querySelector('[data-test="workspace-card"]').className).toContain('opacity-60');
  });
});

describe('a card\'s status dot', () => {
  const dot = () => el.querySelector('[data-test="card-status-dot"]');

  it('stays still for an idle online agent, and is grey for an offline one', async () => {
    await mountComponent(WorkspaceOverviewCard, { workspace: { id: 'a', name: 'api', agentConnected: true } });
    expect(dot().className).toContain('bg-green-500');
    expect(dot().className).not.toMatch(/animate-/);
    expect(dot().getAttribute('title')).toBe('Agent Online');
    app.unmount();
    await mountComponent(WorkspaceOverviewCard, { workspace: { id: 'a', name: 'api', agentConnected: false } });
    expect(dot().className).toContain('bg-gray-300');
    expect(dot().getAttribute('title')).toBe('Agent Offline');
  });

  it('pulses only while a task is ongoing', async () => {
    await mountComponent(WorkspaceOverviewCard, {
      workspace: { id: 'a', name: 'api', agentConnected: true },
      overview: { counts: { ongoing: 1 }, tasks: [] },
    });
    expect(dot().className).toContain('animate-pulse');
    expect(dot().getAttribute('title')).toBe('Task ongoing');
  });
});

describe('a card\'s agent line', () => {
  const live = (extra) => ({ id: 'a', name: 'api', agentConnected: true, ...extra });
  const agentLine = () => row(el.querySelector('h3').nextElementSibling);

  it('names the client and its model when the model cannot be changed from here', async () => {
    await mountComponent(WorkspaceOverviewCard, {
      workspace: live({ agentClient: { name: 'Claude Code' }, agentModels: { currentModel: 'opus', models: [{ id: 'opus', name: 'Opus' }] } }),
    });
    expect(agentLine()).toBe('Claude Code · Opus');
  });

  it('names a client that reports no model', async () => {
    await mountComponent(WorkspaceOverviewCard, { workspace: live({ agentClient: { name: 'Codex' } }) });
    expect(agentLine()).toBe('Codex');
  });

  it('offers the model and effort pickers, whose clicks do not open the workspace', async () => {
    const opened = vi.fn();
    await mountComponent(WorkspaceOverviewCard, {
      workspace: live({
        agentModels: { canSet: true, currentModel: 'opus', models: [{ id: 'opus', name: 'Opus' }, { id: 'sonnet', name: 'Sonnet' }] },
        agentEffort: { canSet: true, currentEffort: 'high', efforts: [{ id: 'high', name: 'High' }, { id: 'low', name: 'Low' }] },
      }),
      onOpen: opened,
    });
    const pickers = [...el.querySelector('h3').nextElementSibling.querySelectorAll(':scope > div.relative')];
    expect(pickers).toHaveLength(2);
    pickers.forEach((p) => p.click());
    expect(opened).not.toHaveBeenCalled();
  });

  it('shows a picker with nothing chosen yet, after a client', async () => {
    await mountComponent(WorkspaceOverviewCard, {
      workspace: live({ agentClient: { name: 'Gemini' }, agentModels: { canSet: true, models: [{ id: 'pro', name: 'Pro' }] } }),
    });
    expect(el.querySelector('h3').nextElementSibling.querySelectorAll(':scope > div.relative')).toHaveLength(1);
    expect(agentLine()).toMatch(/^Gemini ·/);
  });

  it('names a fork\'s parent as another workspace when the list does not say which', async () => {
    await mountComponent(WorkspaceOverviewCard, { workspace: { id: 'f', name: 'api-fork', forkOfId: 'a' } });
    expect(el.querySelector('[data-test="card-fork"]').getAttribute('title')).toBe('Fork of another workspace');
  });

  it('greys a finished task', async () => {
    await mountComponent(WorkspaceOverviewCard, {
      workspace: live({}),
      overview: { counts: {}, tasks: [task('1', 'completed')] },
    });
    expect(el.querySelector('[data-test="preview-task"] span:nth-child(2)').className).toContain('text-gray-500');
  });
});

describe('the workspaces page', () => {
  const workspaces = [
    { id: 'a', name: 'api' },
    { id: 'd', name: 'api-docs', forkOfId: 'a', forkOf: { name: 'api' } },
    { id: 'w', name: 'api-wp10', forkOfId: 'a', forkOf: { name: 'api' } },
    { id: 'l', name: 'landing' },
    { id: 's', name: 'supervisor' },
    { id: 'x', name: 'old', archivedAt: '2026-10-01T00:00:00Z' },
  ];

  it('lays the cards out in three columns with the forks under their parent', async () => {
    fetchWorkspaces.mockResolvedValue({ workspaces });
    fetchTaskOverview.mockResolvedValue({ workspaces: [{ workspaceId: 'a', counts: { ongoing: 1 }, tasks: [task('1', 'ongoing')] }] });
    await mountComponent(WorkspaceView);
    await openTab('Detailed');

    expect(connected.value).toBe(true);
    const columns = $$('[data-test="workspace-column"]');
    expect(columns).toHaveLength(3);
    const names = (node) => [...node.querySelectorAll('h3')].map(text);
    // The supervisor leads the list, and each card after it goes into the
    // shortest column: the parent with two forks beside it, then the next.
    expect(names(columns[0])).toEqual(['supervisor']);
    expect(names(columns[1])).toEqual(['api', 'api-docs', 'api-wp10']);
    expect(names(columns[2])).toEqual(['landing']);
    expect($$('[data-test="fork-card"]')).toHaveLength(2);
    expect(text(columns[1])).toContain('task 1');
  });

  it('opens on the Simple tab, the workspaces without their tasks', async () => {
    fetchWorkspaces.mockResolvedValue({ workspaces });
    fetchTaskOverview.mockResolvedValue({ workspaces: [{ workspaceId: 'a', counts: { ongoing: 1 }, tasks: [task('1', 'ongoing')] }] });
    await mountComponent(WorkspaceView);

    expect($$('h3').map(text)).toEqual(['supervisor', 'api', 'api-docs', 'api-wp10', 'landing']);
    expect($$('[data-test="preview-task"]')).toHaveLength(0);
    expect(text(card('api'))).toContain('1Ongoing');

    await openTab('Detailed');
    expect($$('[data-test="preview-task"]')).toHaveLength(1);
    await openTab('Performance');
    expect($$('[data-test="workspace-card"]')).toHaveLength(0);
    await openTab('Simple');
    expect($$('[data-test="workspace-card"]')).toHaveLength(5);
  });

  it('opens a task from its card, and counts it against the task\'s workspace', async () => {
    fetchWorkspaces.mockResolvedValue({ workspaces });
    fetchTaskOverview.mockResolvedValue({ workspaces: [{ workspaceId: 'a', counts: { ongoing: 1 }, tasks: [task('1', 'ongoing')] }] });
    await mountComponent(WorkspaceView);
    await openTab('Detailed');

    el.querySelector('[data-test="preview-task"]').click();
    expect(push).toHaveBeenCalledWith('/workspaces/a/tasks/1');
    expect(recordTelemetry).toHaveBeenCalledWith('ui_overview_task_open', 'a');

    card('api-docs').click();
    expect(push).toHaveBeenLastCalledWith('/workspaces/d');
    card('landing').click();
    expect(push).toHaveBeenLastCalledWith('/workspaces/l');
  });

  it('keeps a parent, dimmed, for a fork that matches the search', async () => {
    fetchWorkspaces.mockResolvedValue({ workspaces });
    await mountComponent(WorkspaceView);

    const search = el.querySelector('input[placeholder="Search workspaces..."]');
    search.value = 'wp10';
    search.dispatchEvent(new Event('input'));
    await settle();
    expect($$('h3').map(text)).toEqual(['api', 'api-wp10']);
    expect(card('api').className).toContain('opacity-60');

    search.value = 'nothing';
    search.dispatchEvent(new Event('input'));
    await settle();
    expect(text(el)).toContain('No matches for "nothing"');

    // The archived list answers the same search.
    [...el.querySelectorAll('button')].find((b) => b.title === 'Archived').click();
    search.value = 'OLD';
    search.dispatchEvent(new Event('input'));
    await settle();
    expect(text(el)).toContain('Archived Workspaces');
    expect(text(el)).toContain('old');
    expect(text(el)).not.toContain('No archived workspaces found');
  });

  it('fetches the overview again on a task change, and stops listening when left', async () => {
    fetchWorkspaces.mockResolvedValue({ workspaces });
    await mountComponent(WorkspaceView);
    expect(fetchTaskOverview).toHaveBeenCalledTimes(1);

    fetchTaskOverview.mockResolvedValue({ workspaces: [{ workspaceId: 'l', counts: { scheduled: 1 }, tasks: [task('9', 'cron', { workspaceId: 'l', cronSchedule: '0 9 * * *' })] }] });
    emit({ type: 'agent.connected', payload: {} });
    emit({ type: 'task.updated', payload: {} });
    await settle();
    expect(fetchTaskOverview).toHaveBeenCalledTimes(2);
    await openTab('Detailed');
    expect(text(card('landing'))).toContain('task 9');

    emit({ type: 'task.created', payload: {} });
    emit({ type: 'task.deleted', payload: {} });
    await settle();
    expect(fetchTaskOverview).toHaveBeenCalledTimes(4);

    app.unmount();
    app = null;
    expect(connected.value).toBe(false);
  });

  it('fetches the overview again when the stream reconnects, not when it first opens', async () => {
    fetchWorkspaces.mockResolvedValue({ workspaces });
    await mountComponent(WorkspaceView);
    expect(fetchTaskOverview).toHaveBeenCalledTimes(1);
    await openTab('Detailed');
    expect(text(card('landing'))).not.toContain('task 9');

    // A run that started while the stream was down.
    fetchTaskOverview.mockResolvedValue({ workspaces: [{ workspaceId: 'l', counts: { scheduled: 1 }, tasks: [task('9', 'cron', { workspaceId: 'l', cronSchedule: '0 9 * * *' })] }] });
    connected.value = false;
    await settle();
    expect(text(card('landing'))).not.toContain('task 9');
    connected.value = true;
    await settle();
    expect(fetchTaskOverview).toHaveBeenCalledTimes(2);
    expect(text(card('landing'))).toContain('task 9');
  });

  it('shows two columns on a page too narrow for three', async () => {
    fetchWorkspaces.mockResolvedValue({ workspaces });
    const original = globalThis.ResizeObserver;
    globalThis.ResizeObserver = class {
      constructor(cb) { this.cb = cb; }
      observe() { this.cb([{ contentRect: { width: 1000 } }]); }
      disconnect() {}
    };
    try {
      await mountComponent(WorkspaceView);
    } finally {
      globalThis.ResizeObserver = original;
    }
    const columns = $$('[data-test="workspace-column"]');
    expect(columns).toHaveLength(2);
    expect(columns[0].parentElement.className).toContain('grid-cols-2');
  });

  it('shows one column of phone-sized cards on a page too narrow for two', async () => {
    fetchWorkspaces.mockResolvedValue({ workspaces });
    fetchTaskOverview.mockResolvedValue({ workspaces: [{ workspaceId: 'a', counts: { ongoing: 1 }, tasks: [task('1', 'ongoing')] }] });
    const original = globalThis.ResizeObserver;
    globalThis.ResizeObserver = class {
      constructor(cb) { this.cb = cb; }
      observe() { this.cb([{ contentRect: { width: 600 } }]); }
      disconnect() {}
    };
    try {
      await mountComponent(WorkspaceView);
    } finally {
      globalThis.ResizeObserver = original;
    }
    await openTab('Detailed');
    expect($$('[data-test="workspace-column"]')).toHaveLength(1);
    expect(row(el.querySelector('[data-test="preview-task"]'))).toBe('task 1 5m ago');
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

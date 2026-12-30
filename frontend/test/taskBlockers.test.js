// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What a task waits on, mounted for real: the picker that searches the open
 * tasks, the panel on the task's page and the label on its card.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createApp, h, reactive } from 'vue';
import { createPinia, setActivePinia } from 'pinia';
import { clickOutside } from '../src/app';

const api = vi.hoisted(() => ({ fetchGlobalTasks: vi.fn(), getTask: vi.fn(), updateTaskBlockers: vi.fn() }));
vi.mock('../src/api', async (original) => ({ ...(await original()), ...api }));
const saved = vi.hoisted(() => vi.fn());
vi.mock('../src/composables/useCachedReads', async (original) => ({ ...(await original()), searchCachedTasks: (_db, q) => saved(q) }));

const { default: BlockerPicker } = await import('../src/components/BlockerPicker.vue');
const { default: TaskBlockers } = await import('../src/components/TaskBlockers.vue');
const { default: WaitingOnLabel } = await import('../src/components/WaitingOnLabel.vue');
const { useWorkspaceStore } = await import('../src/stores/workspaceStore');
const { useToasts } = await import('../src/composables/useToasts');

const settle = () => new Promise((r) => setTimeout(r, 0));
const $ = (el, test) => el.querySelector(`[data-test="${test}"]`);
const all = (el, test) => [...el.querySelectorAll(`[data-test="${test}"]`)];
const click = async (node) => { node.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true })); await settle(); };
const key = async (node, k) => { const e = new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }); node.dispatchEvent(e); await settle(); return e; };
const type = async (node, value) => { node.value = value; node.dispatchEvent(new Event('input')); await settle(); };

let app;
let host;
async function mount(component, props) {
  host = document.createElement('div');
  document.body.append(host);
  const pinia = createPinia();
  setActivePinia(pinia);
  useWorkspaceStore().workspaces = [{ id: 'w1', name: 'Release' }, { id: 'w2', name: 'Website' }];
  const given = reactive(props);
  app = createApp({ render: () => h(component, given) });
  app.use(pinia);
  app.directive('click-outside', clickOutside);
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', { href: p.to }, slots.default?.()) });
  app.mount(host);
  await settle();
  return { el: host, props: given };
}

const RECENT = [
  { id: 'a', workspaceId: 'w1', title: 'Build', status: 'ongoing', body: 'x' },
  { id: 'b', workspaceId: 'w2', title: 'Pricing page', status: 'notstarted' },
];
beforeEach(() => {
  vi.clearAllMocks();
  api.fetchGlobalTasks.mockResolvedValue({ tasks: RECENT });
  saved.mockResolvedValue([]);
});
afterEach(() => { app?.unmount(); host?.remove(); });

describe('the picker', () => {
  const options = (el) => all(el, 'blocker-option').map((o) => o.dataset.value);

  it('offers the open tasks of every workspace, and gives the one clicked', async () => {
    const onPick = vi.fn();
    const outside = vi.fn();
    const { el, props } = await mount(BlockerPicker, { exclude: [], onPick });
    document.body.addEventListener('click', outside);
    expect(api.fetchGlobalTasks).toHaveBeenCalledWith({ status: 'notstarted,ongoing,blocked,cron,paused', limit: 50 });
    expect(options(el)).toEqual(['a', 'b']);
    expect(all(el, 'blocker-option')[1].textContent).toContain('Website');
    all(el, 'blocker-option')[0].querySelector('.truncate').dispatchEvent(new MouseEvent('mouseenter'));
    await click(all(el, 'blocker-option')[0]);
    document.body.removeEventListener('click', outside);
    expect(onPick).toHaveBeenCalledWith({ id: 'a', workspaceId: 'w1', title: 'Build', status: 'ongoing' });
    // Its row is about to go: a menu around it must not take the click for one outside.
    expect(outside).not.toHaveBeenCalled();
    props.exclude = ['a'];
    await settle();
    expect(options(el)).toEqual(['b']);
  });

  it('is worked from the keyboard, and never submits the form around it', async () => {
    const onPick = vi.fn();
    const { el } = await mount(BlockerPicker, { onPick });
    const search = $(el, 'blocker-search');
    expect(document.activeElement).toBe(search);
    await key(search, 'ArrowDown');
    expect((await key(search, 'Enter')).defaultPrevented).toBe(true);
    expect(onPick.mock.calls[0][0].id).toBe('b');
    await key(search, 'ArrowUp');
    all(el, 'blocker-option')[1].dispatchEvent(new MouseEvent('mousemove'));
    await key(search, 'Enter');
    expect(onPick.mock.calls[1][0].id).toBe('b');
    expect((await key(search, 'x')).defaultPrevented).toBe(false);
    await type(search, 'nothing like it');
    expect($(el, 'blocker-none').textContent).toBe('No open task found');
    expect((await key(search, 'Enter')).defaultPrevented).toBe(true);
    expect(onPick).toHaveBeenCalledTimes(2);
  });

  it('finds a task by its whole ID in the workspace that has it', async () => {
    api.getTask.mockImplementation(async (ws) => { if (ws !== 'w2') throw new Error('404'); return { task: { id: '0oQpbQExdwI', title: 'Old', status: 'notstarted' } }; });
    const onPick = vi.fn();
    const { el } = await mount(BlockerPicker, { onPick });
    await type($(el, 'blocker-search'), '0oQpbQExdwI');
    await key($(el, 'blocker-search'), 'Enter');
    expect(onPick).toHaveBeenCalledWith({ id: '0oQpbQExdwI', workspaceId: 'w2', title: 'Old', status: 'notstarted' });
    api.getTask.mockRejectedValue(new Error('404'));
    await type($(el, 'blocker-search'), '0oQpbQExdwJ');
    expect($(el, 'blocker-none')).not.toBeNull();
  });

  it('keeps a newer search\'s answer over a slower older one\'s', async () => {
    const { el } = await mount(BlockerPicker, {});
    let late;
    saved.mockImplementationOnce(() => new Promise((r) => { late = r; }));
    await type($(el, 'blocker-search'), 'build');
    await type($(el, 'blocker-search'), 'pricing');
    late([{ id: 'c', title: 'Build it', status: 'notstarted' }]);
    await settle();
    expect(options(el)).toEqual(['b']);
  });

  it('still searches this device when the list cannot be read, or is empty', async () => {
    api.fetchGlobalTasks.mockRejectedValue(new Error('down'));
    saved.mockResolvedValue([{ id: 'c', title: 'Saved', status: 'notstarted' }]);
    const { el } = await mount(BlockerPicker, {});
    await type($(el, 'blocker-search'), 'saved');
    expect(options(el)).toEqual(['c']);
    app.unmount();
    host.remove();
    api.fetchGlobalTasks.mockReturnValue(new Promise(() => {}));
    expect($((await mount(BlockerPicker, {})).el, 'blocker-none').textContent).toBe('Searching…');
    app.unmount();
    host.remove();
    api.fetchGlobalTasks.mockResolvedValue({});
    expect($((await mount(BlockerPicker, {})).el, 'blocker-none').textContent).toBe('No open task found');
  });
});

describe('the panel on the task page', () => {
  const T = { id: 't', status: 'notstarted', waitingOn: 1 };
  const BY = [{ id: 'a', workspaceId: 'w1', title: 'Build', status: 'completed' }, { id: 'b', workspaceId: 'w2', title: 'Pricing page', status: 'ongoing' }];

  it('lists what the task waits on and what needs it, each a link', async () => {
    const { el } = await mount(TaskBlockers, { task: T, workspaceId: 'w1', blockedBy: BY, blocks: [{ id: 'z', workspaceId: 'w1', title: 'Post', status: 'notstarted' }] });
    expect($(el, 'task-blocked-by').textContent).toContain('Waiting on 1');
    expect(all(el, 'blocker-chip').map((c) => c.querySelector('a').getAttribute('href'))).toEqual(['/workspaces/w1/tasks/a', '/workspaces/w2/tasks/b']);
    expect(all(el, 'blocker-chip')[0].querySelector('.line-through')).not.toBeNull();
    expect($(el, 'needed-by-chip').getAttribute('href')).toBe('/workspaces/w1/tasks/z');
    for (const title of el.querySelectorAll('.truncate')) title.dispatchEvent(new MouseEvent('mouseenter'));
  });

  it('shows nothing to change once it started, for a reader, or on a repeating schedule', async () => {
    const { el, props } = await mount(TaskBlockers, { task: { ...T, status: 'ongoing' }, workspaceId: 'w1', blockedBy: BY, blocks: [] });
    expect($(el, 'task-blocked-by').textContent).toContain('Waited on');
    expect($(el, 'blocker-add') || $(el, 'blocker-remove')).toBeNull();
    props.blockedBy = [];
    await settle();
    expect($(el, 'task-blockers')).toBeNull();
    props.task = T;
    props.readOnly = true;
    await settle();
    expect($(el, 'task-blockers')).toBeNull();
    props.readOnly = false;
    props.task = { ...T, status: 'cron', cronSchedule: '0 9 * * *' };
    await settle();
    expect($(el, 'task-blockers')).toBeNull();
    props.task = T;
    await settle();
    expect($(el, 'blocker-add').textContent).toContain('Wait for a task');
  });

  it('offers no more than the server takes', async () => {
    const { el } = await mount(TaskBlockers, { task: T, workspaceId: 'w1', blockedBy: Array.from({ length: 20 }, (_, i) => ({ ...BY[1], id: `b${i}` })) });
    expect($(el, 'blocker-add')).toBeNull();
  });

  it('adds and removes, one change at a time, and hands on the answer', async () => {
    const onChanged = vi.fn();
    let answer;
    api.updateTaskBlockers.mockImplementation(() => new Promise((r) => { answer = r; }));
    const { el } = await mount(TaskBlockers, { task: T, workspaceId: 'w1', blockedBy: [BY[0]], onChanged });
    await click($(el, 'blocker-add'));
    await click($(el, 'blocker-option'));
    expect(api.updateTaskBlockers).toHaveBeenCalledWith('w1', 't', { addTaskIds: ['b'] });
    expect($(el, 'blocker-remove').disabled).toBe(true);
    await key($(el, 'blocker-search'), 'Enter');
    expect(api.updateTaskBlockers).toHaveBeenCalledTimes(1);
    answer({ blockedBy: BY });
    await settle();
    expect(onChanged).toHaveBeenCalledWith({ blockedBy: BY });
    await click($(el, 'blocker-remove'));
    expect(api.updateTaskBlockers).toHaveBeenLastCalledWith('w1', 't', { removeTaskIds: ['a'] });
  });

  it('says why a change was refused', async () => {
    api.updateTaskBlockers.mockRejectedValue(new Error('these tasks would wait on each other'));
    const { el } = await mount(TaskBlockers, { task: T, workspaceId: 'w1', blockedBy: BY });
    await click($(el, 'blocker-remove'));
    expect(useToasts().toasts.value.at(-1)).toMatchObject({ message: 'these tasks would wait on each other', type: 'error' });
    expect($(el, 'blocker-remove').disabled).toBe(false);
  });

  it('closes its menu on Escape, which goes no further, and on a click outside', async () => {
    const { el } = await mount(TaskBlockers, { task: T, workspaceId: 'w1' });
    const page = vi.fn();
    document.addEventListener('keydown', page);
    await click($(el, 'blocker-add'));
    await key($(el, 'blocker-search'), 'Escape');
    expect($(el, 'blocker-search')).toBeNull();
    expect(document.activeElement).toBe($(el, 'blocker-add'));
    expect(page).not.toHaveBeenCalled();
    await key($(el, 'blocker-add'), 'Escape');
    expect(page).toHaveBeenCalledTimes(1);
    document.removeEventListener('keydown', page);
    await click($(el, 'blocker-add'));
    await click(document.body);
    expect($(el, 'blocker-search')).toBeNull();
  });
});

it('the label on a card says how many it waits on, and is gone when it waits on none', async () => {
  const { el, props } = await mount(WaitingOnLabel, { task: { status: 'notstarted', waitingOn: 2 } });
  expect($(el, 'task-waiting-on').textContent.trim()).toBe('Waiting on 2');
  expect($(el, 'task-waiting-on').title).toBe('No agent is given it until the 2 tasks it waits on are completed');
  props.task = { status: 'notstarted', waitingOn: 1 };
  await settle();
  expect($(el, 'task-waiting-on').title).toBe('No agent is given it until the task it waits on is completed');
  props.task = { status: 'notstarted', waitingOn: 0 };
  await settle();
  expect($(el, 'task-waiting-on')).toBeNull();
});

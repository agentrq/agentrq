// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// Team Projects: the issue row, list, board and toolbar, and the helpers
// they share.

import { describe, it, expect, afterEach, vi } from 'vitest';
import { createApp, defineComponent, h, nextTick, reactive, ref } from 'vue';
import { createPinia, setActivePinia } from 'pinia';
import IssueRow from '../components/projects/IssueRow.vue';
import IssueList from '../components/projects/IssueList.vue';
import IssueBoard from '../components/projects/IssueBoard.vue';
import IssuesToolbar from '../components/projects/IssuesToolbar.vue';
import ItemPicker from '../../components/ItemPicker.vue';
import SubIssueRing from '../components/projects/SubIssueRing.vue';
import { useTooltipStore } from '../../stores/tooltipStore';
import { resetShortcuts } from '../../composables/useKeyboardShortcuts';
import {
  LOCKED_TIP, PEOPLE, bySortOrder, followsTask, lastWorker, moment, nestIssues, orderBetween, shortAgo,
} from '../utils/projects';

const mounted = [];

// A link as the router draws one, without a router.
const RouterLink = defineComponent({
  props: { to: { type: [String, Object], default: '' } },
  setup(props, { slots }) {
    return () => h('a', { href: String(props.to), 'data-link': '' }, slots.default?.());
  },
});

function mount(Component, props = {}, listeners = {}) {
  const state = reactive({ ...props });
  const el = document.createElement('div');
  document.body.appendChild(el);
  const pinia = createPinia();
  setActivePinia(pinia);
  const app = createApp({ render: () => h(Component, { ...state, ...listeners }) });
  app.use(pinia);
  app.component('router-link', RouterLink);
  app.mount(el);
  mounted.push(app);
  const $ = (s) => el.querySelector(s);
  const $$ = (s) => [...el.querySelectorAll(s)];
  return { el, state, $, $$, pinia };
}

afterEach(() => {
  while (mounted.length) mounted.pop().unmount();
  document.body.innerHTML = '';
  resetShortcuts();
  vi.restoreAllMocks();
});

const NOW = Date.parse('2026-12-07T12:00:00Z');
const ago = (m) => new Date(NOW - m * 60000).toISOString();
const ada = { userId: 'u1', name: 'Ada', picture: 'https://x.test/ada.png' };
const bea = { userId: 'u2', name: 'Bea' };
const cem = { userId: 'u3', email: 'cem@x.test' };

let n = 0;
const issue = (extra = {}) => {
  n += 1;
  return { id: `i${n}`, identifier: `PLT-${n}`, title: `Issue ${n}`, status: 'notstarted', priority: 'medium', sortOrder: n, updatedAt: ago(5), ...extra };
};
const key = (el, k, extra = {}) => el.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true, ...extra }));
const tick = async () => { await nextTick(); await nextTick(); };

describe('issue helpers', () => {
  it('names the last person, workspace and agent once work has started', () => {
    expect(lastWorker({ worker: ada, workspaceName: 'agentrq-code', agent: 'Claude Code' })).toEqual({ owner: ada, workspace: 'agentrq-code', agent: 'Claude Code' });
    expect(lastWorker({ worker: ada })).toEqual({ owner: ada, workspace: '', agent: '' });
    expect(lastWorker({ assignee: bea })).toBeNull();
  });

  it('locks an issue only while it has an open task', () => {
    expect(followsTask({ openTaskId: 't1' })).toBe(true);
    expect(followsTask({ openTaskId: '' })).toBe(false);
    expect(followsTask({})).toBe(false);
    expect(PEOPLE).toEqual({ mine: 'mine', worked: 'worked', unassigned: 'unassigned' });
  });

  it('orders by sortOrder, a missing one as 0', () => {
    const list = [{ id: 'a', sortOrder: 2 }, { id: 'b' }, { id: 'c', sortOrder: -1 }];
    expect(list.sort(bySortOrder).map((i) => i.id)).toEqual(['c', 'b', 'a']);
  });

  it('puts each sub-issue under its parent, and a sub-issue whose parent is elsewhere at the top', () => {
    const parent = { id: 'p', sortOrder: 2 };
    const sub = { id: 's', parentId: 'p', sortOrder: 1 };
    const orphan = { id: 'o', parentId: 'gone', sortOrder: 3 };
    const self = { id: 'x', parentId: 'x', sortOrder: 4 };
    const first = { id: 'f', sortOrder: 0 };
    expect(nestIssues([orphan, sub, parent, self, first]).map((r) => `${r.issue.id}${r.depth}`)).toEqual(['f0', 'p0', 's1', 'o0', 'x0']);
    expect(nestIssues([])).toEqual([]);
  });

  it('drops no issue whose parent is itself a sub-issue, or that loops back on another', () => {
    const a = { id: 'a', sortOrder: 1 };
    const b = { id: 'b', parentId: 'a', sortOrder: 2 };
    const c = { id: 'c', parentId: 'b', sortOrder: 3 };
    const x = { id: 'x', parentId: 'y', sortOrder: 4 };
    const y = { id: 'y', parentId: 'x', sortOrder: 5 };
    expect(nestIssues([c, b, a, y, x]).map((r) => `${r.issue.id}${r.depth}`)).toEqual(['a0', 'b1', 'c0', 'x0', 'y0']);
  });

  it('finds the order between two neighbours, past one, or alone', () => {
    expect(orderBetween({ sortOrder: 1 }, { sortOrder: 2 })).toBe(1.5);
    expect(orderBetween({}, {})).toBe(0);
    expect(orderBetween({ sortOrder: 3 }, undefined)).toBe(4);
    expect(orderBetween({}, undefined)).toBe(1);
    expect(orderBetween(undefined, { sortOrder: 3 })).toBe(2);
    expect(orderBetween(undefined, {})).toBe(-1);
    expect(orderBetween(undefined, undefined)).toBe(0);
  });

  it('says how long ago in as few letters as a row slot holds', () => {
    // Ahead of this clock: the server's a little ahead, so now.
    expect(shortAgo(ago(-5), NOW)).toBe('now');
    expect(shortAgo('nonsense', NOW)).toBe('');
    expect(shortAgo(ago(0.5), NOW)).toBe('now');
    expect(shortAgo(ago(38), NOW)).toBe('38m');
    expect(shortAgo(ago(3 * 60), NOW)).toBe('3h');
    expect(shortAgo(ago(2 * 1440), NOW)).toBe('2d');
    expect(shortAgo('2026-10-04T12:00:00Z', NOW)).toBe('Oct 4');
    expect(shortAgo(new Date(Date.now() - 60000).toISOString())).toBe('1m');
  });

  it('writes a moment on the account clock', () => {
    expect(moment('2026-12-06T14:05:00', '24h')).toBe('Dec 6, 14:05');
    expect(moment('2026-12-06T14:05:00', '12h')).toMatch(/^Dec 6, 02:05\sPM$/);
    expect(moment('')).toBe('');
    expect(moment('nonsense')).toBe('');
  });
});

describe('SubIssueRing', () => {
  it('is a parent branching into a child at 12px, whatever the count, which the chip writes', () => {
    const { $, state } = mount(SubIssueRing, { completed: 1, total: 2 });
    const mark = $('[data-test=sub-ring]');
    expect(mark.getAttribute('data-mark')).toBe('subissue');
    expect(mark.getAttribute('viewBox')).toBe('0 0 12 12');
    expect(mark.getAttribute('class')).toContain('w-3 h-3');
    expect(mark.getAttribute('aria-hidden')).toBe('true');
    expect(mark.getAttribute('data-completed')).toBe('1');
    state.completed = 2;
    return tick().then(() => expect($('[data-test=sub-ring]').getAttribute('data-completed')).toBe('2'));
  });
});

describe('IssueRow', () => {
  it('draws priority, identifier, status, title and the time, each in its slot', () => {
    const { $ } = mount(IssueRow, { issue: issue({ identifier: 'PLT-12', title: 'Issue page', priority: 'high', status: 'ongoing', updatedAt: ago(38) }), now: NOW });
    expect($('[data-test=priority-icon]').getAttribute('data-priority')).toBe('high');
    expect($('[data-test=issue-id]').textContent).toBe('PLT-12');
    expect($('[data-test=issue-id]').classList.contains('w-[3.25rem]')).toBe(true);
    expect($('[data-test=status-icon]').getAttribute('data-status')).toBe('ongoing');
    expect($('[data-test=issue-title]').textContent).toBe('Issue page');
    expect($('[data-test=issue-title]').classList.contains('text-gray-900')).toBe(true);
    expect($('[data-test=issue-updated]').textContent).toBe('38m');
    expect($('[data-test=issue-updated]').getAttribute('title')).toMatch(/^Updated Dec 7, /);
    expect($('[data-test=issue-subs]')).toBeNull();
    expect($('[data-test=issue-milestone]')).toBeNull();
    expect($('[data-test=issue-who]').classList.contains('w-[2.375rem]')).toBe(true);
  });

  it('keeps a slot after the status for the blocked mark, filled only while an open blocker holds it up', async () => {
    const r = mount(IssueRow, { issue: issue(), now: NOW });
    const slot = r.$('[data-test=issue-blocked-slot]');
    expect(slot.classList.contains('w-3.5')).toBe(true);
    expect(slot.previousElementSibling.getAttribute('data-test')).toBe('status-icon');
    expect(slot.querySelector('[data-test=blocked-mark]')).toBeNull();
    r.state.issue = issue({ blockedByOpen: 2, openBlockers: ['PLT-3', 'PLT-7'] });
    await nextTick();
    const mark = r.$('[data-test=issue-blocked-slot] [data-test=blocked-mark]');
    expect(mark.getAttribute('aria-label')).toBe('Blocked by PLT-3, PLT-7');
    const tip = useTooltipStore(r.pinia);
    mark.dispatchEvent(new MouseEvent('mouseenter'));
    expect(tip.text).toBe('Blocked by PLT-3, PLT-7');
  });

  it('shows the sub-issue chip and the milestone chip when they apply, and greys a closed title', () => {
    const { $, state } = mount(IssueRow, { issue: issue({ status: 'completed', subIssues: { completed: 2, total: 3 }, milestone: { id: 'm1', name: 'Pages' } }) });
    expect($('[data-test=issue-subs]').textContent).toBe('2/3');
    expect($('[data-test=issue-subs]').getAttribute('title')).toBe('2 of 3 sub-issues completed');
    expect($('[data-test=issue-milestone]').textContent).toBe('Pages');
    expect($('[data-test=issue-title]').classList.contains('text-gray-500')).toBe(true);
    state.issue = issue({ subIssues: { completed: 0, total: 0 }, milestone: { id: 'm2', name: '' } });
    return tick().then(() => {
      expect($('[data-test=issue-subs]')).toBeNull();
      expect($('[data-test=issue-milestone]')).toBeNull();
    });
  });

  it('shows the last person and agent, the assignee in words after them', () => {
    const { $, $$ } = mount(IssueRow, { issue: issue({ worker: ada, workspaceName: 'agentrq-code', agent: 'Claude Code', assignee: bea }) });
    expect($$('[data-test=issue-person] img[src="https://x.test/ada.png"]').length).toBe(1);
    expect($('[data-test=agent-icon]')).not.toBeNull();
    expect($('[data-test=issue-person-label]').textContent).toBe('Ada · agentrq-code · Claude Code. Assigned to Bea');
  });

  it('shows the assignee before any work, and a dashed circle when nobody is assigned', () => {
    const { $, state } = mount(IssueRow, { issue: issue({ assignee: bea }) });
    expect($('[data-test=issue-person-label]').textContent).toBe('Assigned to Bea');
    state.issue = issue();
    return tick().then(() => {
      expect($('[data-test=unassigned]')).not.toBeNull();
      expect($('[data-test=issue-person-label]').textContent).toBe('Unassigned');
    });
  });

  it('is a button that emits open, a step in for a sub-issue', () => {
    const onOpen = vi.fn();
    const it1 = issue();
    const { $ } = mount(IssueRow, { issue: it1, depth: 1 }, { onOpen });
    const row = $('[data-test=issue-row]');
    expect(row.tagName).toBe('BUTTON');
    expect(row.getAttribute('type')).toBe('button');
    expect(row.getAttribute('data-depth')).toBe('1');
    expect(row.classList.contains('pl-8')).toBe(true);
    row.click();
    expect(onOpen).toHaveBeenCalledWith(it1);
  });

  it('is a link when given where to go, and then emits nothing', () => {
    const onOpen = vi.fn();
    const { $ } = mount(IssueRow, { issue: issue(), to: '/teams/t1/issues/PLT-1' }, { onOpen });
    const row = $('[data-test=issue-row]');
    expect(row.tagName).toBe('A');
    expect(row.getAttribute('href')).toBe('/teams/t1/issues/PLT-1');
    expect(row.classList.contains('pl-2')).toBe(true);
    row.addEventListener('click', (e) => e.preventDefault());
    row.click();
    expect(onOpen).not.toHaveBeenCalled();
  });
});

describe('IssueList', () => {
  const sample = () => [
    issue({ id: 'b1', status: 'backlog' }),
    issue({ id: 'o1', status: 'ongoing', sortOrder: 1 }),
    issue({ id: 'o2', status: 'ongoing', sortOrder: 2, parentId: 'o1' }),
    issue({ id: 'c1', status: 'completed' }),
    issue({ id: 'c2', status: 'completed' }),
    issue({ id: 'r1', status: 'rejected' }),
    issue({ id: 'z1', status: 'someday' }),
  ];

  it('groups by status in the order work moves, hides empty groups, and folds Completed and Rejected with counts', async () => {
    const { $, $$ } = mount(IssueList, { issues: sample() });
    expect($$('section').map((s) => s.getAttribute('data-test'))).toEqual(['issue-group-backlog', 'issue-group-ongoing', 'issue-group-completed', 'issue-group-rejected', 'issue-group-someday']);
    const count = (s) => $(`[data-test=issue-group-${s}] [data-test=issue-group-count]`).textContent;
    expect([count('backlog'), count('ongoing'), count('completed'), count('rejected')]).toEqual(['1', '2', '2', '1']);
    const rows = (s) => $$(`[data-test=issue-group-${s}] [data-test=issue-row]`).length;
    expect(rows('completed')).toBe(0);
    expect(rows('rejected')).toBe(0);
    expect($('[data-test=issue-group-completed] [data-test=issue-group-toggle]').getAttribute('aria-expanded')).toBe('false');
    expect($('[data-test=issue-group-ongoing] [data-test=issue-group-toggle]').getAttribute('aria-expanded')).toBe('true');
    // A status this build does not know shows by its name.
    expect($('[data-test=issue-group-someday] [data-test=issue-group-toggle]').textContent).toContain('someday');

    $('[data-test=issue-group-completed] [data-test=issue-group-toggle]').click();
    await tick();
    expect(rows('completed')).toBe(2);
    $('[data-test=issue-group-backlog] [data-test=issue-group-toggle]').click();
    await tick();
    expect(rows('backlog')).toBe(0);
  });

  it('puts a sub-issue under its parent, one step in', () => {
    const { $$ } = mount(IssueList, { issues: sample() });
    const ongoing = $$('[data-test=issue-group-ongoing] [data-test=issue-row]');
    expect(ongoing.map((r) => r.getAttribute('data-depth'))).toEqual(['0', '1']);
  });

  it('says so when nothing matches', async () => {
    const { $, state } = mount(IssueList, { issues: [] });
    expect($('[data-test=issue-list-empty]').textContent).toBe('No issues match.');
    expect($('[data-test=issue-list-empty] [data-mark=no-issues]').getAttribute('viewBox')).toBe('0 0 48 48');
    state.emptyText = 'No issues yet.';
    await tick();
    expect($('[data-test=issue-list-empty]').textContent).toBe('No issues yet.');
  });

  it('opens a row by emitting, or links rows when told how', async () => {
    const onOpen = vi.fn();
    const list = sample();
    const { $, $$, state } = mount(IssueList, { issues: list }, { onOpen });
    $$('[data-test=issue-row]')[0].click();
    expect(onOpen).toHaveBeenCalledWith(list[0]);
    state.linkOf = (i) => `/issues/${i.identifier}`;
    await tick();
    expect($('[data-test=issue-row]').getAttribute('href')).toBe(`/issues/${list[0].identifier}`);
  });

  it('walks the rows with the arrows and j k, jumps with Home End, and leaves with Esc', () => {
    const { $, $$ } = mount(IssueList, { issues: sample() });
    const list = $('[data-test=issue-list]');
    const rows = $$('[data-test=issue-row]');
    const at = () => rows.indexOf(document.activeElement);

    // Home and End need a row already focused; Esc with none does nothing.
    key(list, 'End');
    key(list, 'Escape');
    expect(at()).toBe(-1);
    key(list, 'ArrowDown');
    expect(at()).toBe(0);
    key(rows[0], 'ArrowUp');
    expect(at()).toBe(0);
    key(rows[0], 'j');
    expect(at()).toBe(1);
    key(rows[1], 'ArrowDown');
    expect(at()).toBe(2);
    key(rows[2], 'ArrowDown');
    expect(at()).toBe(3);
    key(rows[3], 'ArrowDown');
    expect(at()).toBe(3);
    key(rows[3], 'k');
    expect(at()).toBe(2);
    key(rows[2], 'Home');
    expect(at()).toBe(0);
    key(rows[0], 'End');
    expect(at()).toBe(3);
    // With a modifier, or another key, the browser keeps it.
    expect(key(rows[3], 'ArrowUp', { metaKey: true })).toBe(true);
    expect(key(rows[3], 'ArrowUp', { altKey: true })).toBe(true);
    expect(key(rows[3], 'ArrowUp', { ctrlKey: true })).toBe(true);
    expect(key(rows[3], 'x')).toBe(true);
    expect(at()).toBe(3);
    expect(key(rows[3], 'ArrowUp')).toBe(false);
    key(rows[2], 'Escape');
    expect(at()).toBe(-1);
  });

  it('keeps the focus on a row a live update moves to another group, without scrolling', async () => {
    const list = sample();
    const { $, $$, state } = mount(IssueList, { issues: list, now: NOW });
    const row = (id) => $$('[data-test=issue-row]').find((r) => r.getAttribute('data-focus-key') === id);
    row('b1').focus();
    const focus = vi.spyOn(HTMLElement.prototype, 'focus');
    state.issues = list.map((i) => (i.id === 'b1' ? { ...i, status: 'ongoing' } : i));
    await tick();
    expect(document.activeElement).toBe(row('b1'));
    expect($('[data-test=issue-group-ongoing]').contains(document.activeElement)).toBe(true);
    expect(focus).toHaveBeenLastCalledWith({ preventScroll: true });

    // Into a folded group: nowhere to go, so nothing is focused for it.
    state.issues = state.issues.map((i) => (i.id === 'b1' ? { ...i, status: 'completed' } : i));
    await tick();
    expect(row('b1')).toBeUndefined();
    // Focus on a group's toggle, or outside the list, is left alone.
    $('[data-test=issue-group-ongoing] [data-test=issue-group-toggle]').focus();
    state.issues = [...state.issues];
    await tick();
    expect(document.activeElement.getAttribute('data-test')).toBe('issue-group-toggle');
    document.activeElement.blur();
    state.issues = [...state.issues];
    await tick();
    expect(document.activeElement).toBe(document.body);
  });

  it('counts the time on by the minute when not given "now"', async () => {
    vi.useFakeTimers({ now: NOW, toFake: ['setInterval', 'clearInterval', 'Date'] });
    try {
      const { $ } = mount(IssueList, { issues: [issue({ status: 'backlog', updatedAt: ago(5) })] });
      expect($('[data-test=issue-updated]').textContent).toBe('5m');
      vi.advanceTimersByTime(60_000);
      await tick();
      expect($('[data-test=issue-updated]').textContent).toBe('6m');
    } finally {
      vi.useRealTimers();
    }
  });

  it('has no row to move to when every group is folded', () => {
    const { $ } = mount(IssueList, { issues: [issue({ status: 'completed' })] });
    expect(key($('[data-test=issue-list]'), 'ArrowDown')).toBe(true);
  });
});

describe('IssueBoard', () => {
  const locked = () => issue({ id: 'L', identifier: 'PLT-8', status: 'ongoing', openTaskId: 't8', sortOrder: 1, subIssues: { completed: 2, total: 3 }, worker: ada, agent: 'Claude Code' });
  const board = () => [
    issue({ id: 'a', identifier: 'PLT-1', status: 'notstarted', sortOrder: 1 }),
    issue({ id: 'b', identifier: 'PLT-2', status: 'notstarted', sortOrder: 2 }),
    issue({ id: 'c', identifier: 'PLT-3', status: 'notstarted', sortOrder: 3 }),
    locked(),
    issue({ id: 'd', identifier: 'PLT-4', status: 'ongoing', sortOrder: 5 }),
  ];
  const col = ($, s) => $(`[data-test=board-col-${s}]`);
  const cards = ($$, s) => $$(`[data-test=board-col-${s}] [data-test=board-card]`);
  const drag = (el, type, init = {}) => {
    const e = new Event(type, { bubbles: true, cancelable: true });
    Object.assign(e, init);
    el.dispatchEvent(e);
    return e;
  };
  // Cards 100px tall, from y = 0.
  const rect = (el, i) => vi.spyOn(el, 'getBoundingClientRect').mockReturnValue({ top: i * 100, height: 100, left: 0, right: 200, bottom: i * 100 + 100, width: 200 });

  it('draws a column a status with its count, cards in their sort order', () => {
    const list = board().reverse();
    const { $, $$ } = mount(IssueBoard, { issues: list });
    expect($$('section').map((s) => s.getAttribute('data-test'))).toEqual(['board-col-backlog', 'board-col-notstarted', 'board-col-ongoing', 'board-col-blocked', 'board-col-completed', 'board-col-rejected']);
    expect(col($, 'notstarted').querySelector('[data-test=board-count]').textContent).toBe('3');
    expect(cards($$, 'notstarted').map((c) => c.textContent)).toEqual([expect.stringContaining('PLT-1'), expect.stringContaining('PLT-2'), expect.stringContaining('PLT-3')]);
    expect(col($, 'backlog').querySelector('[data-test=board-empty]').textContent).toBe('No issues');
    const card = cards($$, 'ongoing')[0];
    expect(card.querySelector('[data-test=card-subs]').textContent).toBe('2/3');
    expect(card.querySelector('[data-test=issue-person]')).not.toBeNull();
  });

  it('marks a card held up by an open blocker in a slot kept after its identifier, above the card\'s link', () => {
    const { $$ } = mount(IssueBoard, { issues: [issue({ id: 'a', status: 'notstarted', blockedByOpen: 1, openBlockers: ['PLT-9'] }), issue({ id: 'b', status: 'notstarted' })] });
    const [held, free] = cards($$, 'notstarted').map((c) => c.querySelector('[data-test=card-blocked-slot]'));
    expect(held.classList.contains('z-[1]')).toBe(true);
    const mark = held.querySelector('[data-test=blocked-mark]');
    expect(mark.getAttribute('aria-label')).toBe('Blocked by PLT-9');
    expect(mark.getAttribute('data-size')).toBe('12');
    expect(free.classList.contains('w-3')).toBe(true);
    expect(free.querySelector('[data-test=blocked-mark]')).toBeNull();
  });

  it('opens a card by emitting, or by a link when told how', async () => {
    const onOpen = vi.fn();
    const list = board();
    const { $, state } = mount(IssueBoard, { issues: list }, { onOpen });
    $('[data-test=card-open]').click();
    expect(onOpen).toHaveBeenCalledWith(list[0]);
    expect($('[data-test=card-open]').tagName).toBe('BUTTON');
    state.linkOf = (i) => `/issues/${i.identifier}`;
    await tick();
    expect($('[data-test=card-open]').getAttribute('href')).toBe('/issues/PLT-1');
    $('[data-test=card-open]').addEventListener('click', (e) => e.preventDefault());
    $('[data-test=card-open]').click();
    expect(onOpen).toHaveBeenCalledOnce();
  });

  it('never lifts an issue with an open task, and says why on a small lock', async () => {
    const onMove = vi.fn();
    const { $, $$, pinia } = mount(IssueBoard, { issues: board() }, { onMove });
    const card = cards($$, 'ongoing')[0];
    expect(card.getAttribute('data-locked')).toBe('true');
    // The title is never dragged on its own: a link would drag its URL.
    expect(card.querySelector('[data-test=card-open]').getAttribute('draggable')).toBe('false');
    expect(card.querySelector('[data-test=card-menu]')).toBeNull();
    const lock = card.querySelector('[data-test=card-lock]');
    expect(lock.textContent).toBe(LOCKED_TIP);
    expect(LOCKED_TIP).toBe('Its status follows its task, so it moves on its own');
    expect(card.querySelector('[data-test=card-open]').getAttribute('aria-describedby')).toBe(lock.id);

    const tooltip = useTooltipStore(pinia);
    lock.dispatchEvent(new MouseEvent('mouseenter'));
    expect(tooltip.visible).toBe(true);
    expect(tooltip.text).toBe(LOCKED_TIP);
    lock.dispatchEvent(new MouseEvent('mouseleave'));
    expect(tooltip.visible).toBe(false);

    // A drag is refused, and the lock says why until the pointer leaves the card.
    const start = drag(card, 'dragstart');
    expect(start.defaultPrevented).toBe(true);
    expect(tooltip.visible).toBe(true);
    expect(tooltip.text).toBe(LOCKED_TIP);
    card.dispatchEvent(new MouseEvent('mouseleave'));
    expect(tooltip.visible).toBe(false);
    // Leaving a card that can move hides no one's tooltip.
    tooltip.show({ currentTarget: lock }, 'other', 'top');
    cards($$, 'notstarted')[0].dispatchEvent(new MouseEvent('mouseleave'));
    expect(tooltip.visible).toBe(true);
    drag(col($, 'completed'), 'dragover');
    drag(col($, 'completed'), 'drop');
    await tick();
    expect(onMove).not.toHaveBeenCalled();
    // Nor does a right-click offer to move it.
    expect(drag(card, 'contextmenu').defaultPrevented).toBe(false);
    expect(document.querySelector('[role=menu]')).toBeNull();
  });

  it('drops a card between two others, setting its status and an order between theirs', async () => {
    const onMove = vi.fn();
    const list = board();
    const { $, $$ } = mount(IssueBoard, { issues: list }, { onMove });
    const setData = vi.fn();
    const moving = cards($$, 'ongoing')[1];
    drag(moving, 'dragstart', { dataTransfer: { setData } });
    expect(setData).toHaveBeenCalledWith('text/plain', 'PLT-4');
    await tick();
    expect(moving.classList.contains('opacity-40')).toBe(true);

    const targets = $$('[data-test=board-col-notstarted] li');
    rect(targets[1], 1);
    // The top half of PLT-2: before it.
    drag(targets[1], 'dragover', { clientY: 120 });
    await tick();
    expect(col($, 'notstarted').classList.contains('bg-gray-100/80')).toBe(true);
    expect(targets[1].querySelector('[data-test=drop-line]')).not.toBeNull();
    drag(col($, 'notstarted'), 'drop');
    expect(onMove).toHaveBeenLastCalledWith({ issue: list[4], status: 'notstarted', sortOrder: 1.5 });
    await tick();
    expect($('[data-test=board-announce]').textContent).toBe('PLT-4 moved to Not started');
    expect($('[data-test=drop-line]')).toBeNull();
  });

  it('drops after the last card from its lower half, and at the end over empty space', async () => {
    const onMove = vi.fn();
    const list = board();
    const { $, $$ } = mount(IssueBoard, { issues: list }, { onMove });
    drag(cards($$, 'notstarted')[0], 'dragstart');
    const items = $$('[data-test=board-col-ongoing] li');
    rect(items[1], 1);
    drag(items[1], 'dragover', { clientY: 180 });
    await tick();
    // The line past the last card.
    expect($$('[data-test=board-col-ongoing] [data-test=drop-line]').length).toBe(1);
    drag(col($, 'ongoing'), 'drop');
    expect(onMove).toHaveBeenLastCalledWith({ issue: list[0], status: 'ongoing', sortOrder: 6 });

    // An empty column: the first card there.
    drag(cards($$, 'notstarted')[0], 'dragstart');
    drag(col($, 'blocked'), 'dragover');
    drag(col($, 'blocked'), 'dragover');
    drag(col($, 'blocked'), 'drop');
    expect(onMove).toHaveBeenLastCalledWith({ issue: list[0], status: 'blocked', sortOrder: 0 });

    // Dropped with no place marked: the column's end.
    drag(cards($$, 'notstarted')[0], 'dragstart');
    drag(col($, 'ongoing'), 'drop');
    expect(onMove).toHaveBeenLastCalledWith({ issue: list[0], status: 'ongoing', sortOrder: 6 });
  });

  it('emits nothing when a card lands where it already is', () => {
    const onMove = vi.fn();
    const { $, $$ } = mount(IssueBoard, { issues: board() }, { onMove });
    const items = $$('[data-test=board-col-notstarted] li');
    drag(cards($$, 'notstarted')[1], 'dragstart');
    rect(items[1], 1);
    drag(items[1], 'dragover', { clientY: 110 });
    drag(col($, 'notstarted'), 'drop');
    drag(cards($$, 'notstarted')[1], 'dragstart');
    drag(items[1], 'dragover', { clientY: 190 });
    drag(col($, 'notstarted'), 'drop');
    expect(onMove).not.toHaveBeenCalled();
  });

  it('moves a card down its own column, ordered between its new neighbours', () => {
    const onMove = vi.fn();
    const list = board();
    const { $, $$ } = mount(IssueBoard, { issues: list }, { onMove });
    const items = $$('[data-test=board-col-notstarted] li');
    drag(cards($$, 'notstarted')[0], 'dragstart');
    rect(items[2], 2);
    drag(items[2], 'dragover', { clientY: 210 });
    drag(col($, 'notstarted'), 'drop');
    expect(onMove).toHaveBeenLastCalledWith({ issue: list[0], status: 'notstarted', sortOrder: 2.5 });
  });

  it('ignores drag events with no card lifted, and forgets the place on leaving the column', async () => {
    const onMove = vi.fn();
    const { $, $$ } = mount(IssueBoard, { issues: board() }, { onMove });
    const items = $$('[data-test=board-col-notstarted] li');
    drag(items[0], 'dragover', { clientY: 10 });
    drag(col($, 'notstarted'), 'dragover');
    drag(col($, 'notstarted'), 'drop');
    await tick();
    expect($('[data-test=drop-line]')).toBeNull();
    expect(onMove).not.toHaveBeenCalled();

    drag(cards($$, 'ongoing')[1], 'dragstart');
    drag(col($, 'notstarted'), 'dragover');
    await tick();
    expect(col($, 'notstarted').classList.contains('bg-gray-100/80')).toBe(true);
    // Leaving for one of its own cards keeps it; leaving the column clears it.
    drag(col($, 'notstarted'), 'dragleave', { relatedTarget: items[0] });
    drag(col($, 'ongoing'), 'dragleave', { relatedTarget: null });
    await tick();
    expect(col($, 'notstarted').classList.contains('bg-gray-100/80')).toBe(true);
    drag(col($, 'notstarted'), 'dragleave', { relatedTarget: null });
    await tick();
    expect(col($, 'notstarted').classList.contains('bg-gray-100/80')).toBe(false);
    drag(cards($$, 'ongoing')[1], 'dragend');
    await tick();
    expect(cards($$, 'ongoing')[1].classList.contains('opacity-40')).toBe(false);
  });

  it('shows the first few of Completed and Rejected, and the rest on a click', async () => {
    const done = Array.from({ length: 6 }, (_, i) => issue({ status: 'completed', sortOrder: i }));
    const turned = Array.from({ length: 5 }, (_, i) => issue({ status: 'rejected', sortOrder: i }));
    const { $, $$ } = mount(IssueBoard, { issues: [...done, ...turned] });
    expect(cards($$, 'completed').length).toBe(4);
    expect(col($, 'completed').querySelector('[data-test=board-count]').textContent).toBe('6');
    expect(col($, 'completed').querySelector('[data-test=board-more]').textContent.trim()).toBe('Show 2 more');
    // Five fit: folding would hide only one.
    expect(cards($$, 'rejected').length).toBe(5);
    expect(col($, 'rejected').querySelector('[data-test=board-more]')).toBeNull();
    col($, 'completed').querySelector('[data-test=board-more]').click();
    await tick();
    expect(cards($$, 'completed').length).toBe(6);
  });

  it('unfolds a folded column a card is dropped into, so it is seen where it landed', async () => {
    const onMove = vi.fn();
    const done = Array.from({ length: 6 }, (_, i) => issue({ status: 'completed', sortOrder: i }));
    const moving = issue({ status: 'ongoing' });
    const { $, $$ } = mount(IssueBoard, { issues: [...done, moving] }, { onMove });
    drag(cards($$, 'ongoing')[0], 'dragstart');
    drag(col($, 'completed'), 'dragover');
    drag(col($, 'completed'), 'drop');
    expect(onMove).toHaveBeenLastCalledWith({ issue: moving, status: 'completed', sortOrder: 3.5 });
    await tick();
    expect(cards($$, 'completed').length).toBe(6);
    expect(col($, 'completed').querySelector('[data-test=board-more]')).toBeNull();
  });

  it('gives a status this build does not know a column of its own at the end', () => {
    const { $, $$ } = mount(IssueBoard, { issues: [...board(), issue({ status: 'inreview' }), issue({ status: 'inreview' })] });
    expect($$('section').map((s) => s.getAttribute('data-test')).slice(-2)).toEqual(['board-col-rejected', 'board-col-inreview']);
    expect(col($, 'inreview').querySelector('h3').textContent).toBe('inreview');
    expect(cards($$, 'inreview').length).toBe(2);
  });

  it('opens a card\'s menu from Shift+F10 or the menu key, its first choice focused', async () => {
    const { $$ } = mount(IssueBoard, { issues: board() });
    const open = cards($$, 'notstarted')[1].querySelector('[data-card]');
    const button = cards($$, 'notstarted')[1].querySelector('[data-test=card-menu]');
    vi.spyOn(button, 'getBoundingClientRect').mockReturnValue({ top: 100, bottom: 124, left: 300, right: 324 });
    open.focus();
    expect(key(open, 'F10', { shiftKey: true })).toBe(false);
    await tick();
    let menu = document.querySelector('[role=menu]');
    expect(menu.style.left).toBe('44px');
    expect(document.activeElement).toBe(menu.querySelector('[role=menuitem]'));
    key(document.activeElement, 'Escape');
    await tick();
    expect(document.querySelector('[role=menu]')).toBeNull();
    expect(key(open, 'ContextMenu')).toBe(false);
    await tick();
    menu = document.querySelector('[role=menu]');
    expect(menu.textContent).toContain('Here now');
    // A locked card has no menu: the key is left to the browser.
    const locked = cards($$, 'ongoing')[0].querySelector('[data-card]');
    expect(key(locked, 'ContextMenu')).toBe(true);
  });

  it('keeps the focus on a card a live update moves to another column', async () => {
    const list = board();
    const { $$, state } = mount(IssueBoard, { issues: list });
    const open = (id) => $$('[data-test=board-card]').find((c) => c.getAttribute('data-focus-key') === id).querySelector('[data-card]');
    open('b').focus();
    state.issues = list.map((i) => (i.id === 'b' ? { ...i, status: 'blocked' } : i));
    await tick();
    expect(document.activeElement).toBe(open('b'));
    expect(cards($$, 'blocked')[0].contains(document.activeElement)).toBe(true);
  });

  it("moves a card from its ⋯ menu, to the end of the column picked, and gives the focus back", async () => {
    const onMove = vi.fn();
    const list = board();
    const { $$ } = mount(IssueBoard, { issues: list }, { onMove });
    const button = cards($$, 'notstarted')[1].querySelector('[data-test=card-menu]');
    expect(button.getAttribute('aria-label')).toBe('Move PLT-2');
    vi.spyOn(button, 'getBoundingClientRect').mockReturnValue({ top: 100, bottom: 124, left: 300, right: 324 });
    // From the keyboard: a click with no pointer, so the first item takes the focus.
    button.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 0 }));
    await tick();
    const menu = document.querySelector('[role=menu]');
    // Its right edge meets the ⋯'s: the menu is up to 280px wide.
    expect(menu.style.left).toBe('44px');
    expect(menu.style.top).toBe('128px');
    const items = [...menu.querySelectorAll('[role=menuitem]')];
    expect(items.map((b) => b.textContent.trim())).toEqual(['Move to Backlog', 'Move to Not startedHere now', 'Move to Ongoing', 'Move to Blocked', 'Move to Completed', 'Move to Rejected']);
    expect(items[1].disabled).toBe(true);
    expect(document.activeElement).toBe(items[0]);
    items[2].click();
    expect(onMove).toHaveBeenCalledWith({ issue: list[1], status: 'ongoing', sortOrder: 6 });
    await tick();
    expect(document.querySelector('[role=menu]')).toBeNull();
    expect(document.activeElement).toBe(button);
  });

  it("closes on Escape when opened by a click, the focus still on the ⋯, and only the menu", async () => {
    const list = board();
    const { $$ } = mount(IssueBoard, { issues: list });
    const button = cards($$, 'notstarted')[1].querySelector('[data-test=card-menu]');
    const page = vi.fn();
    document.addEventListener('keydown', page);
    // Escape with nothing open is the page's.
    button.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    expect(page).toHaveBeenCalledTimes(1);
    button.focus();
    button.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 1 }));
    await tick();
    expect(document.querySelector('[role=menu]')).not.toBeNull();
    expect(document.activeElement).toBe(button);
    button.dispatchEvent(new KeyboardEvent('keydown', { key: 'Shift', bubbles: true }));
    expect(document.querySelector('[role=menu]')).not.toBeNull();
    const esc = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true });
    button.dispatchEvent(esc);
    expect(esc.defaultPrevented).toBe(true);
    await tick();
    expect(document.querySelector('[role=menu]')).toBeNull();
    expect(document.activeElement).toBe(button);
    expect(page).toHaveBeenCalledTimes(2); // Only the Shift: the menu's Escape stopped there.
    document.removeEventListener('keydown', page);
  });

  it('opens the same menu on a right-click, kept on screen near the edges', async () => {
    const onMove = vi.fn();
    const list = board();
    const { $$ } = mount(IssueBoard, { issues: list }, { onMove });
    const card = cards($$, 'notstarted')[0];
    const e = new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: window.innerWidth - 10, clientY: window.innerHeight - 10 });
    card.dispatchEvent(e);
    expect(e.defaultPrevented).toBe(true);
    await tick();
    const menu = document.querySelector('[role=menu]');
    expect(menu.style.left).toBe(`${window.innerWidth - 288}px`);
    expect(menu.style.top).toBe(`${window.innerHeight - 250}px`);
    menu.querySelectorAll('[role=menuitem]')[0].click();
    expect(onMove).toHaveBeenCalledWith({ issue: list[0], status: 'backlog', sortOrder: 0 });
    await tick();
    // A click anywhere closes it, even with nothing open.
    window.dispatchEvent(new MouseEvent('click'));
    await tick();
    expect(document.querySelector('[role=menu]')).toBeNull();
  });

  it('opens the menu from a pointer click without moving the focus into it', async () => {
    const { $$ } = mount(IssueBoard, { issues: board() });
    const button = cards($$, 'notstarted')[0].querySelector('[data-test=card-menu]');
    vi.spyOn(button, 'getBoundingClientRect').mockReturnValue({ top: 0, bottom: 24, left: 0, right: 24 });
    button.focus();
    button.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 1 }));
    await tick();
    expect(document.querySelector('[role=menu]').style.left).toBe('8px');
    expect(document.activeElement).toBe(button);
  });

  it('walks the cards with the arrow keys, across columns at the same height', () => {
    const { $, $$ } = mount(IssueBoard, { issues: board() });
    const open = (s, i) => cards($$, s)[i].querySelector('[data-card]');
    const scroll = vi.fn();
    Element.prototype.scrollIntoView = scroll;
    try {
      open('notstarted', 2).focus();
      key(document.activeElement, 'ArrowRight');
      expect(document.activeElement).toBe(open('ongoing', 1));
      expect(scroll).toHaveBeenCalled();
      key(document.activeElement, 'ArrowUp');
      expect(document.activeElement).toBe(open('ongoing', 0));
      key(document.activeElement, 'ArrowLeft');
      expect(document.activeElement).toBe(open('notstarted', 0));
      key(document.activeElement, 'ArrowDown');
      expect(document.activeElement).toBe(open('notstarted', 1));
    } finally {
      delete Element.prototype.scrollIntoView;
    }
    // No card that way, or a modifier, or not on a card: the browser keeps it.
    expect(key(document.activeElement, 'ArrowLeft')).toBe(true);
    open('ongoing', 1).focus();
    expect(key(document.activeElement, 'ArrowRight')).toBe(true);
    expect(key(document.activeElement, 'ArrowDown')).toBe(true);
    expect(key(document.activeElement, 'ArrowUp', { altKey: true })).toBe(true);
    expect(key(document.activeElement, 'ArrowUp', { ctrlKey: true })).toBe(true);
    expect(key(document.activeElement, 'ArrowUp', { metaKey: true })).toBe(true);
    expect(key(document.activeElement, 'Enter')).toBe(true);
    // Moving still works without scrollIntoView.
    expect(key(document.activeElement, 'ArrowUp')).toBe(false);
    expect(key($('[data-test=board-col-notstarted] [data-test=card-menu]'), 'ArrowDown')).toBe(true);
  });
});

describe('IssuesToolbar', () => {
  // The toolbar as a page holds it: every choice in a ref of its own.
  function mountToolbar(extra = {}) {
    const model = { view: ref('list'), who: ref(''), priority: ref(''), blocked: ref(''), milestone: ref(''), query: ref('') };
    const onNew = vi.fn();
    const Page = defineComponent({
      setup() {
        return () => h(IssuesToolbar, {
          members: [ada, bea, cem],
          me: 'u1',
          milestones: [{ id: 'm1', name: 'Beta' }],
          ...extra,
          ...Object.fromEntries(Object.entries(model).flatMap(([k, r]) => [[k, r.value], [`onUpdate:${k}`, (v) => { r.value = v; }]])),
          onNewIssue: onNew,
        });
      },
    });
    const view = mount(Page);
    return { ...view, model, onNew };
  }
  // An option's label, without the avatar's initial before it.
  const label = (o) => o.querySelector('.flex-1').textContent.trim();
  const options = ($$, test) => $$(`[data-test=${test}-option]`).map(label);
  async function choose($, $$, test, name) {
    $(`[data-test=${test}]`).click();
    await tick();
    $$(`[data-test=${test}-option]`).find((o) => label(o) === name).click();
    await tick();
  }

  it('switches between List and Board', async () => {
    const { $, model } = mountToolbar();
    const board = $('[data-test=view-board] input');
    board.checked = true;
    board.dispatchEvent(new Event('change'));
    await tick();
    expect(model.view.value).toBe('board');
  });

  it('offers Anyone, Mine, Worked on by me, Unassigned and every other member', async () => {
    const { $, $$, model } = mountToolbar();
    $('[data-test=filter-who]').click();
    await tick();
    expect(options($$, 'filter-who')).toEqual(['Anyone', 'Mine', 'Worked on by me', 'Unassigned', 'Bea', 'cem@x.test']);
    $$('[data-test=filter-who-option]')[2].click();
    await tick();
    expect(model.who.value).toBe(PEOPLE.worked);
    await choose($, $$, 'filter-who', 'Mine');
    expect(model.who.value).toBe(PEOPLE.mine);
    await choose($, $$, 'filter-who', 'Bea');
    expect(model.who.value).toBe('u2');
  });

  it('filters by priority and milestone', async () => {
    const { $, $$, model } = mountToolbar();
    $('[data-test=filter-priority]').click();
    await tick();
    expect(options($$, 'filter-priority')).toEqual(['Any priority', 'Urgent', 'High', 'Medium', 'Low', 'No priority', 'Blocked', 'Not blocked']);
    $$('[data-test=filter-priority-option]')[1].click();
    await tick();
    expect(model.priority.value).toBe('urgent');
    await choose($, $$, 'filter-milestone', 'Beta');
    expect(model.milestone.value).toBe('m1');
  });

  it('filters by blocked or not under the priority menu\'s separator, apart from the priority, and again clears it', async () => {
    const { $, $$, model } = mountToolbar();
    const button = $('[data-test=filter-priority]');
    expect(button.getAttribute('aria-label')).toBe('Priority and blocked');
    button.click();
    await tick();
    const sep = $('[data-test=picker-separator]');
    // Only options in a listbox: the line is not announced.
    expect(sep.getAttribute('role')).toBe('none');
    expect(sep.getAttribute('aria-hidden')).toBe('true');
    expect([...sep.parentElement.children].every((c) => ['option', 'none'].includes(c.getAttribute('role')))).toBe(true);
    expect(sep.nextElementSibling.dataset.value).toBe('blocked');
    $$('[data-test=filter-priority-option]').find((o) => label(o) === 'Blocked').click();
    await tick();
    expect(model.blocked.value).toBe('blocked');
    expect(model.priority.value).toBe('');
    expect($('[data-test=filter-priority] [data-test=picker-label]').textContent).toBe('Blocked');

    await choose($, $$, 'filter-priority', 'High');
    expect(model.priority.value).toBe('high');
    expect(model.blocked.value).toBe('blocked');
    expect($('[data-test=filter-priority] [data-test=picker-label]').textContent).toBe('High · Blocked');
    $('[data-test=filter-priority]').click();
    await tick();
    const ticked = $$('[data-test=filter-priority-option]').filter((o) => o.getAttribute('aria-selected') === 'true').map(label);
    expect(ticked).toEqual(['High', 'Blocked']);
    $('[data-test=filter-priority]').click();
    await tick();

    await choose($, $$, 'filter-priority', 'Blocked');
    expect(model.blocked.value).toBe('');
    expect($('[data-test=filter-priority] [data-test=picker-label]').textContent).toBe('High');
    await choose($, $$, 'filter-priority', 'Not blocked');
    expect(model.blocked.value).toBe('notblocked');
  });

  it('names the second kind alone when nothing of the first is chosen, and a search finds both kinds', async () => {
    const items = Array.from({ length: 12 }, (_, i) => ({ value: `v${i}`, label: `Item ${i}` }));
    const { $, $$ } = mount(ItemPicker, { modelValue: 'gone', items, extra: [{ value: 'blocked', label: 'Blocked' }], extraValue: 'blocked', placeholder: 'Pick' });
    expect($('[data-test=picker-label]').textContent).toBe('Blocked');
    $('[data-test=picker]').click();
    await tick();
    const field = $('[data-test=picker-search]');
    field.value = 'blo';
    field.dispatchEvent(new Event('input'));
    await tick();
    expect($$('[data-test=picker-option]').map((o) => o.dataset.value)).toEqual(['blocked']);
    expect($('[data-test=picker-separator]')).not.toBeNull();
  });

  it('reaches Blocked and Not blocked with the keys, past the separator', async () => {
    const { $, $$, model } = mountToolbar();
    const button = $('[data-test=filter-priority]');
    button.focus();
    key(button, 'ArrowDown');
    await tick();
    key(button, 'End');
    await tick();
    const active = $$('[data-test=filter-priority-option]').find((o) => o.dataset.active === 'true');
    expect(label(active)).toBe('Not blocked');
    key(button, 'Enter');
    await tick();
    expect(model.blocked.value).toBe('notblocked');
  });

  it('folds each picker to an icon on a narrow page', () => {
    const { $$ } = mountToolbar();
    expect($$('[data-test=picker-icon]').length).toBe(3);
  });

  it('focuses the search on /, clears it on Esc, then leaves it', async () => {
    const { $, model } = mountToolbar();
    const search = $('[data-test=issue-search]');
    expect(search.getAttribute('aria-keyshortcuts')).toBe('/');
    key(document.body, '/');
    expect(document.activeElement).toBe(search);
    search.value = 'lock';
    search.dispatchEvent(new Event('input'));
    await tick();
    expect(model.query.value).toBe('lock');
    // While typing, a bare letter is a letter.
    key(search, 'c');
    const outside = vi.fn();
    window.addEventListener('keydown', outside);
    key(search, 'Escape');
    window.removeEventListener('keydown', outside);
    expect(outside).not.toHaveBeenCalled();
    await tick();
    expect(model.query.value).toBe('');
    expect(document.activeElement).toBe(search);
    key(search, 'Escape');
    expect(document.activeElement).not.toBe(search);
  });

  it('asks for a new issue on C or the button', () => {
    const { $, onNew } = mountToolbar();
    key(document.body, 'c');
    expect(onNew).toHaveBeenCalledOnce();
    $('[data-test=new-issue]').click();
    expect(onNew).toHaveBeenCalledTimes(2);
    expect($('[data-test=new-issue]').getAttribute('aria-label')).toBe('New issue');
  });

  it('leaves a letter typed in an open picker to the picker, not to New issue', async () => {
    const { $, onNew } = mountToolbar();
    $('[data-test=filter-who]').click();
    await tick();
    key($('[data-test=filter-who]'), 'c');
    expect(onNew).not.toHaveBeenCalled();
    // Closed again, C is New issue once more.
    key($('[data-test=filter-who]'), 'Escape');
    await tick();
    key($('[data-test=filter-who]'), 'c');
    expect(onNew).toHaveBeenCalledOnce();
  });

  it('draws the controls with no members or milestones yet', async () => {
    const { $, $$ } = mountToolbar({ members: [], milestones: [] });
    $('[data-test=filter-milestone]').click();
    await tick();
    expect(options($$, 'filter-milestone')).toEqual(['Any milestone']);
  });
});

describe('the keyboard help sheet', () => {
  it("lists a project's issues' keys in a group of their own", async () => {
    const { default: ShortcutsHelp } = await import('../../components/ShortcutsHelp.vue');
    mount(ShortcutsHelp, { show: true });
    await tick();
    const text = document.body.textContent;
    expect(text).toContain("In a project's issues");
    expect(text).toContain('Search issues');
    expect(text).toContain('New issue');
    expect(text).toContain('On an issue');
    expect(text).toContain('Work on it in my workspace');
    // A heading for every scope the table has, in its order.
    const { SHORTCUT_SCOPES } = await import('../../composables/useKeyboardShortcuts');
    const headings = [...document.querySelectorAll('[data-test=shortcuts-help] h4')].map((h) => h.textContent);
    expect(headings).toEqual(['Anywhere', 'In a task', "On a team's Projects", "In a project's issues", 'On an issue']);
    expect(headings.length).toBe(SHORTCUT_SCOPES.length);
  });
});

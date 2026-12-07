// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// The Team Projects UI kit: icons, progress and people.

import { describe, it, expect, afterEach } from 'vitest';
import { createApp, h, nextTick, reactive } from 'vue';
import { createPinia, setActivePinia } from 'pinia';
import StatusIcon from '../src/components/projects/StatusIcon.vue';
import PriorityIcon from '../src/components/projects/PriorityIcon.vue';
import ProjectIcon from '../src/components/projects/ProjectIcon.vue';
import ProgressMeter from '../src/components/projects/ProgressMeter.vue';
import IssuePerson from '../src/components/projects/IssuePerson.vue';
import PeopleStack from '../src/components/projects/PeopleStack.vue';
import { useTooltipStore } from '../src/stores/tooltipStore';

const mounted = [];
let pinia;

function mount(Component, props = {}) {
  const state = reactive({ ...props });
  const el = document.createElement('div');
  document.body.appendChild(el);
  pinia = createPinia();
  setActivePinia(pinia);
  const app = createApp({ render: () => h(Component, { ...state }) });
  app.use(pinia);
  app.mount(el);
  mounted.push(app);
  const $ = (s) => el.querySelector(s);
  const $$ = (s) => [...el.querySelectorAll(s)];
  return { el, state, $, $$ };
}

afterEach(() => {
  while (mounted.length) mounted.pop().unmount();
  document.body.innerHTML = '';
});

const ada = { userId: 'u1', name: 'Ada', picture: 'https://x.test/ada.png' };
const bea = { userId: 'u2', name: 'Bea' };
const cem = { userId: 'u3', name: 'Cem' };
const dee = { userId: 'u4', name: 'Dee' };
const eli = { userId: 'u5', email: 'eli@x.test' };

describe('StatusIcon', () => {
  const cases = [
    ['backlog', 'Backlog', 'text-gray-400', 'stroke-dasharray'],
    ['notstarted', 'Not started', 'text-gray-400', null],
    ['ongoing', 'Ongoing', 'text-green-500', null],
    ['blocked', 'Blocked', 'text-red-500', null],
    ['completed', 'Completed', 'text-green-500', null],
    ['rejected', 'Rejected', 'text-red-400', null],
    ['archived', 'Archived', 'text-gray-400', null],
  ];

  it.each(cases)('draws %s with its own shape and its name as the label', (status, label, tone, dashed) => {
    const { $ } = mount(StatusIcon, { status });
    const svg = $('[data-test=status-icon]');
    expect(svg.getAttribute('role')).toBe('img');
    expect(svg.getAttribute('aria-label')).toBe(label);
    expect($('title').textContent).toBe(label);
    expect(svg.classList.contains(tone)).toBe(true);
    expect(svg.getAttribute('data-status')).toBe(status);
    expect(!!$('[stroke-dasharray]')).toBe(!!dashed);
  });

  it('never tells two statuses apart by colour alone', () => {
    const shapes = cases.map(([status]) => mount(StatusIcon, { status }).$('svg').innerHTML.replace(/<title>.*<\/title>/, ''));
    expect(new Set(shapes).size).toBe(cases.length);
  });

  it('has its dark mode classes', () => {
    expect(mount(StatusIcon, { status: 'backlog' }).$('svg').classList.contains('dark:text-zinc-500')).toBe(true);
    expect(mount(StatusIcon, { status: 'rejected' }).$('svg').classList.contains('dark:text-red-500/80')).toBe(true);
    expect(mount(StatusIcon, { status: 'completed' }).$('path').classList.contains('dark:stroke-zinc-900')).toBe(true);
  });

  it('draws an unknown status as not started, under its own name', () => {
    const { $, state } = mount(StatusIcon, { status: 'paused' });
    expect($('svg').getAttribute('aria-label')).toBe('paused');
    expect($('svg').classList.contains('text-gray-400')).toBe(true);
    state.status = 'ongoing';
    return nextTick().then(() => expect($('svg').getAttribute('aria-label')).toBe('Ongoing'));
  });
});

describe('PriorityIcon', () => {
  it.each([['high', 3], ['medium', 2], ['low', 1]])('fills %s with %i bars', (priority, filled) => {
    const { $, $$ } = mount(PriorityIcon, { priority });
    expect($('svg').getAttribute('aria-label')).toMatch(/^Priority: /);
    const bars = $$('[data-test=priority-bar]');
    expect(bars).toHaveLength(3);
    expect(bars.filter((b) => b.classList.contains('fill-gray-600')).length).toBe(filled);
    expect(bars.filter((b) => b.classList.contains('dark:fill-zinc-600')).length).toBe(3 - filled);
  });

  it('marks urgent in red, the one that pulls the eye', () => {
    const { $ } = mount(PriorityIcon, { priority: 'urgent' });
    expect($('svg').getAttribute('aria-label')).toBe('Priority: Urgent');
    expect($('rect').classList.contains('fill-red-500')).toBe(true);
  });

  it('is a dash for none, labelled, whatever says none', () => {
    for (const priority of ['none', '', undefined, 'whatever']) {
      const { $ } = mount(PriorityIcon, priority === undefined ? {} : { priority });
      expect($('[data-test=priority-bar]')).toBeNull();
      expect($('path').classList.contains('dark:stroke-zinc-500')).toBe(true);
      expect($('svg').getAttribute('data-priority')).toBe(priority || 'none');
    }
    expect(mount(PriorityIcon, {}).$('title').textContent).toBe('Priority: No priority');
  });
});

describe('ProjectIcon', () => {
  it('draws the icon in the project\'s colour at its size, hidden beside the name', () => {
    const { $ } = mount(ProjectIcon, { icon: 'book', color: 'purple', size: 'lg' });
    const svg = $('[data-test=project-icon]');
    expect(svg.classList.contains('text-purple-500')).toBe(true);
    expect(svg.classList.contains('dark:text-purple-400')).toBe(true);
    expect(svg.classList.contains('w-6')).toBe(true);
    expect(svg.getAttribute('aria-hidden')).toBe('true');
    expect(svg.getAttribute('role')).toBeNull();
    expect($('title')).toBeNull();
    expect($('path').getAttribute('d')).toMatch(/^M12 6.042/);
  });

  it('falls back to a grey cube at 14px for what it does not know', () => {
    const { $ } = mount(ProjectIcon, { icon: 'rocket', color: 'green', size: 'xl' });
    expect($('svg').classList.contains('text-gray-500')).toBe(true);
    expect($('svg').classList.contains('dark:text-zinc-400')).toBe(true);
    expect($('svg').classList.contains('w-3.5')).toBe(true);
    expect($('path').getAttribute('d')).toMatch(/^M21 7.5l-9-5.25/);
    expect(mount(ProjectIcon).$('svg').classList.contains('h-3.5')).toBe(true);
    expect(mount(ProjectIcon, { size: 'md' }).$('svg').classList.contains('w-4')).toBe(true);
  });

  it('is labelled when it stands alone', () => {
    const { $ } = mount(ProjectIcon, { color: 'sky', label: 'Team projects' });
    expect($('svg').getAttribute('role')).toBe('img');
    expect($('svg').getAttribute('aria-label')).toBe('Team projects');
    expect($('svg').getAttribute('aria-hidden')).toBeNull();
    expect($('title').textContent).toBe('Team projects');
  });
});

describe('ProgressMeter', () => {
  it('fills completed out of the counted, grey in light and #aec477 in dark, with the count in a fixed slot', () => {
    const { $ } = mount(ProgressMeter, { done: 18, total: 38 });
    const fill = $('[data-test=progress-fill]');
    expect(fill.style.width).toBe('47%');
    expect(fill.className).toContain('bg-gray-500');
    expect(fill.className).toContain('dark:bg-[#aec477]');
    expect(fill.parentElement.className).toContain('bg-gray-200');
    expect(fill.parentElement.className).toContain('dark:bg-zinc-700');
    expect($('[data-test=progress-count]').textContent).toBe('18 / 38');
    expect($('[data-test=progress-count]').className).toContain('w-11');
    const bar = $('[role=progressbar]');
    expect(bar.getAttribute('aria-valuenow')).toBe('47');
    expect(bar.getAttribute('aria-valuetext')).toBe('18 of 38 completed');
    expect($('[data-test=progress]').getAttribute('title')).toBe('18 of 38 completed');
  });

  it('never uses a traffic-light colour', () => {
    for (const props of [{ done: 0, total: 3 }, { done: 3, total: 3 }, { done: 9, total: 10, summary: true }]) {
      const { el } = mount(ProgressMeter, props);
      expect(el.innerHTML).not.toMatch(/green|amber|orange|yellow|indigo|emerald|lime/);
    }
  });

  it('names the rejected it leaves out', () => {
    const { $ } = mount(ProgressMeter, { done: 18, total: 38, rejected: 4 });
    expect($('[data-test=progress]').getAttribute('title')).toBe('18 of 38 completed (4 rejected not counted)');
  });

  it('is empty for nothing, and never overflows', async () => {
    const { $, state } = mount(ProgressMeter, {});
    expect($('[data-test=progress-fill]').style.width).toBe('0%');
    expect($('[data-test=progress-count]').textContent).toBe('0 / 0');
    state.done = 5;
    state.total = 4;
    await nextTick();
    expect($('[data-test=progress-fill]').style.width).toBe('100%');
  });

  it('draws the bar alone, bare, and takes its count slot', () => {
    expect(mount(ProgressMeter, { done: 1, total: 2, bare: true }).$('[data-test=progress-count]')).toBeNull();
    expect(mount(ProgressMeter, { done: 1, total: 2, countClass: 'w-14' }).$('[data-test=progress-count]').className).toContain('w-14');
  });

  it('sums a project up: the share, the line with the rejected, and the bar', async () => {
    const { $, state } = mount(ProgressMeter, { done: 18, total: 38, rejected: 4, summary: true });
    expect($('[data-test=progress]')).toBeNull();
    expect($('[data-test=progress-percent]').textContent).toBe('47%');
    expect($('[data-test=progress-line]').textContent).toBe('18 of 38 issues completed (4 rejected not counted)');
    expect($('[data-test=progress-percent]').className).toContain('dark:text-zinc-100');
    expect($('[role=progressbar]').getAttribute('aria-valuetext')).toBe('18 of 38 completed (4 rejected not counted)');
    state.rejected = 0;
    state.noun = 'sub-issues';
    await nextTick();
    expect($('[data-test=progress-line]').textContent).toBe('18 of 38 sub-issues completed');
  });
});

describe('IssuePerson', () => {
  const last = { owner: ada, workspace: 'agentrq-code', agent: 'Claude Code' };

  it('shows the last person at 16px and their agent at 14px, and says who in the tooltip', async () => {
    const { $ } = mount(IssuePerson, { last, assignee: bea });
    const avatar = $('[data-test=owner-avatar] span');
    expect(avatar.className).toContain('w-4 h-4');
    expect($('[data-test=owner-avatar]').getAttribute('title')).toBe('');
    expect($('[data-test=agent-icon]').className).toContain('w-3.5 h-3.5');
    expect($('[data-test=unassigned]')).toBeNull();
    expect($('[data-test=issue-person-label]').textContent).toBe('Ada · agentrq-code · Claude Code. Assigned to Bea');

    const tip = useTooltipStore(pinia);
    $('[data-test=issue-person]').dispatchEvent(new MouseEvent('mouseenter'));
    expect(tip.visible).toBe(true);
    expect(tip.text).toBe('Ada · agentrq-code · Claude Code. Assigned to Bea');
    expect(tip.style.transform).toBe('translate(-100%, -50%)');
    $('[data-test=issue-person]').dispatchEvent(new MouseEvent('mouseleave'));
    expect(tip.visible).toBe(false);
  });

  it('shows no agent icon when the task names none', () => {
    const { $ } = mount(IssuePerson, { last: { owner: ada, workspace: 'w' } });
    expect($('[data-test=agent-icon]')).toBeNull();
    expect($('[data-test=issue-person-label]').textContent).toBe('Ada · w');
  });

  it('shows the assignee before any work, and a dashed circle for nobody', async () => {
    const { $, state } = mount(IssuePerson, { assignee: bea });
    expect($('[data-test=owner-avatar]')).not.toBeNull();
    expect($('[data-test=agent-icon]')).toBeNull();
    expect($('[data-test=issue-person-label]').textContent).toBe('Assigned to Bea');
    state.assignee = null;
    await nextTick();
    expect($('[data-test=owner-avatar]')).toBeNull();
    const circle = $('[data-test=unassigned]');
    expect(circle.className).toContain('w-4 h-4');
    expect(circle.className).toContain('border-dashed');
    expect(circle.className).toContain('dark:border-zinc-500');
    expect($('[data-test=issue-person-label]').textContent).toBe('Unassigned');
  });
});

describe('PeopleStack', () => {
  const people = [
    { owner: ada, workspace: 'agentrq-code', agent: 'Claude Code' },
    { owner: bea, workspace: 'docs-site', agent: 'Codex' },
    { owner: cem },
    { owner: dee, workspace: 'desktop-app' },
    { owner: eli },
  ];
  const full = 'Working on it now: Ada · agentrq-code · Claude Code, Bea · docs-site · Codex, Cem, Dee · desktop-app, eli@x.test';

  it('draws three at most, then +N, and names everyone in its label', () => {
    const { $, $$ } = mount(PeopleStack, { people });
    expect($$('[data-test=owner-avatar]')).toHaveLength(3);
    expect($('[data-test=people-more]').textContent).toBe('+2');
    expect($('[data-test=people-stack]').getAttribute('aria-label')).toBe(full);
    expect($('[data-test=people-stack]').getAttribute('tabindex')).toBe('0');
    expect($('[data-test=people-stack]').getAttribute('role')).toBe('img');
    expect($('[data-test=people-stack]').className).toContain('dark:focus-visible:ring-white/25');
    expect($('[data-test=people-more]').className).toContain('dark:text-zinc-400');
  });

  it('has no +N for three or fewer, and draws nothing for nobody', async () => {
    const { $, $$, state } = mount(PeopleStack, { people: people.slice(0, 3) });
    expect($$('[data-test=owner-avatar]')).toHaveLength(3);
    expect($('[data-test=people-more]')).toBeNull();
    state.people = [{ owner: null }];
    await nextTick();
    expect($('[data-test=people-stack]').getAttribute('aria-label')).toBe('Working on it now: Someone');
    state.people = [];
    await nextTick();
    expect($('[data-test=people-stack]')).toBeNull();
    expect(mount(PeopleStack).$('[data-test=people-stack]')).toBeNull();
  });

  it('draws a person once, though they work in two workspaces, and names both', async () => {
    const { $, $$, state } = mount(PeopleStack, {
      people: [{ owner: ada, workspace: 'a' }, { owner: ada, workspace: 'b' }, { owner: bea }, { owner: cem }, { owner: null }],
    });
    expect($$('[data-test=owner-avatar]')).toHaveLength(3);
    expect($('[data-test=people-more]').textContent).toBe('+1');
    expect($('[data-test=people-stack]').getAttribute('aria-label')).toBe('Working on it now: Ada · a, Ada · b, Bea, Cem, Someone');
    state.people = [{ owner: null }, { owner: null }];
    await nextTick();
    expect($$('[data-test=owner-avatar]')).toHaveLength(2);
  });

  it('shows the whole list in the tooltip on pointing and on focus', () => {
    const { $ } = mount(PeopleStack, { people, title: 'Members', position: 'left' });
    const tip = useTooltipStore(pinia);
    const stack = $('[data-test=people-stack]');
    stack.dispatchEvent(new MouseEvent('mouseenter'));
    expect(tip.text).toBe(full.replace('Working on it now', 'Members'));
    expect(tip.style.transform).toBe('translate(-100%, -50%)');
    stack.dispatchEvent(new MouseEvent('mouseleave'));
    expect(tip.visible).toBe(false);
    stack.dispatchEvent(new FocusEvent('focus'));
    expect(tip.visible).toBe(true);
    stack.dispatchEvent(new FocusEvent('blur'));
    expect(tip.visible).toBe(false);
  });

  it('opens and closes the tooltip on a tap, without following the row\'s link', () => {
    const { $ } = mount(PeopleStack, { people });
    const tip = useTooltipStore(pinia);
    const stack = $('[data-test=people-stack]');
    let followed = 0;
    document.body.addEventListener('click', () => { followed += 1; });

    // A browser's order for a tap: pointerdown, then the compatibility
    // mouseenter and the focus, which both show the tip, then the click.
    const tap = () => {
      const down = new Event('pointerdown', { bubbles: true });
      down.pointerType = 'touch';
      stack.dispatchEvent(down);
      stack.dispatchEvent(new MouseEvent('mouseenter'));
      stack.dispatchEvent(new FocusEvent('focus'));
      const click = new MouseEvent('click', { bubbles: true, cancelable: true });
      stack.dispatchEvent(click);
      return click;
    };
    expect(tap().defaultPrevented).toBe(true);
    expect(tip.visible).toBe(true);
    expect(tip.text).toBe(full);
    tap();
    expect(tip.visible).toBe(false);
    // Another tip on screen: the tap shows this one.
    tip.show({ currentTarget: stack }, 'something else');
    const down = new Event('pointerdown', { bubbles: true });
    down.pointerType = 'touch';
    stack.dispatchEvent(down);
    stack.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }));
    expect(tip.text).toBe(full);
    expect(followed).toBe(0);

    // A mouse click goes on to the row.
    const mouse = new Event('pointerdown', { bubbles: true });
    mouse.pointerType = 'mouse';
    stack.dispatchEvent(mouse);
    const click = new MouseEvent('click', { bubbles: true, cancelable: true });
    stack.dispatchEvent(click);
    expect(click.defaultPrevented).toBe(false);
    expect(followed).toBe(1);
  });
});

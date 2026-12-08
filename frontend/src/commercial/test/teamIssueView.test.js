// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// One issue's page, mounted for real at /teams/:teamId/issues/:issueRef
// against a mocked API and a stream the test drives. The dialogs, the
// property menus and the day button are stood in for: they are tested on
// their own, and here only what they take and emit matters.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { TITLE_ACTIONS } from '../utils/projects';
import { useTooltipStore } from '../../stores/tooltipStore';
import { createApp, defineComponent, h, nextTick } from 'vue';
import { createPinia, setActivePinia } from 'pinia';
import { createRouter, createMemoryHistory } from 'vue-router';

const reg = vi.hoisted(() => ({ stubs: {}, handlers: [], connected: null }));

// The calls stubbed in the module that defines each, core or projects, so a
// core store's call is caught too; ../api re-exports both.
const { stubs, only } = vi.hoisted(() => ({
  stubs: {
    getIssue: vi.fn(),
    getIssueHistory: vi.fn(),
    listTeamMembers: vi.fn(),
    fetchUser: vi.fn(),
    getProject: vi.fn(),
    searchProjects: vi.fn(),
    searchIssues: vi.fn(),
    updateIssue: vi.fn(),
    deleteIssue: vi.fn(),
    unlinkIssueTask: vi.fn(),
    removeIssueLink: vi.fn(),
  },
  only: (original, stubs) => ({ ...original, ...Object.fromEntries(Object.entries(stubs).filter(([name]) => name in original)) }),
}));
vi.mock('../../api', async (importOriginal) => only(await importOriginal(), stubs));
vi.mock('../projectApi', async (importOriginal) => only(await importOriginal(), stubs));

vi.mock('../../useEventBus', async () => {
  const { ref } = await import('vue');
  return {
    useEventBus: () => {
      const isConnected = ref(false);
      reg.connected = isConnected;
      return {
        connect: () => { isConnected.value = true; },
        disconnect: () => {},
        onEvent: (fn) => { reg.handlers.push(fn); return () => {}; },
        isConnected,
      };
    },
  };
});

const standIn = vi.hoisted(() => async (name, props, { keyOf = () => name, draw = () => null } = {}) => {
  const { defineComponent: dc, h: hh } = await import('vue');
  return {
    default: dc({
      name,
      props,
      setup(p, { emit, slots }) {
        return () => {
          reg.stubs[keyOf(p)] = { props: p, emit };
          return hh('div', { 'data-stub': name }, draw(p, slots, hh));
        };
      },
    }),
  };
});

vi.mock('../components/projects/WorkOnIssueModal.vue', () => standIn('WorkOnIssueModal', ['show', 'teamId', 'issue', 'projectName', 'projectWorkspaces', 'me', 'blockedBy']));
// Each list draws its rows as links, as the real one does, so focus can land on one.
vi.mock('../components/projects/IssueBlockers.vue', () => standIn('IssueBlockers', ['teamId', 'issue', 'kind', 'list', 'linkOf'], {
  keyOf: (p) => `blockers:${p.kind}`,
  draw: (p, slots, hh) => [hh('div', { 'data-test': `issue-${p.kind}` },
    p.list.map((b) => hh('a', { href: `#${b.identifier}`, 'data-test': 'blocker-row' }, b.identifier)))],
}));
vi.mock('../components/projects/NewIssueModal.vue', () => standIn('NewIssueModal', ['show', 'teamId', 'projectId', 'parentId', 'members']));
vi.mock('../components/projects/EditIssueModal.vue', () => standIn('EditIssueModal', ['show', 'teamId', 'issue']));
vi.mock('../../components/DeleteModal.vue', () => standIn('DeleteModal', ['show', 'title', 'message', 'confirmLabel'], {
  keyOf: (p) => `delete:${p.title}`,
}));
vi.mock('../components/projects/LinkGroups.vue', () => standIn('LinkGroups', ['links', 'teamId', 'empty', 'removable']));
vi.mock('../components/projects/AddLinkModal.vue', () => standIn('AddLinkModal', ['show', 'teamId', 'issueId', 'links']));
// A menu draws its icon slot for no option and for each option, as the real
// one does for its button and its list.
vi.mock('../components/projects/PropertyMenu.vue', () => standIn('PropertyMenu', ['modelValue', 'options', 'ariaLabel', 'placeholder', 'disabled', 'reason', 'lockedTip', 'fullTitle'], {
  keyOf: (p) => `menu:${p.ariaLabel}`,
  draw: (p, slots, hh) => [
    slots.icon?.({ option: null }),
    ...p.options.map((o) => hh('span', { 'data-test': 'menu-option', 'data-value': o.value }, [slots.icon?.({ option: o }), o.label])),
  ],
}));
vi.mock('../components/projects/DayButton.vue', () => standIn('DayButton', ['modelValue', 'label', 'placeholder', 'pastWarning'], {
  keyOf: (p) => `day:${p.label}`,
}));

import * as api from '../api';
import { useToasts } from '../../composables/useToasts';
import TeamIssueView from '../views/TeamIssueView.vue';

const alice = { userId: 'u1', name: 'Alice', picture: 'https://x/a.png' };
const bob = { userId: 'u2', name: 'Bob' };
const BANNER = 'Changed by someone else: reload to see it';

const flush = async () => {
  for (let i = 0; i < 4; i += 1) {
    await new Promise((resolve) => setTimeout(resolve, 0));
    await nextTick();
  }
};
const settle = async () => {
  await new Promise((resolve) => setTimeout(resolve, 250));
  await flush();
};
const failure = (status, message = 'nope', extra = {}) => Object.assign(new Error(message), { status, ...extra });
const deferred = () => {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
};

let app;
let el;
let router;

async function mount(path = '/teams/t1/issues/PLT-12') {
  el = document.createElement('div');
  document.body.appendChild(el);
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/teams/:teamId/issues/:issueRef', component: { render: () => null } },
      { path: '/:rest(.*)*', component: { render: () => null } },
    ],
  });
  await router.push(path);
  await router.isReady();
  const pinia = createPinia();
  setActivePinia(pinia);
  app = createApp(defineComponent({ render: () => h(TeamIssueView) })).use(pinia).use(router);
  app.mount(el);
  await flush();
  return el;
}

const $ = (sel) => document.body.querySelector(sel);
const $$ = (sel) => [...document.body.querySelectorAll(sel)];
const text = (node) => {
  if (!node) return undefined;
  const walker = document.createTreeWalker(node, NodeFilter.SHOW_TEXT);
  const parts = [];
  while (walker.nextNode()) parts.push(walker.currentNode.nodeValue);
  return parts.join(' ').replace(/\s+/g, ' ').trim();
};
const click = async (node) => {
  node.click();
  await flush();
};
const hover = (node) => {
  node.dispatchEvent(new MouseEvent('mouseenter'));
  node.dispatchEvent(new MouseEvent('mouseleave'));
};
const toasts = () => useToasts().toasts.value.map((t) => t.message);
const stub = (name) => reg.stubs[name];
const emit = async (name, event, ...args) => {
  stub(name).emit(event, ...args);
  await flush();
};
const streamed = async (ev) => {
  for (const fn of reg.handlers) fn(ev);
  await flush();
};
const issueEvent = (type, id) => ({ type: `team.${type}`, teamId: 't1', payload: id === undefined ? {} : { id } });

// ---------------------------------------------------------------------------

const ISSUE = {
  id: 'i1', identifier: 'PLT-12', title: 'Fix sync', description: 'It **breaks**.', status: 'ongoing', priority: 'high',
  projectId: 'p1', projectName: 'Desktop', milestoneId: 'm1', milestoneName: 'Alpha', parentId: '', assignee: alice,
  createdBy: alice, createdAt: '2026-11-01T10:00:00Z', dueDate: '2026-12-20', version: 3,
};
const SUBS = [
  { id: 's1', identifier: 'PLT-13', title: 'Part one', status: 'completed', priority: 'low' },
  { id: 's2', identifier: 'PLT-14', title: 'Part two', status: 'ongoing', priority: 'none', blockedByOpen: 1, openBlockers: ['PLT-3'] },
  { id: 's3', identifier: 'PLT-15', title: 'Dropped', status: 'rejected', priority: 'none' },
];
const OPEN_TASK = { taskId: 'k1', title: 'Sync it', status: 'ongoing', owner: bob, workspace: { workspaceId: 'w2', name: 'api' }, agent: 'claude-code', createdAt: '2026-11-03T10:00:00Z' };
const DONE_TASK = { taskId: 'k2', title: 'Try it', status: 'completed', owner: alice, workspace: { workspaceId: 'w1', name: 'web' }, createdAt: '2026-11-02T10:00:00Z' };
const detail = (over = {}) => ({
  issue: { ...ISSUE }, parent: null, subIssues: SUBS, tasks: [DONE_TASK, OPEN_TASK],
  links: [{ id: 'l1', url: 'https://github.com/x/y/pull/1', title: 'PR 1' }], ...over,
});
const HISTORY = [
  { id: 'h1', action: 'created', actor: alice, createdAt: '2026-11-01T10:00:00Z' },
  { id: 'h2', action: 'statusChanged', to: 'ongoing', agent: 'claude-code', byWorkspaceId: 'w2', createdAt: '2026-11-03T10:00:00Z' },
  { id: 'h3', action: 'priorityChanged', to: 'high', agent: 'helper-bot', createdAt: '2026-11-04T10:00:00Z' },
];
const PROJECTS = [
  { id: 'p1', name: 'Desktop', status: 'ongoing', icon: 'desktop', color: 'blue' },
  { id: 'p2', name: 'Old', status: 'archived' },
  { id: 'p3', name: 'Sync', status: 'blocked', icon: 'sync', color: 'red' },
];
const TOP = [
  { id: 'i1', identifier: 'PLT-12', title: 'Fix sync', status: 'ongoing' },
  { id: 'i9', identifier: 'PLT-9', title: 'Other', status: 'backlog' },
];
const projectDetail = (over = {}) => ({
  project: { id: 'p1', name: 'Desktop', icon: 'desktop', color: 'blue' },
  milestones: [{ id: 'm1', name: 'Alpha' }], workspaces: [{ workspaceId: 'w1', name: 'web', owner: alice }], ...over,
});

beforeEach(() => {
  vi.clearAllMocks();
  reg.stubs = {};
  reg.handlers = [];
  useToasts().toasts.value = [];
  api.getIssue.mockResolvedValue(detail());
  api.getIssueHistory.mockResolvedValue({ activities: HISTORY });
  api.listTeamMembers.mockResolvedValue({ members: [alice, bob, { userId: 'u3', email: 'c@x.io' }] });
  api.fetchUser.mockResolvedValue({ id: 'u1' });
  api.getProject.mockResolvedValue(projectDetail());
  api.searchProjects.mockResolvedValue({ projects: PROJECTS });
  api.searchIssues.mockResolvedValue({ issues: TOP });
});

afterEach(() => {
  app?.unmount();
  el?.remove();
  app = null;
});

describe('TeamIssueView', () => {
  it('keeps Edit and Delete hidden until the header is hovered or holds focus', async () => {
    api.getIssue.mockResolvedValue(detail());
    await mount();

    const actions = $('[data-test="issue-actions"]');
    expect($('[data-test="issue-header"]').classList).toContain('group/title');
    expect(actions.classList).toContain('shrink-0');
    for (const c of TITLE_ACTIONS.split(' ')) expect(actions.classList).toContain(c);
    expect([...actions.querySelectorAll('button')].map((b) => b.dataset.test)).toEqual(['issue-edit', 'issue-delete']);
  });

  it('keeps Work on it always shown at the right of the title row, after the hover-only icons', async () => {
    api.getIssue.mockResolvedValue(detail({ tasks: [DONE_TASK] }));
    await mount();

    const work = $('[data-test="work-open"]');
    // Not one of the hover-only icons: they fade in beside it, keeping their space.
    expect(work.closest('[data-test="issue-actions"]')).toBeNull();
    expect(work.closest('[data-test="issue-header"]')).not.toBeNull();
    expect(work.previousElementSibling).toBe($('[data-test="issue-actions"]'));
    expect(work.nextElementSibling).toBeNull();
    expect(work.getAttribute('aria-label')).toBe('Work on it in my workspace');
    expect(work.getAttribute('aria-keyshortcuts')).toBe('S');
    expect([...work.querySelectorAll('span')].map((s) => s.textContent)).toEqual(['Work on it in my workspace', 'Work on it']);
    // The section below has no second way to do it.
    expect($('[data-test="issue-working"] [aria-label="Work on it in my workspace"]')).toBeNull();

    work.dispatchEvent(new MouseEvent('mouseenter'));
    expect(useTooltipStore().text).toBe('Work on it in my workspace · S');
    work.dispatchEvent(new MouseEvent('mouseleave'));
  });

  it('S works on the issue', async () => {
    api.getIssue.mockResolvedValue(detail({ tasks: [DONE_TASK] }));
    await mount();
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 's', bubbles: true }));
    await flush();
    expect(stub('WorkOnIssueModal').props.show).toBe(true);
  });

  it('S does nothing while a task is open, as its button is disabled, whose tooltip says why in a few words', async () => {
    api.getIssue.mockResolvedValue(detail());
    await mount();
    const work = $('[data-test="work-open"]');
    expect(work.disabled).toBe(true);
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 's', bubbles: true }));
    await flush();
    expect(stub('WorkOnIssueModal').props.show).toBe(false);

    work.dispatchEvent(new MouseEvent('mouseenter'));
    expect(useTooltipStore().text).toBe('One open task at a time');
    work.dispatchEvent(new MouseEvent('mouseleave'));
  });

  it('S and C open nothing over a dialog of the page', async () => {
    api.getIssue.mockResolvedValue(detail({ tasks: [DONE_TASK] }));
    await mount();
    const press = async (key) => {
      window.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }));
      await flush();
    };
    for (const [open, close] of [['issue-edit', 'EditIssueModal'], ['issue-delete', 'delete:Delete issue'], ['issue-add-link', 'AddLinkModal'], ['add-subissue', 'NewIssueModal']]) {
      await click($(`[data-test=${open}]`));
      await press('s');
      expect(stub('WorkOnIssueModal').props.show, open).toBe(false);
      await press('c');
      // A new issue asked from here stays a sub-issue; C opens no other.
      expect(stub('NewIssueModal').props.show, open).toBe(close === 'NewIssueModal');
      if (close === 'NewIssueModal') expect(stub('NewIssueModal').props.parentId).toBe('i1');
      await emit(close, 'close');
    }
    await press('s');
    expect(stub('WorkOnIssueModal').props.show).toBe(true);
    await press('c');
    expect(stub('NewIssueModal').props.show).toBe(false);
  });

  it('S and C do nothing on an issue that has not loaded', async () => {
    api.getIssue.mockRejectedValueOnce(failure(500));
    await mount();
    expect($('[data-test="issue-failed"]')).not.toBeNull();
    for (const key of ['s', 'c']) window.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }));
    api.getIssue.mockResolvedValue(detail({ tasks: [DONE_TASK] }));
    await click($('[data-test="issue-retry"]'));
    expect(stub('WorkOnIssueModal').props.show).toBe(false);
    expect(stub('NewIssueModal').props.show).toBe(false);
  });

  it('shows the issue: its heading, properties, description, sub-issues, who worked on it, links and history', async () => {
    api.getIssue.mockResolvedValue(detail({ issue: { ...ISSUE, subIssues: 3, subIssuesCompleted: 1 } }));
    await mount();

    expect(api.getIssue).toHaveBeenCalledWith('t1', 'PLT-12');
    expect(api.getIssueHistory).toHaveBeenCalledWith('t1', 'i1', { limit: 100, cursor: '' });
    expect(api.searchIssues).toHaveBeenCalledWith('t1', expect.objectContaining({ project: 'p1', parent: 'none' }));
    expect(text($('[data-test="issue-heading"]'))).toBe('Fix sync');
    expect(text($('[data-test="issue-ident"]'))).toBe('PLT-12');
    expect(text($('[data-test="issue-project-crumb"]'))).toBe('Desktop');
    expect($('[data-test="issue-project-crumb"]').getAttribute('href')).toBe('/teams/t1/projects/p1?tab=issues');
    expect($('[data-test="issue-description"] strong').textContent).toBe('breaks');
    expect($('[data-test="issue-describe"]')).toBeNull();
    expect(text($('[data-test="issue-created"]'))).toContain('Alice ·');

    // Properties.
    expect(stub('menu:Assignee').props.modelValue).toBe('u1');
    expect(stub('menu:Assignee').props.options.map((o) => o.label)).toEqual(['Unassigned', 'Alice', 'Bob', 'c@x.io']);
    expect(stub('menu:Milestone').props.modelValue).toBe('m1');
    expect(stub('menu:Milestone').props.options).toEqual([{ value: '', label: 'No milestone' }, { value: 'm1', label: 'Alpha' }]);
    // An archived project is not offered, unless it is the issue's own.
    expect(stub('menu:Project').props.options.map((o) => o.value)).toEqual(['p1', 'p3']);
    // An issue is not its own parent.
    expect(stub('menu:Parent').props.options.map((o) => o.value)).toEqual(['', 'i9']);
    // A parent's title can be long: cut short, whole in its tooltip.
    expect(stub('menu:Parent').props.fullTitle).toBe(true);
    expect(stub('menu:Status').props.fullTitle).toBeUndefined();
    // With sub-issues of its own, it can't become one.
    expect(stub('menu:Parent').props.disabled).toBe(true);
    expect(stub('menu:Parent').props.lockedTip).toBe('It has sub-issues of its own:\none level only');
    expect(stub('day:Due date').props.modelValue).toBe('2026-12-20');
    expect(stub('day:Due date').props.pastWarning).toBe(true);

    // Status follows the open task.
    expect(stub('menu:Status').props.disabled).toBe(true);
    expect(stub('menu:Status').props.reason).toBe("Follows Bob's open task");
    expect(stub('menu:Status').props.lockedTip).toBe('Follows the open task: once it closes,\nset it here, or unlink the task.');

    // Sub-issues: the rejected one not counted.
    expect(text($('[data-test="subissue-progress"]'))).toBe('1 of 2 completed');
    expect($$('[data-test="issue-subissues"] [data-test="issue-row"]')).toHaveLength(3);
    // A sub-issue row carries its open blockers, named as the server sends them.
    expect([...$$('[data-test="issue-subissues"] [data-test="blocked-mark"]')].map((m) => m.getAttribute('aria-label'))).toEqual(['Blocked by PLT-3']);
    expect($('[data-test="issue-subissues"] [aria-current="page"]')).toBeNull();
    expect(text($('[data-test="add-subissue"]'))).toBe('Add a sub-issue');
    expect($('[data-test="subissues-parent"]')).toBeNull();

    // Worked on by: the open task first.
    expect(text($('[data-test="issue-working"] h2'))).toBe('Worked on by 2');
    expect($$('[data-test="issue-task-workspace"]').map(text)).toEqual(['api', 'web']);
    expect($$('[data-test="issue-task"]')[0].querySelector('a').getAttribute('href')).toBe('/teams/t1/workspaces/w2/tasks/k1');
    expect(text($$('[data-test="issue-task"]')[0])).toContain('Claude Code');
    expect($('[data-test="work-open"]').disabled).toBe(true);
    expect($('[data-test="work-open"]').getAttribute('aria-describedby')).toBe('issue-open-note');
    expect(text($('[data-test="open-task-note"]'))).toBe("PLT-12 already has an open task in Bob's api");
    expect($('[data-test="issue-no-tasks"]')).toBeNull();

    expect(text($('[data-test="issue-links"] h2'))).toBe('Links 1');
    expect(stub('LinkGroups').props.links).toEqual([{ id: 'l1', kind: 'url', url: 'https://github.com/x/y/pull/1', title: 'PR 1', addedBy: undefined }]);

    const history = $$('[data-test="history-row"]').map(text);
    expect(history[0]).toContain('Alice created the issue');
    expect(history[1]).toContain('Claude Code in api moved it to Ongoing');
    expect(history[2]).toContain('helper-bot set the priority to High');

    expect(stub('WorkOnIssueModal').props.projectWorkspaces).toEqual([{ workspaceId: 'w1', name: 'web', owner: alice }]);
    expect(stub('WorkOnIssueModal').props.me).toBe('u1');
    expect(stub('NewIssueModal').props.members).toHaveLength(3);
    expect(stub('delete:Delete issue').props.message).toBe('Delete PLT-12 for the whole team? Its history goes with it. Its tasks stay, and stop working on it; its sub-issues become top-level issues.');
  });

  it('a bare issue asks for a description, and has no one on it, no links and no sub-issues', async () => {
    api.getIssue.mockResolvedValue(detail({
      issue: { ...ISSUE, description: '', assignee: null, milestoneId: '', status: 'completed', createdBy: null, createdAt: '', dueDate: '' },
      subIssues: undefined, tasks: undefined, links: undefined,
    }));
    api.getProject.mockResolvedValue({ project: { id: 'p1', name: 'Desktop' } });
    api.listTeamMembers.mockResolvedValue({});
    api.fetchUser.mockResolvedValue(null);
    api.getIssueHistory.mockResolvedValue({});
    await mount();

    expect($('[data-test="issue-description"]')).toBeNull();
    expect(stub('menu:Assignee').props.modelValue).toBe('');
    expect(stub('menu:Assignee').props.options).toEqual([{ value: '', label: 'Unassigned' }]);
    expect(stub('menu:Milestone').props.modelValue).toBe('');
    expect(stub('menu:Milestone').props.options).toEqual([{ value: '', label: 'No milestone' }]);
    expect(stub('menu:Status').props.disabled).toBe(false);
    expect(stub('menu:Status').props.reason).toBe('');
    expect(stub('menu:Status').props.lockedTip).toBe('');
    expect(stub('menu:Parent').props.disabled).toBe(false);
    expect(stub('menu:Parent').props.lockedTip).toBe('');
    expect(stub('day:Due date').props.pastWarning).toBe(false);
    // No one named it: a placeholder face, and no day.
    expect(text($('[data-test="issue-created"]'))).toBe('? ·');
    expect($('[data-test="subissue-progress"]')).toBeNull();
    // No links yet: the section stays, with its way to add one.
    expect(text($('[data-test="issue-links"] h2'))).toBe('Links 0');
    expect(stub('LinkGroups').props.links).toEqual([]);
    expect($('[data-test="issue-add-link"]')).not.toBeNull();
    expect(text($('[data-test="issue-no-tasks"]'))).toBe("No one yet. Use Work on it above, and your workspace's agent picks it up.");
    expect($('[data-test="work-open"]').disabled).toBe(false);
    expect($('[data-test="work-open"]').getAttribute('aria-describedby')).toBeNull();
    expect($('[data-test="open-task-note"]')).toBeNull();
    expect($$('[data-test="history-row"]')).toHaveLength(0);
    expect(stub('WorkOnIssueModal').props.projectWorkspaces).toEqual([]);
    expect(stub('WorkOnIssueModal').props.me).toBe('');
    expect(stub('delete:Delete issue').props.message).toBe('Delete PLT-12 for the whole team? Its history goes with it. Its tasks stay, and stop working on it.');

    await click($('[data-test="issue-describe"]'));
    expect(stub('EditIssueModal').props.show).toBe(true);
    await emit('EditIssueModal', 'close');
    expect(stub('EditIssueModal').props.show).toBe(false);
  });

  it('closed tasks leave the status to be set by hand, and say so', async () => {
    api.getIssue.mockResolvedValue(detail({ tasks: [DONE_TASK, { ...OPEN_TASK, status: 'rejected', owner: undefined, workspace: { workspaceId: 'w9' }, agent: '' }] }));
    await mount();
    expect(stub('menu:Status').props.disabled).toBe(false);
    expect(stub('menu:Status').props.reason).toBe('Its tasks are closed; set it by hand. The next change to a task sets it again.');
    // A task with no owner or workspace still has its row.
    expect($$('[data-test="issue-task-workspace"]').map(text)).toEqual(['', 'web']);
    expect($$('[data-test="issue-task-unlink"]')[0].getAttribute('aria-label')).toBe("Unlink undefined's task");
  });

  it('an open task whose owner has no name is still followed', async () => {
    api.getIssue.mockResolvedValue(detail({ tasks: [{ ...OPEN_TASK, owner: undefined }] }));
    await mount();
    expect(stub('menu:Status').props.reason).toBe('Follows its open task');
  });

  it("a project the issue is in but the list doesn't hold is offered from the page's own read", async () => {
    api.searchProjects.mockResolvedValue({ projects: [PROJECTS[2]] });
    await mount();
    expect(stub('menu:Project').props.options).toEqual([
      { value: 'p1', label: 'Desktop', icon: 'desktop', color: 'blue' },
      { value: 'p3', label: 'Sync', icon: 'sync', color: 'red' },
    ]);
  });

  it('an issue in an archived project still offers that project', async () => {
    api.searchProjects.mockResolvedValue({ projects: [{ ...PROJECTS[0], status: 'archived' }, PROJECTS[1]] });
    await mount();
    expect(stub('menu:Project').props.options.map((o) => o.value)).toEqual(['p1']);
  });

  it("a sub-issue shows its parent's sub-issues, itself among them, and adds to the parent", async () => {
    const sub = { ...ISSUE, id: 's2', identifier: 'PLT-14', title: 'Part two', parentId: 'i0' };
    const parentIssue = { id: 'i0', identifier: 'PLT-10', title: 'Big one', status: 'ongoing' };
    api.getIssue.mockImplementation(async (team, ref) => (ref === 'i0'
      ? { issue: parentIssue, subIssues: SUBS }
      : detail({ issue: sub, parent: parentIssue, subIssues: undefined, tasks: [] })));
    await mount('/teams/t1/issues/PLT-14');

    expect(api.getIssue).toHaveBeenCalledWith('t1', 'i0');
    expect(text($('[data-test="issue-subissues"] h2'))).toBe('Sub-issues of PLT-10');
    expect($('[data-test="subissues-parent"]').getAttribute('href')).toBe('/teams/t1/issues/PLT-10');
    expect($$('[data-test="issue-subissues"] [data-test="issue-row"]')).toHaveLength(3);
    expect(text($('[data-test="issue-subissues"] [aria-current="page"]'))).toContain('Part two');
    expect(text($('[data-test="add-subissue"]'))).toBe('Add to PLT-10');
    // A sub-issue deleted leaves its parent's other sub-issues as they are.
    expect(stub('delete:Delete issue').props.message).not.toContain('top-level');

    await click($('[data-test="add-subissue"]'));
    expect(stub('NewIssueModal').props.show).toBe(true);
    expect(stub('NewIssueModal').props.parentId).toBe('i0');
    expect(stub('NewIssueModal').props.projectId).toBe('p1');
  });

  it('adds a sub-issue to this one, and C opens a new issue in its project', async () => {
    await mount();
    await click($('[data-test="add-subissue"]'));
    expect(stub('NewIssueModal').props.parentId).toBe('i1');
    await emit('NewIssueModal', 'close');
    expect(stub('NewIssueModal').props.show).toBe(false);

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'c', bubbles: true }));
    await flush();
    expect(stub('NewIssueModal').props.show).toBe(true);
    expect(stub('NewIssueModal').props.parentId).toBe('');

    api.getIssue.mockClear();
    await emit('NewIssueModal', 'created', { issue: { identifier: 'PLT-20' } });
    expect(stub('NewIssueModal').props.show).toBe(false);
    expect(toasts()).toEqual(['PLT-20 created']);
    expect(api.getIssue).toHaveBeenCalledTimes(1);
  });

  it('saves each property as it is changed, one after another, from the version each made', async () => {
    const first = deferred();
    const { description, ...undescribed } = ISSUE;
    api.updateIssue.mockImplementationOnce(() => first.promise)
      .mockImplementation(async (team, id, fields, version) => ({ ...undescribed, ...fields, version: version + 1 }));
    await mount();

    await emit('menu:Priority', 'update:modelValue', 'urgent');
    await emit('menu:Assignee', 'update:modelValue', 'u2');
    expect(api.updateIssue).toHaveBeenCalledTimes(1);
    expect(api.updateIssue).toHaveBeenLastCalledWith('t1', 'i1', { priority: 'urgent' }, 3);
    first.resolve({ ...ISSUE, priority: 'urgent', version: 4 });
    await flush();
    expect(api.updateIssue).toHaveBeenCalledTimes(2);
    expect(api.updateIssue).toHaveBeenLastCalledWith('t1', 'i1', { assigneeUserId: 'u2' }, 4);

    await emit('menu:Status', 'update:modelValue', 'blocked');
    expect(api.updateIssue).toHaveBeenLastCalledWith('t1', 'i1', { status: 'blocked' }, 5);
    await emit('menu:Milestone', 'update:modelValue', '');
    expect(api.updateIssue).toHaveBeenLastCalledWith('t1', 'i1', { milestoneId: '' }, 6);
    await emit('menu:Parent', 'update:modelValue', 'i9');
    expect(api.updateIssue).toHaveBeenLastCalledWith('t1', 'i1', { parentId: 'i9' }, 7);
    await emit('day:Due date', 'update:modelValue', '2027-01-01');
    expect(api.updateIssue).toHaveBeenLastCalledWith('t1', 'i1', { dueDate: '2027-01-01' }, 8);
    expect(stub('day:Due date').props.modelValue).toBe('2027-01-01');
    // The answer leaves an empty description out: it is cleared, not kept.
    expect($('[data-test="issue-description"]')).toBeNull();
  });

  it('moved to another project, the page reads that project again', async () => {
    api.updateIssue.mockImplementation(async (team, id, fields, version) => ({ ...ISSUE, ...fields, version: version + 1 }));
    await mount();
    api.getIssue.mockResolvedValue(detail({ issue: { ...ISSUE, projectId: 'p3', projectName: 'Sync', version: 4 } }));
    api.getProject.mockClear();
    await emit('menu:Project', 'update:modelValue', 'p3');
    expect(api.updateIssue).toHaveBeenLastCalledWith('t1', 'i1', { projectId: 'p3' }, 3);
    expect(api.getProject).toHaveBeenCalledWith('t1', 'p3');
  });

  it('a save that lost to a teammate says so, and Reload reads the issue again', async () => {
    api.updateIssue.mockRejectedValue(failure(409, 'conflict', { conflict: true }));
    await mount();
    await emit('menu:Priority', 'update:modelValue', 'low');
    expect(text($('[data-test="issue-conflict"]'))).toBe(`${BANNER} Reload`);
    expect(stub('menu:Priority').props.modelValue).toBe('high');
    expect(toasts()).toEqual([]);

    api.getIssue.mockResolvedValue(detail({ issue: { ...ISSUE, priority: 'low', version: 4 } }));
    await click($('[data-test="issue-reload"]'));
    expect($('[data-test="issue-conflict"]')).toBeNull();
    expect(stub('menu:Priority').props.modelValue).toBe('low');
  });

  it("a refused save says the server's words, and the next one still goes", async () => {
    await mount();
    api.updateIssue.mockRejectedValueOnce(failure(400, 'the due date is not a day'))
      .mockResolvedValueOnce({ ...ISSUE, priority: 'low', version: 4 });
    await emit('day:Due date', 'update:modelValue', 'soon');
    expect(toasts()).toEqual(['The due date is not a day']);
    expect($('[data-test="issue-conflict"]')).toBeNull();
    await emit('menu:Priority', 'update:modelValue', 'low');
    expect(stub('menu:Priority').props.modelValue).toBe('low');
  });

  it('edits the title and description through Edit issue', async () => {
    await mount();
    const edit = $('[data-test="issue-edit"]');
    hover(edit);
    await click(edit);
    expect(stub('EditIssueModal').props.show).toBe(true);
    expect(stub('EditIssueModal').props.issue.version).toBe(3);
    await emit('EditIssueModal', 'saved', { ...ISSUE, title: 'Fix the sync', description: 'Now *slow*.', version: 4 });
    expect(stub('EditIssueModal').props.show).toBe(false);
    expect(text($('[data-test="issue-heading"]'))).toBe('Fix the sync');
    expect($('[data-test="issue-description"] em').textContent).toBe('slow');
  });

  it('Work on it starts a task, says where, and shows it at once', async () => {
    api.getIssue.mockResolvedValue(detail({ tasks: [DONE_TASK] }));
    await mount();
    await click($('[data-test="work-open"]'));
    expect(stub('WorkOnIssueModal').props.show).toBe(true);
    expect(stub('WorkOnIssueModal').props.projectName).toBe('Desktop');
    await emit('WorkOnIssueModal', 'close');
    expect(stub('WorkOnIssueModal').props.show).toBe(false);

    const later = deferred();
    api.getIssue.mockReturnValueOnce(later.promise);
    await click($('[data-test="work-open"]'));
    await emit('WorkOnIssueModal', 'started', {
      workspace: { name: 'web' },
      issue: { issue: { ...ISSUE, version: 4 }, tasks: [DONE_TASK, OPEN_TASK] },
    });
    expect(stub('WorkOnIssueModal').props.show).toBe(false);
    expect(toasts()).toEqual(['Task created in web']);
    expect($$('[data-test="issue-task"]')).toHaveLength(2);
    expect($('[data-test="work-open"]').disabled).toBe(true);
    later.resolve(detail());
    await flush();
  });

  it('a task started with no workspace named, and no tasks in the answer, says your workspace', async () => {
    api.getIssue.mockResolvedValue(detail({ tasks: [] }));
    await mount();
    await emit('WorkOnIssueModal', 'started', { issue: { issue: { ...ISSUE, version: 4 } } });
    expect(toasts()).toEqual(['Task created in your workspace']);
  });

  it('adds a link through AddLinkModal and removes one, which the page reads again; a refused remove says why', async () => {
    await mount();
    // Set bare, as the template writes it: the stand-in takes it untyped.
    expect(stub('LinkGroups').props.removable).toBe('');
    expect(stub('AddLinkModal').props.show).toBe(false);
    await click($('[data-test="issue-add-link"]'));
    expect(stub('AddLinkModal').props).toMatchObject({ show: true, teamId: 't1', issueId: 'i1' });
    expect(stub('AddLinkModal').props.links).toHaveLength(1);
    await emit('AddLinkModal', 'close');
    expect(stub('AddLinkModal').props.show).toBe(false);

    await click($('[data-test="issue-add-link"]'));
    const added = { id: 'l2', url: 'https://x.test/a', title: 'A', source: 'manual', addedBy: alice };
    api.getIssue.mockResolvedValue(detail({ links: [detail().links[0], added] }));
    const reads = api.getIssue.mock.calls.length;
    await emit('AddLinkModal', 'added', added);
    expect(stub('AddLinkModal').props.show).toBe(false);
    expect(text($('[data-test="issue-links"] h2'))).toBe('Links 2');
    await vi.waitFor(() => expect(api.getIssue.mock.calls.length).toBeGreaterThan(reads));

    api.removeIssueLink.mockResolvedValue(undefined);
    api.getIssue.mockResolvedValue(detail({ links: [added] }));
    await emit('LinkGroups', 'remove', { id: 'l1' });
    expect(api.removeIssueLink).toHaveBeenCalledWith('t1', 'i1', 'l1');
    expect(stub('LinkGroups').props.links.map((l) => l.id)).toEqual(['l2']);

    api.removeIssueLink.mockRejectedValueOnce(failure(500, 'failed to remove the link'));
    await emit('LinkGroups', 'remove', { id: 'l2' });
    expect(toasts()).toEqual(['Failed to remove the link']);
    expect(stub('LinkGroups').props.links.map((l) => l.id)).toEqual(['l2']);
  });

  it('a link found in a task\'s reply carries the agent, its workspace and the task', async () => {
    api.getIssue.mockResolvedValue(detail({ links: [{ id: 'l3', url: 'https://github.com/x/y/pull/3', title: 'r#3', source: 'auto', agent: 'claude-code', workspace: 'api', fromTaskTitle: 'Sync it', addedBy: bob }] }));
    await mount();
    expect(stub('LinkGroups').props.links).toEqual([{ id: 'l3', kind: 'url', url: 'https://github.com/x/y/pull/3', title: 'r#3', addedBy: bob, found: true, agent: 'claude-code', workspace: 'api', fromTask: 'Sync it' }]);
  });

  it('an issue an event trigger created says so in its byline and its history', async () => {
    api.getIssue.mockResolvedValue(detail({ issue: { ...ISSUE, triggerId: 'e1' } }));
    await mount();
    expect(text($('[data-test="issue-created"]'))).toContain("Alice's event trigger ·");
    const history = $$('[data-test="history-row"]').map(text);
    expect(history[0]).toContain("Alice's event trigger created the issue");
    expect(history[1]).toContain('Claude Code in api moved it to Ongoing');
  });

  it("unlinks a task through DeleteModal, saying whose it is, and a refused unlink says why", async () => {
    api.unlinkIssueTask.mockResolvedValue(undefined);
    api.getIssue.mockResolvedValue(detail({ issue: { ...ISSUE, taskId: 'k1', taskStatus: 'ongoing' } }));
    await mount();
    const [openUnlink] = $$('[data-test="issue-task-unlink"]');
    hover(openUnlink);
    await click(openUnlink);
    expect(stub('delete:Unlink the task').props.show).toBe(true);
    // Another task stays linked: the issue follows it, not the status it had.
    expect(stub('delete:Unlink the task').props.message).toBe("Bob's task in api stops working on PLT-12. The task itself stays, and the issue follows its other tasks again.");
    await emit('delete:Unlink the task', 'close');
    expect(stub('delete:Unlink the task').props.show).toBe(false);
    expect(stub('delete:Unlink the task').props.message).toBe('');

    api.getIssue.mockResolvedValue(detail({ tasks: [DONE_TASK] }));
    await click(openUnlink);
    await emit('delete:Unlink the task', 'confirm');
    expect(api.unlinkIssueTask).toHaveBeenCalledWith('t1', 'i1', 'k1');
    expect($$('[data-test="issue-task"]')).toHaveLength(1);

    api.unlinkIssueTask.mockRejectedValueOnce(failure(500, 'failed to unlink the task'));
    await click($('[data-test="issue-task-unlink"]'));
    await emit('delete:Unlink the task', 'confirm');
    expect(toasts()).toEqual(['Failed to unlink the task']);
  });

  it('unlinking a task the issue does not follow says the issue keeps its status', async () => {
    api.getIssue.mockResolvedValue(detail({ issue: { ...ISSUE, taskId: 'k1', taskStatus: 'ongoing' } }));
    await mount();
    const unlinks = $$('[data-test="issue-task-unlink"]');
    expect(unlinks).toHaveLength(2);
    await click(unlinks[1]);
    expect(stub('delete:Unlink the task').props.message).toBe("Alice's task in web stops working on PLT-12. The task itself stays, and the issue keeps its status.");
  });

  it("the last task, with no owner or workspace, is unlinked as the task, in its workspace, and the issue keeps its status", async () => {
    api.getIssue.mockResolvedValue(detail({ tasks: [{ ...DONE_TASK, owner: undefined, workspace: { workspaceId: 'w9' } }] }));
    await mount();
    await click($('[data-test="issue-task-unlink"]'));
    expect(stub('delete:Unlink the task').props.message).toBe('The task in its workspace stops working on PLT-12. The task itself stays, and the issue keeps its status.');
  });

  it('keeps an empty milestone and parent in the icon column, and gives the due date its calendar', async () => {
    api.getIssue.mockResolvedValue(detail({ issue: { ...detail().issue, milestoneId: '', parentId: '' } }));
    await mount();
    const empties = $$('[data-test="menu-option"][data-value=""]');
    // Assignee, milestone and parent each offer an empty choice, drawn with a mark of the icon's size.
    expect(empties).toHaveLength(3);
    for (const e of empties) expect(e.firstElementChild?.getAttribute('aria-hidden')).toBe('true');
    expect(empties.filter((e) => e.firstElementChild.className === 'w-3.5 h-3.5 shrink-0')).toHaveLength(2);
    expect($('[data-test="due-icon"]').getAttribute('aria-hidden')).toBe('true');
  });

  it('deletes through DeleteModal and goes back to the project', async () => {
    api.deleteIssue.mockResolvedValue(undefined);
    await mount();
    const del = $('[data-test="issue-delete"]');
    hover(del);
    await click(del);
    expect(stub('delete:Delete issue').props.show).toBe(true);
    await emit('delete:Delete issue', 'close');
    expect(stub('delete:Delete issue').props.show).toBe(false);

    await click(del);
    await emit('delete:Delete issue', 'confirm');
    expect(stub('delete:Delete issue').props.show).toBe(false);
    expect(api.deleteIssue).toHaveBeenCalledWith('t1', 'i1', 3);
    expect(toasts()).toEqual(['PLT-12 deleted']);
    expect(router.currentRoute.value.fullPath).toBe('/teams/t1/projects/p1?tab=issues');
  });

  it('a refused delete says why, and one that lost to a teammate shows the banner', async () => {
    await mount();
    api.deleteIssue.mockRejectedValueOnce(failure(500, 'failed to delete the issue'));
    await emit('delete:Delete issue', 'confirm');
    expect(toasts()).toEqual(['Failed to delete the issue']);

    api.deleteIssue.mockRejectedValueOnce(failure(409, 'conflict', { conflict: true }));
    await emit('delete:Delete issue', 'confirm');
    expect(text($('[data-test="issue-conflict"]'))).toContain(BANNER);
    expect(router.currentRoute.value.path).toBe('/teams/t1/issues/PLT-12');
  });

  it("its own delete, coming back on the stream, never shows 'not found' on the way out", async () => {
    api.deleteIssue.mockResolvedValue(undefined);
    await mount();
    await emit('delete:Delete issue', 'confirm');
    await streamed(issueEvent('issue.deleted', 'i1'));
    expect($('[data-test="issue-missing"]')).toBeNull();
  });

  it("follows a teammate's change to this issue, its parent, its sub-issues and its project", async () => {
    await mount();
    api.getIssue.mockClear();

    api.getIssue.mockResolvedValue(detail({ issue: { ...ISSUE, title: 'Renamed', version: 4 } }));
    await streamed(issueEvent('issue.updated', 'i1'));
    await streamed(issueEvent('issue.updated', 'i1'));
    await settle();
    // A burst reads once.
    expect(api.getIssue).toHaveBeenCalledTimes(1);
    expect(text($('[data-test="issue-heading"]'))).toBe('Renamed');

    for (const ev of [issueEvent('issue.updated', 's2'), issueEvent('project.updated', 'p1'), issueEvent('issue.created', 'x9'), issueEvent('issue.updated')]) {
      api.getIssue.mockClear();
      await streamed(ev);
      await settle();
      expect(api.getIssue).toHaveBeenCalledTimes(1);
    }

    // Someone else's issue, another project, or another team: nothing.
    api.getIssue.mockClear();
    await streamed(issueEvent('issue.updated', 'x9'));
    await streamed(issueEvent('issue.deleted', 'x9'));
    await streamed(issueEvent('project.updated', 'p9'));
    await streamed({ type: 'team.issue.updated', teamId: 't2', payload: { id: 'i1' } });
    await settle();
    expect(api.getIssue).not.toHaveBeenCalled();

    // The stream back after a drop reads again.
    reg.connected.value = false;
    await nextTick();
    reg.connected.value = true;
    await settle();
    expect(api.getIssue).toHaveBeenCalledTimes(1);
  });

  describe('blocked by', () => {
    const P3 = { id: 'b3', identifier: 'PLT-3', title: 'Schema', status: 'ongoing', projectId: 'p1' };
    const P5 = { id: 'b5', identifier: 'PLT-5', title: 'Done one', status: 'completed', projectId: 'p1' };
    const P7 = { id: 'b7', identifier: 'PLT-7', title: 'Auth', status: 'backlog', projectId: 'p3' };
    const P20 = { id: 'b20', identifier: 'PLT-20', title: 'Waits on us', status: 'notstarted', projectId: 'p1' };

    it('lists what it waits on, open first, and what it blocks, and the line under the title names the first', async () => {
      api.getIssue.mockResolvedValue(detail({ blockedBy: [P5, P3, P7], blocks: [P20] }));
      await mount();
      expect(stub('blockers:blockedBy').props.list.map((b) => b.identifier)).toEqual(['PLT-3', 'PLT-7', 'PLT-5']);
      expect(stub('blockers:blocks').props.list.map((b) => b.identifier)).toEqual(['PLT-20']);
      expect(stub('blockers:blockedBy').props.issue.identifier).toBe('PLT-12');
      expect(router.resolve(stub('blockers:blockedBy').props.linkOf(P3)).fullPath).toBe('/teams/t1/issues/PLT-3');
      expect(stub('WorkOnIssueModal').props.blockedBy.map((b) => b.identifier)).toEqual(['PLT-3', 'PLT-7', 'PLT-5']);

      expect(text($('[data-test="issue-waiting"]'))).toBe('Waiting on PLT-3 and 1 more');
      expect($('[data-test="issue-waiting-first"]').getAttribute('href')).toBe('/teams/t1/issues/PLT-3');
      expect($('[data-test="issue-waiting"] [data-test="blocked-mark"]').getAttribute('aria-hidden')).toBe('true');
      const more = $('[data-test="issue-waiting-more"]');
      expect(more.getAttribute('aria-label')).toBe('and 1 more: Blocked by PLT-3, PLT-7');
      await click(more);
      expect(document.activeElement).toBe($('[data-test="issue-blockedBy"] [data-test="blocker-row"]'));
    });

    it('one open blocker is named alone, and none open leaves no line', async () => {
      api.getIssue.mockResolvedValue(detail({ blockedBy: [P3, P5] }));
      await mount();
      expect(text($('[data-test="issue-waiting"]'))).toBe('Waiting on PLT-3');
      expect($('[data-test="issue-waiting-more"]')).toBeNull();
      app.unmount();
      el.remove();

      api.getIssue.mockResolvedValue(detail({ blockedBy: [P5] }));
      await mount();
      expect($('[data-test="issue-waiting"]')).toBeNull();
      expect(stub('blockers:blocks').props.list).toEqual([]);
    });

    it("a change made here shows this issue's answer at once and reads the page again; one on another issue only reads", async () => {
      await mount();
      expect($('[data-test="issue-waiting"]')).toBeNull();
      api.getIssue.mockClear();
      const answered = deferred();
      api.getIssue.mockReturnValue(answered.promise);
      await emit('blockers:blockedBy', 'changed', { detail: detail({ blockedBy: [P3] }), own: true });
      expect(text($('[data-test="issue-waiting"]'))).toBe('Waiting on PLT-3');
      expect(api.getIssue).toHaveBeenCalledTimes(1);
      answered.resolve(detail({ blockedBy: [P3], blocks: [P20] }));
      await flush();
      expect(stub('blockers:blocks').props.list.map((b) => b.id)).toEqual(['b20']);

      api.getIssue.mockClear();
      api.getIssue.mockResolvedValue(detail({ blockedBy: [P3] }));
      await emit('blockers:blocks', 'changed', { detail: { issue: { ...P20 }, blockedBy: [] }, own: false });
      expect(api.getIssue).toHaveBeenCalledTimes(1);
      expect(stub('blockers:blocks').props.list).toEqual([]);
    });

    it("follows a teammate's change to an issue it waits on or holds up, and clears the line when it completes", async () => {
      api.getIssue.mockResolvedValue(detail({ blockedBy: [P3], blocks: [P20] }));
      await mount();
      for (const id of ['b3', 'b20']) {
        api.getIssue.mockClear();
        await streamed(issueEvent('issue.updated', id));
        await settle();
        expect(api.getIssue).toHaveBeenCalledTimes(1);
      }
      api.getIssue.mockResolvedValue(detail({ blockedBy: [{ ...P3, status: 'completed' }], blocks: [P20] }));
      await streamed(issueEvent('issue.updated', 'b3'));
      await settle();
      expect($('[data-test="issue-waiting"]')).toBeNull();
    });
  });

  it("a change to its parent reads a sub-issue's page again", async () => {
    const sub = { ...ISSUE, id: 's2', identifier: 'PLT-14', parentId: 'i0' };
    const parentIssue = { id: 'i0', identifier: 'PLT-10', title: 'Big one', status: 'ongoing' };
    api.getIssue.mockImplementation(async (team, ref) => (ref === 'i0'
      ? { issue: parentIssue, subIssues: SUBS }
      : detail({ issue: sub, parent: parentIssue })));
    await mount('/teams/t1/issues/PLT-14');
    api.getIssue.mockClear();
    await streamed(issueEvent('issue.updated', 'i0'));
    await settle();
    expect(api.getIssue).toHaveBeenCalledWith('t1', 'PLT-14');
  });

  it("a teammate deleting this issue leaves the page saying so, and a later change asks nothing", async () => {
    await mount();
    await streamed(issueEvent('issue.deleted', 'i1'));
    expect(text($('[data-test="issue-missing"] h1'))).toBe('Issue not found');
    expect($('[data-test="issue-missing-back"]').getAttribute('href')).toBe('/teams/t1/projects');

    api.getIssue.mockClear();
    await streamed(issueEvent('issue.updated', 'x9'));
    await settle();
    expect(api.getIssue).not.toHaveBeenCalled();
  });

  it('an issue not found says so', async () => {
    api.getIssue.mockRejectedValue(failure(404));
    await mount();
    expect(text($('[data-test="issue-missing"] h1'))).toBe('Issue not found');
    expect(toasts()).toEqual([]);
  });

  it('Projects turned off says so', async () => {
    api.getIssue.mockRejectedValue(failure(403, 'projects are turned off on this server'));
    await mount();
    expect(text($('[data-test="issue-off"] h1'))).toBe('Projects are turned off');
    expect($('[data-test="issue-missing"]')).toBeNull();
    expect(toasts()).toEqual([]);
  });

  it("a first read that fails says so, never 'not found', and Try again reads again", async () => {
    api.getIssue.mockRejectedValueOnce(failure(500, 'failed to load the issue'));
    await mount();
    expect(text($('[data-test="issue-failed"]'))).toContain('Failed to load the issue');
    expect($('[data-test="issue-missing"]')).toBeNull();
    expect(toasts()).toEqual([]);

    await click($('[data-test="issue-retry"]'));
    expect($('[data-test="issue-failed"]')).toBeNull();
    expect(text($('[data-test="issue-heading"]'))).toBe('Fix sync');
  });

  it('a later read that fails keeps the page and says why', async () => {
    await mount();
    api.getIssue.mockRejectedValueOnce(failure(500, 'failed to load the issue'));
    await streamed(issueEvent('issue.updated', 'i1'));
    await settle();
    expect(toasts()).toEqual(['Failed to load the issue']);
    expect(text($('[data-test="issue-heading"]'))).toBe('Fix sync');
  });

  it('only the latest of two overlapping reads is shown, and a stale failure says nothing', async () => {
    await mount();
    const first = deferred();
    const second = deferred();
    api.getIssue.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    await click($('[data-test="issue-edit"]'));
    // Two reads: a sub-issue made, then another.
    await emit('NewIssueModal', 'created', { issue: { identifier: 'PLT-20' } });
    await emit('NewIssueModal', 'created', { issue: { identifier: 'PLT-21' } });
    second.resolve(detail({ issue: { ...ISSUE, title: 'Newest', version: 5 } }));
    await flush();
    first.resolve(detail({ issue: { ...ISSUE, title: 'Older', version: 4 } }));
    await flush();
    expect(text($('[data-test="issue-heading"]'))).toBe('Newest');

    const third = deferred();
    const fourth = deferred();
    api.getIssue.mockReturnValueOnce(third.promise).mockReturnValueOnce(fourth.promise);
    await emit('NewIssueModal', 'created', { issue: { identifier: 'PLT-22' } });
    await emit('NewIssueModal', 'created', { issue: { identifier: 'PLT-23' } });
    fourth.resolve(detail({ issue: { ...ISSUE, title: 'Newest', version: 5 } }));
    await flush();
    third.reject(failure(500, 'stale'));
    await flush();
    expect(toasts().filter((t) => !t.endsWith('created'))).toEqual([]);
  });

  it('a read that left before its own save answered never puts back the older version', async () => {
    api.updateIssue.mockImplementation(async (team, id, fields, version) => ({ ...ISSUE, ...fields, version: version + 1 }));
    await mount();
    const stale = deferred();
    api.getIssue.mockReturnValueOnce(stale.promise);
    await emit('NewIssueModal', 'created', { issue: { identifier: 'PLT-20' } });
    await emit('menu:Priority', 'update:modelValue', 'low');
    stale.resolve(detail());
    await flush();
    expect(stub('menu:Priority').props.modelValue).toBe('low');
    await emit('menu:Priority', 'update:modelValue', 'urgent');
    expect(api.updateIssue).toHaveBeenLastCalledWith('t1', 'i1', { priority: 'urgent' }, 4);
  });

  it('the icons each menu draws: a face, a status, a priority, a diamond and a project', async () => {
    await mount();
    const options = (label) => $$(`[data-test="issue-${label}"] [data-test="menu-option"]`);
    // Unassigned is a dashed ring; a teammate their face.
    expect(options('assignee')[0].querySelector('.border-dashed')).not.toBeNull();
    expect(options('assignee')[1].querySelector('.border-dashed')).toBeNull();
    expect(options('status')[0].querySelector('svg')).not.toBeNull();
    expect(options('priority')[0].querySelector('svg')).not.toBeNull();
    expect(options('milestone')[0].querySelector('svg')).toBeNull();
    expect(options('milestone')[1].querySelector('svg')).not.toBeNull();
    expect(options('project')[0].querySelector('svg')).not.toBeNull();
    expect(options('parent')[0].querySelector('svg')).toBeNull();
    expect(options('parent')[1].querySelector('svg')).not.toBeNull();
  });
  it('Esc goes back where the issue was opened from, else to its project\'s issues', async () => {
    await mount();
    const back = vi.spyOn(router, 'back').mockImplementation(() => {});
    window.history.replaceState({ back: '/teams/t1/projects/p1?tab=issues' }, '');
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }));
    await flush();
    expect(back).toHaveBeenCalledTimes(1);

    window.history.replaceState(null, '');
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }));
    await flush();
    expect(router.currentRoute.value.fullPath).toBe('/teams/t1/projects/p1?tab=issues');
  });

  it('Esc leaves an issue that is not there for Projects', async () => {
    window.history.replaceState(null, '');
    api.getIssue.mockRejectedValue(failure(404));
    await mount();
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }));
    await flush();
    expect(router.currentRoute.value.fullPath).toBe('/teams/t1/projects');
  });

  it('Esc is left alone while typing, or with a dialog of the page open', async () => {
    window.history.replaceState(null, '');
    await mount();
    const field = document.createElement('input');
    document.body.appendChild(field);
    field.focus();
    const typing = new KeyboardEvent('keydown', { key: 'Escape', cancelable: true });
    window.dispatchEvent(typing);
    await flush();
    expect(typing.defaultPrevented).toBe(false);
    field.remove();
    for (const [open, close] of [['issue-edit', 'EditIssueModal'], ['issue-add-link', 'AddLinkModal'], ['issue-delete', null], ['add-subissue', 'NewIssueModal']]) {
      await click($(`[data-test=${open}]`));
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }));
      await flush();
      expect(router.currentRoute.value.fullPath, open).toBe('/teams/t1/issues/PLT-12');
      if (close) await emit(close, 'close');
    }
  });
});

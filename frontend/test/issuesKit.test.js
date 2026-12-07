// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Team issues: the rules the Issues tab, the issue page and the dialogs
// share (useIssues), the issue helpers in utils/projects, the project
// helpers they lean on, and the small pieces an issue is drawn with.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createApp, h, nextTick, reactive } from 'vue';
import { createPinia, setActivePinia } from 'pinia';

// One stream, whose handlers and connection the test drives.
const stream = vi.hoisted(() => ({ handlers: [], connect: null, disconnect: null, isConnected: null }));
vi.mock('../src/useEventBus', async () => {
  const { ref } = await import('vue');
  return {
    useEventBus: () => {
      stream.isConnected = ref(false);
      return {
        connect: stream.connect, disconnect: stream.disconnect, isConnected: stream.isConnected,
        onEvent: (fn) => { stream.handlers.push(fn); return () => {}; },
      };
    },
  };
});

import {
  ISSUE_ABOUT, debounced, filtered, historyPhrase, historyWho, issueProblem, issueQuery, loadAllIssues, loadHistory,
  openTaskNote, sortTasks, workBody, workChoices,
} from '../src/composables/useIssues';
import { CHANGED_ELSEWHERE, projectProgress, useProjectEvents, workingPeople } from '../src/composables/useProjects';
import { PEOPLE, agentLabel, isOpenTask, issueRowOf } from '../src/utils/projects';
import IssueRow from '../src/components/projects/IssueRow.vue';
import PeopleStack from '../src/components/projects/PeopleStack.vue';
import MilestoneIcon from '../src/components/projects/MilestoneIcon.vue';

const mounted = [];

function mount(Component, props = {}, listeners = {}) {
  const state = reactive({ ...props });
  const el = document.createElement('div');
  document.body.appendChild(el);
  const pinia = createPinia();
  setActivePinia(pinia);
  const app = createApp({ render: () => h(Component, { ...state, ...listeners }) });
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
  vi.useRealTimers();
});

const ada = { userId: 'u1', name: 'Ada' };
const bea = { userId: 'u2', name: 'Bea' };

// ---------------------------------------------------------------------------

describe('the issue search', () => {
  it('asks for the project alone when nothing narrows it', () => {
    expect(issueQuery({ projectId: 'p1' })).toEqual({ project: 'p1' });
    expect(issueQuery()).toEqual({ project: '' });
  });

  it('turns each people choice into the field the server reads', () => {
    expect(issueQuery({ projectId: 'p1', who: PEOPLE.mine })).toEqual({ project: 'p1', assignee: 'me' });
    expect(issueQuery({ projectId: 'p1', who: PEOPLE.worked })).toEqual({ project: 'p1', workedBy: 'me' });
    expect(issueQuery({ projectId: 'p1', who: PEOPLE.unassigned })).toEqual({ project: 'p1', assignee: 'unassigned' });
    expect(issueQuery({ projectId: 'p1', who: 'u7' })).toEqual({ project: 'p1', assignee: 'u7' });
  });

  it('adds the priority, the milestone and the trimmed words, and drops words that are only spaces', () => {
    expect(issueQuery({ projectId: 'p1', priority: 'high', milestone: 'm1', q: '  login  ' }))
      .toEqual({ project: 'p1', priority: 'high', milestone: 'm1', q: 'login' });
    expect(issueQuery({ projectId: 'p1', q: '   ' })).toEqual({ project: 'p1' });
  });

  it('counts as filtered once any choice is made, and not for spaces alone', () => {
    expect(filtered()).toBe(false);
    expect(filtered({ q: '  ' })).toBe(false);
    expect(filtered({ who: 'mine' })).toBe(true);
    expect(filtered({ priority: 'low' })).toBe(true);
    expect(filtered({ milestone: 'm1' })).toBe(true);
    expect(filtered({ q: 'x' })).toBe(true);
  });

  it('says what an issue is', () => {
    expect(ISSUE_ABOUT).toMatch(/^An issue is one piece of the project's work/);
  });
});

describe('reading every page', () => {
  it('reads issues page by page, fifty at a time, as rows', async () => {
    const api = {
      searchIssues: vi.fn()
        .mockResolvedValueOnce({ issues: [{ id: 'i1', agent: 'claude-code' }], nextCursor: 'c2' })
        .mockResolvedValueOnce({}),
    };
    const rows = await loadAllIssues(api, 't1', { project: 'p1' });
    expect(api.searchIssues.mock.calls).toEqual([
      ['t1', { project: 'p1', limit: 50, cursor: '' }],
      ['t1', { project: 'p1', limit: 50, cursor: 'c2' }],
    ]);
    expect(rows).toHaveLength(1);
    expect(rows[0]).toMatchObject({ id: 'i1', agent: 'Claude Code', parentId: '', milestone: null });
  });

  it('reads an issue\'s history page by page, a hundred at a time, oldest first', async () => {
    const api = {
      getIssueHistory: vi.fn()
        .mockResolvedValueOnce({ activities: [{ id: 'a1' }], nextCursor: 'c2' })
        .mockResolvedValueOnce({ activities: [{ id: 'a2' }] })
        .mockResolvedValueOnce({}),
    };
    expect(await loadHistory(api, 't1', 'i1')).toEqual([{ id: 'a1' }, { id: 'a2' }]);
    expect(api.getIssueHistory.mock.calls).toEqual([
      ['t1', 'i1', { limit: 100, cursor: '' }],
      ['t1', 'i1', { limit: 100, cursor: 'c2' }],
    ]);
    expect(await loadHistory(api, 't1', 'i1')).toEqual([]);
  });
});

describe('a refused change', () => {
  it('says a lost version in its own words', () => {
    expect(issueProblem({ status: 409, conflict: true })).toBe(CHANGED_ELSEWHERE);
  });

  it('gives the server\'s message with a capital, and its own words when there is none', () => {
    expect(issueProblem({ status: 409, message: 'issue cap reached' })).toBe('Issue cap reached');
    expect(issueProblem(new Error('too many issues today'))).toBe('Too many issues today');
    expect(issueProblem({})).toBe('Something went wrong');
    expect(issueProblem(undefined)).toBe('Something went wrong');
  });
});

describe('an issue\'s tasks', () => {
  it('puts the open task on top, then the newest first', () => {
    const tasks = [
      { id: 'old', status: 'completed', createdAt: '2026-01-01T00:00:00Z' },
      { id: 'new', status: 'rejected', createdAt: '2026-03-01T00:00:00Z' },
      { id: 'open', status: 'ongoing', createdAt: '2025-01-01T00:00:00Z' },
    ];
    expect(sortTasks(tasks).map((t) => t.id)).toEqual(['open', 'new', 'old']);
    expect(tasks[0].id).toBe('old');
    expect(sortTasks()).toEqual([]);
  });

  it('names the open task\'s owner and workspace, and says nothing with none open', () => {
    expect(openTaskNote('PLT-6', [{ status: 'ongoing', owner: ada, workspace: { name: 'agentrq-code' } }]))
      .toBe('PLT-6 already has an open task in Ada\'s agentrq-code');
    expect(openTaskNote('PLT-6', [{ status: 'blocked' }])).toBe('PLT-6 already has an open task in someone\'s workspace');
    expect(openTaskNote('PLT-6', [{ status: 'completed', owner: ada }])).toBe('');
    expect(openTaskNote('PLT-6')).toBe('');
  });
});

describe('the history', () => {
  it.each([
    [{ action: 'created' }, 'created the issue'],
    [{ action: 'statusChanged', to: 'ongoing' }, 'moved it to Ongoing'],
    [{ action: 'priorityChanged', to: 'urgent' }, 'set the priority to Urgent'],
    [{ action: 'priorityChanged', to: '' }, 'set the priority to No priority'],
    [{ action: 'assigneeChanged', to: 'Bea' }, 'set the assignee to Bea'],
    [{ action: 'assigneeChanged', to: '' }, 'removed the assignee'],
    [{ action: 'projectChanged', to: 'Ops' }, 'moved it to Ops'],
    [{ action: 'projectChanged' }, 'moved it to another project'],
    [{ action: 'milestoneChanged', to: 'Beta' }, 'added it to Beta'],
    [{ action: 'milestoneChanged', from: 'Alpha' }, 'took it out of Alpha'],
    [{ action: 'milestoneChanged' }, 'took it out of its milestone'],
    [{ action: 'parentChanged', to: 'PLT-1' }, 'made it a sub-issue of PLT-1'],
    [{ action: 'parentChanged' }, 'made it a top-level issue'],
    [{ action: 'taskLinked', workspace: 'docs' }, 'started a task on it in docs'],
    [{ action: 'taskLinked' }, 'started a task on it in a workspace'],
    [{ action: 'taskUnlinked', workspace: 'docs' }, 'unlinked its task in docs'],
    [{ action: 'taskUnlinked' }, 'unlinked its task in a workspace'],
    [{ action: 'linkAdded', to: 'https://x.test' }, 'linked https://x.test'],
    [{ action: 'linkRemoved', to: 'https://x.test' }, 'removed the link https://x.test'],
    [{ action: 'linkAdded', linkTitle: 'r#12', linkUrl: 'https://x.test/12' }, 'linked r#12'],
    [{ action: 'linkAdded', linkUrl: 'https://x.test/12' }, 'linked https://x.test/12'],
    [{ action: 'linkAdded' }, 'linked a link'],
    [{ action: 'linkRemoved', linkTitle: 'Spec', linkUrl: 'https://x.test/s' }, 'removed the link Spec'],
    [{ action: 'linkRemoved', linkUrl: 'https://x.test/s' }, 'removed the link https://x.test/s'],
    [{ action: 'linkRemoved' }, 'removed the link'],
    [{ action: 'somethingNew' }, 'edited it'],
  ])('says %j as "%s"', (activity, words) => {
    expect(historyPhrase(activity)).toBe(words);
  });

  it('names the member who made a change, or someone', () => {
    expect(historyWho({ actor: ada })).toEqual({ name: 'Ada', where: '' });
    expect(historyWho({})).toEqual({ name: 'Someone', where: '' });
  });

  it('names an event trigger for the creation of an issue it created, and only that', () => {
    expect(historyWho({ action: 'created', actor: ada }, {}, true)).toEqual({ name: "Ada's event trigger", where: '' });
    expect(historyWho({ action: 'created' }, {}, true)).toEqual({ name: "A member's event trigger", where: '' });
    expect(historyWho({ action: 'created', actor: ada }, {}, false)).toEqual({ name: 'Ada', where: '' });
    expect(historyWho({ action: 'edited', actor: ada }, {}, true)).toEqual({ name: 'Ada', where: '' });
  });

  it('names the agent that made a change, in the workspace it worked in', () => {
    expect(historyWho({ agent: 'claude-code', byWorkspaceId: 'w1', workspace: 'old' }, { w1: 'agentrq-code' }))
      .toEqual({ name: 'Claude Code', where: 'agentrq-code' });
    expect(historyWho({ agent: 'codex', byWorkspaceId: 'w2', workspace: 'docs' }, { w1: 'agentrq-code' }))
      .toEqual({ name: 'Codex', where: 'docs' });
    expect(historyWho({ agent: 'my-bot' })).toEqual({ name: 'my-bot', where: '' });
  });
});

describe('Work on it', () => {
  it('offers your workspaces on the project first, then your others that can join it', () => {
    const team = [
      { id: 1, name: 'agentrq-code', owner: { userId: 7 }, tasks: true },
      { id: 2, name: 'docs', owner: { userId: 7 }, tasks: true },
      { id: 3, name: 'hers', owner: { userId: 8 }, tasks: true },
      { id: 4, name: 'private', owner: { userId: 7 }, tasks: false },
    ];
    const onProject = [
      { workspaceId: 1, name: 'agentrq-code', owner: { userId: 7 } },
      { workspaceId: 3, name: 'hers', owner: { userId: 8 } },
      { workspaceId: 5, name: 'nobody' },
    ];
    expect(workChoices(team, '7', onProject)).toEqual([
      { id: '1', name: 'agentrq-code', mapped: true },
      { id: '2', name: 'docs', mapped: false },
    ]);
    expect(workChoices()).toEqual([]);
  });

  it('starts the task\'s body from the identifier, the title, the link and the description', () => {
    expect(workBody({ identifier: 'PLT-6', title: 'Login', description: '  Fix it.  ' }, 'https://x.test/i'))
      .toBe('PLT-6: Login\n\nhttps://x.test/i\n\nFix it.\n');
    expect(workBody({ identifier: 'PLT-6', title: 'Login' }, 'https://x.test/i')).toBe('PLT-6: Login\n\nhttps://x.test/i\n');
  });
});

describe('a burst of changes', () => {
  beforeEach(() => vi.useFakeTimers());

  it('is read once, after things go quiet, with the last call\'s arguments', () => {
    const fn = vi.fn();
    const call = debounced(fn, 100);
    call(1);
    vi.advanceTimersByTime(50);
    call(2);
    vi.advanceTimersByTime(99);
    expect(fn).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(fn).toHaveBeenCalledTimes(1);
    expect(fn).toHaveBeenCalledWith(2);
  });

  it('waits a quarter second by default, and a cancelled call never runs', () => {
    const fn = vi.fn();
    const call = debounced(fn);
    call();
    vi.advanceTimersByTime(249);
    expect(fn).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(fn).toHaveBeenCalledTimes(1);
    call();
    call.cancel();
    vi.advanceTimersByTime(1000);
    expect(fn).toHaveBeenCalledTimes(1);
  });
});

// ---------------------------------------------------------------------------

describe('the issue helpers', () => {
  it('names an agent as people say it, by a word in its id, and any other as it came', () => {
    expect(agentLabel('claude-code')).toBe('Claude Code');
    expect(agentLabel('Codex-MCP-Client')).toBe('Codex');
    expect(agentLabel('gemini')).toBe('Gemini CLI');
    expect(agentLabel('copilot')).toBe('GitHub Copilot');
    expect(agentLabel('cursor-agent')).toBe('Cursor');
    expect(agentLabel('opencode')).toBe('OpenCode');
    expect(agentLabel('my-bot')).toBe('my-bot');
    expect(agentLabel()).toBe('');
  });

  it('counts a task as open until it is completed, rejected or archived', () => {
    expect(isOpenTask('ongoing')).toBe(true);
    expect(isOpenTask('notstarted')).toBe(true);
    for (const s of ['completed', 'rejected', 'archived', '', undefined]) expect(isOpenTask(s)).toBe(false);
  });

  it('makes a row of a bare issue, with nothing made up', () => {
    expect(issueRowOf({ id: 'i1', title: 'Login' })).toEqual({
      id: 'i1', title: 'Login', parentId: '', assignee: null, worker: null, agent: '', workspaceName: '',
      openTaskId: '', subIssues: null, milestone: null, blockedByOpen: 0, openBlockers: [],
    });
  });

  it('makes a row of a full issue, keeping every field the API sent', () => {
    const row = issueRowOf({
      id: 'i1', version: 3, parentId: 'i0', assignee: bea, worker: ada, agent: 'claude-code', workspace: { name: 'agentrq-code' },
      taskId: 't1', taskStatus: 'ongoing', subIssues: 3, subIssuesCompleted: 1, milestoneId: 'm1', milestoneName: 'Beta',
    });
    expect(row).toMatchObject({
      version: 3, parentId: 'i0', assignee: bea, worker: ada, agent: 'Claude Code', workspaceName: 'agentrq-code',
      openTaskId: 't1', subIssues: { completed: 1, total: 3 }, milestone: { id: 'm1', name: 'Beta' },
    });
    expect(issueRowOf({ id: 'i2', taskId: 't1', taskStatus: 'completed', subIssues: 2, milestoneId: 'm1' })).toMatchObject({
      openTaskId: '', subIssues: { completed: 0, total: 2 }, milestone: { id: 'm1', name: '' },
    });
  });
});

describe('a project\'s progress and people', () => {
  it('takes the server\'s progress when it sends one', () => {
    expect(projectProgress({ progress: { completed: 2, total: 8, rejected: 1 } })).toEqual({ done: 2, total: 8, rejected: 1, ratio: 0.25 });
    expect(projectProgress({ progress: {} })).toEqual({ done: 0, total: 0, rejected: 0, ratio: 0 });
  });

  it('works it out from the counts without one', () => {
    expect(projectProgress({ counts: { completed: 1, ongoing: 1, rejected: 2 } })).toEqual({ done: 1, total: 2, rejected: 2, ratio: 0.5 });
    expect(projectProgress()).toEqual({ done: 0, total: 0, rejected: 0, ratio: 0 });
  });

  it('gives the people working on it as PeopleStack takes them', () => {
    expect(workingPeople({ people: [ada, bea] })).toEqual([{ owner: ada }, { owner: bea }]);
    expect(workingPeople({})).toEqual([]);
    expect(workingPeople(undefined)).toEqual([]);
  });
});

describe('live issue updates', () => {
  beforeEach(() => {
    stream.handlers = [];
    stream.connect = vi.fn(() => { stream.isConnected.value = true; });
    stream.disconnect = vi.fn();
  });

  const host = (setup) => {
    const app = createApp({ setup() { setup(); return () => h('div'); } });
    app.mount(document.createElement('div'));
    mounted.push(app);
    return app;
  };
  const send = (ev) => stream.handlers.forEach((fn) => fn(ev));

  it('passes on every change to the team\'s issues when asked to, whatever the project', async () => {
    const reload = vi.fn();
    host(() => useProjectEvents(() => 't1', reload, { projectId: () => 'p1', issues: true }));
    await nextTick();
    send({ type: 'team.issue.updated', teamId: 't1', payload: { id: 'i1', projectId: 'p2' } });
    expect(reload).toHaveBeenCalledWith(expect.objectContaining({ type: 'issue.updated' }));
    reload.mockClear();
    // Another team's, or not a team's at all: nothing.
    send({ type: 'team.issue.updated', teamId: 't2' });
    send({ type: 'task.created' });
    expect(reload).not.toHaveBeenCalled();
    // Its project's changes still pass.
    send({ type: 'team.project.updated', teamId: 't1', payload: { id: 'p1' } });
    expect(reload).toHaveBeenCalledWith(expect.objectContaining({ type: 'project.updated' }));
  });

  it('passes on no issue change when not asked to', async () => {
    const reload = vi.fn();
    host(() => useProjectEvents(() => 't1', reload));
    await nextTick();
    send({ type: 'team.issue.created', teamId: 't1', payload: { id: 'i1' } });
    expect(reload).not.toHaveBeenCalled();
  });
});

// ---------------------------------------------------------------------------

const issue = (extra = {}) => ({
  id: 'i1', identifier: 'PLT-1', title: 'Login', status: 'backlog', priority: 'none', updatedAt: '2026-12-07T11:00:00Z', ...extra,
});

describe('IssueRow, among a parent\'s sub-issues', () => {
  it('marks the issue whose page this is, and no other', async () => {
    const { $, state } = mount(IssueRow, { issue: issue(), here: true });
    const row = $('[data-test=issue-row]');
    expect($('[data-test=issue-here]').textContent).toBe('This issue');
    expect(row.getAttribute('aria-current')).toBe('page');
    expect(row.classList.contains('bg-gray-50')).toBe(true);
    expect(row.classList.contains('dark:bg-zinc-800/40')).toBe(true);
    state.here = false;
    await nextTick();
    expect($('[data-test=issue-here]')).toBeNull();
    expect(row.hasAttribute('aria-current')).toBe(false);
    expect(row.classList.contains('bg-gray-50')).toBe(false);
  });

  it('shows how long since it changed by default, and leaves it out when told to', async () => {
    const { $, state } = mount(IssueRow, { issue: issue() });
    expect($('[data-test=issue-updated]')).not.toBeNull();
    state.aged = false;
    await nextTick();
    expect($('[data-test=issue-updated]')).toBeNull();
    expect($('[data-test=issue-who]')).not.toBeNull();
  });
});

describe('PeopleStack, when only some came', () => {
  const people = [{ owner: ada }, { owner: bea }];

  it('counts the rest in +N, and says how many more in its label', async () => {
    const { $, $$, state } = mount(PeopleStack, { people, total: 6 });
    expect($$('[data-test=owner-avatar]')).toHaveLength(2);
    expect($('[data-test=people-more]').textContent).toBe('+3');
    expect($('[data-test=people-stack]').getAttribute('aria-label')).toBe('Working on it now: Ada, Bea and 4 more');
    // A total under the people who came counts those who came.
    state.total = 1;
    await nextTick();
    expect($('[data-test=people-more]')).toBeNull();
    expect($('[data-test=people-stack]').getAttribute('aria-label')).toBe('Working on it now: Ada, Bea');
  });
});

describe('MilestoneIcon', () => {
  it('is an outline until every issue in it is completed, then filled', async () => {
    const { $, state } = mount(MilestoneIcon);
    expect($('svg').getAttribute('aria-hidden')).toBe('true');
    expect($('path').getAttribute('class')).toContain('fill-none');
    expect($('path').getAttribute('class')).toContain('dark:stroke-zinc-500');
    state.done = true;
    await nextTick();
    expect($('path').getAttribute('class')).toContain('fill-gray-500');
    expect($('path').getAttribute('class')).toContain('dark:fill-[#aec477]');
    expect($('path').getAttribute('class')).not.toContain('fill-none');
  });
});

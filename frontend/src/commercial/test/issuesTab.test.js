// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// A project's Issues tab, mounted under /teams/:teamId/... against a mocked
// API. The toolbar, the list, the board and New issue are stood in for: they
// are tested on their own, and here only what they take and emit matters.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createApp, defineComponent, h, nextTick, ref } from 'vue';
import { createPinia, setActivePinia } from 'pinia';
import { createRouter, createMemoryHistory } from 'vue-router';

const reg = vi.hoisted(() => ({ stubs: {} }));

// The calls stubbed in the module that defines each, core or projects, so a
// core store's call is caught too; ../api re-exports both.
const { stubs, only } = vi.hoisted(() => ({
  stubs: {
    searchIssues: vi.fn(),
    updateIssue: vi.fn(),
  },
  only: (original, stubs) => ({ ...original, ...Object.fromEntries(Object.entries(stubs).filter(([name]) => name in original)) }),
}));
vi.mock('../../api', async (importOriginal) => only(await importOriginal(), stubs));
vi.mock('../projectApi', async (importOriginal) => only(await importOriginal(), stubs));

const standIn = vi.hoisted(() => async (name, props, { draw = () => null } = {}) => {
  const { defineComponent: dc, h: hh } = await import('vue');
  return {
    default: dc({
      name,
      props,
      setup(p, { emit }) {
        return () => {
          reg.stubs[name] = { props: p, emit };
          return hh('div', { 'data-stub': name }, draw(p, hh));
        };
      },
    }),
  };
});

vi.mock('../components/projects/IssuesToolbar.vue', () => standIn('IssuesToolbar', ['view', 'who', 'priority', 'blocked', 'milestone', 'query', 'members', 'me', 'milestones'], {
  draw: (p, hh) => [hh('input', { 'data-test': 'issue-search' }), hh('span', { 'data-test': 'toolbar-other', tabindex: 0 })],
}));
vi.mock('../components/projects/IssueList.vue', () => standIn('IssueList', ['issues', 'linkOf', 'emptyText'], {
  draw: (p, hh) => [
    ...p.issues.map((i) => hh('a', { 'data-row': '', 'data-test': 'row', href: p.linkOf(i) && '#', tabindex: 0 }, i.title)),
    p.issues.length ? null : hh('p', { 'data-test': 'list-empty' }, p.emptyText),
  ],
}));
vi.mock('../components/projects/IssueBoard.vue', () => standIn('IssueBoard', ['issues', 'linkOf'], {
  draw: (p, hh) => p.issues.map((i) => hh('a', { 'data-card': '', 'data-test': 'card', tabindex: 0 }, `${i.title}:${i.status}`)),
}));
vi.mock('../components/projects/NewIssueModal.vue', () => standIn('NewIssueModal', ['show', 'teamId', 'projectId', 'members']));

import * as api from '../api';
import { useToasts } from '../../composables/useToasts';
import IssuesTab from '../components/projects/IssuesTab.vue';

const BANNER = 'Changed by someone else: reload to see it';
const VIEW_KEY = 'agentrq:issues:view';

const flush = async () => {
  for (let i = 0; i < 4; i += 1) {
    await new Promise((resolve) => setTimeout(resolve, 0));
    await nextTick();
  }
};
const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const failure = (status, message = 'nope', extra = {}) => Object.assign(new Error(message), { status, ...extra });
const deferred = () => {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
};
const issue = (over = {}) => ({ id: 'i1', identifier: 'PLT-1', title: 'First', status: 'ongoing', priority: 'high', sortOrder: 1, version: 3, ...over });
const page = (issues, nextCursor) => ({ issues, nextCursor });

let app;
let el;
let tab;

async function mount(props = {}) {
  el = document.createElement('div');
  document.body.appendChild(el);
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:rest(.*)*', component: { render: () => null } }] });
  await router.push('/teams/t1/projects/p1');
  await router.isReady();
  const pinia = createPinia();
  setActivePinia(pinia);
  tab = ref(null);
  app = createApp(defineComponent({
    render: () => h(IssuesTab, { ref: tab, teamId: 't1', projectId: 'p1', members: [{ userId: 'u1', name: 'Alice' }], me: 'u1', milestones: [{ id: 'm1', name: 'Alpha' }], ...props }),
  })).use(pinia).use(router);
  app.mount(el);
  await flush();
  return el;
}

const $ = (sel) => document.body.querySelector(sel);
const $$ = (sel) => [...document.body.querySelectorAll(sel)];
const stub = (name) => reg.stubs[name];
const emit = async (name, event, ...args) => {
  stub(name).emit(event, ...args);
  await flush();
};
const key = async (node, k) => {
  const ev = new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true });
  node.dispatchEvent(ev);
  await flush();
  return ev;
};
const toasts = () => useToasts().toasts.value.map((t) => t.message);

beforeEach(() => {
  vi.clearAllMocks();
  vi.restoreAllMocks();
  reg.stubs = {};
  useToasts().toasts.value = [];
  localStorage.clear();
  api.searchIssues.mockResolvedValue(page([issue(), issue({ id: 'i2', identifier: 'PLT-2', title: 'Second', status: 'backlog', version: 1 })]));
});

afterEach(() => {
  app?.unmount();
  el?.remove();
  app = null;
  vi.unstubAllGlobals();
});

describe('IssuesTab', () => {
  it("reads the project's issues, every page, and lists them linking to each issue", async () => {
    api.searchIssues
      .mockResolvedValueOnce(page([issue()], 'c2'))
      .mockResolvedValueOnce(page([issue({ id: 'i2', title: 'Second' })]));
    await mount();
    expect(api.searchIssues).toHaveBeenNthCalledWith(1, 't1', { project: 'p1', limit: 50, cursor: '' });
    expect(api.searchIssues).toHaveBeenNthCalledWith(2, 't1', { project: 'p1', limit: 50, cursor: 'c2' });
    expect($$('[data-test="row"]').map((r) => r.textContent)).toEqual(['First', 'Second']);
    expect(stub('IssueList').props.linkOf({ identifier: 'PLT-9' })).toMatchObject({ path: '/teams/t1/issues/PLT-9' });
    expect(stub('IssueList').props.emptyText).toBe('No issues match.');
    expect(stub('IssuesToolbar').props.members).toEqual([{ userId: 'u1', name: 'Alice' }]);
    expect(stub('IssuesToolbar').props.me).toBe('u1');
    expect(stub('IssuesToolbar').props.milestones).toEqual([{ id: 'm1', name: 'Alpha' }]);
    expect(stub('NewIssueModal').props.projectId).toBe('p1');
  });

  it('takes the defaults when nothing but the team and project is given', async () => {
    el = document.createElement('div');
    document.body.appendChild(el);
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:rest(.*)*', component: { render: () => null } }] });
    await router.push('/teams/t1/projects/p1');
    const pinia = createPinia();
    setActivePinia(pinia);
    app = createApp(defineComponent({ render: () => h(IssuesTab, { teamId: 't1', projectId: 'p1' }) })).use(pinia).use(router);
    app.mount(el);
    await flush();
    expect(stub('IssuesToolbar').props.members).toEqual([]);
    expect(stub('IssuesToolbar').props.me).toBe('');
    expect(stub('IssuesToolbar').props.milestones).toEqual([]);
  });

  it('remembers the layout picked, and opens on the board next time', async () => {
    await mount();
    expect(stub('IssuesToolbar').props.view).toBe('list');
    await emit('IssuesToolbar', 'update:view', 'board');
    expect(localStorage.getItem(VIEW_KEY)).toBe('board');
    expect($$('[data-test="card"]').map((c) => c.textContent)).toEqual(['First:ongoing', 'Second:backlog']);
    app.unmount();
    el.remove();

    await mount();
    expect(stub('IssuesToolbar').props.view).toBe('board');
    expect($('[data-stub="IssueBoard"]')).not.toBeNull();
  });

  it('a layout stored as anything else opens the list', async () => {
    localStorage.setItem(VIEW_KEY, 'grid');
    await mount();
    expect(stub('IssuesToolbar').props.view).toBe('list');
  });

  it('with storage blocked, the layout still switches for this visit', async () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => { throw new Error('blocked'); });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('blocked'); });
    await mount();
    expect(stub('IssuesToolbar').props.view).toBe('list');
    await emit('IssuesToolbar', 'update:view', 'board');
    expect($('[data-stub="IssueBoard"]')).not.toBeNull();
  });

  it('with no storage at all, the layout still switches for this visit', async () => {
    vi.stubGlobal('localStorage', undefined);
    await mount();
    expect(stub('IssuesToolbar').props.view).toBe('list');
    await emit('IssuesToolbar', 'update:view', 'board');
    expect($('[data-stub="IssueBoard"]')).not.toBeNull();
  });

  it('asks the server again for each filter at once, and for the search once typing pauses', async () => {
    await mount();
    api.searchIssues.mockClear();

    await emit('IssuesToolbar', 'update:who', 'mine');
    expect(api.searchIssues).toHaveBeenLastCalledWith('t1', expect.objectContaining({ project: 'p1', assignee: 'me' }));
    await emit('IssuesToolbar', 'update:priority', 'urgent');
    expect(api.searchIssues).toHaveBeenLastCalledWith('t1', expect.objectContaining({ assignee: 'me', priority: 'urgent' }));
    await emit('IssuesToolbar', 'update:milestone', 'm1');
    expect(api.searchIssues).toHaveBeenLastCalledWith('t1', expect.objectContaining({ milestone: 'm1' }));
    await emit('IssuesToolbar', 'update:blocked', 'blocked');
    expect(api.searchIssues).toHaveBeenLastCalledWith('t1', expect.objectContaining({ milestone: 'm1', blocked: 'true' }));
    expect(api.searchIssues).toHaveBeenCalledTimes(4);
    // The quiet read keeps the rows on screen.
    expect($('[data-test="issues-tab"]').textContent).not.toContain('Loading');

    await emit('IssuesToolbar', 'update:query', 'cra');
    await emit('IssuesToolbar', 'update:query', 'crash');
    expect(api.searchIssues).toHaveBeenCalledTimes(4);
    await wait(250);
    await flush();
    expect(api.searchIssues).toHaveBeenCalledTimes(5);
    expect(api.searchIssues).toHaveBeenLastCalledWith('t1', expect.objectContaining({ q: 'crash' }));
  });

  it('with nothing found under a filter, says no issues match rather than offering the first', async () => {
    await mount();
    api.searchIssues.mockResolvedValue(page([]));
    await emit('IssuesToolbar', 'update:blocked', 'notblocked');
    expect($('[data-test="issues-empty"]')).toBeNull();
    expect($('[data-test="list-empty"]').textContent).toBe('No issues match.');
  });

  it('with no issues at all, says what one is and opens New issue', async () => {
    api.searchIssues.mockResolvedValue({});
    await mount();
    expect($('[data-test="issues-empty"]').textContent).toContain('An issue is one piece');
    $('[data-test="issues-empty-new"]').click();
    await flush();
    expect(stub('NewIssueModal').props.show).toBe(true);
    await emit('NewIssueModal', 'close');
    expect(stub('NewIssueModal').props.show).toBe(false);
  });

  it("the toolbar's New issue opens the dialog, and an issue made is said and read", async () => {
    await mount();
    await emit('IssuesToolbar', 'new-issue');
    expect(stub('NewIssueModal').props.show).toBe(true);
    api.searchIssues.mockClear();
    await emit('NewIssueModal', 'created', { issue: { identifier: 'PLT-3' } });
    expect(stub('NewIssueModal').props.show).toBe(false);
    expect(toasts()).toEqual(['PLT-3 created']);
    expect(api.searchIssues).toHaveBeenCalledTimes(1);
  });

  it('a first read that fails says so, and Try again reads again', async () => {
    api.searchIssues.mockRejectedValueOnce(failure(500, 'failed to load the issues'));
    await mount();
    expect($('[data-test="issues-failed"]').textContent).toContain('Failed to load the issues');
    expect(toasts()).toEqual([]);

    $('[data-test="issues-retry"]').click();
    await flush();
    expect($('[data-test="issues-failed"]')).toBeNull();
    expect($$('[data-test="row"]')).toHaveLength(2);
  });

  it('a quiet read that fails while the failure is on screen keeps saying so there', async () => {
    api.searchIssues.mockRejectedValue(failure(500, 'down'));
    await mount();
    await emit('IssuesToolbar', 'update:who', 'worked');
    expect($('[data-test="issues-failed"]').textContent).toContain('Down');
    expect(toasts()).toEqual([]);
  });

  it('a later read that fails keeps the list and says why in a toast', async () => {
    await mount();
    api.searchIssues.mockRejectedValueOnce(failure(500, 'failed to load the issues'));
    await emit('IssuesToolbar', 'update:who', 'unassigned');
    expect(toasts()).toEqual(['Failed to load the issues']);
    expect($('[data-test="issues-failed"]')).toBeNull();
    expect($$('[data-test="row"]')).toHaveLength(2);
  });

  it('only the latest of two overlapping reads is shown, and a stale failure says nothing', async () => {
    await mount();
    const first = deferred();
    const second = deferred();
    api.searchIssues.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    await emit('IssuesToolbar', 'update:who', 'u2');
    await emit('IssuesToolbar', 'update:priority', 'high');
    second.resolve(page([issue({ title: 'Newest' })]));
    await flush();
    first.resolve(page([issue({ title: 'Older' })]));
    await flush();
    expect($$('[data-test="row"]').map((r) => r.textContent)).toEqual(['Newest']);

    const third = deferred();
    const fourth = deferred();
    api.searchIssues.mockReturnValueOnce(third.promise).mockReturnValueOnce(fourth.promise);
    await emit('IssuesToolbar', 'update:who', '');
    await emit('IssuesToolbar', 'update:priority', '');
    fourth.resolve(page([issue({ title: 'Newest' })]));
    await flush();
    third.reject(failure(500, 'stale'));
    await flush();
    expect(toasts()).toEqual([]);
    expect($$('[data-test="row"]').map((r) => r.textContent)).toEqual(['Newest']);
  });

  it('a card dropped on the board moves at once and keeps the version the save made', async () => {
    localStorage.setItem(VIEW_KEY, 'board');
    const saving = deferred();
    api.updateIssue.mockReturnValue(saving.promise);
    await mount();
    const [first] = stub('IssueBoard').props.issues;
    await emit('IssueBoard', 'move', { issue: first, status: 'completed', sortOrder: 5 });
    expect(api.updateIssue).toHaveBeenCalledWith('t1', 'i1', { status: 'completed', sortOrder: 5 }, 3);
    expect($$('[data-test="card"]').map((c) => c.textContent)).toEqual(['First:completed', 'Second:backlog']);

    saving.resolve({ version: 4, updatedAt: '2026-12-01T00:00:00Z' });
    await flush();
    const moved = stub('IssueBoard').props.issues;
    expect(moved[0]).toMatchObject({ status: 'completed', sortOrder: 5, version: 4, updatedAt: '2026-12-01T00:00:00Z' });
    expect(moved[1].version).toBe(1);
  });

  it('a move that lost to a teammate goes back, says so, and Reload reads again', async () => {
    localStorage.setItem(VIEW_KEY, 'board');
    api.updateIssue.mockRejectedValue(failure(409, 'conflict', { conflict: true }));
    await mount();
    await emit('IssueBoard', 'move', { issue: stub('IssueBoard').props.issues[0], status: 'completed', sortOrder: 5 });
    expect($$('[data-test="card"]').map((c) => c.textContent)).toEqual(['First:ongoing', 'Second:backlog']);
    expect($('[data-test="issues-conflict"]').textContent).toContain(BANNER);
    expect(toasts()).toEqual([]);

    api.searchIssues.mockClear();
    $('[data-test="issues-reload"]').click();
    await flush();
    expect($('[data-test="issues-conflict"]')).toBeNull();
    expect(api.searchIssues).toHaveBeenCalledTimes(1);
  });

  it("a move refused for another reason goes back and says the server's words", async () => {
    localStorage.setItem(VIEW_KEY, 'board');
    api.updateIssue.mockRejectedValueOnce(failure(409, 'its status follows its task'));
    await mount();
    await emit('IssueBoard', 'move', { issue: stub('IssueBoard').props.issues[0], status: 'completed', sortOrder: 5 });
    expect(toasts()).toEqual(['Its status follows its task']);
    expect($('[data-test="issues-conflict"]')).toBeNull();
    expect($$('[data-test="card"]').map((c) => c.textContent)).toEqual(['First:ongoing', 'Second:backlog']);
  });

  it('a second drop before the first is saved is sent from the version the first made', async () => {
    localStorage.setItem(VIEW_KEY, 'board');
    const first = deferred();
    api.updateIssue.mockReturnValueOnce(first.promise).mockResolvedValueOnce({ version: 5, updatedAt: 'b' });
    await mount();
    await emit('IssueBoard', 'move', { issue: stub('IssueBoard').props.issues[0], status: 'completed', sortOrder: 5 });
    await emit('IssueBoard', 'move', { issue: stub('IssueBoard').props.issues[0], status: 'blocked', sortOrder: 6 });
    expect(api.updateIssue).toHaveBeenCalledTimes(1);
    expect($$('[data-test="card"]').map((c) => c.textContent)).toEqual(['First:blocked', 'Second:backlog']);

    first.resolve({ version: 4, updatedAt: 'a' });
    await flush();
    expect(api.updateIssue).toHaveBeenNthCalledWith(2, 't1', 'i1', { status: 'blocked', sortOrder: 6 }, 4);
    expect(stub('IssueBoard').props.issues[0]).toMatchObject({ status: 'blocked', sortOrder: 6, version: 5 });
    expect($('[data-test="issues-conflict"]')).toBeNull();
  });

  it('a refused move puts back only its own card, keeping what changed meanwhile', async () => {
    localStorage.setItem(VIEW_KEY, 'board');
    const first = deferred();
    api.updateIssue.mockReturnValueOnce(first.promise).mockResolvedValueOnce({ version: 2, updatedAt: 'b' });
    await mount();
    const [one, two] = stub('IssueBoard').props.issues;
    await emit('IssueBoard', 'move', { issue: one, status: 'completed', sortOrder: 5 });
    await emit('IssueBoard', 'move', { issue: two, status: 'blocked', sortOrder: 2 });
    first.reject(failure(422, 'no'));
    await flush();
    expect($$('[data-test="card"]').map((c) => c.textContent)).toEqual(['First:ongoing', 'Second:blocked']);
    expect(api.updateIssue).toHaveBeenNthCalledWith(2, 't1', 'i2', { status: 'blocked', sortOrder: 2 }, 1);
  });

  it('a read that left before a save answered keeps the saved row, and takes a newer one', async () => {
    localStorage.setItem(VIEW_KEY, 'board');
    api.updateIssue.mockResolvedValueOnce({ version: 4, updatedAt: 'a' });
    await mount();
    await emit('IssueBoard', 'move', { issue: stub('IssueBoard').props.issues[0], status: 'completed', sortOrder: 5 });
    // The server's rows as they were before the save, and a teammate's newer PLT-2.
    api.searchIssues.mockResolvedValueOnce(page([issue(), issue({ id: 'i2', identifier: 'PLT-2', title: 'Second', status: 'blocked', version: 2 })]));
    await emit('IssuesToolbar', 'update:priority', 'high');
    expect($$('[data-test="card"]').map((c) => c.textContent)).toEqual(['First:completed', 'Second:blocked']);
    expect(stub('IssueBoard').props.issues[0].version).toBe(4);
  });

  it('a card the board passes on that the tab no longer holds is still saved from its own version', async () => {
    localStorage.setItem(VIEW_KEY, 'board');
    api.updateIssue.mockResolvedValueOnce({ version: 8, updatedAt: 'a' });
    await mount();
    await emit('IssueBoard', 'move', { issue: issue({ id: 'gone', version: 7 }), status: 'completed', sortOrder: 5 });
    expect(api.updateIssue).toHaveBeenCalledWith('t1', 'gone', { status: 'completed', sortOrder: 5 }, 7);
  });

  it('↓ from the search reaches the first row, and the first card on the board', async () => {
    await mount();
    const down = await key($('[data-test="issue-search"]'), 'ArrowDown');
    expect(down.defaultPrevented).toBe(true);
    expect(document.activeElement).toBe($$('[data-test="row"]')[0]);

    await emit('IssuesToolbar', 'update:view', 'board');
    await key($('[data-test="issue-search"]'), 'ArrowDown');
    expect(document.activeElement).toBe($$('[data-test="card"]')[0]);
  });

  it('other keys, and ↓ from elsewhere, are left alone', async () => {
    await mount();
    expect((await key($('[data-test="issue-search"]'), 'ArrowUp')).defaultPrevented).toBe(false);
    expect((await key($('[data-test="toolbar-other"]'), 'ArrowDown')).defaultPrevented).toBe(false);
    // An element with no data attributes at all.
    const odd = document.createElementNS('urn:x', 'odd');
    $('[data-test="issues-tab"]').appendChild(odd);
    expect((await key(odd, 'ArrowDown')).defaultPrevented).toBe(false);
  });

  it('↓ from the search with no rows does nothing', async () => {
    api.searchIssues.mockResolvedValue(page([]));
    await mount();
    await emit('IssuesToolbar', 'update:priority', 'low');
    expect((await key($('[data-test="issue-search"]'), 'ArrowDown')).defaultPrevented).toBe(false);
  });

  it('reload, as the project page calls it, reads again once a burst settles', async () => {
    await mount();
    api.searchIssues.mockClear();
    tab.value.reload();
    tab.value.reload();
    await wait(250);
    await flush();
    expect(api.searchIssues).toHaveBeenCalledTimes(1);

    // One still pending when the tab goes is dropped.
    tab.value.reload();
    app.unmount();
    app = null;
    await wait(250);
    expect(api.searchIssues).toHaveBeenCalledTimes(1);
  });
});

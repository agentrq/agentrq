// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// A team's Projects list and a project's page, mounted for real at
// /teams/:teamId/... against a mocked API and a stream the test drives. The
// dialogs, the property menus and the day buttons are stood in for: they are
// tested on their own, and here only what they emit matters.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { TITLE_ACTIONS } from '../utils/projects';
import { createApp, defineComponent, h, nextTick } from 'vue';
import { createPinia, setActivePinia } from 'pinia';
import { createRouter, createMemoryHistory } from 'vue-router';

const reg = vi.hoisted(() => ({ stubs: {}, handlers: [], connected: null }));

// The calls stubbed in the module that defines each, core or projects, so a
// core store's call is caught too; ../api re-exports both.
const { stubs, only } = vi.hoisted(() => ({
  stubs: {
    searchProjects: vi.fn(),
    listTeamMembers: vi.fn(),
    fetchUser: vi.fn(),
    getTeam: vi.fn(),
    listTeams: vi.fn(),
    listMyInvitations: vi.fn(),
    getProject: vi.fn(),
    updateProject: vi.fn(),
    deleteProject: vi.fn(),
    removeProjectLink: vi.fn(),
    removeProjectWorkspace: vi.fn(),
  },
  only: (original, stubs) => ({ ...original, ...Object.fromEntries(Object.entries(stubs).filter(([name]) => name in original)) }),
}));
vi.mock('../../api', async (importOriginal) => only(await importOriginal(), stubs));
vi.mock('../projectApi', async (importOriginal) => only(await importOriginal(), stubs));

// The account stream: the handlers the page listens with, and whether it is open.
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

// A stand-in that keeps its props and emit where the test can reach them,
// keyed by `keyOf(props)`, and draws what `draw` says.
const standIn = vi.hoisted(() => async (name, props, { keyOf = () => name, draw = () => null } = {}) => {
  const { defineComponent: dc, h: hh } = await import('vue');
  return {
    default: dc({
      name,
      props,
      inheritAttrs: true,
      setup(p, { emit, slots }) {
        return () => {
          reg.stubs[keyOf(p)] = { props: p, emit };
          return hh('div', { 'data-stub': name }, draw(p, slots, hh));
        };
      },
    }),
  };
});

vi.mock('../components/projects/NewProjectModal.vue', () => standIn('NewProjectModal', ['show', 'teamId', 'team', 'caps', 'members', 'me']));
vi.mock('../components/projects/EditProjectModal.vue', () => standIn('EditProjectModal', ['show', 'teamId', 'project']));
vi.mock('../components/projects/MilestoneModal.vue', () => standIn('MilestoneModal', ['show', 'teamId', 'projectId', 'milestone']));
vi.mock('../components/projects/AddLinkModal.vue', () => standIn('AddLinkModal', ['show', 'teamId', 'projectId', 'links']));
vi.mock('../components/projects/AddWorkspaceModal.vue', () => standIn('AddWorkspaceModal', ['show', 'teamId', 'projectId', 'me', 'workspaces']));
vi.mock('../../components/DeleteModal.vue', () => standIn('DeleteModal', ['show', 'title', 'message', 'confirmLabel', 'alternativeLabel'], {
  draw: (p) => (p.show ? p.message : null),
}));
vi.mock('../components/projects/LinkGroups.vue', () => standIn('LinkGroups', ['links', 'teamId', 'removable', 'empty'], {
  draw: (p, slots, hh) => p.links.map((l) => hh('span', { 'data-test': 'link-item', 'data-kind': l.kind }, l.title)),
}));
// A menu draws its icon slot for no option and for each option, as the real
// one does for its button and its list.
vi.mock('../components/projects/PropertyMenu.vue', () => standIn('PropertyMenu', ['modelValue', 'options', 'ariaLabel', 'placeholder'], {
  keyOf: (p) => `menu:${p.ariaLabel}`,
  draw: (p, slots, hh) => [
    hh('span', { 'data-test': 'menu-value' }, String(p.modelValue)),
    slots.icon?.({ option: null }),
    ...p.options.map((o) => hh('span', { 'data-test': 'menu-option', 'data-value': o.value }, [slots.icon?.({ option: o }), o.label])),
  ],
}));
vi.mock('../components/projects/DayButton.vue', () => standIn('DayButton', ['modelValue', 'label', 'placeholder', 'max', 'min', 'pastWarning'], {
  keyOf: (p) => `day:${p.label}`,
  draw: (p) => p.modelValue || p.placeholder,
}));

import * as api from '../api';
import { useToasts } from '../../composables/useToasts';
import { useTooltipStore } from '../../stores/tooltipStore';
import TeamProjectsView from '../views/TeamProjectsView.vue';
import TeamProjectView from '../views/TeamProjectView.vue';

const alice = { userId: 'u1', name: 'Alice', picture: 'https://x/a.png' };
const bob = { userId: 'u2', name: 'Bob' };
const BANNER = 'Changed by someone else: reload to see it';

const flush = async () => {
  for (let i = 0; i < 4; i += 1) {
    await new Promise((resolve) => setTimeout(resolve, 0));
    await nextTick();
  }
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

async function mount(component, path) {
  el = document.createElement('div');
  document.body.appendChild(el);
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/teams/:teamId/projects/:projectId', component: { render: () => null } },
      { path: '/:rest(.*)*', component: { render: () => null } },
    ],
  });
  await router.push(path);
  await router.isReady();
  const pinia = createPinia();
  setActivePinia(pinia);
  app = createApp(defineComponent({ render: () => h(component) })).use(pinia).use(router);
  app.mount(el);
  await flush();
  return el;
}

const $ = (sel) => document.body.querySelector(sel);
const $$ = (sel) => [...document.body.querySelectorAll(sel)];
// Every text node apart, as a reader sees adjacent elements.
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
const key = async (node, k) => {
  const ev = new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true });
  node.dispatchEvent(ev);
  await flush();
  return ev;
};
const type = async (input, value) => {
  input.value = value;
  input.dispatchEvent(new Event('input'));
  await flush();
};
const toasts = () => useToasts().toasts.value.map((t) => t.message);
const stub = (name) => reg.stubs[name];
const emit = async (name, event, ...args) => {
  stub(name).emit(event, ...args);
  await flush();
};
// A teammate's change, as the account stream carries it.
const streamed = async (ev) => {
  for (const fn of reg.handlers) fn(ev);
  await flush();
};
const reconnect = async () => {
  reg.connected.value = false;
  await nextTick();
  reg.connected.value = true;
  await flush();
};

beforeEach(() => {
  vi.clearAllMocks();
  reg.stubs = {};
  reg.handlers = [];
  useToasts().toasts.value = [];
  api.listTeamMembers.mockResolvedValue({ members: [alice, bob] });
  api.fetchUser.mockResolvedValue({ id: 'u1' });
  api.getTeam.mockResolvedValue({ id: 't1', name: 'Core', version: 2 });
});

afterEach(() => {
  app?.unmount();
  el?.remove();
  app = null;
});

// ---------------------------------------------------------------------------

const project = (over = {}) => ({
  id: 'p1', name: 'Desktop', status: 'ongoing', priority: 'high', icon: 'desktop', color: 'blue',
  lead: alice, targetDate: '2020-01-15', counts: { completed: 2, ongoing: 3 }, working: [bob], ...over,
});

const LIST = [
  project(),
  project({ id: 'p2', name: 'Sync engine', status: 'blocked', lead: null, targetDate: '', working: undefined, counts: undefined }),
  project({ id: 'p3', name: 'Website', status: 'completed', targetDate: '2020-02-01' }),
  project({ id: 'p4', name: 'Old docs', status: 'archived' }),
];

describe('TeamProjectsView', () => {
  const mountList = () => mount(TeamProjectsView, '/teams/t1/projects');

  it('reads every project and shows the active ones grouped by status, with their facts', async () => {
    api.searchProjects.mockResolvedValue({ projects: LIST, caps: { maxProjects: 10 } });
    await mountList();

    expect(api.searchProjects).toHaveBeenCalledWith('t1', expect.objectContaining({ status: expect.stringContaining('archived') }));
    expect($$('section[data-test^="project-group-"]').map((s) => s.dataset.test)).toEqual(['project-group-ongoing', 'project-group-blocked']);
    expect([...$('[data-test="project-group-ongoing"] h2').querySelectorAll(':scope > span')].map(text)).toEqual(['Ongoing', '1']);
    expect($$('[data-test="project-name"]').map(text)).toEqual(['Desktop', 'Sync engine']);

    const [desktop, sync] = $$('[data-test="project-row"]');
    expect(desktop.getAttribute('href')).toBe('/teams/t1/projects/p1');
    // A day gone by on a project still being worked on is red.
    const target = desktop.querySelector('[data-test="project-target"]');
    expect(target.className).toContain('text-red-600');
    expect(target.getAttribute('title')).toMatch(/^Target .*2020/);
    expect(sync.querySelector('[data-test="project-target"]').getAttribute('title')).toBe('No target date');
    expect(desktop.querySelector('[data-test="project-lead"]').innerHTML).toContain('Alice');
    expect(sync.querySelector('[data-test="project-lead"]').children).toHaveLength(0);
    expect(text(desktop.querySelector('[data-test="progress-count"]'))).toBe('2 / 5');
    expect(stub('NewProjectModal').props.caps).toEqual({ maxProjects: 10 });
    expect(stub('NewProjectModal').props.members).toEqual([alice, bob]);
    expect(stub('NewProjectModal').props.me).toBe('u1');
  });

  it('switches between Active, All and Archived, and searches by name', async () => {
    api.searchProjects.mockResolvedValue({ projects: LIST, caps: {} });
    await mountList();

    await click($('[data-test="projects-all"]'));
    expect($$('[data-test="project-name"]').map(text)).toEqual(['Desktop', 'Sync engine', 'Website']);
    // A finished project's past day is not overdue.
    expect($$('[data-test="project-target"]')[2].className).not.toContain('text-red-600');

    await click($('[data-test="projects-archived"]'));
    expect($$('[data-test="project-name"]').map(text)).toEqual(['Old docs']);

    await type($('[data-test="project-search"]'), 'zzz');
    expect(text($('[data-test="projects-empty"]'))).toBe('No project matches.');

    await type($('[data-test="project-search"]'), '');
    await key($('[data-test="project-search"]'), 'Escape');
    await click($('[data-test="projects-all"]'));
    await type($('[data-test="project-search"]'), 'SYNC');
    expect($$('[data-test="project-name"]').map(text)).toEqual(['Sync engine']);
  });

  it('says what each view holds when nothing is in it', async () => {
    api.searchProjects.mockResolvedValue({ projects: [project({ status: 'completed' })], caps: {} });
    await mountList();
    expect(text($('[data-test="projects-empty"]'))).toBe('Nothing here: every project is done or archived.');
    await click($('[data-test="projects-archived"]'));
    expect(text($('[data-test="projects-empty"]'))).toBe('Nothing archived.');
  });

  it('with no project yet, says what one is and opens New project from there', async () => {
    api.searchProjects.mockResolvedValue({ projects: [], caps: {} });
    api.listTeamMembers.mockResolvedValue({});
    api.fetchUser.mockResolvedValue(null);
    await mountList();
    expect(text($('[data-test="projects-none"]'))).toContain('A project gathers the team');
    expect($('[data-test="projects-none"] [data-mark=no-projects]')).not.toBeNull();
    expect(stub('NewProjectModal').props.members).toEqual([]);
    expect(stub('NewProjectModal').props.me).toBe('');

    await click($('[data-test="projects-none-new"]'));
    expect(stub('NewProjectModal').props.show).toBe(true);
    await emit('NewProjectModal', 'close');
    expect(stub('NewProjectModal').props.show).toBe(false);

    // `/` has no search to go to here, and asks nothing of the page.
    await key(window, '/');
    expect(document.activeElement).toBe(document.body);
  });

  it('a user without an id is no one', async () => {
    api.searchProjects.mockResolvedValue({ projects: [], caps: {} });
    api.fetchUser.mockResolvedValue({});
    await mountList();
    expect(stub('NewProjectModal').props.me).toBe('');
  });

  it('C opens New project, its tooltip says so, and a project made opens', async () => {
    api.searchProjects.mockResolvedValue({ projects: LIST, caps: {} });
    await mountList();

    const button = $('[data-test="new-project"]');
    button.dispatchEvent(new MouseEvent('mouseenter'));
    button.dispatchEvent(new MouseEvent('mouseleave'));
    await key(window, 'c');
    expect(stub('NewProjectModal').props.show).toBe(true);

    // While the dialog is open, `/` leaves its fields alone.
    await key(window, '/');
    expect(document.activeElement).not.toBe($('[data-test="project-search"]'));

    await emit('NewProjectModal', 'created', { project: { id: 'p9', name: 'Mobile' } });
    expect(stub('NewProjectModal').props.show).toBe(false);
    expect(toasts()).toContain('Mobile created');
    expect(api.getTeam).not.toHaveBeenCalled();
    expect(router.currentRoute.value.path).toBe('/teams/t1/projects/p9');
  });

  it('a first project read the team again for its key, as does a team change', async () => {
    api.searchProjects.mockResolvedValue({ projects: LIST, caps: {} });
    await mountList();
    await click($('[data-test="new-project"]'));
    await emit('NewProjectModal', 'created', { project: { id: 'p9', name: 'Mobile' }, teamVersion: 3 });
    expect(api.getTeam).toHaveBeenCalledWith('t1');

    // A refused read of the team is no error on screen.
    api.getTeam.mockRejectedValueOnce(failure(500));
    await emit('NewProjectModal', 'team-changed');
    expect(api.getTeam).toHaveBeenCalledTimes(2);
    expect(toasts()).toEqual(['Mobile created']);
  });

  it('/ goes to the search, ↑ ↓ move through the rows, Esc goes back and then out', async () => {
    api.searchProjects.mockResolvedValue({ projects: LIST, caps: {} });
    await mountList();
    await click($('[data-test="projects-all"]'));
    const search = $('[data-test="project-search"]');
    const rows = $$('[data-test="project-row"]');

    await key(window, '/');
    expect(document.activeElement).toBe(search);

    const down = await key(search, 'ArrowDown');
    expect(down.defaultPrevented).toBe(true);
    expect(document.activeElement).toBe(rows[0]);
    await key(rows[0], 'ArrowDown');
    expect(document.activeElement).toBe(rows[1]);
    await key(rows[1], 'ArrowDown');
    await key(rows[2], 'ArrowDown');
    expect(document.activeElement).toBe(rows[2]);
    await key(rows[2], 'ArrowUp');
    expect(document.activeElement).toBe(rows[1]);
    // Another key on a row is the row's own.
    expect((await key(rows[1], 'x')).defaultPrevented).toBe(false);

    await key(rows[1], 'Escape');
    expect(document.activeElement).toBe(search);
    // From the search, other keys are typing.
    expect((await key(search, 'a')).defaultPrevented).toBe(false);

    await type(search, 'web');
    await key(search, 'Escape');
    expect(search.value).toBe('');
    await key(search, 'Escape');
    expect(document.activeElement).not.toBe(search);
  });

  it('a row key with nothing focused starts at the first row', async () => {
    api.searchProjects.mockResolvedValue({ projects: LIST, caps: {} });
    await mountList();
    const holder = $('[data-test="project-group-ongoing"]').parentElement;
    await key(holder, 'ArrowUp');
    expect(document.activeElement).toBe($$('[data-test="project-row"]')[0]);
  });

  it('keys from a list that is gone move nothing', async () => {
    api.searchProjects.mockResolvedValue({ projects: LIST, caps: {} });
    await mountList();
    const search = $('[data-test="project-search"]');
    const holder = $('[data-test="project-group-ongoing"]').parentElement;
    // The last project is deleted by a teammate: the rows and search go.
    api.searchProjects.mockResolvedValue({ projects: [], caps: {} });
    await streamed({ type: 'team.project.deleted', teamId: 't1', payload: { id: 'p1' } });
    expect($('[data-test="projects-none"]')).not.toBeNull();

    const down = await key(search, 'ArrowDown');
    expect(down.defaultPrevented).toBe(true);
    const up = await key(holder, 'ArrowUp');
    expect(up.defaultPrevented).toBe(false);
    await key(holder, 'Escape');
    expect(document.activeElement).toBe(document.body);
  });

  it('reads every page of projects', async () => {
    api.searchProjects
      .mockResolvedValueOnce({ projects: [LIST[0]], caps: { maxProjects: 5 }, nextCursor: 'c2' })
      .mockResolvedValueOnce({ projects: [LIST[1]] });
    await mountList();
    expect(api.searchProjects).toHaveBeenLastCalledWith('t1', expect.objectContaining({ cursor: 'c2' }));
    expect($$('[data-test="project-name"]').map(text)).toEqual(['Desktop', 'Sync engine']);
  });

  it("shows a teammate's change as it is made, and reads again after the stream comes back", async () => {
    api.searchProjects.mockResolvedValue({ projects: [LIST[0]], caps: {} });
    await mountList();
    expect(api.searchProjects).toHaveBeenCalledTimes(1);

    api.searchProjects.mockResolvedValue({ projects: [LIST[0], LIST[1]], caps: {} });
    await streamed({ type: 'team.project.created', teamId: 't1', payload: { id: 'p2' } });
    expect($$('[data-test="project-name"]').map(text)).toEqual(['Desktop', 'Sync engine']);
    // The quiet read keeps the list on screen.
    expect($('[data-test="team-projects"]').textContent).not.toContain('Loading');

    // Another team's, or not a project's, change is not this page's.
    await streamed({ type: 'team.project.updated', teamId: 't2', payload: { id: 'p1' } });
    await streamed({ type: 'team.task.updated', teamId: 't1' });
    expect(api.searchProjects).toHaveBeenCalledTimes(2);

    await reconnect();
    expect(api.searchProjects).toHaveBeenCalledTimes(3);
  });

  it('reads again when a clean-up elsewhere may have changed the projects', async () => {
    // A member leaving or removed, a workspace unshared, holding its tasks
    // back or archived, a doc unshared or deleted: the team hears it as a
    // change naming no project.
    await mountList();
    expect(api.searchProjects).toHaveBeenCalledTimes(1);
    api.searchProjects.mockResolvedValue({ projects: [LIST[1]], caps: {} });
    await streamed({ type: 'team.project.updated', teamId: 't1', payload: { action: 'project_parts_drop' } });
    expect(api.searchProjects).toHaveBeenCalledTimes(2);
    expect($$('[data-test="project-name"]').map(text)).toEqual(['Sync engine']);
    await streamed({ type: 'team.project.updated', teamId: 't1', payload: { action: 'workspace_update' } });
    expect(api.searchProjects).toHaveBeenCalledTimes(3);
  });

  it('only the latest of two overlapping reads is shown', async () => {
    api.searchProjects.mockResolvedValue({ projects: [LIST[0]], caps: {} });
    await mountList();

    const first = deferred();
    const second = deferred();
    api.searchProjects.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    await streamed({ type: 'team.project.updated', teamId: 't1', payload: { id: 'p1' } });
    await streamed({ type: 'team.project.updated', teamId: 't1', payload: { id: 'p2' } });
    second.resolve({ projects: [LIST[1]], caps: {} });
    await flush();
    first.resolve({ projects: [LIST[0], LIST[2]], caps: {} });
    await flush();
    expect($$('[data-test="project-name"]').map(text)).toEqual(['Sync engine']);

    // A stale read that fails says nothing either.
    const third = deferred();
    const fourth = deferred();
    api.searchProjects.mockReturnValueOnce(third.promise).mockReturnValueOnce(fourth.promise);
    await streamed({ type: 'team.project.updated', teamId: 't1', payload: { id: 'p1' } });
    await streamed({ type: 'team.project.updated', teamId: 't1', payload: { id: 'p1' } });
    fourth.resolve({ projects: [LIST[1]], caps: {} });
    await flush();
    third.reject(failure(500, 'stale'));
    await flush();
    expect(toasts()).toEqual([]);
  });

  it('a first read that fails says so, never "no projects yet", and Try again reads again', async () => {
    api.searchProjects.mockRejectedValueOnce(failure(500, 'Failed to load projects'));
    await mountList();
    expect(text($('[data-test="projects-failed"]'))).toContain("The projects didn't load: Failed to load projects");
    expect($('[data-test="projects-none"]')).toBeNull();
    expect(toasts()).toEqual([]);

    await click($('[data-test="projects-retry"]'));
    expect($('[data-test="projects-failed"]')).toBeNull();
    expect($$('[data-test="project-row"]').length).toBeGreaterThan(0);
  });

  it('a later read that fails keeps the list and says why', async () => {
    await mountList();
    api.searchProjects.mockRejectedValueOnce(failure(500, 'Failed to load projects'));
    await streamed({ type: 'team.project.updated', teamId: 't1', payload: { id: 'p1' } });
    expect(toasts()).toContain('Failed to load projects');
    expect($('[data-test="projects-failed"]')).toBeNull();
    expect($$('[data-test="project-row"]').length).toBeGreaterThan(0);
  });

  it('a team you are no longer in takes you back to Me', async () => {
    api.listTeams.mockResolvedValue({ teams: [{ id: 't1', name: 'Core' }] });
    api.searchProjects.mockRejectedValue(failure(404));
    await mountList();
    expect(toasts()).toContain("You're no longer in Core");
    expect(router.currentRoute.value.path).toBe('/');
  });

  it('Projects turned off says so and keeps you in the team', async () => {
    api.searchProjects.mockRejectedValue(failure(403, 'projects are turned off on this server'));
    await mountList();
    expect(text($('[data-test="projects-off"]'))).toContain('turned Projects off');
    expect($('[data-test="projects-off"] [data-mark=no-projects]')).not.toBeNull();
    expect(router.currentRoute.value.path).toBe('/teams/t1/projects');
    expect(toasts()).toEqual([]);
    expect(api.getTeam).toHaveBeenCalledWith('t1');
    // Nothing offers what the server refuses.
    expect($('[data-test="new-project"]')).toBeNull();
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'c', bubbles: true }));
    await flush();
    expect(stub('NewProjectModal').props.show).toBe(false);
  });
});

// ---------------------------------------------------------------------------

const PROJECT = {
  id: 'p1', name: 'Desktop', status: 'ongoing', priority: 'high', icon: 'desktop', color: 'blue', version: 4,
  lead: alice, startDate: '2026-01-01', targetDate: '2027-03-01', summary: 'The app on the desk.', description: 'It **ships**.',
  counts: { completed: 3, ongoing: 2, rejected: 1 },
};
const MILESTONES = [
  { id: 'm1', name: 'Alpha', targetDate: '2026-06-01', description: 'First cut', done: 2, total: 2 },
  { id: 'm2', name: 'Beta', targetDate: '', done: 1, total: 4 },
  { id: 'm3', name: 'GA' },
];
const LINKS = [
  { id: 'l1', url: 'https://github.com/x/y', title: 'Repo' },
  { id: 'l2', docId: 'd1', title: 'Spec' },
];
const WORKSPACES = [
  { workspaceId: 'w1', name: 'api', sharedName: 'api', teamWorkspaceId: 'tw1', owner: alice },
  { workspaceId: 'w2', name: 'api', sharedName: 'api', teamWorkspaceId: 'tw1', owner: bob },
  // An owner the server could not name, and a row with none: one face.
  { workspaceId: 'w3', name: 'web', sharedName: 'web', owner: { name: 'Gone' } },
  { workspaceId: 'w5', name: 'web', sharedName: 'web' },
];
const detail = (over = {}) => ({ project: { ...PROJECT }, milestones: MILESTONES, links: LINKS, workspaces: WORKSPACES, ...over });

describe('TeamProjectView', () => {
  const mountProject = () => mount(TeamProjectView, '/teams/t1/projects/p1');

  it("shows the project's header, overview, milestones, progress, workspaces and links", async () => {
    api.getProject.mockResolvedValue(detail());
    await mountProject();

    expect(api.getProject).toHaveBeenCalledWith('t1', 'p1');
    expect(text($('[data-test="project-title"]'))).toBe('Desktop');
    expect($('[data-test="project-back"]').getAttribute('href')).toBe('/teams/t1/projects');
    expect(text($('[data-test="project-summary"]'))).toBe('The app on the desk.');
    expect($('[data-test="project-description"] strong').textContent).toBe('ships');
    expect($('[data-test="project-describe"]')).toBeNull();
    expect($('[data-test="project-conflict"]')).toBeNull();

    expect(stub('menu:Status').props.modelValue).toBe('ongoing');
    expect(stub('menu:Priority').props.modelValue).toBe('high');
    expect(stub('menu:Lead').props.modelValue).toBe('u1');
    expect(stub('menu:Lead').props.options.map((o) => o.label)).toEqual(['No lead', 'Alice', 'Bob']);
    // A teammate is shown by their face in the Lead menu; No lead by nothing.
    const leadOptions = $$('[data-test="project-lead-menu"] [data-test="menu-option"]');
    expect(leadOptions[0].querySelector('img, [title], span span')).toBeNull();
    expect(leadOptions[1].innerHTML).not.toBe(leadOptions[0].innerHTML);
    expect(stub('day:Start date').props.max).toBe('2027-03-01');
    expect(stub('day:Target date').props.min).toBe('2026-01-01');
    expect(stub('day:Target date').props.pastWarning).toBe(true);

    expect(text($('[data-test="project-milestones"] h2'))).toBe('Milestones 3');
    const rows = $$('[data-test="milestone-row"]');
    expect(rows.map((r) => r.getAttribute('aria-label'))).toEqual(['Edit milestone Alpha', 'Edit milestone Beta', 'Edit milestone GA']);
    // A milestone all done is a filled pennant, grey, and #aec477 in dark as the meter.
    const flag = (r) => r.querySelector('[data-test=milestone-flag]');
    expect(rows[0].querySelector('[data-mark=milestone]').getAttribute('class')).toContain('dark:text-[#aec477]');
    expect(flag(rows[0]).getAttribute('fill-opacity')).toBe('1');
    for (const r of [rows[1], rows[2]]) {
      expect(r.querySelector('[data-mark=milestone]').getAttribute('class')).toContain('text-gray-400');
      expect(flag(r).getAttribute('fill-opacity')).toBe('0.18');
    }
    expect(rows[0].querySelector('[title="First cut"]')).not.toBeNull();
    expect(rows[1].querySelector('[title="No target date"]')).not.toBeNull();
    expect(text(rows[2].querySelector('[data-test="progress-count"]'))).toBe('0 / 0');

    expect(text($('[data-test="project-progress"]'))).toContain('60%');
    expect(text($('[data-test="progress-line"]'))).toBe('3 of 5 issues completed (1 rejected not counted)');

    expect(text($('[data-test="project-workspaces"] h2'))).toBe('Working on it 2');
    expect($$('[data-test="project-workspace"] > span.truncate').map(text)).toEqual(['api', 'web']);
    // Only your own workspace can be taken off by you.
    expect($$('[data-test="workspace-remove"]').map((b) => b.getAttribute('aria-label'))).toEqual(['Take api off the project']);

    expect(text($('[data-test="project-links"] h2'))).toBe('Links 2');
    expect(stub('LinkGroups').props.links).toEqual([
      { id: 'l1', kind: 'url', url: 'https://github.com/x/y', title: 'Repo', addedBy: undefined },
      { id: 'l2', kind: 'pano', targetId: 'd1', title: 'Spec', addedBy: undefined },
    ]);
    expect(stub('DeleteModal').props.alternativeLabel).toBe('Archive instead');
  });

  it('a bare project asks for a description, and has no lead, issues or lists', async () => {
    api.getProject.mockResolvedValue({ project: { ...PROJECT, lead: null, summary: '', description: '', counts: undefined, status: 'completed' } });
    api.listTeamMembers.mockResolvedValue({});
    api.fetchUser.mockResolvedValue(null);
    await mountProject();

    expect(stub('menu:Lead').props.modelValue).toBe('');
    expect(stub('menu:Lead').props.options).toEqual([{ value: '', label: 'No lead' }]);
    expect(stub('day:Target date').props.pastWarning).toBe(false);
    expect(text($('[data-test="progress-line"]'))).toBe('No issues yet');
    expect(text($('[data-test="project-milestones"] h2'))).toBe('Milestones 0');
    expect(text($('[data-test="project-links"] h2'))).toBe('Links 0');
    expect(text($('[data-test="project-workspaces"] h2'))).toBe('Working on it 0');
    expect(stub('AddWorkspaceModal').props.me).toBe('');

    await click($('[data-test="project-describe"]'));
    expect(stub('EditProjectModal').props.show).toBe(true);
    await emit('EditProjectModal', 'close');
    expect(stub('EditProjectModal').props.show).toBe(false);
  });

  it('a user without an id owns nothing here', async () => {
    api.getProject.mockResolvedValue(detail({ project: { ...PROJECT, counts: { ongoing: 2 } } }));
    api.fetchUser.mockResolvedValue({});
    await mountProject();
    expect($$('[data-test="workspace-remove"]')).toHaveLength(0);
    expect(text($('[data-test="progress-line"]'))).toBe('0 of 2 issues completed');
  });

  it('a teammate with no name is shown by their email in the Lead menu', async () => {
    api.getProject.mockResolvedValue(detail());
    api.listTeamMembers.mockResolvedValue({ members: [{ userId: 'u3', email: 'c@x.io' }] });
    await mountProject();
    expect(stub('menu:Lead').props.options.map((o) => o.label)).toEqual(['No lead', 'c@x.io']);
  });

  it('saves each header fact as it is changed, with the version read', async () => {
    api.getProject.mockResolvedValue(detail());
    api.updateProject.mockImplementation(async (team, id, fields, version) => ({ ...fields, version: version + 1 }));
    await mountProject();

    await emit('menu:Status', 'update:modelValue', 'blocked');
    expect(api.updateProject).toHaveBeenLastCalledWith('t1', 'p1', { status: 'blocked' }, 4);
    expect(stub('menu:Status').props.modelValue).toBe('blocked');

    await emit('menu:Priority', 'update:modelValue', 'low');
    expect(api.updateProject).toHaveBeenLastCalledWith('t1', 'p1', { priority: 'low' }, 5);
    await emit('menu:Lead', 'update:modelValue', 'u2');
    expect(api.updateProject).toHaveBeenLastCalledWith('t1', 'p1', { leadUserId: 'u2' }, 6);
    await emit('day:Start date', 'update:modelValue', '2026-02-01');
    expect(api.updateProject).toHaveBeenLastCalledWith('t1', 'p1', { startDate: '2026-02-01' }, 7);
    await emit('day:Target date', 'update:modelValue', '');
    expect(api.updateProject).toHaveBeenLastCalledWith('t1', 'p1', { targetDate: '' }, 8);
    expect(stub('day:Target date').props.modelValue).toBe('');
  });

  it('a save that lost to a teammate says so, and Reload reads the project again', async () => {
    api.getProject.mockResolvedValue(detail());
    api.updateProject.mockRejectedValue(failure(409, 'conflict', { conflict: true }));
    await mountProject();

    await emit('menu:Priority', 'update:modelValue', 'urgent');
    expect(text($('[data-test="project-conflict"]'))).toBe(`${BANNER} Reload`);
    expect(stub('menu:Priority').props.modelValue).toBe('high');
    expect(toasts()).toEqual([]);

    api.getProject.mockResolvedValue(detail({ project: { ...PROJECT, priority: 'urgent', version: 5 } }));
    await click($('[data-test="project-reload"]'));
    expect($('[data-test="project-conflict"]')).toBeNull();
    expect(stub('menu:Priority').props.modelValue).toBe('urgent');
  });

  it("a refused save says the server's words", async () => {
    api.getProject.mockResolvedValue(detail());
    await mountProject();
    api.updateProject.mockRejectedValueOnce(failure(409, 'the team has too many active projects'));
    await emit('menu:Status', 'update:modelValue', 'ongoing');
    expect(toasts()).toEqual(['The team has too many active projects']);
    expect($('[data-test="project-conflict"]')).toBeNull();
  });

  it('keeps Edit, Archive and Delete hidden until the header is hovered or holds focus, and never the tabs', async () => {
    api.getProject.mockResolvedValue(detail());
    await mountProject();

    const header = $('[data-test="project-header"]');
    const actions = $('[data-test="project-actions"]');
    expect(header.classList).toContain('group/title');
    expect(actions.className).toBe(TITLE_ACTIONS);
    expect([...actions.querySelectorAll('button')].map((b) => b.dataset.test)).toEqual(['project-edit', 'project-archive', 'project-delete']);
    expect(actions.querySelectorAll('[role="radiogroup"]')).toHaveLength(0);
  });

  it('archives and unarchives from the header', async () => {
    api.getProject.mockResolvedValue(detail());
    api.updateProject.mockImplementation(async (team, id, fields, version) => ({ ...fields, version: version + 1 }));
    await mountProject();

    const archive = $('[data-test="project-archive"]');
    expect(archive.getAttribute('aria-label')).toBe('Archive project');
    archive.dispatchEvent(new MouseEvent('mouseenter'));
    expect(useTooltipStore().text).toBe('Archive');
    archive.dispatchEvent(new MouseEvent('mouseleave'));
    expect(useTooltipStore().visible).toBe(false);
    archive.dispatchEvent(new MouseEvent('mouseenter'));
    // The tip under the pointer would name what the button no longer does.
    await click(archive);
    expect(useTooltipStore().visible).toBe(false);
    expect(api.updateProject).toHaveBeenLastCalledWith('t1', 'p1', { status: 'archived' }, 4);
    expect(archive.getAttribute('aria-label')).toBe('Unarchive project');
    // Archived, there is nothing to archive instead, and the delete says nothing of it.
    expect(stub('DeleteModal').props.alternativeLabel).toBe('');
    expect(stub('DeleteModal').props.message).toBe('Delete Desktop for the whole team? Its 6 issues, milestones and links go with it.');

    archive.dispatchEvent(new MouseEvent('mouseenter'));
    await click(archive);
    expect(api.updateProject).toHaveBeenLastCalledWith('t1', 'p1', { status: 'notstarted' }, 5);
    expect(archive.getAttribute('aria-label')).toBe('Archive project');
  });

  it('edits the name and description through Edit project', async () => {
    api.getProject.mockResolvedValue(detail());
    await mountProject();
    const edit = $('[data-test="project-edit"]');
    edit.dispatchEvent(new MouseEvent('mouseenter'));
    edit.dispatchEvent(new MouseEvent('mouseleave'));
    await click(edit);
    expect(stub('EditProjectModal').props.show).toBe(true);
    expect(stub('EditProjectModal').props.project.version).toBe(4);
    await emit('EditProjectModal', 'saved', { name: 'Desktop app', version: 5 });
    expect(stub('EditProjectModal').props.show).toBe(false);
    expect(text($('[data-test="project-title"]'))).toBe('Desktop app');
  });

  it('deletes through DeleteModal, saying what goes with it', async () => {
    api.getProject.mockResolvedValue(detail());
    api.deleteProject.mockResolvedValue(undefined);
    await mountProject();

    const del = $('[data-test="project-delete"]');
    del.dispatchEvent(new MouseEvent('mouseenter'));
    del.dispatchEvent(new MouseEvent('mouseleave'));
    await click(del);
    expect(stub('DeleteModal').props.show).toBe(true);
    expect(stub('DeleteModal').props.message).toBe('Delete Desktop for the whole team? Its 6 issues, milestones and links go with it. Archiving keeps it, out of the way.');

    await emit('DeleteModal', 'close');
    expect(stub('DeleteModal').props.show).toBe(false);

    await click(del);
    await emit('DeleteModal', 'confirm');
    expect(api.deleteProject).toHaveBeenCalledWith('t1', 'p1', 4);
    expect(toasts()).toContain('Desktop deleted');
    expect(router.currentRoute.value.path).toBe('/teams/t1/projects');
  });

  it('a project with no issues names only its milestones and links in the delete', async () => {
    api.getProject.mockResolvedValue(detail({ project: { ...PROJECT, counts: {} } }));
    await mountProject();
    expect(stub('DeleteModal').props.message).toBe('Delete Desktop for the whole team? Its milestones and links go with it. Archiving keeps it, out of the way.');
  });

  it('a project with one issue says so in the singular', async () => {
    api.getProject.mockResolvedValue(detail({ project: { ...PROJECT, counts: { backlog: 1 } } }));
    await mountProject();
    expect(stub('DeleteModal').props.message).toBe('Delete Desktop for the whole team? Its issue, milestones and links go with it. Archiving keeps it, out of the way.');
  });

  it('its own delete, coming back on the stream, never shows "not found" on the way out', async () => {
    api.getProject.mockResolvedValue(detail());
    const gone = deferred();
    api.deleteProject.mockReturnValue(gone.promise);
    await mountProject();
    await click($('[data-test="project-delete"]'));
    await emit('DeleteModal', 'confirm');
    // Before the server answers, a teammate's delete would still say so.
    gone.resolve(undefined);
    await flush();
    await streamed({ type: 'team.project.deleted', teamId: 't1', payload: { id: 'p1' } });
    expect($('[data-test="project-missing"]')).toBeNull();
  });

  it('Archive instead archives, and a refused delete says why', async () => {
    api.getProject.mockResolvedValue(detail());
    api.updateProject.mockImplementation(async (team, id, fields, version) => ({ ...fields, version: version + 1 }));
    await mountProject();

    await click($('[data-test="project-delete"]'));
    await emit('DeleteModal', 'alternative');
    expect(stub('DeleteModal').props.show).toBe(false);
    expect(api.updateProject).toHaveBeenLastCalledWith('t1', 'p1', { status: 'archived' }, 4);

    api.deleteProject.mockRejectedValueOnce(failure(500, 'failed to delete the project'));
    await emit('DeleteModal', 'confirm');
    expect(toasts()).toEqual(['Failed to delete the project']);

    api.deleteProject.mockRejectedValueOnce(failure(409, 'conflict', { conflict: true }));
    await emit('DeleteModal', 'confirm');
    expect(text($('[data-test="project-conflict"]'))).toContain(BANNER);
    expect(router.currentRoute.value.path).toBe('/teams/t1/projects/p1');
  });

  it('adds, edits and removes milestones', async () => {
    api.getProject.mockResolvedValue(detail());
    await mountProject();

    await click($('[data-test="add-milestone"]'));
    expect(stub('MilestoneModal').props.show).toBe(true);
    expect(stub('MilestoneModal').props.milestone).toBeNull();
    expect(stub('MilestoneModal').props.projectId).toBe('p1');
    await emit('MilestoneModal', 'saved', { id: 'm4', name: 'RC', done: 0, total: 0 });
    expect(stub('MilestoneModal').props.show).toBe(false);
    expect(text($('[data-test="project-milestones"] h2'))).toBe('Milestones 4');

    await click($$('[data-test="milestone-row"]')[1]);
    expect(stub('MilestoneModal').props.milestone.id).toBe('m2');
    await emit('MilestoneModal', 'saved', { id: 'm2', name: 'Beta 2' });
    expect($$('[data-test="milestone-row"]').map((r) => r.getAttribute('aria-label'))).toEqual([
      'Edit milestone Alpha', 'Edit milestone Beta 2', 'Edit milestone GA', 'Edit milestone RC',
    ]);
    // The edit keeps what it did not change.
    expect(text($$('[data-test="milestone-row"]')[1].querySelector('[data-test="progress-count"]'))).toBe('1 / 4');

    await click($$('[data-test="milestone-row"]')[0]);
    await emit('MilestoneModal', 'removed', 'm1');
    expect(stub('MilestoneModal').props.show).toBe(false);
    expect(text($('[data-test="project-milestones"] h2'))).toBe('Milestones 3');

    await click($('[data-test="add-milestone"]'));
    await emit('MilestoneModal', 'close');
    expect(stub('MilestoneModal').props.show).toBe(false);
  });

  it('adds and removes links', async () => {
    api.getProject.mockResolvedValue(detail());
    api.removeProjectLink.mockResolvedValue(undefined);
    await mountProject();

    await click($('[data-test="add-link"]'));
    expect(stub('AddLinkModal').props.show).toBe(true);
    expect(stub('AddLinkModal').props.links).toHaveLength(2);
    await emit('AddLinkModal', 'added', { id: 'l3', url: 'https://x.io', title: 'Site' });
    expect(stub('AddLinkModal').props.show).toBe(false);
    expect(text($('[data-test="project-links"] h2'))).toBe('Links 3');
    // Added again, a link is not listed twice.
    await emit('AddLinkModal', 'added', { id: 'l3', url: 'https://x.io', title: 'Site' });
    expect(text($('[data-test="project-links"] h2'))).toBe('Links 3');

    await emit('LinkGroups', 'remove', { id: 'l1' });
    expect(api.removeProjectLink).toHaveBeenCalledWith('t1', 'p1', 'l1');
    expect(text($('[data-test="project-links"] h2'))).toBe('Links 2');

    api.removeProjectLink.mockRejectedValueOnce(failure(500, 'failed to remove the link'));
    await emit('LinkGroups', 'remove', { id: 'l2' });
    expect(toasts()).toEqual(['Failed to remove the link']);
    expect(text($('[data-test="project-links"] h2'))).toBe('Links 2');

    await click($('[data-test="add-link"]'));
    await emit('AddLinkModal', 'close');
    expect(stub('AddLinkModal').props.show).toBe(false);
  });

  it('adds your workspace, and takes it off', async () => {
    api.getProject.mockResolvedValue(detail());
    api.removeProjectWorkspace.mockResolvedValue(undefined);
    await mountProject();

    await click($('[data-test="add-my-workspace"]'));
    expect(stub('AddWorkspaceModal').props.show).toBe(true);
    expect(stub('AddWorkspaceModal').props.me).toBe('u1');
    await emit('AddWorkspaceModal', 'added', { workspaceId: 'w4', name: 'docs', owner: alice });
    expect(stub('AddWorkspaceModal').props.show).toBe(false);
    expect(text($('[data-test="project-workspaces"] h2'))).toBe('Working on it 3');
    await emit('AddWorkspaceModal', 'added', { workspaceId: 'w4', name: 'docs', owner: alice });
    expect(text($('[data-test="project-workspaces"] h2'))).toBe('Working on it 3');

    const remove = $$('[data-test="workspace-remove"]').find((b) => b.getAttribute('aria-label') === 'Take docs off the project');
    remove.dispatchEvent(new MouseEvent('mouseenter'));
    remove.dispatchEvent(new MouseEvent('mouseleave'));
    await click(remove);
    expect(api.removeProjectWorkspace).toHaveBeenCalledWith('t1', 'p1', 'w4');
    expect(text($('[data-test="project-workspaces"] h2'))).toBe('Working on it 2');

    api.removeProjectWorkspace.mockRejectedValueOnce(failure(500, 'failed to remove the workspace'));
    await click($('[data-test="workspace-remove"]'));
    expect(toasts()).toEqual(['Failed to remove the workspace']);
    expect(text($('[data-test="project-workspaces"] h2'))).toBe('Working on it 2');

    await click($('[data-test="add-my-workspace"]'));
    await emit('AddWorkspaceModal', 'close');
    expect(stub('AddWorkspaceModal').props.show).toBe(false);
  });

  it("follows a teammate's change, and leaves when they delete the project", async () => {
    api.getProject.mockResolvedValue(detail());
    await mountProject();
    expect(api.getProject).toHaveBeenCalledTimes(1);

    api.getProject.mockResolvedValue(detail({ project: { ...PROJECT, name: 'Desktop 2' } }));
    await streamed({ type: 'team.project.updated', teamId: 't1', payload: { id: 'p1' } });
    expect(text($('[data-test="project-title"]'))).toBe('Desktop 2');
    // Another project's change is not this page's.
    await streamed({ type: 'team.project.updated', teamId: 't1', payload: { id: 'p2' } });
    expect(api.getProject).toHaveBeenCalledTimes(2);

    await reconnect();
    expect(api.getProject).toHaveBeenCalledTimes(3);

    // A clean-up elsewhere names no project: every open one reads again.
    api.getProject.mockResolvedValue(detail({ project: { ...PROJECT, name: 'Desktop 3' } }));
    await streamed({ type: 'team.project.updated', teamId: 't1', payload: { action: 'project_parts_drop' } });
    expect(api.getProject).toHaveBeenCalledTimes(4);
    expect(text($('[data-test="project-title"]'))).toBe('Desktop 3');
    await streamed({ type: 'team.project.updated', teamId: 't1', payload: { action: 'pano_delete' } });
    expect(api.getProject).toHaveBeenCalledTimes(5);

    await streamed({ type: 'team.project.deleted', teamId: 't1', payload: { id: 'p1' } });
    expect(text($('[data-test="project-missing"] h1'))).toBe('Project not found');
    expect($('[data-test="project-missing-back"]').getAttribute('href')).toBe('/teams/t1/projects');
  });

  it('a project not found says so', async () => {
    api.getProject.mockRejectedValue(failure(404));
    await mountProject();
    expect(text($('[data-test="project-missing"] h1'))).toBe('Project not found');
    expect($('[data-test="project-missing"] [data-mark=no-projects]')).not.toBeNull();
    expect(toasts()).toEqual([]);
  });

  it('Projects turned off says so and keeps you in the team', async () => {
    api.getProject.mockRejectedValue(failure(403, 'projects are turned off on this server'));
    await mountProject();
    expect(text($('[data-test="projects-off"]'))).toContain('Projects are turned off');
    expect($('[data-test="project-missing"]')).toBeNull();
    expect(router.currentRoute.value.path).toBe('/teams/t1/projects/p1');
    expect(toasts()).toEqual([]);
  });

  it('a first read that fails says so, never "not found", and Try again reads again', async () => {
    api.getProject.mockRejectedValueOnce(failure(500, 'failed to load the project'));
    await mountProject();
    expect(text($('[data-test="project-failed"]'))).toContain('Failed to load the project');
    expect($('[data-test="project-missing"]')).toBeNull();
    expect(toasts()).toEqual([]);

    api.getProject.mockResolvedValue(detail());
    await click($('[data-test="project-retry"]'));
    expect($('[data-test="project-failed"]')).toBeNull();
    expect(text($('[data-test="project-title"]'))).toBe('Desktop');
  });

  it('a later read that fails keeps the page and says why', async () => {
    api.getProject.mockResolvedValue(detail());
    await mountProject();
    api.getProject.mockRejectedValueOnce(failure(500, 'Failed to load the project'));
    await streamed({ type: 'team.project.updated', teamId: 't1', payload: { id: 'p1' } });
    expect(toasts()).toEqual(['Failed to load the project']);
    expect(text($('[data-test="project-title"]'))).toBe('Desktop');
  });

  it('two changes made before the first answers go one after the other, from the version each made', async () => {
    api.getProject.mockResolvedValue(detail());
    const first = deferred();
    api.updateProject.mockImplementationOnce(() => first.promise)
      .mockImplementation(async (team, id, fields, version) => ({ ...PROJECT, ...fields, version: version + 1 }));
    await mountProject();

    await emit('menu:Status', 'update:modelValue', 'blocked');
    await emit('menu:Priority', 'update:modelValue', 'low');
    expect(api.updateProject).toHaveBeenCalledTimes(1);
    first.resolve({ ...PROJECT, status: 'blocked', version: 5 });
    await flush();
    expect(api.updateProject).toHaveBeenCalledTimes(2);
    expect(api.updateProject).toHaveBeenLastCalledWith('t1', 'p1', { priority: 'low' }, 5);
    expect($('[data-test="project-conflict"]')).toBeNull();
    expect(stub('menu:Priority').props.modelValue).toBe('low');
  });

  it('a read that left before its own save answered never puts back the older version', async () => {
    api.getProject.mockResolvedValue(detail());
    api.updateProject.mockImplementation(async (team, id, fields, version) => ({ ...PROJECT, ...fields, version: version + 1 }));
    await mountProject();

    const stale = deferred();
    api.getProject.mockReturnValueOnce(stale.promise);
    await streamed({ type: 'team.project.updated', teamId: 't1', payload: { id: 'p1' } });
    await emit('menu:Status', 'update:modelValue', 'blocked');
    stale.resolve(detail());
    await flush();
    expect(stub('menu:Status').props.modelValue).toBe('blocked');
    await emit('menu:Priority', 'update:modelValue', 'low');
    expect(api.updateProject).toHaveBeenLastCalledWith('t1', 'p1', { priority: 'low' }, 5);
  });

  it('a description cleared in Edit project is gone, though the answer leaves it out', async () => {
    api.getProject.mockResolvedValue(detail());
    await mountProject();
    expect($('[data-test="project-description"]')).not.toBeNull();
    const { description, ...rest } = PROJECT;
    await emit('EditProjectModal', 'saved', { ...rest, version: 5 });
    expect($('[data-test="project-description"]')).toBeNull();
    expect(stub('EditProjectModal').props.project.description).toBe('');
  });

  it('only the latest of two overlapping reads is shown', async () => {
    api.getProject.mockResolvedValue(detail());
    await mountProject();

    const first = deferred();
    const second = deferred();
    api.getProject.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    await streamed({ type: 'team.project.updated', teamId: 't1', payload: { id: 'p1' } });
    await streamed({ type: 'team.project.updated', teamId: 't1', payload: { id: 'p1' } });
    second.resolve(detail({ project: { ...PROJECT, name: 'Newest' } }));
    await flush();
    first.resolve(detail({ project: { ...PROJECT, name: 'Older' } }));
    await flush();
    expect(text($('[data-test="project-title"]'))).toBe('Newest');

    const third = deferred();
    const fourth = deferred();
    api.getProject.mockReturnValueOnce(third.promise).mockReturnValueOnce(fourth.promise);
    await streamed({ type: 'team.project.updated', teamId: 't1', payload: { id: 'p1' } });
    await streamed({ type: 'team.project.updated', teamId: 't1', payload: { id: 'p1' } });
    fourth.resolve(detail({ project: { ...PROJECT, name: 'Newest' } }));
    await flush();
    third.reject(failure(500, 'stale'));
    await flush();
    expect(toasts()).toEqual([]);
    expect(text($('[data-test="project-title"]'))).toBe('Newest');
  });
});

// ---------------------------------------------------------------------------
// Issue changes, and the project page's Issues tab. The tab is the real one:
// its read of the issues goes out through a stubbed fetch.

const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

describe('TeamProjectsView, on an issue change', () => {
  it("reads the projects again once a burst of issue changes settles, since they move a project's progress", async () => {
    api.searchProjects.mockResolvedValue({ projects: LIST, caps: {} });
    await mount(TeamProjectsView, '/teams/t1/projects');
    expect(api.searchProjects).toHaveBeenCalledTimes(1);

    await streamed({ type: 'team.issue.updated', teamId: 't1', payload: { id: 'i1' } });
    await streamed({ type: 'team.issue.created', teamId: 't1', payload: { id: 'i2' } });
    expect(api.searchProjects).toHaveBeenCalledTimes(1);
    await pause(350);
    await flush();
    expect(api.searchProjects).toHaveBeenCalledTimes(2);
  });
});

describe('TeamProjectView, the Issues tab', () => {
  let issueReads;
  beforeEach(() => {
    issueReads = 0;
    vi.stubGlobal('fetch', vi.fn(async (url) => {
      if (String(url).includes('/issues')) issueReads += 1;
      return new Response(JSON.stringify({ issues: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }));
  });
  afterEach(() => vi.unstubAllGlobals());

  it('opens on the Issues tab from the address, and either section switch moves between the two', async () => {
    api.getProject.mockResolvedValue(detail());
    await mount(TeamProjectView, '/teams/t1/projects/p1?tab=issues');
    expect($('[data-test="issues-tab"]')).not.toBeNull();
    expect($('[data-test="project-overview"]')).toBeNull();
    expect(issueReads).toBe(1);

    // The wide header's switch, then the phone's.
    const [wideOverview, phoneOverview] = $$('[data-test="tab-overview"] input');
    wideOverview.dispatchEvent(new Event('change'));
    await flush();
    expect(router.currentRoute.value.query.tab).toBeUndefined();
    expect($('[data-test="project-overview"]')).not.toBeNull();

    const [, phoneIssues] = $$('[data-test="tab-issues"] input');
    phoneIssues.dispatchEvent(new Event('change'));
    await flush();
    expect(router.currentRoute.value.query.tab).toBe('issues');
    expect($('[data-test="issues-tab"]')).not.toBeNull();

    phoneOverview.dispatchEvent(new Event('change'));
    await flush();
    expect(router.currentRoute.value.query.tab).toBeUndefined();
  });

  it("an issue's change reads the project and the open Issues tab again, once a burst settles", async () => {
    api.getProject.mockResolvedValue(detail());
    await mount(TeamProjectView, '/teams/t1/projects/p1?tab=issues');
    expect(api.getProject).toHaveBeenCalledTimes(1);
    expect(issueReads).toBe(1);

    await streamed({ type: 'team.issue.updated', teamId: 't1', payload: { id: 'i1' } });
    await streamed({ type: 'team.issue.updated', teamId: 't1', payload: { id: 'i2' } });
    await pause(250);
    await flush();
    expect(api.getProject).toHaveBeenCalledTimes(2);
    expect(issueReads).toBe(2);

    // A change to the project itself reads it at once, and the tab once settled.
    await streamed({ type: 'team.project.updated', teamId: 't1', payload: { id: 'p1' } });
    expect(api.getProject).toHaveBeenCalledTimes(3);
    await pause(250);
    await flush();
    expect(issueReads).toBe(3);
  });

  it('on the Overview, an issue change reads only the project', async () => {
    api.getProject.mockResolvedValue(detail());
    await mount(TeamProjectView, '/teams/t1/projects/p1');
    await streamed({ type: 'team.issue.updated', teamId: 't1', payload: { id: 'i1' } });
    await pause(250);
    await flush();
    expect(api.getProject).toHaveBeenCalledTimes(2);
    expect(issueReads).toBe(0);
  });
});

describe('TeamProjectView, who is working on it now', () => {
  it('shows the people with an open task on its issues, with how many in all', async () => {
    api.getProject.mockResolvedValue(detail({ project: { ...PROJECT, working: { people: [alice, bob], total: 3 } } }));
    await mount(TeamProjectView, '/teams/t1/projects/p1');
    expect(text($('[data-test="project-working-now"]'))).toContain('working on it now');
  });

  it('a count left out of the answer still shows the people', async () => {
    api.getProject.mockResolvedValue(detail({ project: { ...PROJECT, working: { people: [alice] } } }));
    await mount(TeamProjectView, '/teams/t1/projects/p1');
    expect(text($('[data-test="project-working-now"]'))).toContain('working on it now');
  });

  it('with no one on it now, says nothing', async () => {
    api.getProject.mockResolvedValue(detail({ project: { ...PROJECT, working: { people: [] } } }));
    await mount(TeamProjectView, '/teams/t1/projects/p1');
    expect($('[data-test="project-working-now"]')).toBeNull();
  });
});

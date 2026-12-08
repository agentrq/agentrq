// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// The Team Projects dialogs (add a link, add a workspace, edit a project, a
// milestone, a new project) and the team's issue key on its settings page.
// Mounted for real, against a mocked API.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createApp, h, nextTick, reactive } from 'vue';
import { createPinia, setActivePinia } from 'pinia';
import { createRouter, createMemoryHistory } from 'vue-router';

// The calls stubbed in the module that defines each, core or projects, so a
// core store's call is caught too; ../api re-exports both.
const { stubs, only } = vi.hoisted(() => ({
  stubs: {
    listPanoDocs: vi.fn(),
    listTeamPanoDocs: vi.fn(),
    addProjectLink: vi.fn(),
    addIssueLink: vi.fn(),
    fetchTeamWorkspaces: vi.fn(),
    addProjectWorkspace: vi.fn(),
    updateProject: vi.fn(),
    createMilestone: vi.fn(),
    updateMilestone: vi.fn(),
    deleteMilestone: vi.fn(),
    createProject: vi.fn(),
    setTeamIssueKey: vi.fn(),
    getTeam: vi.fn(),
  },
  only: (original, stubs) => ({ ...original, ...Object.fromEntries(Object.entries(stubs).filter(([name]) => name in original)) }),
}));
vi.mock('../../api', async (importOriginal) => only(await importOriginal(), stubs));
vi.mock('../projectApi', async (importOriginal) => only(await importOriginal(), stubs));

import * as api from '../api';
import { useTeamStore } from '../../stores/teamStore';
import { CHANGED_ELSEWHERE } from '../composables/useProjects';
import AddLinkModal from '../components/projects/AddLinkModal.vue';
import AddWorkspaceModal from '../components/projects/AddWorkspaceModal.vue';
import EditProjectModal from '../components/projects/EditProjectModal.vue';
import MilestoneModal from '../components/projects/MilestoneModal.vue';
import NewProjectModal from '../components/projects/NewProjectModal.vue';
import TeamIssueKey from '../components/projects/TeamIssueKey.vue';

const flush = async () => {
  for (let i = 0; i < 3; i += 1) {
    await new Promise((resolve) => setTimeout(resolve, 0));
    await nextTick();
  }
};

const failure = (status, message = 'nope') => Object.assign(new Error(message), { status });
const conflict = () => Object.assign(new Error('changed'), { status: 409, conflict: true });
// A promise the test settles when it chooses.
const pending = () => {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
};

let app;
let el;
let pinia;

const EVENTS = ['close', 'added', 'saved', 'removed', 'created', 'teamChanged'];

/** Mounts `component` with reactive props; `emitted.<name>` lists each emit's payload. */
async function mount(component, props = {}, { wait = true } = {}) {
  el = document.createElement('div');
  document.body.appendChild(el);
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:rest(.*)*', component: { render: () => null } }] });
  await router.push('/');
  await router.isReady();
  pinia = createPinia();
  setActivePinia(pinia);
  const state = reactive({ ...props });
  const emitted = Object.fromEntries(EVENTS.map((e) => [e, []]));
  const handlers = Object.fromEntries(EVENTS.map((e) => [`on${e[0].toUpperCase()}${e.slice(1)}`, (v) => emitted[e].push(v)]));
  app = createApp({ render: () => h(component, { ...state, ...handlers }) }).use(pinia).use(router);
  app.mount(el);
  if (wait) await flush();
  return { state, emitted, router };
}

afterEach(() => {
  app?.unmount();
  app = null;
  document.body.innerHTML = '';
});

beforeEach(() => {
  vi.clearAllMocks();
});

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
const type = async (input, value) => {
  input.value = value;
  input.dispatchEvent(new Event('input'));
  await flush();
};
const submit = async (sel) => {
  $(sel).dispatchEvent(new Event('submit', { cancelable: true }));
  await flush();
};
const pickKind = async (test) => {
  const input = $(`[data-test=${test}] input`);
  input.checked = true;
  input.dispatchEvent(new Event('change'));
  await flush();
};
// Opens a PropertyMenu and picks the option labelled `label`.
const pickOption = async (test, label) => {
  $(`[data-test=${test}]`).click();
  await nextTick();
  const opt = $$('[data-test=property-option]').find((o) => [...o.querySelectorAll('span')].some((s) => s.textContent.trim() === label));
  opt.dispatchEvent(new MouseEvent('mousedown', { cancelable: true }));
  await flush();
};

// ---------------------------------------------------------------------------

describe('AddLinkModal', () => {
  const mine = { docs: [{ id: 'd1', title: 'My notes' }, { id: 'd2', title: 'Roadmap' }] };
  const team = { docs: [{ id: 'd2', title: 'Roadmap', ownerName: 'Me' }, { id: 'd3', title: 'Team spec', ownerName: 'Bea' }, { id: 'd4', title: '' }] };
  const props = (extra = {}) => ({ show: true, teamId: 't1', projectId: 'p1', links: [{ id: 'l1', docId: 'd3' }, { id: 'l2', url: 'https://x' }], ...extra });
  const docRow = (title) => $$('[data-test=link-doc]').find((d) => text(d).startsWith(title));

  beforeEach(() => {
    api.listPanoDocs.mockResolvedValue(mine);
    api.listTeamPanoDocs.mockResolvedValue(team);
  });

  it('reads nothing while closed, then lists your docs and the team\'s once each as it opens', async () => {
    const { state } = await mount(AddLinkModal, props({ show: false }));
    expect($('[data-test=add-link-modal]')).toBeNull();
    expect(api.listPanoDocs).not.toHaveBeenCalled();

    const team$ = pending();
    api.listTeamPanoDocs.mockReturnValueOnce(team$.promise);
    state.show = true;
    await flush();
    expect(text($('[data-test=add-link-modal] h3'))).toBe('Add a link');
    expect($('[data-test=link-docs]')).toBeNull();
    expect(text($('[data-test=add-link-modal]'))).toContain('Loading…');
    expect(document.activeElement).toBe($('[data-test=link-doc-search]'));
    team$.resolve(team);
    await flush();

    expect(api.listTeamPanoDocs).toHaveBeenCalledWith('t1');
    const rows = $$('[data-test=link-doc]').map(text);
    expect(rows).toEqual(['My notes Yours', 'Roadmap Yours, shared', 'Team spec Linked', 'Untitled A teammate']);
    // Buttons, so the keyboard picks a doc too; a linked one cannot be.
    expect(docRow('Team spec').tagName).toBe('BUTTON');
    expect(docRow('Team spec').disabled).toBe(true);
    expect(docRow('My notes').disabled).toBe(false);
    expect($('[data-test=link-add]').disabled).toBe(true);
  });

  it('keeps only the latest read when the dialog is reopened before the first answers', async () => {
    const first = pending();
    api.listPanoDocs.mockReturnValueOnce(first.promise);
    const { state } = await mount(AddLinkModal, props());
    state.show = false;
    await flush();
    api.listPanoDocs.mockResolvedValueOnce({ docs: [{ id: 'd9', title: 'Newer' }] });
    state.show = true;
    await flush();
    first.resolve(mine);
    await flush();
    expect($$('[data-test=link-doc]').map(text)[0]).toBe('Newer Yours');
    expect(docRow('My notes')).toBeUndefined();
  });

  it('names a teammate\'s doc by its owner', async () => {
    await mount(AddLinkModal, props({ links: [] }));
    expect(text(docRow('Team spec'))).toBe('Team spec Bea');
  });

  it('filters by title, and says when nothing matches', async () => {
    await mount(AddLinkModal, props());
    await type($('[data-test=link-doc-search]'), '  ROAD ');
    expect($$('[data-test=link-doc]').map(text)).toEqual(['Roadmap Yours, shared']);
    await type($('[data-test=link-doc-search]'), 'zzz');
    expect($$('[data-test=link-doc]')).toHaveLength(0);
    expect(text($('[data-test=link-docs-empty]'))).toBe('No doc matches.');
  });

  it('says there is no doc yet when both lists fail or come back without docs', async () => {
    api.listPanoDocs.mockRejectedValue(failure(500));
    api.listTeamPanoDocs.mockRejectedValue(failure(500));
    await mount(AddLinkModal, props());
    expect(text($('[data-test=link-docs-empty]'))).toBe('No Pano doc to link yet.');

    app.unmount();
    api.listPanoDocs.mockResolvedValue({});
    api.listTeamPanoDocs.mockResolvedValue({});
    await mount(AddLinkModal, props());
    expect(text($('[data-test=link-docs-empty]'))).toBe('No Pano doc to link yet.');
  });

  it('says linking shares only a doc of yours not shared yet, and never picks a linked one', async () => {
    await mount(AddLinkModal, props());
    expect($('[data-test=link-shares]')).toBeNull();
    await click(docRow('Team spec'));
    expect(docRow('Team spec').getAttribute('aria-pressed')).toBe('false');
    expect($('[data-test=link-add]').disabled).toBe(true);

    await click(docRow('My notes'));
    expect(docRow('My notes').getAttribute('aria-pressed')).toBe('true');
    expect(text($('[data-test=link-shares]'))).toContain('Linking it shares it with the team');
    expect($('[data-test=link-add]').disabled).toBe(false);

    await click(docRow('Roadmap'));
    expect($('[data-test=link-shares]')).toBeNull();
    await click(docRow('Untitled'));
    expect($('[data-test=link-shares]')).toBeNull();
  });

  it('links the doc picked, once, and hands the link back', async () => {
    const add = pending();
    api.addProjectLink.mockReturnValue(add.promise);
    const { emitted } = await mount(AddLinkModal, props());
    await submit('form');
    expect(api.addProjectLink).not.toHaveBeenCalled();

    await click(docRow('My notes'));
    await submit('form');
    expect($('[data-test=link-add]').disabled).toBe(true);
    await submit('form');
    expect(api.addProjectLink).toHaveBeenCalledTimes(1);
    expect(api.addProjectLink).toHaveBeenCalledWith('t1', 'p1', { docId: 'd1' });
    add.resolve({ id: 'l9', docId: 'd1' });
    await flush();
    expect(emitted.added).toEqual([{ id: 'l9', docId: 'd1' }]);
    expect($('[data-test=link-add]').disabled).toBe(false);
  });

  it('links a URL with its title, trimmed, and shows a refusal in words', async () => {
    api.addProjectLink.mockRejectedValueOnce(failure(400, 'not a valid url'));
    const { emitted } = await mount(AddLinkModal, props());
    await pickKind('link-kind-url');
    expect($('[data-test=link-doc-search]')).toBeNull();
    expect(document.activeElement).toBe($('[data-test=link-url]'));

    await type($('[data-test=link-url]'), 'example.com');
    expect($('[data-test=link-add]').disabled).toBe(true);
    await type($('[data-test=link-url]'), ' https://example.com/spec ');
    await type($('[data-test=link-title]'), '  Spec  ');
    expect($('[data-test=link-add]').disabled).toBe(false);
    await submit('form');
    expect(api.addProjectLink).toHaveBeenCalledWith('t1', 'p1', { url: 'https://example.com/spec', title: 'Spec' });
    expect(text($('[data-test=link-error]'))).toBe('Not a valid url');
    expect(emitted.added).toEqual([]);

    api.addProjectLink.mockRejectedValueOnce(conflict());
    await submit('form');
    expect(text($('[data-test=link-error]'))).toBe(CHANGED_ELSEWHERE);

    // Switching kind clears the error and moves focus to the search.
    await pickKind('link-kind-pano');
    expect($('[data-test=link-error]')).toBeNull();
    expect(document.activeElement).toBe($('[data-test=link-doc-search]'));
  });

  it('on an issue, adds the link there, and its cap says removed links count too', async () => {
    api.addIssueLink.mockResolvedValueOnce({ id: 'l7', url: 'https://example.com/a' });
    const { emitted } = await mount(AddLinkModal, { ...props(), projectId: '', issueId: 'i1' });
    await pickKind('link-kind-url');
    await type($('[data-test=link-url]'), 'https://example.com/a');
    await submit('form');
    expect(api.addIssueLink).toHaveBeenCalledWith('t1', 'i1', { url: 'https://example.com/a', title: '' });
    expect(api.addProjectLink).not.toHaveBeenCalled();
    expect(emitted.added).toEqual([{ id: 'l7', url: 'https://example.com/a' }]);

    api.addIssueLink.mockRejectedValueOnce(failure(429, 'this issue has reached its limit of 500 links, and the links removed from it count too'));
    await submit('form');
    expect(text($('[data-test=link-error]'))).toBe('This issue has reached its limit of 500 links, and the links removed from it count too');
    api.addIssueLink.mockRejectedValueOnce(failure(409, 'the issue shows this link already'));
    await submit('form');
    expect(text($('[data-test=link-error]'))).toBe('The issue shows this link already');
  });

  it('starts over each time it opens, and closes on Cancel', async () => {
    const { state, emitted } = await mount(AddLinkModal, props());
    await pickKind('link-kind-url');
    await type($('[data-test=link-url]'), 'https://a.b');
    state.show = false;
    await flush();
    expect($('[data-test=add-link-modal]')).toBeNull();
    state.show = true;
    await flush();
    expect($('[data-test=link-doc-search]')).not.toBeNull();
    expect(api.listPanoDocs).toHaveBeenCalledTimes(2);
    await click($$('[data-test=add-link-modal] button').find((b) => text(b) === 'Cancel'));
    expect(emitted.close).toHaveLength(1);
  });

  it('focuses nothing when it is gone before it draws', async () => {
    await mount(AddLinkModal, props(), { wait: false });
    app.unmount();
    app = null;
    await flush();

    // And a switch of kind as the dialog closes.
    const { state } = await mount(AddLinkModal, props());
    $('[data-test=link-kind-url] input').checked = true;
    $('[data-test=link-kind-url] input').dispatchEvent(new Event('change'));
    state.show = false;
    await flush();
    expect($('[data-test=add-link-modal]')).toBeNull();
  });
});

// ---------------------------------------------------------------------------

describe('AddWorkspaceModal', () => {
  const me = { userId: 'u1', name: 'Ada' };
  const workspaces = [
    { id: 'w1', name: 'api', sharedName: 'Backend', owner: me, tasks: true },
    { id: 'w2', name: 'web', sharedName: 'web', owner: me, tasks: true },
    { id: 'w3', name: 'theirs', owner: { userId: 'u2' }, tasks: true },
    { id: 'w4', name: 'private-tasks', owner: me, tasks: false },
    { id: 'w5', name: 'a-fork', owner: me, tasks: true, forkOfId: 'w1' },
    { id: 'w6', name: 'already', owner: me, tasks: true },
  ];
  const props = (extra = {}) => ({ show: true, teamId: 't1', projectId: 'p1', me: 'u1', workspaces: [{ workspaceId: 'w6' }], ...extra });

  it('lists only my workspaces with tasks visible, not forks, not on the project already', async () => {
    const res = pending();
    api.fetchTeamWorkspaces.mockReturnValue(res.promise);
    const { state } = await mount(AddWorkspaceModal, props({ show: false }));
    expect(api.fetchTeamWorkspaces).not.toHaveBeenCalled();
    state.show = true;
    await flush();
    expect(text($('[data-test=add-workspace-modal] h3'))).toBe('Add my workspace');
    expect(text($('[data-test=add-workspace-modal]'))).toContain('Loading…');
    res.resolve({ workspaces });
    await flush();
    expect(api.fetchTeamWorkspaces).toHaveBeenCalledWith('t1');
    expect($$('[data-test=workspace-candidate]').map(text)).toEqual(['api in Backend', 'web']);
    expect(text($('[data-test=add-workspace-modal]'))).toContain('shows here for the whole team');
  });

  it('puts the one clicked on the project, and says why when refused', async () => {
    api.fetchTeamWorkspaces.mockResolvedValue({ workspaces });
    const add = pending();
    api.addProjectWorkspace.mockReturnValueOnce(add.promise);
    const { emitted } = await mount(AddWorkspaceModal, props());
    await click($$('[data-test=workspace-candidate]')[1]);
    expect(api.addProjectWorkspace).toHaveBeenCalledWith('t1', 'p1', 'w2');
    expect($$('[data-test=workspace-candidate]').every((b) => b.disabled)).toBe(true);
    add.resolve({ workspaceId: 'w2' });
    await flush();
    expect(emitted.added).toEqual([{ workspaceId: 'w2' }]);
    expect($$('[data-test=workspace-candidate]').some((b) => b.disabled)).toBe(false);

    api.addProjectWorkspace.mockRejectedValueOnce(failure(403, 'its tasks are not visible to the team'));
    await click($$('[data-test=workspace-candidate]')[0]);
    expect(text($('[data-test=workspace-error]'))).toBe('Its tasks are not visible to the team');
    expect(emitted.added).toHaveLength(1);
  });

  it('with none to offer, says how to share one, and the link closes it', async () => {
    api.fetchTeamWorkspaces.mockRejectedValue(failure(500));
    const { emitted, router } = await mount(AddWorkspaceModal, props());
    expect($('[data-test=workspace-candidates]')).toBeNull();
    expect(text($('[data-test=workspace-none]'))).toContain('None of your workspaces can join yet');
    const link = $('[data-test=workspace-share-link]');
    expect(link.getAttribute('href')).toBe('/teams/t1/settings?tab=workspaces');
    await click(link);
    expect(emitted.close).toHaveLength(1);
    expect(router.currentRoute.value.fullPath).toBe('/teams/t1/settings?tab=workspaces');
  });

  it('closes on Close', async () => {
    api.fetchTeamWorkspaces.mockResolvedValue({ workspaces: [] });
    const { emitted } = await mount(AddWorkspaceModal, props({ me: undefined }));
    expect($('[data-test=workspace-none]')).not.toBeNull();
    await click($$('[data-test=add-workspace-modal] button').find((b) => text(b) === 'Close'));
    expect(emitted.close).toHaveLength(1);
  });
});

// ---------------------------------------------------------------------------

describe('EditProjectModal', () => {
  const project = { id: 'p1', name: 'Sync', summary: 'Two-way', description: '# Plan', icon: 'bolt', color: 'red', version: 7 };
  const props = (extra = {}) => ({ show: true, teamId: 't1', project, ...extra });

  it('fills in the project as it opens', async () => {
    const { state } = await mount(EditProjectModal, props({ show: false }));
    expect($('[data-test=edit-project-modal]')).toBeNull();
    state.show = true;
    await flush();
    expect(text($('[data-test=edit-project-modal] h3'))).toBe('Edit project');
    expect($('[data-test=edit-name]').value).toBe('Sync');
    expect($('[data-test=edit-summary]').value).toBe('Two-way');
    expect($('[data-test=edit-description]').value).toBe('# Plan');
    expect($('[data-test=edit-icon-bolt]').getAttribute('aria-checked')).toBe('true');
    expect($('[data-test=edit-color-red]').getAttribute('aria-checked')).toBe('true');
    expect(document.activeElement).toBe($('[data-test=edit-name]'));
  });

  it('shows a project stored with the cube as the stack, its icon now', async () => {
    await mount(EditProjectModal, props({ project: { ...project, icon: 'cube' } }));
    await flush();
    expect($('[data-test=edit-icon-stack]').getAttribute('aria-checked')).toBe('true');
    expect($$('[role=radio][data-test^=edit-icon-]')).toHaveLength(14);
  });

  it('keeps an icon key this build does not know when only the name changes', async () => {
    api.updateProject.mockResolvedValue({ id: 'p1', version: 8 });
    await mount(EditProjectModal, props({ project: { ...project, icon: 'rocket' } }));
    await flush();
    // Drawn as the default, but no chip claims it.
    expect($$('[role=radio][data-test^=edit-icon-][aria-checked=true]')).toHaveLength(0);
    await type($('[data-test=edit-name]'), 'Sync 2');
    await submit('form');
    expect(api.updateProject).toHaveBeenCalledWith('t1', 'p1', expect.objectContaining({ name: 'Sync 2', icon: 'rocket' }), 7);
  });

  it('saves what changed with the version it read, and hands the project back', async () => {
    api.updateProject.mockResolvedValue({ id: 'p1', version: 8 });
    const { emitted } = await mount(EditProjectModal, props({ project: { ...project, description: undefined } }));
    expect($('[data-test=edit-description]').value).toBe('');
    await type($('[data-test=edit-name]'), '  Sync 2 ');
    await type($('[data-test=edit-summary]'), ' Both ways ');
    await type($('[data-test=edit-description]'), 'Line one\nLine two');
    // Enter in the description is a new line, not a save.
    $('[data-test=edit-description]').dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
    await click($('[data-test=edit-icon-globe]'));
    await click($('[data-test=edit-color-sky]'));
    expect($('[data-test=edit-icon-globe]').getAttribute('aria-checked')).toBe('true');
    expect($('[data-test=edit-icon-bolt]').getAttribute('aria-checked')).toBe('false');
    expect($('[data-test=edit-color-sky]').getAttribute('aria-checked')).toBe('true');
    expect(api.updateProject).not.toHaveBeenCalled();
    await submit('form');
    expect(api.updateProject).toHaveBeenCalledWith('t1', 'p1', { name: 'Sync 2', summary: 'Both ways', description: 'Line one\nLine two', icon: 'globe', color: 'sky' }, 7);
    expect(emitted.saved).toEqual([{ id: 'p1', version: 8 }]);
  });

  it('saves from the version it was filled from, though the page has read a teammate\'s change since', async () => {
    api.updateProject.mockRejectedValue(Object.assign(new Error('conflict'), { status: 409, conflict: true }));
    const { state } = await mount(EditProjectModal, props());
    // A teammate renames it: the page reads version 8 while the form shows 7.
    state.project = { ...project, name: 'Sync (renamed)', version: 8 };
    await flush();
    expect($('[data-test=edit-name]').value).toBe('Sync');
    await click($('[data-test=edit-icon-globe]'));
    await submit('form');
    expect(api.updateProject).toHaveBeenCalledWith('t1', 'p1', expect.objectContaining({ name: 'Sync', icon: 'globe' }), 7);
    expect(text($('[data-test=edit-project-modal]'))).toContain('Changed by someone else: reload to see it');

    // Opened again, it starts from the newer one.
    state.show = false;
    await flush();
    state.show = true;
    await flush();
    expect($('[data-test=edit-name]').value).toBe('Sync (renamed)');
    await submit('form');
    expect(api.updateProject).toHaveBeenLastCalledWith('t1', 'p1', expect.objectContaining({ name: 'Sync (renamed)' }), 8);
  });

  it('says a lost race in words, and saves nothing without a name or twice at once', async () => {
    const save = pending();
    api.updateProject.mockReturnValueOnce(save.promise);
    const { emitted } = await mount(EditProjectModal, props());
    await type($('[data-test=edit-name]'), '   ');
    expect($('[data-test=edit-save]').disabled).toBe(true);
    await submit('form');
    expect(api.updateProject).not.toHaveBeenCalled();

    await type($('[data-test=edit-name]'), 'Sync');
    await submit('form');
    await submit('form');
    expect(api.updateProject).toHaveBeenCalledTimes(1);
    save.reject(conflict());
    await flush();
    expect(text($('[data-test=edit-error]'))).toBe(CHANGED_ELSEWHERE);
    expect(emitted.saved).toEqual([]);
    await click($$('[data-test=edit-project-modal] button').find((b) => text(b) === 'Cancel'));
    expect(emitted.close).toHaveLength(1);
  });

  it('opens on no project without filling anything, and focuses nothing once gone', async () => {
    await mount(EditProjectModal, props({ project: null }));
    expect($('[data-test=edit-name]').value).toBe('');
    expect($('[data-test=edit-save]').disabled).toBe(true);
    app.unmount();
    await mount(EditProjectModal, props(), { wait: false });
    app.unmount();
    app = null;
    await flush();
  });
});

// ---------------------------------------------------------------------------

describe('MilestoneModal', () => {
  const milestone = { id: 'm1', name: 'Alpha', targetDate: '2027-01-15', description: 'First cut', version: 2 };
  const props = (extra = {}) => ({ show: true, teamId: 't1', projectId: 'p1', milestone: null, ...extra });
  const button = (label) => $$('[data-test=milestone-modal] button').find((b) => text(b) === label);

  it('adds a new one, trimmed', async () => {
    api.createMilestone.mockResolvedValue({ id: 'm2', name: 'Beta' });
    const { state, emitted } = await mount(MilestoneModal, props({ show: false }));
    expect($('[data-test=milestone-modal]')).toBeNull();
    state.show = true;
    await flush();
    expect(text($('[data-test=milestone-modal] h3'))).toBe('New milestone');
    // Its icon is drawn, not left as an unknown element.
    expect($('[data-test=milestone-modal] svg[data-mark=milestone]')).not.toBeNull();
    expect($('[data-test=milestone-delete]')).toBeNull();
    expect(text($('[data-test=milestone-save]'))).toBe('Add milestone');
    expect($('[data-test=milestone-save]').disabled).toBe(true);
    expect(document.activeElement).toBe($('[data-test=milestone-name]'));
    await type($('[data-test=milestone-name]'), ' Beta ');
    $('[data-test=milestone-target]').value = '2027-03-01';
    $('[data-test=milestone-target]').dispatchEvent(new Event('input'));
    await type($('[data-test=milestone-description]'), ' Public ');
    await submit('form');
    expect(api.createMilestone).toHaveBeenCalledWith('t1', 'p1', { name: 'Beta', targetDate: '2027-03-01', description: 'Public' });
    expect(emitted.saved).toEqual([{ id: 'm2', name: 'Beta' }]);
  });

  it('changes one with the version it read', async () => {
    api.updateMilestone.mockResolvedValue({ id: 'm1', version: 3 });
    const { emitted } = await mount(MilestoneModal, props({ milestone }));
    expect(text($('[data-test=milestone-modal] h3'))).toBe('Edit milestone');
    expect($('[data-test=milestone-name]').value).toBe('Alpha');
    expect($('[data-test=milestone-target]').value).toBe('2027-01-15');
    expect($('[data-test=milestone-description]').value).toBe('First cut');
    expect(text($('[data-test=milestone-save]'))).toBe('Save');
    await type($('[data-test=milestone-name]'), 'Alpha 2');
    await submit('form');
    expect(api.updateMilestone).toHaveBeenCalledWith('t1', 'p1', 'm1', { name: 'Alpha 2', targetDate: '2027-01-15', description: 'First cut' }, 2);
    expect(emitted.saved).toEqual([{ id: 'm1', version: 3 }]);
  });

  it('fills in only what a milestone has', async () => {
    await mount(MilestoneModal, props({ milestone: { id: 'm3', name: 'Bare', version: 1 } }));
    expect($('[data-test=milestone-target]').value).toBe('');
    expect($('[data-test=milestone-description]').value).toBe('');
  });

  it('deletes one with its version, and says a lost race in words', async () => {
    api.deleteMilestone.mockRejectedValueOnce(conflict()).mockResolvedValueOnce(undefined);
    const { emitted } = await mount(MilestoneModal, props({ milestone }));
    await click($('[data-test=milestone-delete]'));
    expect(api.deleteMilestone).toHaveBeenCalledWith('t1', 'p1', 'm1', 2);
    expect(text($('[data-test=milestone-error]'))).toBe(CHANGED_ELSEWHERE);
    expect(emitted.removed).toEqual([]);
    await click($('[data-test=milestone-delete]'));
    expect(emitted.removed).toEqual(['m1']);
    expect($('[data-test=milestone-error]')).toBeNull();
  });

  it('saves nothing without a name or twice at once, and shows a refused save', async () => {
    const save = pending();
    api.createMilestone.mockReturnValueOnce(save.promise);
    const { emitted } = await mount(MilestoneModal, props());
    await submit('form');
    expect(api.createMilestone).not.toHaveBeenCalled();
    await type($('[data-test=milestone-name]'), 'Beta');
    await submit('form');
    expect($('[data-test=milestone-save]').disabled).toBe(true);
    await submit('form');
    expect(api.createMilestone).toHaveBeenCalledTimes(1);
    save.reject(failure(429, 'this project has reached its limit of milestones'));
    await flush();
    expect(text($('[data-test=milestone-error]'))).toBe('This project has reached its limit of milestones');
    await click(button('Cancel'));
    expect(emitted.close).toHaveLength(1);
  });

  it('focuses nothing once gone', async () => {
    await mount(MilestoneModal, props(), { wait: false });
    app.unmount();
    app = null;
    await flush();
  });
});

// ---------------------------------------------------------------------------

describe('NewProjectModal', () => {
  const alice = { userId: 'u1', name: 'Alice' };
  const bob = { userId: 'u2', email: 'bob@x.io' };
  const props = (extra = {}) => ({
    show: true, teamId: 't1', team: { id: 't1', name: 'Platform', version: 4, issueKey: '' },
    caps: {}, members: [alice, bob], me: 'u1', ...extra,
  });
  const keyed = { id: 't1', name: 'Platform', version: 4, issueKey: 'PLT' };
  const input = (test) => $(`[data-test=${test}]`);
  const setValue = async (test, value) => type(input(test), value);

  it('at the cap of all projects, says so with the number and offers only Close', async () => {
    const { emitted } = await mount(NewProjectModal, props({ caps: { maxProjects: 5, projectCount: 5 } }));
    expect(text($('[data-test=new-project-modal] h3'))).toBe('Project limit reached');
    expect(text($('[data-test=project-cap]'))).toBe('This team has reached its limit of 5 projects.');
    expect(text($('[data-test=new-project-modal]'))).toContain('Archived projects count too');
    expect(input('project-name')).toBeNull();
    expect(input('project-create')).toBeNull();
    await submit('form');
    expect(api.createProject).not.toHaveBeenCalled();
    await click(input('project-cap-close'));
    expect(emitted.close).toHaveLength(1);
  });

  it('at the cap of active projects, says so with that number', async () => {
    await mount(NewProjectModal, props({ caps: { maxActiveProjects: 3, activeProjectCount: 3 } }));
    expect(text($('[data-test=project-cap]'))).toBe('This team has reached its limit of 3 active projects.');
    expect(text($('[data-test=new-project-modal]'))).toContain('Complete or archive one first');
  });

  it('at a cap of one, says it in the singular', async () => {
    await mount(NewProjectModal, props({ caps: { maxProjects: 1, projectCount: 1 } }));
    expect(text($('[data-test=project-cap]'))).toBe('This team has reached its limit of 1 project.');
  });

  it('at a cap of one active project, says it in the singular', async () => {
    await mount(NewProjectModal, props({ caps: { maxActiveProjects: 1, activeProjectCount: 1 } }));
    expect(text($('[data-test=project-cap]'))).toBe('This team has reached its limit of 1 active project.');
  });

  it('a team with no key sets one with its first project, from a suggestion, sending the team\'s version', async () => {
    api.createProject.mockResolvedValue({ project: { id: 'p1' } });
    const { state, emitted } = await mount(NewProjectModal, props({ show: false }));
    expect($('[data-test=new-project-modal]')).toBeNull();
    state.show = true;
    await flush();
    expect(text($('[data-test=new-project-modal] h3'))).toBe('New project');
    expect(input('team-key-setup')).not.toBeNull();
    expect(input('team-key-input').value).toBe('PLT');
    expect(text(input('team-key-help'))).toContain('like PLT-1 ; it can never be changed');
    expect(document.activeElement).toBe(input('project-name'));
    expect(text($('[data-test=project-lead] [data-test=property-value]'))).toBe('Alice');
    expect(text($('[data-test=project-status] [data-test=property-value]'))).toBe('Backlog');
    expect(text($('[data-test=project-priority] [data-test=property-value]'))).toBe('No priority');
    expect(input('project-create').disabled).toBe(true);

    await setValue('project-name', '  Desktop sync ');
    await setValue('project-summary', ' Files both ways ');
    expect(input('project-create').disabled).toBe(false);
    await submit('form');
    expect(api.createProject).toHaveBeenCalledWith('t1', {
      name: 'Desktop sync', summary: 'Files both ways', status: 'backlog', priority: 'none',
      leadUserId: 'u1', startDate: '', targetDate: '', issueKey: 'PLT', teamVersion: 4,
    });
    expect(emitted.created).toEqual([{ project: { id: 'p1' } }]);
  });

  it('keeps only capital letters in the key, and wants three', async () => {
    await mount(NewProjectModal, props());
    await setValue('project-name', 'Sync');
    await setValue('team-key-input', 'a1c');
    expect(input('team-key-input').value).toBe('AC');
    expect(input('team-key-input').getAttribute('aria-invalid')).toBe('true');
    expect(text(input('team-key-setup'))).toContain('Three letters, A to Z.');
    expect(text(input('team-key-help'))).toContain('like AC-1');
    expect(input('project-create').disabled).toBe(true);
    await submit('form');
    expect(api.createProject).not.toHaveBeenCalled();

    await setValue('team-key-input', '');
    expect(input('team-key-input').getAttribute('aria-invalid')).toBe('false');
    expect(text(input('team-key-help'))).toContain('like ABC-1');
    expect(input('project-create').disabled).toBe(true);

    await setValue('team-key-input', 'syncs');
    expect(input('team-key-input').value).toBe('SYN');
    expect(input('project-create').disabled).toBe(false);
  });

  it('a team with a key sends none, and its picks of status, priority, lead and dates', async () => {
    api.createProject.mockResolvedValue({ project: { id: 'p2' } });
    await mount(NewProjectModal, props({ team: keyed, me: 'u9' }));
    expect(input('team-key-setup')).toBeNull();
    expect(text($('[data-test=project-lead] [data-test=property-value]'))).toBe('No lead');
    await setValue('project-name', 'Sync');
    await pickOption('project-status', 'Ongoing');
    await pickOption('project-priority', 'High');
    await pickOption('project-lead', 'bob@x.io');
    expect(text($('[data-test=project-lead] [data-test=property-value]'))).toBe('bob@x.io');
    expect($('[data-test=project-lead] [data-test=owner-avatar]')).not.toBeNull();
    expect(input('project-target').getAttribute('min')).toBeNull();
    await setValue('project-start', '2027-02-01');
    expect(input('project-target').getAttribute('min')).toBe('2027-02-01');
    await setValue('project-target', '2027-01-01');
    expect(text($('[data-test=new-project-modal]'))).toContain('After the start date.');
    expect(input('project-create').disabled).toBe(true);
    await setValue('project-target', '2027-03-01');
    expect(input('project-create').disabled).toBe(false);
    await submit('form');
    expect(api.createProject).toHaveBeenCalledWith('t1', {
      name: 'Sync', summary: '', status: 'ongoing', priority: 'high',
      leadUserId: 'u2', startDate: '2027-02-01', targetDate: '2027-03-01',
    });
    // Archived is not offered for a new project.
    $('[data-test=project-status]').click();
    await nextTick();
    expect($$('[data-test=property-option]').map(text)).not.toContain('Archived');
  });

  it('a key lost to a teammate reads the team again and keeps the form', async () => {
    api.createProject.mockRejectedValueOnce(conflict());
    const { emitted } = await mount(NewProjectModal, props());
    await setValue('project-name', 'Sync');
    await submit('form');
    expect(emitted.teamChanged).toHaveLength(1);
    expect(text(input('project-create-error'))).toBe('Someone changed the team meanwhile: check its issue key, then create the project again.');
    expect(input('project-name').value).toBe('Sync');
    expect(emitted.created).toEqual([]);
  });

  it('a refused key is shown at the key, and typing clears it', async () => {
    api.createProject.mockRejectedValueOnce(failure(400, 'issue key PLT is taken'));
    await mount(NewProjectModal, props());
    await setValue('project-name', 'Sync');
    await submit('form');
    expect(text(input('team-key-setup'))).toContain('Issue key PLT is taken');
    expect(input('team-key-input').getAttribute('aria-invalid')).toBe('true');
    expect(input('project-create-error')).toBeNull();
    expect(input('project-create').disabled).toBe(true);
    await setValue('team-key-input', 'PLX');
    expect(text(input('team-key-setup'))).not.toContain('is taken');
    expect(input('project-create').disabled).toBe(false);
  });

  it('any other refusal is shown under the form', async () => {
    api.createProject.mockRejectedValueOnce(failure(429, 'this team has reached its limit of projects'));
    const { emitted } = await mount(NewProjectModal, props());
    await setValue('project-name', 'Sync');
    await submit('form');
    expect(text(input('project-create-error'))).toBe('This team has reached its limit of projects');
    expect(emitted.teamChanged).toEqual([]);
  });

  it('with the team keyed, a 409 or an issue-key message is the project\'s own refusal', async () => {
    api.createProject.mockRejectedValueOnce(conflict()).mockRejectedValueOnce(failure(400, 'issue key missing'));
    const { emitted } = await mount(NewProjectModal, props({ team: keyed }));
    await setValue('project-name', 'Sync');
    await submit('form');
    expect(text(input('project-create-error'))).toBe(CHANGED_ELSEWHERE);
    expect(emitted.teamChanged).toEqual([]);
    await submit('form');
    expect(text(input('project-create-error'))).toBe('Issue key missing');
  });

  it('creates once at a time', async () => {
    const create = pending();
    api.createProject.mockReturnValueOnce(create.promise);
    await mount(NewProjectModal, props({ team: keyed }));
    await setValue('project-name', 'Sync');
    await submit('form');
    expect(input('project-create').disabled).toBe(true);
    await submit('form');
    expect(api.createProject).toHaveBeenCalledTimes(1);
    create.resolve({});
    await flush();
    expect(input('project-create').disabled).toBe(false);
  });

  it('with no team read yet, suggests XXX and sends no version', async () => {
    api.createProject.mockResolvedValue({});
    const { emitted } = await mount(NewProjectModal, props({ team: null, members: [], me: '' }));
    expect(input('team-key-input').value).toBe('XXX');
    await setValue('project-name', 'Sync');
    await submit('form');
    expect(api.createProject).toHaveBeenCalledWith('t1', expect.objectContaining({ issueKey: 'XXX', teamVersion: undefined, leadUserId: '' }));
    await click($$('[data-test=new-project-modal] button').find((b) => text(b) === 'Cancel'));
    expect(emitted.close).toHaveLength(1);
  });

  it('starts over each time it opens', async () => {
    const { state } = await mount(NewProjectModal, props());
    await setValue('project-name', 'Sync');
    state.show = false;
    await flush();
    state.caps = { maxProjects: 1, projectCount: 1 };
    state.show = true;
    await flush();
    expect(input('project-cap')).not.toBeNull();
    state.show = false;
    await flush();
    state.caps = {};
    state.show = true;
    await flush();
    expect(input('project-name').value).toBe('');
  });

  it('focuses nothing once gone', async () => {
    await mount(NewProjectModal, props(), { wait: false });
    app.unmount();
    app = null;
    await flush();
  });
});

// ---------------------------------------------------------------------------

describe('TeamIssueKey', () => {
  const team = { id: 't1', name: 'Agent Core', version: 3, issueKey: '' };

  it('shows nothing without a team, or for one with projects off', async () => {
    await mount(TeamIssueKey, { team: null });
    expect(el.textContent.trim()).toBe('');
    app.unmount();
    await mount(TeamIssueKey, { team: { ...team, projectsEnabled: false } });
    expect($('[data-test=team-issue-key-form]')).toBeNull();
  });

  it('shows a set key, locked', async () => {
    await mount(TeamIssueKey, { team: { ...team, issueKey: 'PLT' } });
    expect(text($('[data-test=team-issue-key-value]'))).toBe('PLT');
    expect(text($('[data-test=team-issue-key]'))).toBe('Issue key PLT · set once, can\'t be changed');
    expect($('[data-test=team-issue-key-form]')).toBeNull();
  });

  it('suggests a key from the name, again when the name changes, and keeps only capital letters typed', async () => {
    const { state } = await mount(TeamIssueKey, { team });
    const input = $('[data-test=team-issue-key-input]');
    expect(input.value).toBe('ACR');
    expect(text($('[data-test=team-issue-key-form]'))).toContain('as in ACR-1');
    state.team = { ...team, name: 'Platform' };
    await flush();
    expect(input.value).toBe('PLT');

    await type(input, 'd1s-k');
    expect(input.value).toBe('DSK');
    expect($('[data-test=team-issue-key-set]').disabled).toBe(false);
    await type(input, 'd');
    expect(input.value).toBe('D');
    expect($('[data-test=team-issue-key-set]').disabled).toBe(true);
    await submit('[data-test=team-issue-key-form]');
    expect(api.setTeamIssueKey).not.toHaveBeenCalled();
    await type(input, '');
    expect(text($('[data-test=team-issue-key-form]'))).toContain('as in ABC-1');
  });

  it('sets the key with the team\'s version, once, and shows the team as it comes back', async () => {
    const res = pending();
    api.setTeamIssueKey.mockReturnValueOnce(res.promise);
    await mount(TeamIssueKey, { team });
    await submit('[data-test=team-issue-key-form]');
    expect($('[data-test=team-issue-key-set]').disabled).toBe(true);
    await submit('[data-test=team-issue-key-form]');
    expect(api.setTeamIssueKey).toHaveBeenCalledTimes(1);
    expect(api.setTeamIssueKey).toHaveBeenCalledWith('t1', 'ACR', 3);
    res.resolve({ ...team, issueKey: 'ACR', version: 4 });
    await flush();
    expect(useTeamStore(pinia).getTeam('t1')).toMatchObject({ issueKey: 'ACR', version: 4 });
    expect($('[data-test=team-issue-key-error]')).toBeNull();
    expect($('[data-test=team-issue-key-set]').disabled).toBe(false);
  });

  it('a lost race reads the team again and says to set it again', async () => {
    api.setTeamIssueKey.mockRejectedValueOnce(conflict());
    api.getTeam.mockResolvedValueOnce({ ...team, version: 5 });
    await mount(TeamIssueKey, { team });
    await submit('[data-test=team-issue-key-form]');
    expect(api.getTeam).toHaveBeenCalledWith('t1');
    expect(useTeamStore(pinia).getTeam('t1')).toMatchObject({ version: 5 });
    expect(text($('[data-test=team-issue-key-error]'))).toBe('Someone changed the team meanwhile: set it again.');
    expect($('[data-test=team-issue-key-error]').getAttribute('role')).toBe('alert');
    // Typing clears it.
    await type($('[data-test=team-issue-key-input]'), 'ACX');
    expect($('[data-test=team-issue-key-error]')).toBeNull();
  });

  it('a key taken (409, no version conflict) reads the team again, even when that fails, and shows the server\'s words', async () => {
    api.setTeamIssueKey.mockRejectedValueOnce(failure(409, 'issue key ACR is taken'));
    api.getTeam.mockRejectedValueOnce(failure(500));
    await mount(TeamIssueKey, { team });
    await submit('[data-test=team-issue-key-form]');
    expect(api.getTeam).toHaveBeenCalledWith('t1');
    expect(text($('[data-test=team-issue-key-error]'))).toBe('Issue key ACR is taken');
  });

  it('any other refusal is shown without reading the team', async () => {
    api.setTeamIssueKey.mockRejectedValueOnce(failure(403, 'only the team\'s owner can set it'));
    await mount(TeamIssueKey, { team });
    await submit('[data-test=team-issue-key-form]');
    expect(api.getTeam).not.toHaveBeenCalled();
    expect(text($('[data-test=team-issue-key-error]'))).toBe('Only the team\'s owner can set it');
  });
});

// ---------------------------------------------------------------------------

describe('every dialog closes from its frame', () => {
  const dialogs = [
    ['AddLinkModal', AddLinkModal, { teamId: 't1', projectId: 'p1' }],
    ['AddWorkspaceModal', AddWorkspaceModal, { teamId: 't1', projectId: 'p1' }],
    ['EditProjectModal', EditProjectModal, { teamId: 't1', project: { id: 'p1', name: 'Sync', summary: '', icon: 'cube', color: 'gray', version: 1 } }],
    ['MilestoneModal', MilestoneModal, { teamId: 't1', projectId: 'p1' }],
    ['NewProjectModal', NewProjectModal, { teamId: 't1' }],
  ];

  it.each(dialogs)('%s: the ✕ and Escape both close it', async (_name, component, props) => {
    api.listPanoDocs.mockResolvedValue({ docs: [] });
    api.listTeamPanoDocs.mockResolvedValue({ docs: [] });
    api.fetchTeamWorkspaces.mockResolvedValue({ workspaces: [] });
    const { emitted } = await mount(component, { show: true, ...props });
    await click($('[data-test=modal-close]'));
    expect(emitted.close).toHaveLength(1);
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    await flush();
    expect(emitted.close).toHaveLength(2);
  });
});

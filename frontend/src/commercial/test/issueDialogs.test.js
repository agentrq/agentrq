// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// The issue dialogs: a new issue, an issue's words, and Work on it in my
// workspace. Mounted for real, against a mocked API.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createApp, h, nextTick, reactive } from 'vue';
import { createPinia, setActivePinia } from 'pinia';
import { createRouter, createMemoryHistory } from 'vue-router';

// The calls stubbed in the module that defines each, core or projects, so a
// core store's call is caught too; ../api re-exports both.
const { stubs, only } = vi.hoisted(() => ({
  stubs: {
    searchProjects: vi.fn(),
    getProject: vi.fn(),
    searchIssues: vi.fn(),
    createIssue: vi.fn(),
    updateIssue: vi.fn(),
    workOnIssue: vi.fn(),
    serverOrigin: vi.fn(),
    fetchTeamWorkspaces: vi.fn(),
    fetchWorkspaces: vi.fn(),
  },
  only: (original, stubs) => ({ ...original, ...Object.fromEntries(Object.entries(stubs).filter(([name]) => name in original)) }),
}));
vi.mock('../../api', async (importOriginal) => only(await importOriginal(), stubs));
vi.mock('../projectApi', async (importOriginal) => only(await importOriginal(), stubs));

// The agent picker reads the agents attached to a workspace; here it is a
// button that picks what the test gives it, and shows the workspace it got.
const chip = vi.hoisted(() => ({ pick: null }));
vi.mock('../../components/AgentPickerChip.vue', async () => {
  const { defineComponent, h: el } = await import('vue');
  return {
    default: defineComponent({
      props: { workspace: { type: Object, default: null }, variant: { type: String, default: '' }, choice: { type: Object, default: null } },
      emits: ['update:choice'],
      setup(props, { emit }) {
        return () => el('button', {
          type: 'button', 'data-test': 'agent-chip', 'data-workspace': props.workspace?.name || '', 'data-variant': props.variant,
          onClick: () => emit('update:choice', chip.pick),
        }, props.choice?.agent || 'Pick');
      },
    }),
  };
});

import * as api from '../api';
import { useTeamStore } from '../../stores/teamStore';
import { useWorkspaceStore } from '../../stores/workspaceStore';
import { CHANGED_ELSEWHERE } from '../composables/useProjects';
import NewIssueModal from '../components/projects/NewIssueModal.vue';
import EditIssueModal from '../components/projects/EditIssueModal.vue';
import WorkOnIssueModal from '../components/projects/WorkOnIssueModal.vue';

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

const EVENTS = ['close', 'created', 'saved', 'started'];

/**
 * Mounts `component` with reactive props; `emitted.<name>` lists each emit's
 * payload. `before(pinia)` runs once the stores exist, before the mount.
 */
async function mount(component, props = {}, { wait = true, before } = {}) {
  el = document.createElement('div');
  document.body.appendChild(el);
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:rest(.*)*', component: { render: () => null } }] });
  await router.push('/');
  await router.isReady();
  pinia = createPinia();
  setActivePinia(pinia);
  before?.(pinia);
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
// The words as one sentence, its inline parts run together.
const plain = (node) => node?.textContent.replace(/\s+/g, ' ').trim();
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
// Opens a PropertyMenu and presses on the option labelled `label`, without waiting.
const pressOption = async (test, label) => {
  $(`[data-test=${test}]`).click();
  await nextTick();
  const opt = $$('[data-test=property-option]').find((o) => [...o.querySelectorAll('span')].some((s) => s.textContent.trim() === label));
  opt.dispatchEvent(new MouseEvent('mousedown', { cancelable: true }));
};
const pickOption = async (test, label) => {
  await pressOption(test, label);
  await flush();
};
const optionsOf = async (test) => {
  $(`[data-test=${test}]`).click();
  await nextTick();
  const labels = $$('[data-test=property-option]').map(text);
  $(`[data-test=${test}]`).click();
  await nextTick();
  return labels;
};

// ---------------------------------------------------------------------------

describe('NewIssueModal', () => {
  const projects = [
    { id: 'p1', name: 'Ops', status: 'ongoing', icon: 'cube', color: 'blue' },
    { id: 'p2', name: 'Docs', status: 'backlog', icon: 'book', color: 'red' },
    { id: 'p3', name: 'Old', status: 'archived' },
  ];
  const members = [{ userId: 'u1', name: 'Ada' }, { userId: 'u2', email: 'bea@x.test' }];
  const props = (extra = {}) => ({ show: true, teamId: 't1', projectId: 'p1', members, ...extra });

  beforeEach(() => {
    api.searchProjects.mockResolvedValue({ projects });
    api.getProject.mockImplementation(async (teamId, id) => ({
      id, milestones: id === 'p1' ? [{ id: 'm1', name: 'Beta' }] : [{ id: 'm2', name: 'Launch' }],
    }));
    api.searchIssues.mockImplementation(async (teamId, q) => ({
      issues: q.project === 'p1' ? [{ id: 'i1', identifier: 'PLT-1', title: 'Login', status: 'ongoing' }] : [{ id: 'i9', identifier: 'PLT-9', title: 'Guide', status: 'backlog' }],
    }));
    api.createIssue.mockResolvedValue({ issue: { id: 'i5', identifier: 'PLT-5' } });
  });

  it('reads nothing while closed, then opens on its project with the focus on the title', async () => {
    const { state } = await mount(NewIssueModal, props({ show: false }));
    expect($('[data-test=new-issue-modal]')).toBeNull();
    expect(api.searchProjects).not.toHaveBeenCalled();

    state.show = true;
    await flush();
    expect(text($('[data-test=new-issue-modal] h3'))).toBe('New issue');
    expect(document.activeElement).toBe($('[data-test=issue-title-input]'));
    expect(api.getProject).toHaveBeenCalledWith('t1', 'p1');
    expect(api.searchIssues).toHaveBeenCalledWith('t1', { project: 'p1', parent: 'none', limit: 50, cursor: '' });
    expect(text($('[data-test=issue-project] [data-test=property-value]'))).toBe('Ops');
    expect(text($('[data-test=issue-milestone] [data-test=property-value]'))).toBe('No milestone');
    expect(text($('[data-test=issue-priority] [data-test=property-value]'))).toBe('No priority');
    expect(text($('[data-test=issue-assignee] [data-test=property-value]'))).toBe('Unassigned');
  });

  it('offers the team\'s projects but the archived, its project\'s milestones and top-level issues, and the members', async () => {
    await mount(NewIssueModal, props());
    expect(await optionsOf('issue-project')).toEqual(['Ops', 'Docs']);
    expect(await optionsOf('issue-milestone')).toEqual(['No milestone', 'Beta']);
    expect(await optionsOf('issue-parent')).toEqual(['No parent', 'Ongoing PLT-1 Login']);
    expect(await optionsOf('issue-assignee')).toEqual(['Unassigned', 'A Ada', 'B bea@x.test']);
  });

  it('creates nothing until it has a title, then sends every choice and hands on the new issue', async () => {
    const { emitted } = await mount(NewIssueModal, props());
    expect($('[data-test=issue-create]').disabled).toBe(true);
    await type($('[data-test=issue-title-input]'), '   ');
    expect($('[data-test=issue-create]').disabled).toBe(true);
    await submit('form');
    expect(api.createIssue).not.toHaveBeenCalled();

    await type($('[data-test=issue-title-input]'), '  Fix the login  ');
    await type($('[data-test=issue-description-input]'), 'It **fails**.');
    await pickOption('issue-milestone', 'Beta');
    await pickOption('issue-parent', 'PLT-1 Login');
    await pickOption('issue-priority', 'High');
    await pickOption('issue-assignee', 'Ada');
    expect($('[data-test=issue-create]').disabled).toBe(false);
    await submit('form');

    expect(api.createIssue).toHaveBeenCalledWith('t1', {
      projectId: 'p1', title: 'Fix the login', description: 'It **fails**.', priority: 'high',
      milestoneId: 'm1', parentId: 'i1', assigneeUserId: 'u1',
    });
    expect(emitted.created).toEqual([{ issue: { id: 'i5', identifier: 'PLT-5' } }]);
  });

  it('starts under the parent it was asked from', async () => {
    await mount(NewIssueModal, props({ parentId: 'i1' }));
    await type($('[data-test=issue-title-input]'), 'Sub');
    await submit('form');
    expect(api.createIssue).toHaveBeenCalledWith('t1', expect.objectContaining({ parentId: 'i1', milestoneId: '' }));
  });

  it('creates with Ctrl+Enter or Cmd+Enter in the description', async () => {
    await mount(NewIssueModal, props());
    await type($('[data-test=issue-title-input]'), 'Keys');
    const area = $('[data-test=issue-description-input]');
    area.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', ctrlKey: true, cancelable: true }));
    await flush();
    area.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', metaKey: true, cancelable: true }));
    await flush();
    expect(api.createIssue).toHaveBeenCalledTimes(2);
  });

  it('needs a project when opened from none, and reads a picked project\'s parts', async () => {
    await mount(NewIssueModal, props({ projectId: '' }));
    expect(api.getProject).not.toHaveBeenCalled();
    expect(text($('[data-test=issue-project] [data-test=property-value]'))).toBe('Choose a project');
    await type($('[data-test=issue-title-input]'), 'Anything');
    expect($('[data-test=issue-create]').disabled).toBe(true);

    await pickOption('issue-project', 'Docs');
    expect(api.getProject).toHaveBeenCalledWith('t1', 'p2');
    expect(await optionsOf('issue-milestone')).toEqual(['No milestone', 'Launch']);
    expect($('[data-test=issue-create]').disabled).toBe(false);
  });

  it('clears the milestone and the parent picked from the last project when another is chosen', async () => {
    await mount(NewIssueModal, props({ parentId: 'i1' }));
    await pickOption('issue-milestone', 'Beta');
    await pickOption('issue-project', 'Docs');
    expect(text($('[data-test=issue-milestone] [data-test=property-value]'))).toBe('No milestone');
    expect(text($('[data-test=issue-parent] [data-test=property-value]'))).toBe('No parent');
    expect(await optionsOf('issue-parent')).toEqual(['No parent', 'Backlog PLT-9 Guide']);
    // Back to the project it opened on: its parts are read again.
    await pickOption('issue-project', 'Ops');
    expect(await optionsOf('issue-milestone')).toEqual(['No milestone', 'Beta']);
  });

  it('keeps only the parts of the project picked last', async () => {
    await mount(NewIssueModal, props());
    const docs = pending();
    api.getProject.mockReturnValueOnce(docs.promise);
    await pickOption('issue-project', 'Docs');
    await pickOption('issue-project', 'Ops');
    docs.resolve({ id: 'p2', milestones: [{ id: 'm2', name: 'Launch' }] });
    await flush();
    expect(await optionsOf('issue-milestone')).toEqual(['No milestone', 'Beta']);
  });

  it('says why a project\'s parts could not be read, but not for a project no longer picked', async () => {
    await mount(NewIssueModal, props());
    const docs = pending();
    api.getProject.mockReturnValueOnce(docs.promise);
    await pickOption('issue-project', 'Docs');
    await pickOption('issue-project', 'Ops');
    docs.reject(failure(500, 'gone'));
    await flush();
    expect($('[data-test=issue-create-error]')).toBeNull();

    api.getProject.mockRejectedValueOnce(failure(404, 'project not found'));
    await pickOption('issue-project', 'Docs');
    expect(text($('[data-test=issue-create-error]'))).toBe('Project not found');
  });

  it('takes a project without milestones', async () => {
    api.getProject.mockResolvedValue({ id: 'p1' });
    await mount(NewIssueModal, props());
    expect(await optionsOf('issue-milestone')).toEqual(['No milestone']);
  });

  it('says why the projects could not be read', async () => {
    api.searchProjects.mockRejectedValue(failure(500, 'server down'));
    await mount(NewIssueModal, props());
    expect(text($('[data-test=issue-create-error]'))).toBe('Server down');
  });

  it('says a refusal in the server\'s words, keeps what was typed, and sends once while it waits', async () => {
    const answer = pending();
    api.createIssue.mockReturnValueOnce(answer.promise);
    const { emitted } = await mount(NewIssueModal, props());
    await type($('[data-test=issue-title-input]'), 'One more');
    await submit('form');
    expect($('[data-test=issue-create]').disabled).toBe(true);
    await submit('form');
    expect(api.createIssue).toHaveBeenCalledTimes(1);
    answer.reject(failure(429, 'you can create 100 issues a day'));
    await flush();
    expect(text($('[data-test=issue-create-error]'))).toBe('You can create 100 issues a day');
    expect($('[data-test=issue-title-input]').value).toBe('One more');
    expect($('[data-test=issue-create]').disabled).toBe(false);
    expect(emitted.created).toEqual([]);
  });

  it('starts afresh each time it opens', async () => {
    const { state } = await mount(NewIssueModal, props());
    await type($('[data-test=issue-title-input]'), 'Left over');
    await pickOption('issue-priority', 'Low');
    state.show = false;
    await flush();
    state.show = true;
    await flush();
    expect($('[data-test=issue-title-input]').value).toBe('');
    expect(text($('[data-test=issue-priority] [data-test=property-value]'))).toBe('No priority');
  });

  it('reads nothing for a project picked as the dialog closes', async () => {
    const { state } = await mount(NewIssueModal, props());
    api.getProject.mockClear();
    $('[data-test=issue-project]').click();
    await nextTick();
    // Closed first, then the press lands on the menu still drawn.
    state.show = false;
    $$('[data-test=property-option]').find((o) => text(o).includes('Docs')).dispatchEvent(new MouseEvent('mousedown', { cancelable: true }));
    await flush();
    expect(api.getProject).not.toHaveBeenCalled();
  });

  it('closes on Cancel and on its close button', async () => {
    const { emitted } = await mount(NewIssueModal, props());
    await click([...$$('[data-test=new-issue-modal] button')].find((b) => text(b) === 'Cancel'));
    await click($('[data-test=modal-close]'));
    expect(emitted.close).toHaveLength(2);
  });

  it('focuses nothing when it is gone before it drew', async () => {
    await mount(NewIssueModal, props(), { wait: false });
    app.unmount();
    app = null;
    await flush();
    expect(api.searchProjects).toHaveBeenCalledTimes(1);
  });
});

// ---------------------------------------------------------------------------

describe('EditIssueModal', () => {
  const issue = { id: 'i1', title: 'Login', description: 'It fails.', status: 'ongoing', version: 4 };
  const props = (extra = {}) => ({ show: true, teamId: 't1', issue, ...extra });

  beforeEach(() => {
    api.updateIssue.mockResolvedValue({ ...issue, title: 'Login page', version: 5 });
  });

  it('opens filled from the issue, with the focus on the title, under its status', async () => {
    const { state } = await mount(EditIssueModal, props({ show: false }));
    expect($('[data-test=edit-issue-modal]')).toBeNull();
    state.show = true;
    await flush();
    expect(text($('[data-test=edit-issue-modal] h3'))).toBe('Edit issue');
    expect($('[data-test=edit-issue-title]').value).toBe('Login');
    expect($('[data-test=edit-issue-description]').value).toBe('It fails.');
    expect(document.activeElement).toBe($('[data-test=edit-issue-title]'));
    expect($('[data-test=modal-icon] [data-test=status-icon]').getAttribute('data-status')).toBe('ongoing');
  });

  it('saves the trimmed title and the description, at the version it was filled from', async () => {
    const { state, emitted } = await mount(EditIssueModal, props());
    // A teammate's change read meanwhile: the save still names the version the words came from.
    state.issue = { ...issue, version: 9 };
    await flush();
    await type($('[data-test=edit-issue-title]'), '  Login page ');
    await type($('[data-test=edit-issue-description]'), 'Now **fixed**.');
    await submit('form');
    expect(api.updateIssue).toHaveBeenCalledWith('t1', 'i1', { title: 'Login page', description: 'Now **fixed**.' }, 4);
    expect(emitted.saved).toEqual([{ ...issue, title: 'Login page', version: 5 }]);
  });

  it('keeps Enter in the description for a new line', async () => {
    await mount(EditIssueModal, props());
    $('[data-test=edit-issue-description]').dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
    await flush();
    expect(api.updateIssue).not.toHaveBeenCalled();
  });

  it('saves nothing without a title', async () => {
    await mount(EditIssueModal, props());
    await type($('[data-test=edit-issue-title]'), '  ');
    expect($('[data-test=edit-issue-save]').disabled).toBe(true);
    await submit('form');
    expect(api.updateIssue).not.toHaveBeenCalled();
  });

  it('starts an issue without a description from an empty one', async () => {
    await mount(EditIssueModal, props({ issue: { ...issue, description: undefined } }));
    expect($('[data-test=edit-issue-description]').value).toBe('');
  });

  it('fills nothing with no issue yet, under the backlog icon', async () => {
    await mount(EditIssueModal, props({ issue: null }));
    expect($('[data-test=edit-issue-title]').value).toBe('');
    expect($('[data-test=modal-icon] [data-test=status-icon]').getAttribute('data-status')).toBe('backlog');
  });

  it('says a lost version rather than overwriting it, and sends once while it waits', async () => {
    const answer = pending();
    api.updateIssue.mockReturnValueOnce(answer.promise);
    const { emitted } = await mount(EditIssueModal, props());
    await submit('form');
    expect($('[data-test=edit-issue-save]').disabled).toBe(true);
    await submit('form');
    expect(api.updateIssue).toHaveBeenCalledTimes(1);
    answer.reject(conflict());
    await flush();
    expect(text($('[data-test=edit-issue-error]'))).toBe(CHANGED_ELSEWHERE);
    expect(emitted.saved).toEqual([]);
    expect($('[data-test=edit-issue-save]').disabled).toBe(false);
  });

  it('clears the last error when it opens again, and closes on Cancel', async () => {
    api.updateIssue.mockRejectedValueOnce(failure(500, 'down'));
    const { state, emitted } = await mount(EditIssueModal, props());
    await submit('form');
    expect(text($('[data-test=edit-issue-error]'))).toBe('Down');
    state.show = false;
    await flush();
    state.show = true;
    await flush();
    expect($('[data-test=edit-issue-error]')).toBeNull();
    await click([...$$('[data-test=edit-issue-modal] button')].find((b) => text(b) === 'Cancel'));
    await click($('[data-test=modal-close]'));
    expect(emitted.close).toHaveLength(2);
  });

  it('focuses nothing when it is gone before it drew', async () => {
    await mount(EditIssueModal, props(), { wait: false });
    app.unmount();
    app = null;
    await flush();
    expect(api.updateIssue).not.toHaveBeenCalled();
  });
});

// ---------------------------------------------------------------------------

describe('WorkOnIssueModal', () => {
  const me = '7';
  const mine = { userId: 7, name: 'Me' };
  const issue = { id: 'i1', identifier: 'PLT-6', title: 'Login', description: 'It fails.', assignee: null };
  const teamWorkspaces = [
    { id: 1, name: 'agentrq-code', owner: mine, tasks: true },
    { id: 2, name: 'docs', owner: mine, tasks: true },
    { id: 3, name: 'hers', owner: { userId: 8 }, tasks: true },
  ];
  const projectWorkspaces = [{ workspaceId: 1, name: 'agentrq-code', owner: mine }];
  const props = (extra = {}) => ({ show: true, teamId: 't1', issue, projectName: 'Ops', projectWorkspaces, me, ...extra });
  const body = (origin) => `PLT-6: Login\n\n${origin}/teams/t1/issues/PLT-6\n\nIt fails.\n`;

  beforeEach(() => {
    chip.pick = null;
    api.serverOrigin.mockResolvedValue('https://rq.test');
    api.fetchTeamWorkspaces.mockResolvedValue({ workspaces: teamWorkspaces });
    api.fetchWorkspaces.mockResolvedValue({ workspaces: [{ id: '1', name: 'agentrq-code' }, { id: '2', name: 'docs' }] });
    api.workOnIssue.mockResolvedValue({ task: { id: 'tk1' } });
  });

  it('cuts the title at the 255 characters a task takes when the identifier makes it longer', async () => {
    const long = `${'é'.repeat(250)}🙂xyz`;
    await mount(WorkOnIssueModal, props({ issue: { ...issue, title: long } }));
    const value = $('[data-test=work-title]').value;
    expect([...value]).toHaveLength(255);
    expect(value).toBe(`PLT-6 ${'é'.repeat(249)}`);
  });

  it('waits for your workspaces, then fills the title and the instructions from the issue', async () => {
    const origin = pending();
    api.serverOrigin.mockReturnValueOnce(origin.promise);
    const { state } = await mount(WorkOnIssueModal, props({ show: false }));
    expect($('[data-test=work-modal]')).toBeNull();
    state.show = true;
    await flush();
    expect(text($('[data-test=work-modal]'))).toContain('Loading…');
    expect(text($('[data-test=work-modal]'))).toContain('linked to PLT-6');
    origin.resolve('https://rq.test');
    await flush();

    expect(api.fetchTeamWorkspaces).toHaveBeenCalledWith('t1');
    expect(api.fetchWorkspaces).toHaveBeenCalledTimes(1);
    expect($('[data-test=work-title]').value).toBe('PLT-6 Login');
    expect($('[data-test=work-body]').value).toBe(body('https://rq.test'));
    // Your workspace on the project first, and chosen.
    expect($('[data-test=work-workspace]').value).toBe('agentrq-code');
    expect($('[data-test=work-adds]')).toBeNull();
    expect($('[data-test=agent-chip]').getAttribute('data-workspace')).toBe('agentrq-code');
    expect($('[data-test=agent-chip]').getAttribute('data-variant')).toBe('form');
  });

  it('lists your workspaces on the project, then those it would add, and says what picking one of those does', async () => {
    await mount(WorkOnIssueModal, props());
    $('[data-test=work-workspace]').click();
    await flush();
    const options = $$('[data-test=work-workspace-option]');
    expect(options.map(text)).toEqual(['agentrq-code on this project', 'docs adds it to the project']);
    options[1].dispatchEvent(new MouseEvent('mousedown', { cancelable: true }));
    await flush();
    expect(plain($('[data-test=work-adds]'))).toBe('docs isn\'t working on Ops yet. Working on it here adds it, so its agent can reach this project\'s issues.');
    expect($('[data-test=agent-chip]').getAttribute('data-workspace')).toBe('docs');
  });

  it('names a single workspace on the project rather than asking', async () => {
    api.fetchTeamWorkspaces.mockResolvedValue({ workspaces: [teamWorkspaces[0]] });
    await mount(WorkOnIssueModal, props());
    expect($('[data-test=work-workspace]')).toBeNull();
    expect(plain($('[data-test=work-single]'))).toBe('In agentrq-code, your workspace on Ops.');
  });

  it('says a single workspace off the project is added to it', async () => {
    api.fetchTeamWorkspaces.mockResolvedValue({ workspaces: [teamWorkspaces[1]] });
    await mount(WorkOnIssueModal, props({ projectWorkspaces: [] }));
    expect(plain($('[data-test=work-single]'))).toBe('In docs, which this adds to Ops.');
  });

  it('points to sharing a workspace when none of yours can work on it, and closes as you follow it', async () => {
    api.fetchTeamWorkspaces.mockRejectedValue(failure(500));
    const { emitted, router } = await mount(WorkOnIssueModal, props({ projectWorkspaces: [] }));
    expect(text($('[data-test=work-none]'))).toMatch(/^None of your workspaces can work on it yet/);
    expect($('[data-test=work-submit]')).toBeNull();
    await click($('[data-test=work-share-link]'));
    expect(emitted.close).toHaveLength(1);
    expect(router.currentRoute.value.fullPath).toBe('/teams/t1/settings?tab=workspaces');
  });

  it('builds the issue\'s link on this page\'s address when the server\'s cannot be read', async () => {
    api.serverOrigin.mockRejectedValue(new Error('no bridge'));
    await mount(WorkOnIssueModal, props());
    expect($('[data-test=work-body]').value).toBe(body(window.location.origin));
  });

  it('reads your workspaces only when they are not read yet', async () => {
    await mount(WorkOnIssueModal, props(), {
      before: () => { useWorkspaceStore().workspaces = [{ id: '1', name: 'agentrq-code' }]; },
    });
    expect(api.fetchWorkspaces).not.toHaveBeenCalled();
    expect($('[data-test=agent-chip]').getAttribute('data-workspace')).toBe('agentrq-code');
  });

  it('hands the picker no workspace it does not know', async () => {
    api.fetchWorkspaces.mockResolvedValue({ workspaces: [] });
    await mount(WorkOnIssueModal, props());
    expect($('[data-test=agent-chip]').getAttribute('data-workspace')).toBe('');
  });

  it.each([
    ['nobody', null, 'You\'ll be the assignee'],
    ['someone else', { userId: 8, name: 'Bea' }, 'Assigned to Bea; that stays'],
    ['someone without a name', { userId: 8 }, 'Assigned to someone else; that stays'],
  ])('says who the assignee will be when the issue is assigned to %s', async (_, assignee, words) => {
    await mount(WorkOnIssueModal, props({ issue: { ...issue, assignee } }));
    expect(text($('[data-test=work-assignee-note]').lastElementChild)).toBe(words);
    expect(!!$('[data-test=work-assignee-note] [data-test=owner-avatar]')).toBe(!!assignee);
  });

  it('warns, above the button, of what it waits on that is still open, and still lets you start', async () => {
    await mount(WorkOnIssueModal, props({ blockedBy: [{ identifier: 'PLT-3', status: 'ongoing' }, { identifier: 'PLT-4', status: 'completed' }] }));
    const note = $('[data-test=work-waits]');
    expect(text(note.lastElementChild)).toBe('Waits on PLT-3 (Ongoing). You can still start.');
    expect(note.querySelector('[data-test=blocked-mark]').getAttribute('aria-hidden')).toBe('true');
    expect($('[data-test=work-submit]').disabled).toBe(false);
  });

  it('says nothing of blockers when none is open', async () => {
    await mount(WorkOnIssueModal, props({ blockedBy: [{ identifier: 'PLT-4', status: 'rejected' }] }));
    expect($('[data-test=work-waits]')).toBeNull();
  });

  it('says nothing about the assignee when it is you', async () => {
    await mount(WorkOnIssueModal, props({ issue: { ...issue, assignee: mine } }));
    expect($('[data-test=work-assignee-note]')).toBeNull();
  });

  it('sends the workspace, an agent and the title, and the body only once changed', async () => {
    const { emitted } = await mount(WorkOnIssueModal, props());
    await submit('form');
    expect(api.workOnIssue).toHaveBeenCalledWith('t1', 'i1', { workspaceId: '1', assignee: 'agent', title: 'PLT-6 Login' });
    expect(emitted.started).toEqual([{ task: { id: 'tk1' } }]);

    await type($('[data-test=work-title]'), '  Fix login  ');
    await type($('[data-test=work-body]'), 'Just fix it.');
    await submit('form');
    expect(api.workOnIssue).toHaveBeenLastCalledWith('t1', 'i1', { workspaceId: '1', assignee: 'agent', title: 'Fix login', body: 'Just fix it.' });
  });

  it('sends the agent picked, with its model and effort, or none for them', async () => {
    await mount(WorkOnIssueModal, props());
    chip.pick = { agent: 'codex', model: 'gpt', effort: 'high' };
    await click($('[data-test=agent-chip]'));
    await submit('form');
    expect(api.workOnIssue).toHaveBeenLastCalledWith('t1', 'i1', expect.objectContaining({ chosenAgent: 'codex', chosenModel: 'gpt', chosenEffort: 'high' }));

    chip.pick = { agent: 'claude' };
    await click($('[data-test=agent-chip]'));
    await submit('form');
    expect(api.workOnIssue).toHaveBeenLastCalledWith('t1', 'i1', expect.objectContaining({ chosenAgent: 'claude', chosenModel: '', chosenEffort: '' }));
  });

  it('hands the task to a human with no agent, and hides the agent picker', async () => {
    await mount(WorkOnIssueModal, props());
    chip.pick = { agent: 'codex' };
    await click($('[data-test=agent-chip]'));
    await pickKind('work-human');
    expect($('[data-test=agent-chip]')).toBeNull();
    await submit('form');
    expect(api.workOnIssue).toHaveBeenCalledWith('t1', 'i1', { workspaceId: '1', assignee: 'human', title: 'PLT-6 Login' });
  });

  it('creates nothing without a title', async () => {
    await mount(WorkOnIssueModal, props());
    await type($('[data-test=work-title]'), '   ');
    expect($('[data-test=work-submit]').disabled).toBe(true);
    await submit('form');
    expect(api.workOnIssue).not.toHaveBeenCalled();
  });

  it('says a refusal in the server\'s words, and sends once while it waits', async () => {
    const answer = pending();
    api.workOnIssue.mockReturnValueOnce(answer.promise);
    const { emitted } = await mount(WorkOnIssueModal, props());
    await submit('form');
    expect($('[data-test=work-submit]').disabled).toBe(true);
    await submit('form');
    expect(api.workOnIssue).toHaveBeenCalledTimes(1);
    answer.reject(failure(403, 'this workspace is not shared with the team'));
    await flush();
    expect(text($('[data-test=work-error]'))).toBe('This workspace is not shared with the team');
    expect(emitted.started).toEqual([]);
  });

  it('starts afresh each time it opens: an agent again, no pick, no error', async () => {
    api.workOnIssue.mockRejectedValueOnce(failure(500, 'down'));
    const { state, emitted } = await mount(WorkOnIssueModal, props());
    await pickKind('work-human');
    await submit('form');
    expect(text($('[data-test=work-error]'))).toBe('Down');
    state.show = false;
    await flush();
    state.show = true;
    await flush();
    expect($('[data-test=work-error]')).toBeNull();
    expect($('[data-test=agent-chip]')).not.toBeNull();
    await click([...$$('[data-test=work-modal] button')].find((b) => text(b) === 'Cancel'));
    await click($('[data-test=modal-close]'));
    expect(emitted.close).toHaveLength(2);
  });

  it('chooses the first of your workspaces shared after it opened with none, ready to create', async () => {
    api.fetchTeamWorkspaces.mockResolvedValueOnce({ workspaces: [] });
    await mount(WorkOnIssueModal, props({ projectWorkspaces: [] }));
    expect($('[data-test=work-none]')).not.toBeNull();
    await useTeamStore().loadWorkspaces('t1');
    await flush();
    expect($('[data-test=work-workspace]').value).toBe('agentrq-code');
    expect($('[data-test=work-submit]').disabled).toBe(false);
  });

  it('names a single workspace shared after it opened with none', async () => {
    api.fetchTeamWorkspaces.mockResolvedValueOnce({ workspaces: [] });
    await mount(WorkOnIssueModal, props({ projectWorkspaces: [] }));
    api.fetchTeamWorkspaces.mockResolvedValueOnce({ workspaces: [teamWorkspaces[1]] });
    await useTeamStore().loadWorkspaces('t1');
    await flush();
    expect(plain($('[data-test=work-single]'))).toBe('In docs, which this adds to Ops.');
  });

  it('lets go of a workspace no longer offered, and of all when none is', async () => {
    await mount(WorkOnIssueModal, props({ projectWorkspaces: [] }));
    expect($('[data-test=work-workspace]').value).toBe('agentrq-code');
    api.fetchTeamWorkspaces.mockResolvedValueOnce({ workspaces: [teamWorkspaces[1], teamWorkspaces[2]] });
    await useTeamStore().loadWorkspaces('t1');
    await flush();
    expect(plain($('[data-test=work-single]'))).toBe('In docs, which this adds to Ops.');
    api.fetchTeamWorkspaces.mockResolvedValueOnce({ workspaces: [] });
    await useTeamStore().loadWorkspaces('t1');
    await flush();
    expect($('[data-test=work-none]')).not.toBeNull();
    await submit('form');
    expect(api.workOnIssue).not.toHaveBeenCalled();
  });
});

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Team workspace skills, mounted against a mocked API: the "Team skills"
 * group on a workspace's Skills tab, with its switches, a clash and "Use the
 * team's instead"; "Give to team" on your own skills; and the team's Skills
 * page, where any member creates, imports, edits and deletes the team
 * workspace's skills.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createApp, h, nextTick, ref } from 'vue';
import { createPinia } from 'pinia';
import { createMemoryHistory, createRouter } from 'vue-router';

const api = vi.hoisted(() => ({
  // Teams is on: the Skills tab draws its group.
  fetchUser: vi.fn(() => Promise.resolve({ id: 'me', addons: ['teams'] })),
  fetchWorkspaces: vi.fn(() => Promise.resolve({ workspaces: [] })),
  searchSkills: vi.fn(),
  searchWorkspaceSkills: vi.fn(),
  importSkills: vi.fn(),
  setSkillEnabled: vi.fn(),
  setWorkspaceSkillEnabled: vi.fn(),
  listWorkspaceTeamSkills: vi.fn(),
  setWorkspaceTeamSkill: vi.fn(),
  giveSkillToTeam: vi.fn(),
  fetchTeamWorkspaces: vi.fn(),
  listTeamWorkspaceSkills: vi.fn(),
  createTeamWorkspaceSkill: vi.fn(),
  importTeamWorkspaceSkills: vi.fn(),
  getGitLabConnection: vi.fn(() => Promise.resolve({ host: 'gitlab.com', enabled: false })),
  getTeamWorkspaceSkill: vi.fn(),
  deleteTeamWorkspaceSkill: vi.fn(),
  getTeamWorkspaceSkillFile: vi.fn(),
  saveTeamWorkspaceSkillFile: vi.fn(),
  deleteTeamWorkspaceSkillFile: vi.fn(),
  // The teammates' listing under the team's page; drawn, not tested, here.
  addTeamSkill: vi.fn(),
  getTeam: vi.fn(() => Promise.resolve({ id: 'tm1', name: 'Core', version: 1 })),
  listTeams: vi.fn(() => Promise.resolve({ teams: [] })),
}));
vi.mock('../../../src/api', () => api);
vi.mock('../api', () => api);

// The stream, by hand: each handler a component registers, to send events to.
const stream = vi.hoisted(() => ({ handlers: new Set(), connected: 0 }));
const connected = ref(false);
vi.mock('../../../src/useEventBus', () => ({
  useEventBus: () => ({
    isConnected: connected,
    connect: () => { stream.connected += 1; },
    disconnect: () => {},
    onEvent: (fn) => { stream.handlers.add(fn); return () => stream.handlers.delete(fn); },
  }),
}));

const { default: SkillsPanel } = await import('../../../src/components/SkillsPanel.vue');
const { CANCEL_BUTTON, PRIMARY_BUTTON } = await import('../../../src/utils/formStyles');
const { expectButtonRow } = await import('../../../test/buttonRow');
const { default: SkillsView } = await import('../views/SkillsView.vue');
const { default: TeamWorkspaceSkills } = await import('../components/TeamWorkspaceSkills.vue');
const { default: GiveSkillModal } = await import('../components/GiveSkillModal.vue');
const { toasts } = (await import('../../../src/composables/useToasts')).useToasts();

const settle = async () => {
  for (let i = 0; i < 3; i += 1) {
    await new Promise((r) => setTimeout(r, 0));
    await nextTick();
  }
};
const failure = (status, message) => Object.assign(new Error(message), { status });
// An answer held back, to arrive when the test says.
const later = () => {
  const d = {};
  d.promise = new Promise((resolve, reject) => Object.assign(d, { resolve, reject }));
  return d;
};

let app;
let router;

async function mount(component, { path = '/', props = {} } = {}) {
  const el = document.createElement('div');
  document.body.append(el);
  router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/teams/:teamId/skills/:name', component: { render: () => null } },
    { path: '/:any(.*)*', component: { render: () => null } },
  ] });
  await router.push(path);
  await router.isReady();
  app = createApp({ render: () => h(component, props) });
  app.use(createPinia());
  app.use(router);
  app.directive('click-outside', {});
  app.mount(el);
  await settle();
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
  return parts.join(' ').replace(/\s+/g, ' ').replace(/ \./g, '.').trim();
};
// The text as the DOM renders it, so a missing space between two nodes shows.
const sentence = (node) => node?.textContent.replace(/\s+/g, ' ').trim();
const click = async (node) => {
  node.dispatchEvent(new MouseEvent('click', { bubbles: true }));
  await settle();
};
const type = async (node, value) => {
  node.value = value;
  node.dispatchEvent(new Event('input'));
  node.dispatchEvent(new Event('change'));
  await settle();
};
const send = async (event) => {
  for (const fn of stream.handlers) fn(event);
  await settle();
};
const toastText = () => toasts.value.map((t) => t.message);

beforeEach(() => {
  vi.clearAllMocks();
  stream.handlers.clear();
  stream.connected = 0;
  connected.value = false;
  toasts.value = [];
});
afterEach(() => {
  app?.unmount();
  document.body.innerHTML = '';
});

const MINE = [{ name: 'deploy', description: 'Ship it.', totalBytes: 10, enabled: true, workspaceEnabled: true, workspaceIds: ['ws1'] }];
const backend = { id: 'tw1', name: 'backend', teamId: 'tm1', teamName: 'Core' };
const frontend = { id: 'tw2', name: 'frontend', teamId: 'tm2', teamName: 'Web' };
const teamDeploy = { id: 's1', name: 'deploy', description: 'The team way.', teamId: 'tm1', teamWorkspaceId: 'tw1', teamWorkspaceName: 'backend', on: true, clash: true };
const teamReview = { id: 's2', name: 'review', description: 'Review code.', teamId: 'tm1', teamWorkspaceId: 'tw1', teamWorkspaceName: 'backend', on: false, clash: false };

describe("a workspace's Skills tab", () => {
  beforeEach(() => {
    api.searchWorkspaceSkills.mockResolvedValue({ skills: MINE });
  });

  it('shows no team skills and no "Give to team" when the workspace is in no team workspace', async () => {
    api.listWorkspaceTeamSkills.mockResolvedValue({ skills: [], teamWorkspaces: [] });
    await mount(SkillsPanel, { props: { workspaceId: 'ws1' } });
    expect(api.listWorkspaceTeamSkills).toHaveBeenCalledWith('ws1');
    expect($('[data-test=workspace-team-skills]')).toBe(null);
    expect($('[data-test=skill-card-give]')).toBe(null);
    expect($$('[data-test=skill-card]')).toHaveLength(1);
  });

  it('keeps your own skills on screen when the team skills cannot be read', async () => {
    api.listWorkspaceTeamSkills.mockRejectedValue(failure(500, 'down'));
    await mount(SkillsPanel, { props: { workspaceId: 'ws1' } });
    expect($('[data-test=workspace-team-skills]')).toBe(null);
    expect($$('[data-test=skill-card]')).toHaveLength(1);
  });

  it('reads no team skills on the account\'s Skills page', async () => {
    api.searchSkills.mockResolvedValue({ skills: MINE });
    await mount(SkillsPanel);
    expect(api.listWorkspaceTeamSkills).not.toHaveBeenCalled();
    expect(stream.connected).toBe(0);
  });

  it('lists each team skill with its team workspace and switch, and flags a clash', async () => {
    api.listWorkspaceTeamSkills.mockResolvedValue({ skills: [teamDeploy, teamReview], teamWorkspaces: [backend] });
    await mount(SkillsPanel, { props: { workspaceId: 'ws1' } });
    const items = $$('[data-test=team-skill-item]');
    expect(items.map((i) => text(i.querySelector('[data-test=team-skill-name]')))).toEqual(['deploy', 'review']);
    expect(text(items[0].querySelector('[data-test=team-skill-workspace]'))).toBe('backend');
    expect(text(items[0])).toContain('The team way.');
    expect(items.map((i) => i.querySelector('[data-test=team-skill-switch]').getAttribute('aria-checked'))).toEqual(['true', 'false']);
    expect(text(items[0].querySelector('[data-test=team-skill-clash]'))).toBe("Your own skill deploy is used instead. Use the team's instead");
    expect(items[1].querySelector('[data-test=team-skill-clash]')).toBe(null);
  });

  it('says so when the team workspace has no skills yet', async () => {
    api.listWorkspaceTeamSkills.mockResolvedValue({ skills: [], teamWorkspaces: [backend] });
    await mount(SkillsPanel, { props: { workspaceId: 'ws1' } });
    expect(text($('[data-test=team-skills-none]'))).toBe('No team skills yet.');
  });

  it('opts the workspace in, and out, with the switch', async () => {
    api.listWorkspaceTeamSkills.mockResolvedValue({ skills: [teamReview], teamWorkspaces: [backend] });
    api.setWorkspaceTeamSkill.mockResolvedValue({ skill: { ...teamReview, on: true } });
    await mount(SkillsPanel, { props: { workspaceId: 'ws1' } });
    const toggle = () => $('[data-test=team-skill-switch]');
    await click(toggle());
    expect(api.setWorkspaceTeamSkill).toHaveBeenCalledWith('ws1', 's2', true);
    expect(toggle().getAttribute('aria-checked')).toBe('true');
    expect(toastText()).toContain('Turned review on in this workspace');

    api.setWorkspaceTeamSkill.mockRejectedValueOnce(failure(500, 'Could not'));
    await click(toggle());
    expect(api.setWorkspaceTeamSkill).toHaveBeenLastCalledWith('ws1', 's2', false);
    expect(toggle().getAttribute('aria-checked')).toBe('true');
    expect(toastText()).toContain('Could not');
  });

  it('turns one on, and off, when the server answers with nothing more, leaving the others as they were', async () => {
    api.listWorkspaceTeamSkills.mockResolvedValue({ skills: [{ ...teamDeploy, clash: false }, teamReview], teamWorkspaces: [backend] });
    api.setWorkspaceTeamSkill.mockResolvedValue(undefined);
    await mount(SkillsPanel, { props: { workspaceId: 'ws1' } });
    const switches = () => $$('[data-test=team-skill-switch]').map((s) => s.getAttribute('aria-checked'));
    expect(switches()).toEqual(['true', 'false']);
    await click($$('[data-test=team-skill-switch]')[1]);
    expect(api.setWorkspaceTeamSkill).toHaveBeenCalledWith('ws1', 's2', true);
    expect(switches()).toEqual(['true', 'true']);
    expect($$('[data-test=team-skill-name]').map(text)).toEqual(['deploy', 'review']);

    await click($$('[data-test=team-skill-switch]')[1]);
    expect(api.setWorkspaceTeamSkill).toHaveBeenLastCalledWith('ws1', 's2', false);
    expect(switches()).toEqual(['true', 'false']);
    expect(toastText()).toContain('Turned review off in this workspace');
  });

  it('says there are no team skills when the answer lists none at all', async () => {
    api.listWorkspaceTeamSkills.mockResolvedValue({ teamWorkspaces: [backend] });
    await mount(SkillsPanel, { props: { workspaceId: 'ws1' } });
    expect(text($('[data-test=team-skills-none]'))).toBe('No team skills yet.');
  });

  it("uses the team's skill instead by turning your own off here, then reads both lists again", async () => {
    api.listWorkspaceTeamSkills.mockResolvedValue({ skills: [teamDeploy], teamWorkspaces: [backend] });
    api.setWorkspaceSkillEnabled.mockResolvedValue({ skill: { name: 'deploy' } });
    await mount(SkillsPanel, { props: { workspaceId: 'ws1' } });
    api.listWorkspaceTeamSkills.mockResolvedValue({ skills: [{ ...teamDeploy, clash: false }], teamWorkspaces: [backend] });
    await click($('[data-test=team-skill-use-team]'));
    expect(api.setWorkspaceSkillEnabled).toHaveBeenCalledWith('ws1', 'deploy', false);
    expect(api.listWorkspaceTeamSkills).toHaveBeenCalledTimes(2);
    expect(api.searchWorkspaceSkills).toHaveBeenCalledTimes(2);
    expect($('[data-test=team-skill-clash]')).toBe(null);
    expect(toastText()).toContain("This workspace now uses the team's deploy");
  });

  it('reads both lists again on a team skill event, and on no other', async () => {
    api.listWorkspaceTeamSkills.mockResolvedValue({ skills: [], teamWorkspaces: [backend] });
    await mount(SkillsPanel, { props: { workspaceId: 'ws1' } });
    expect(stream.connected).toBe(1);
    await send({ type: 'team.task.updated', teamId: 'tm1' });
    expect(api.listWorkspaceTeamSkills).toHaveBeenCalledTimes(1);
    api.listWorkspaceTeamSkills.mockResolvedValue({ skills: [teamReview], teamWorkspaces: [backend] });
    await send({ type: 'team.skill.created', teamId: 'tm1', payload: { id: 's2' } });
    expect(api.listWorkspaceTeamSkills).toHaveBeenCalledTimes(2);
    expect(api.searchWorkspaceSkills).toHaveBeenCalledTimes(2);
    expect($$('[data-test=team-skill-item]')).toHaveLength(1);
  });

  describe('giving one of your skills to the team', () => {
    it('confirms first, then moves it into the only team workspace and reads both lists again', async () => {
      api.listWorkspaceTeamSkills.mockResolvedValue({ skills: [], teamWorkspaces: [backend] });
      api.giveSkillToTeam.mockResolvedValue({ skill: { ...teamDeploy, clash: false } });
      await mount(SkillsPanel, { props: { workspaceId: 'ws1' } });
      await click($('[data-test=skill-card-give]'));
      expect(api.giveSkillToTeam).not.toHaveBeenCalled();
      expect(sentence($('[data-test=give-skill-modal] p'))).toBe('deploy moves out of your skills and belongs to the team workspace backend in Core. Every teammate can then read and change it.');
      expect($('[data-test=give-skill-target]')).toBe(null);
      await click($('[data-test=give-skill-confirm]'));
      expect(api.giveSkillToTeam).toHaveBeenCalledWith('ws1', 'deploy', 'tw1');
      expect($('[data-test=give-skill-modal]')).toBe(null);
      expect(toastText()).toContain('Gave deploy to backend');
      expect(api.listWorkspaceTeamSkills).toHaveBeenCalledTimes(2);
      expect(api.searchWorkspaceSkills).toHaveBeenCalledTimes(2);
    });

    it('picks the team workspace when there are several, and gives nothing on cancel', async () => {
      api.listWorkspaceTeamSkills.mockResolvedValue({ skills: [], teamWorkspaces: [backend, frontend] });
      api.giveSkillToTeam.mockResolvedValue({});
      await mount(SkillsPanel, { props: { workspaceId: 'ws1' } });
      await click($('[data-test=skill-card-give]'));
      await click($('[data-test=give-skill-cancel]'));
      expect($('[data-test=give-skill-modal]')).toBe(null);
      expect(api.giveSkillToTeam).not.toHaveBeenCalled();

      await click($('[data-test=skill-card-give]'));
      expect(sentence($('[data-test=give-skill-modal] p'))).toBe('deploy moves out of your skills and belongs to the team workspace. Every teammate can then read and change it.');
      const select = $('[data-test=give-skill-target]');
      expect([...select.options].map((o) => o.textContent.trim())).toEqual(['backend · Core', 'frontend · Web']);
      await type(select, 'tw2');
      await click($('[data-test=give-skill-confirm]'));
      expect(api.giveSkillToTeam).toHaveBeenCalledWith('ws1', 'deploy', 'tw2');
    });

    it.each([
      [409, 'backend already has a skill named deploy'],
      [422, 'backend has as many skills as it may hold'],
    ])('shows a %s in the server\'s words and stays open', async (status, message) => {
      api.listWorkspaceTeamSkills.mockResolvedValue({ skills: [], teamWorkspaces: [backend] });
      api.giveSkillToTeam.mockRejectedValue(failure(status, message));
      await mount(SkillsPanel, { props: { workspaceId: 'ws1' } });
      await click($('[data-test=skill-card-give]'));
      await click($('[data-test=give-skill-confirm]'));
      expect(text($('[data-test=give-skill-error]'))).toBe(message);
      expect($('[data-test=give-skill-modal]')).not.toBe(null);
      expect(api.searchWorkspaceSkills).toHaveBeenCalledTimes(1);
    });

    // The workspace left the team workspace while the skill was on its way.
    it('names the team when the team workspace it went to is no longer listed', async () => {
      api.listWorkspaceTeamSkills.mockResolvedValue({ skills: [], teamWorkspaces: [backend] });
      const given = later();
      api.giveSkillToTeam.mockReturnValue(given.promise);
      await mount(SkillsPanel, { props: { workspaceId: 'ws1' } });
      await click($('[data-test=skill-card-give]'));
      await click($('[data-test=give-skill-confirm]'));
      api.listWorkspaceTeamSkills.mockResolvedValue({ skills: [], teamWorkspaces: [frontend] });
      await send({ type: 'team.skill.updated', teamId: 'tm1', payload: { id: 's1' } });
      given.resolve({});
      await settle();
      expect(api.giveSkillToTeam).toHaveBeenCalledWith('ws1', 'deploy', 'tw1');
      expect(toastText()).toContain('Gave deploy to the team');
      expect($('[data-test=give-skill-modal]')).toBe(null);
    });

    it('offers nowhere to give it, and no Give, with no team workspace to pick', async () => {
      await mount(GiveSkillModal, { props: { show: true, name: 'deploy' } });
      expect(sentence($('[data-test=give-skill-modal] p'))).toBe('deploy moves out of your skills and belongs to the team workspace. Every teammate can then read and change it.');
      expect($('[data-test=give-skill-target]')).toBe(null);
      expect($('[data-test=give-skill-confirm]').disabled).toBe(true);
    });

    it('gives nothing when the dialog is closed with Escape', async () => {
      api.listWorkspaceTeamSkills.mockResolvedValue({ skills: [], teamWorkspaces: [backend] });
      await mount(SkillsPanel, { props: { workspaceId: 'ws1' } });
      await click($('[data-test=skill-card-give]'));
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
      await settle();
      expect($('[data-test=give-skill-modal]')).toBe(null);
      expect(api.giveSkillToTeam).not.toHaveBeenCalled();
    });
  });
});

describe("the team's Skills page", () => {
  const rows = [
    { id: 'w1', name: 'api', sharedName: 'backend', teamWorkspaceId: 'tw1', owner: { userId: 'u1' } },
    { id: 'w2', name: 'api', sharedName: 'backend', teamWorkspaceId: 'tw1', owner: { userId: 'u2' } },
    { id: 'w3', name: 'web', sharedName: 'frontend', teamWorkspaceId: 'tw2', owner: { userId: 'u2' } },
  ];
  const deploy = { id: 's1', name: 'deploy', description: 'Ship it.', fileCount: 2, totalBytes: 2048 };
  const files = [
    { path: 'scripts/run.sh', sizeBytes: 20, version: 1 },
    { path: 'SKILL.md', sizeBytes: 100, version: 3 },
  ];

  beforeEach(() => {
    api.fetchTeamWorkspaces.mockResolvedValue({ workspaces: rows });
    api.listTeamWorkspaceSkills.mockResolvedValue({ skills: [deploy] });
    api.getTeamWorkspaceSkill.mockResolvedValue({ skill: { ...deploy, files } });
    api.getTeamWorkspaceSkillFile.mockImplementation((_t, _tw, _s, path) => Promise.resolve({ file: { path, content: `content of ${path}`, version: path === 'SKILL.md' ? 3 : 1 } }));
  });

  it("shows the team workspace's own skills alone: teammates' own are no longer listed", async () => {
    await mount(SkillsView, { path: '/teams/tm1/skills?workspace=backend' });
    expect($('[data-test=team-workspace-skills]')).not.toBe(null);
    expect($('[data-test=teammates-own-skills]')).toBe(null);
  });

  it('shows the same page for a link to a teammate\'s skill from before', async () => {
    await mount(SkillsView, { path: '/teams/tm1/skills/deploy?workspace=backend' });
    expect($('[data-test=team-workspace-skills]')).not.toBe(null);
  });

  it('lists the skills of the team workspace the route names, one per team workspace to pick', async () => {
    await mount(SkillsView, { path: '/teams/tm1/skills?workspace=Backend' });
    expect([...$('[data-test=tws-pick]').options].map((o) => o.textContent.trim())).toEqual(['backend', 'frontend']);
    expect($('[data-test=tws-pick]').value).toBe('tw1');
    expect(api.listTeamWorkspaceSkills).toHaveBeenCalledWith('tm1', 'tw1');
    expect(text($('[data-test=tws-row]'))).toBe('deploy Ship it. 2 files · 2.0 KB');

    await type($('[data-test=tws-pick]'), 'tw2');
    expect(router.currentRoute.value.fullPath).toBe('/teams/tm1/skills?workspace=frontend');
    expect(api.listTeamWorkspaceSkills).toHaveBeenLastCalledWith('tm1', 'tw2');
  });

  it('starts on the first team workspace, and names a lone one', async () => {
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    expect(api.listTeamWorkspaceSkills).toHaveBeenCalledWith('tm1', 'tw1');
    app.unmount();

    api.fetchTeamWorkspaces.mockResolvedValue({ workspaces: [rows[2]] });
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    expect(text($('[data-test=tws-name]'))).toBe('Team workspace · frontend');
  });

  it('says when there is no team workspace, or no skill in it', async () => {
    api.fetchTeamWorkspaces.mockResolvedValue({ workspaces: [] });
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    expect(text($('[data-test=tws-none]'))).toContain('No team workspaces yet.');
    app.unmount();

    api.fetchTeamWorkspaces.mockResolvedValue({ workspaces: rows });
    api.listTeamWorkspaceSkills.mockResolvedValue({ skills: [] });
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    expect(text($('[data-test=tws-empty]'))).toContain('No team skills yet.');
  });

  it('creates a skill from a SKILL.md and opens it', async () => {
    api.createTeamWorkspaceSkill.mockResolvedValue({ skill: { id: 's9', name: 'lint' } });
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-new]'));
    const md = '---\nname: lint\ndescription: Use when linting\n---\n\nRun it.';
    await type($('[data-test=tws-create-content]'), md);
    await click($('[data-test=tws-create-submit]'));
    expect(api.createTeamWorkspaceSkill).toHaveBeenCalledWith('tm1', 'tw1', md);
    expect(toastText()).toContain('Created lint in backend');
    expect(api.getTeamWorkspaceSkill).toHaveBeenCalledWith('tm1', 'tw1', 's9');
  });

  it('puts the create form\'s buttons at the right, Cancel first, and Cancel closes it', async () => {
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-new]'));
    expectButtonRow($('[data-test=tws-create-actions]'), { labels: ['Cancel', 'Create'], primary: PRIMARY_BUTTON, cancel: CANCEL_BUTTON });
    await click($('[data-test=tws-create-cancel]'));
    expect($('[data-test=tws-create]')).toBe(null);
  });

  it("shows a refused create in the server's words", async () => {
    api.createTeamWorkspaceSkill.mockRejectedValue(failure(409, 'backend already has a skill named lint'));
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-new]'));
    await click($('[data-test=tws-create-submit]'));
    expect(text($('[data-test=tws-create-error]'))).toBe('backend already has a skill named lint');
  });

  it('imports from GitHub, choosing the skills of a repository too large to import whole', async () => {
    api.importTeamWorkspaceSkills
      .mockResolvedValueOnce({ sourceRepo: 'o/r', tooLarge: true, candidates: [{ name: 'a', path: 'skills/a', sizeBytes: 10 }, { name: 'b', path: 'skills/b', sizeBytes: 10, reason: 'too large' }] })
      .mockResolvedValueOnce({ imported: [{ id: 's5', name: 'a' }], skipped: [], sourceRepo: 'o/r', sourceCommit: '0123456789' });
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await type($('[data-test=tws-import-url]'), 'https://github.com/o/r');
    expect($('[data-test=tws-import-overwrite]')).toBeNull();
    $('[data-test=tws-import]').closest('form').dispatchEvent(new Event('submit', { cancelable: true }));
    await settle();
    expect(api.importTeamWorkspaceSkills).toHaveBeenCalledWith('tm1', 'tw1', 'https://github.com/o/r', false, undefined, true, undefined);
    await click($('[data-test=tws-import-overwrite]'));
    expect($$('[data-test=tws-candidate]')).toHaveLength(2);
    expect(text($('[data-test=tws-import-choice]'))).toContain('o/r is too large to import whole');
    expect($('[data-test=tws-import-chosen]').disabled).toBe(true);
    await click($('[data-test=tws-choice-all]'));
    await click($('[data-test=tws-import-chosen]'));
    expect(api.importTeamWorkspaceSkills).toHaveBeenLastCalledWith('tm1', 'tw1', 'https://github.com/o/r', true, ['skills/a'], false, expect.any(Function));
    expect(text($('[data-test=tws-import-report]'))).toBe('Imported 1 skill from o/r @0123456.');
  });

  it('lists a repository\'s skills first, all on, and imports only those left on', async () => {
    const listed = { sourceRepo: 'o/r', candidates: [{ name: 'a', path: 'skills/a' }, { name: 'b', path: 'skills/b' }] };
    api.importTeamWorkspaceSkills
      .mockResolvedValueOnce(listed)
      .mockResolvedValueOnce({ imported: [{ id: 's5', name: 'a' }, { id: 's6', name: 'b' }], skipped: [], sourceRepo: 'o/r' })
      .mockResolvedValueOnce(listed)
      .mockResolvedValueOnce({ imported: [{ id: 's6', name: 'b' }], skipped: [], sourceRepo: 'o/r' });
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await type($('[data-test=tws-import-url]'), 'https://github.com/o/r');
    const submit = async () => {
      $('[data-test=tws-import]').closest('form').dispatchEvent(new Event('submit', { cancelable: true }));
      await settle();
    };
    await submit();
    expect(text($('[data-test=tws-import-choice]'))).toContain('Choose the skills to import from o/r');
    expect($$('[data-test=tws-candidate-switch]').map((b) => b.getAttribute('aria-checked'))).toEqual(['true', 'true']);
    // Every skill on: the repository is imported whole.
    await click($('[data-test=tws-import-chosen]'));
    expect(api.importTeamWorkspaceSkills).toHaveBeenLastCalledWith('tm1', 'tw1', 'https://github.com/o/r', false, undefined, false, expect.any(Function));

    await submit();
    await click($$('[data-test=tws-candidate-switch]')[0]);
    await click($('[data-test=tws-import-chosen]'));
    expect(api.importTeamWorkspaceSkills).toHaveBeenLastCalledWith('tm1', 'tw1', 'https://github.com/o/r', false, ['skills/b'], false, expect.any(Function));
    expect(text($('[data-test=tws-import-report]'))).toContain('Imported 1 skill');
  });

  it('reports an import whatever the answer leaves out, naming a skipped skill by its path or name', async () => {
    api.importTeamWorkspaceSkills
      .mockResolvedValueOnce({ sourceRepo: 'o/r', candidates: [{ name: 'a', path: 'skills/a' }, { name: 'b', path: 'skills/b' }] })
      .mockResolvedValueOnce(undefined)
      .mockResolvedValueOnce({ sourceRepo: 'o/r', candidates: [{ name: 'a', path: 'skills/a' }] })
      .mockResolvedValueOnce({ imported: [], skipped: [{ name: 'a', reason: 'taken' }, { path: 'skills/b', name: 'b', reason: 'too big' }], sourceRepo: 'o/r' });
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await type($('[data-test=tws-import-url]'), 'https://github.com/o/r');
    const discover = async () => {
      $('[data-test=tws-import]').closest('form').dispatchEvent(new Event('submit', { cancelable: true }));
      await settle();
    };
    await discover();
    await click($('[data-test=tws-import-chosen]'));
    expect(text($('[data-test=tws-import-report]'))).toBe('Imported 0 skills from.');
    await discover();
    await click($('[data-test=tws-import-chosen]'));
    expect(text($('[data-test=tws-import-report]'))).toContain('a — taken');
    expect(text($('[data-test=tws-import-report]'))).toContain('skills/b — too big');
  });

  it("opens a skill with its files, SKILL.md first and in the editor", async () => {
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    expect(api.getTeamWorkspaceSkill).toHaveBeenCalledWith('tm1', 'tw1', 's1');
    expect($$('[data-test=tws-file-open]').map(text)).toEqual(['SKILL.md', 'scripts/run.sh']);
    // SKILL.md cannot be deleted; another file can.
    expect($$('[data-test=tws-file]').map((f) => !!f.querySelector('[data-test=tws-file-delete]'))).toEqual([false, true]);
    expect(api.getTeamWorkspaceSkillFile).toHaveBeenCalledWith('tm1', 'tw1', 's1', 'SKILL.md');
    expect($('[data-test=tws-content]').value).toBe('content of SKILL.md');
    expect($('[data-test=tws-save]').disabled).toBe(true);
    expectButtonRow($('[data-test=tws-editor-actions]'), { labels: ['Close', 'Save'], primary: PRIMARY_BUTTON, cancel: CANCEL_BUTTON });

    await click($('[data-test=tws-back]'));
    expect($('[data-test=tws-skill]')).toBe(null);
    expect($$('[data-test=tws-row]')).toHaveLength(1);
  });

  it('saves a file with the version read', async () => {
    api.saveTeamWorkspaceSkillFile.mockResolvedValue({ skill: { ...deploy, files }, file: { path: 'SKILL.md', version: 4 } });
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    await type($('[data-test=tws-content]'), 'better');
    await click($('[data-test=tws-save]'));
    expect(api.saveTeamWorkspaceSkillFile).toHaveBeenCalledWith('tm1', 'tw1', 's1', 'SKILL.md', 'better', 3);
    expect(toastText()).toContain('Saved SKILL.md');

    await type($('[data-test=tws-content]'), 'better still');
    await click($('[data-test=tws-save]'));
    expect(api.saveTeamWorkspaceSkillFile).toHaveBeenLastCalledWith('tm1', 'tw1', 's1', 'SKILL.md', 'better still', 4);
  });

  it("shows a stale save's message, keeps the edit, and reloads the file on request", async () => {
    api.saveTeamWorkspaceSkillFile.mockRejectedValue(failure(409, 'SKILL.md was saved since you read it'));
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    await type($('[data-test=tws-content]'), 'mine');
    await click($('[data-test=tws-save]'));
    expect(text($('[data-test=tws-save-error]'))).toContain('SKILL.md was saved since you read it');
    expect($('[data-test=tws-content]').value).toBe('mine');

    api.getTeamWorkspaceSkillFile.mockResolvedValueOnce({ file: { path: 'SKILL.md', content: 'theirs', version: 5 } });
    await click($('[data-test=tws-reload]'));
    expect($('[data-test=tws-content]').value).toBe('theirs');
    expect($('[data-test=tws-save-error]')).toBe(null);
  });

  it('offers no reload for a refusal that is not stale', async () => {
    api.saveTeamWorkspaceSkillFile.mockRejectedValue(failure(422, 'SKILL.md needs a name'));
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    await type($('[data-test=tws-content]'), 'x');
    await click($('[data-test=tws-save]'));
    expect(text($('[data-test=tws-save-error]'))).toBe('SKILL.md needs a name');
    expect($('[data-test=tws-reload]')).toBe(null);
  });

  it('adds a file with no version, and deletes one once confirmed', async () => {
    api.saveTeamWorkspaceSkillFile.mockResolvedValue({ skill: { ...deploy, files: [...files, { path: 'notes.md', version: 1 }] }, file: { path: 'notes.md', version: 1 } });
    api.deleteTeamWorkspaceSkillFile.mockResolvedValue({ skill: { ...deploy, files: [files[1]] } });
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    expect($('[data-test=tws-add-file]')).toBe(null);
    await click($('[data-test=tws-cancel]'));
    expect($('[data-test=tws-add-file]').nextElementSibling).toBe($('[data-test=tws-delete-skill]'));
    await click($('[data-test=tws-add-file]'));
    await type($('[data-test=tws-new-path]'), ' notes.md ');
    await type($('[data-test=tws-content]'), 'Notes');
    await click($('[data-test=tws-save]'));
    expect(api.saveTeamWorkspaceSkillFile).toHaveBeenCalledWith('tm1', 'tw1', 's1', 'notes.md', 'Notes', undefined);
    expect($$('[data-test=tws-file-open]').map(text)).toEqual(['SKILL.md', 'notes.md', 'scripts/run.sh']);

    const run = $$('[data-test=tws-file]').find((f) => text(f).startsWith('scripts/run.sh'));
    await click(run.querySelector('[data-test=tws-file-delete]'));
    expect(api.deleteTeamWorkspaceSkillFile).not.toHaveBeenCalled();
    const dialog = $('[role=dialog]');
    expect(text(dialog)).toContain('Deletes scripts/run.sh from deploy.');
    await click([...dialog.querySelectorAll('button')].find((b) => text(b) === 'Delete'));
    expect(api.deleteTeamWorkspaceSkillFile).toHaveBeenCalledWith('tm1', 'tw1', 's1', 'scripts/run.sh');
    expect($$('[data-test=tws-file-open]').map(text)).toEqual(['SKILL.md']);
  });

  it('deletes the skill for everyone once confirmed', async () => {
    api.deleteTeamWorkspaceSkill.mockResolvedValue(null);
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    await click($('[data-test=tws-delete-skill]'));
    const dialog = $('[role=dialog]');
    expect(text(dialog)).toContain('Deletes deploy for every workspace in the team.');
    api.listTeamWorkspaceSkills.mockResolvedValue({ skills: [] });
    await click([...dialog.querySelectorAll('button')].find((b) => text(b) === 'Delete'));
    expect(api.deleteTeamWorkspaceSkill).toHaveBeenCalledWith('tm1', 'tw1', 's1');
    expect(toastText()).toContain('Deleted deploy for the team');
    expect($('[data-test=tws-skill]')).toBe(null);
    expect($('[data-test=tws-empty]')).not.toBe(null);
  });

  it("reads the list again on this team's skill events, and closes a skill deleted elsewhere", async () => {
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await send({ type: 'team.skill.created', teamId: 'tm2', payload: { id: 's7' } });
    expect(api.listTeamWorkspaceSkills).toHaveBeenCalledTimes(1);
    await send({ type: 'team.skill.created', teamId: 'tm1', payload: { id: 's7' } });
    expect(api.listTeamWorkspaceSkills).toHaveBeenCalledTimes(2);

    await click($('[data-test=tws-open]'));
    await send({ type: 'team.skill.deleted', teamId: 'tm1', payload: { id: 's1' } });
    expect($('[data-test=tws-skill]')).toBe(null);
    expect(toastText()).toContain('deploy was deleted');
  });

  it('reads the list again when the stream reconnects', async () => {
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    connected.value = true;
    await settle();
    expect(api.listTeamWorkspaceSkills).toHaveBeenCalledTimes(1);
    expect($$('[data-test=tws-row]')).toHaveLength(1);

    api.listTeamWorkspaceSkills.mockResolvedValue({ skills: [deploy, { ...deploy, id: 's2', name: 'review' }] });
    connected.value = false;
    await settle();
    expect($$('[data-test=tws-row]')).toHaveLength(1);
    connected.value = true;
    await settle();
    expect(api.listTeamWorkspaceSkills).toHaveBeenCalledTimes(2);
    expect($$('[data-test=tws-row]')).toHaveLength(2);
  });

  // Two reads of the open skill overlap (the stream reopening, a teammate's
  // change): the older answer, or its failure, arriving last must not win.
  it('shows the latest read of the open skill when two overlap', async () => {
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    connected.value = true;
    await settle();

    const answers = [];
    api.getTeamWorkspaceSkill.mockImplementation(() => new Promise((resolve, reject) => answers.push({ resolve, reject })));
    connected.value = false;
    await settle();
    connected.value = true;
    await settle();
    await send({ type: 'team.skill.updated', teamId: 'tm1', payload: { id: 's1' } });
    expect(answers).toHaveLength(2);

    const more = [...files, { path: 'notes.md', sizeBytes: 5, version: 1 }];
    answers[1].resolve({ skill: { ...deploy, files: more } });
    await settle();
    answers[0].resolve({ skill: { ...deploy, files } });
    await settle();
    expect($$('[data-test=tws-file-open]').map(text)).toEqual(['SKILL.md', 'notes.md', 'scripts/run.sh']);

    connected.value = false;
    await settle();
    connected.value = true;
    await settle();
    await send({ type: 'team.skill.updated', teamId: 'tm1', payload: { id: 's1' } });
    answers[3].resolve({ skill: { ...deploy, files: more } });
    await settle();
    answers[2].reject(failure(500, 'older read failed'));
    await settle();
    expect($('[data-test=tws-skill-error]')).toBe(null);
    expect($$('[data-test=tws-file-open]').map(text)).toEqual(['SKILL.md', 'notes.md', 'scripts/run.sh']);
  });

  it("says why the open skill could not be read again, and shows none the server no longer has", async () => {
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    connected.value = true;
    await settle();

    api.getTeamWorkspaceSkill.mockRejectedValueOnce(failure(500, 'the server is restarting'));
    connected.value = false;
    await settle();
    connected.value = true;
    await settle();
    expect(text($('[data-test=tws-skill-error]'))).toBe('the server is restarting');

    api.getTeamWorkspaceSkill.mockResolvedValueOnce({});
    await send({ type: 'team.skill.updated', teamId: 'tm1', payload: { id: 's1' } });
    expect($('[data-test=tws-skill-error]')).toBe(null);
    expect($$('[data-test=tws-file-open]')).toHaveLength(0);
  });

  it('keeps unsaved edits when a teammate changes the open skill', async () => {
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    await type($('[data-test=tws-content]'), 'draft');
    await send({ type: 'team.skill.optedIn', teamId: 'tm1', payload: { id: 's1' } });
    expect(api.getTeamWorkspaceSkill).toHaveBeenCalledTimes(1);
    expect($('[data-test=tws-content]').value).toBe('draft');
  });

  it("goes to the team workspace's tasks from the heading", async () => {
    await mount(SkillsView, { path: '/teams/tm1/skills?workspace=backend' });
    await click($('[data-test=team-skills-workspace]'));
    expect(router.currentRoute.value.fullPath).toBe('/teams/tm1/tasks/active?workspace=backend');
  });

  it("says why the team's workspaces could not be read", async () => {
    api.fetchTeamWorkspaces.mockRejectedValue(failure(500, 'the server is restarting'));
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    expect(text($('[data-test=tws-error]'))).toBe('the server is restarting');
    expect(api.listTeamWorkspaceSkills).not.toHaveBeenCalled();
  });

  it('goes back to Me when the team is no longer yours to see', async () => {
    api.fetchTeamWorkspaces.mockRejectedValue(failure(404, 'no such team'));
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    expect(router.currentRoute.value.fullPath).toBe('/');
    expect($('[data-test=tws-error]')).toBe(null);
  });

  it('says there is no team workspace when the answer lists none at all', async () => {
    api.fetchTeamWorkspaces.mockResolvedValue(undefined);
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    expect(text($('[data-test=tws-none]'))).toContain('No team workspaces yet.');
    // A teammate's change to the team's skills reads nothing: there are none to show.
    await send({ type: 'team.skill.created', teamId: 'tm1', payload: { id: 's7' } });
    expect(api.listTeamWorkspaceSkills).not.toHaveBeenCalled();
  });

  it('reads nothing outside a team', async () => {
    await mount(SkillsView, { path: '/skills' });
    expect(api.fetchTeamWorkspaces).not.toHaveBeenCalled();
    expect(api.listTeamWorkspaceSkills).not.toHaveBeenCalled();
    expect($('[data-test=tws-none]')).toBe(null);
  });

  // The team changes while its workspaces are read: a pick from the old
  // team's list, arriving late, goes nowhere.
  it("ignores a pick from the last team's list while the next team's is read", async () => {
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    const select = $('[data-test=tws-pick]');
    api.fetchTeamWorkspaces.mockReturnValue(new Promise(() => {}));
    await router.push('/teams/tm2/skills');
    await settle();
    expect(api.fetchTeamWorkspaces).toHaveBeenLastCalledWith('tm2');
    select.value = 'tw2';
    select.dispatchEvent(new Event('change'));
    await settle();
    expect(router.currentRoute.value.fullPath).toBe('/teams/tm2/skills');
  });

  it("shows the one team workspace it is given, with no picker, and none for one the team does not have", async () => {
    await mount(TeamWorkspaceSkills, { path: '/teams/tm1/skills', props: { teamWorkspaceId: 'tw2' } });
    expect(api.listTeamWorkspaceSkills).toHaveBeenCalledWith('tm1', 'tw2');
    expect($('[data-test=tws-pick]')).toBe(null);
    expect($('[data-test=tws-name]')).toBe(null);
    expect($$('[data-test=tws-row]')).toHaveLength(1);
    app.unmount();

    await mount(TeamWorkspaceSkills, { path: '/teams/tm1/skills', props: { teamWorkspaceId: 'tw9' } });
    expect($('[data-test=tws-none]')).not.toBe(null);
    expect(api.listTeamWorkspaceSkills).toHaveBeenCalledTimes(1);
  });

  it('counts one file, and none for a skill the answer gives no count', async () => {
    api.listTeamWorkspaceSkills.mockResolvedValue({ skills: [{ ...deploy, fileCount: 1 }, { id: 's2', name: 'review', totalBytes: 0 }] });
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    expect($$('[data-test=tws-row]').map(text)).toEqual(['deploy Ship it. 1 file · 2.0 KB', 'review 0 files · 0 bytes']);
  });

  it('says why the list could not be read, and tries again', async () => {
    api.listTeamWorkspaceSkills.mockRejectedValueOnce(failure(500, 'the server is restarting'));
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    expect(text($('[data-test=tws-list-error]'))).toBe('the server is restarting');
    await send({ type: 'team.skill.created', teamId: 'tm1', payload: { id: 's1' } });
    expect($('[data-test=tws-list-error]')).toBe(null);
    expect($$('[data-test=tws-row]')).toHaveLength(1);

    api.listTeamWorkspaceSkills.mockResolvedValueOnce({});
    await send({ type: 'team.skill.deleted', teamId: 'tm1', payload: { id: 's1' } });
    expect($('[data-test=tws-empty]')).not.toBe(null);
  });

  // Two reads of the list overlap (the first, a teammate's change): the
  // older answer, or its failure, arriving last must not win.
  it('shows the latest read of the list when two overlap', async () => {
    const answers = [];
    api.listTeamWorkspaceSkills.mockImplementation(() => new Promise((resolve, reject) => answers.push({ resolve, reject })));
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await send({ type: 'team.skill.created', teamId: 'tm1', payload: { id: 's2' } });
    expect(answers).toHaveLength(2);
    answers[1].resolve({ skills: [deploy, { ...deploy, id: 's2', name: 'review' }] });
    await settle();
    answers[0].resolve({ skills: [deploy] });
    await settle();
    expect($$('[data-test=tws-row-name]').map(text)).toEqual(['deploy', 'review']);

    await send({ type: 'team.skill.updated', teamId: 'tm1', payload: { id: 's2' } });
    await send({ type: 'team.skill.updated', teamId: 'tm1', payload: { id: 's2' } });
    answers[3].resolve({ skills: [deploy, { ...deploy, id: 's2', name: 'review' }] });
    await settle();
    answers[2].reject(failure(500, 'older read failed'));
    await settle();
    expect($('[data-test=tws-list-error]')).toBe(null);
    expect($$('[data-test=tws-row-name]').map(text)).toEqual(['deploy', 'review']);
  });

  it('names no skill, and opens none, when the create is answered with nothing', async () => {
    api.createTeamWorkspaceSkill.mockResolvedValue(undefined);
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-new]'));
    await type($('[data-test=tws-create-content]'), '---\nname: lint\n---\n');
    await click($('[data-test=tws-create-submit]'));
    expect(toastText()).toContain('Created the skill in backend');
    expect($('[data-test=tws-create]')).toBe(null);
    expect($('[data-test=tws-skill]')).toBe(null);
    expect(api.getTeamWorkspaceSkill).not.toHaveBeenCalled();
  });

  it('says why a skill could not be opened, and reads none of its files', async () => {
    api.getTeamWorkspaceSkill.mockRejectedValue(failure(500, 'the server is restarting'));
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    expect(text($('[data-test=tws-skill-error]'))).toBe('the server is restarting');
    expect(api.getTeamWorkspaceSkillFile).not.toHaveBeenCalled();
  });

  it('lists no files for a skill the server answers without them, and still opens its SKILL.md', async () => {
    api.getTeamWorkspaceSkill.mockResolvedValue({ skill: deploy });
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    expect($$('[data-test=tws-file]')).toHaveLength(0);
    expect($('[data-test=tws-content]').value).toBe('content of SKILL.md');
  });

  it('opens another file in the editor, and not over unsaved changes', async () => {
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    const fileButton = (path) => $$('[data-test=tws-file-open]').find((b) => text(b) === path);
    await click(fileButton('scripts/run.sh'));
    expect(api.getTeamWorkspaceSkillFile).toHaveBeenLastCalledWith('tm1', 'tw1', 's1', 'scripts/run.sh');
    expect(text($('[data-test=tws-editor] label'))).toBe('scripts/run.sh');
    expect($('[data-test=tws-content]').value).toBe('content of scripts/run.sh');
    expect(fileButton('scripts/run.sh').className).toContain('font-bold');

    await type($('[data-test=tws-content]'), 'draft');
    await click(fileButton('SKILL.md'));
    expect(toastText()).toContain('Save or close the file you are editing first');
    expect(api.getTeamWorkspaceSkillFile).toHaveBeenCalledTimes(2);
    expect(text($('[data-test=tws-editor] label'))).toBe('scripts/run.sh');
    expect($('[data-test=tws-content]').value).toBe('draft');
  });

  it("shows an empty file for an answer without content, and why a file could not be read", async () => {
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    const run = () => $$('[data-test=tws-file-open]').find((b) => text(b) === 'scripts/run.sh');
    api.getTeamWorkspaceSkillFile.mockResolvedValueOnce({});
    await click(run());
    expect($('[data-test=tws-content]').value).toBe('');

    api.getTeamWorkspaceSkillFile.mockRejectedValueOnce(failure(500, 'the server is restarting'));
    await click(run());
    expect(text($('[data-test=tws-save-error]'))).toBe('the server is restarting');
    expect($('[data-test=tws-reload]')).toBe(null);
  });

  // The editor was closed before the file's read answered: it stays closed.
  it('drops the answer for a file closed while it was read, or its failure', async () => {
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    const run = () => $$('[data-test=tws-file-open]').find((b) => text(b) === 'scripts/run.sh');
    for (const answer of ['resolve', 'reject']) {
      const read = later();
      api.getTeamWorkspaceSkillFile.mockReturnValueOnce(read.promise);
      await click(run());
      await click($('[data-test=tws-cancel]'));
      if (answer === 'resolve') read.resolve({ file: { path: 'scripts/run.sh', content: 'late', version: 1 } });
      else read.reject(failure(500, 'too late'));
      await settle();
      expect($('[data-test=tws-editor]')).toBe(null);
      expect($('[data-test=tws-save-error]')).toBe(null);
    }
  });

  it('keeps the files and the version read when a save is answered with neither', async () => {
    api.saveTeamWorkspaceSkillFile.mockResolvedValue({});
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    await type($('[data-test=tws-content]'), 'better');
    await click($('[data-test=tws-save]'));
    expect(toastText()).toContain('Saved SKILL.md');
    expect($$('[data-test=tws-file-open]').map(text)).toEqual(['SKILL.md', 'scripts/run.sh']);
    await type($('[data-test=tws-content]'), 'better still');
    await click($('[data-test=tws-save]'));
    expect(api.saveTeamWorkspaceSkillFile).toHaveBeenLastCalledWith('tm1', 'tw1', 's1', 'SKILL.md', 'better still', 3);
  });

  it('closes the editor on the file deleted, even when the answer leaves out the skill', async () => {
    api.deleteTeamWorkspaceSkillFile.mockResolvedValue({});
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    const run = $$('[data-test=tws-file]').find((f) => text(f).startsWith('scripts/run.sh'));
    await click(run.querySelector('[data-test=tws-file-open]'));
    expect(text($('[data-test=tws-editor] label'))).toBe('scripts/run.sh');
    await click(run.querySelector('[data-test=tws-file-delete]'));
    await click([...$('[role=dialog]').querySelectorAll('button')].find((b) => text(b) === 'Delete'));
    expect(api.deleteTeamWorkspaceSkillFile).toHaveBeenCalledWith('tm1', 'tw1', 's1', 'scripts/run.sh');
    expect($('[data-test=tws-editor]')).toBe(null);
    expect(toastText()).toContain('Deleted scripts/run.sh');
  });

  it('deletes nothing on Cancel, and once on a double click of Delete', async () => {
    api.deleteTeamWorkspaceSkill.mockResolvedValue(null);
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    await click($('[data-test=tws-delete-skill]'));
    await click([...$('[role=dialog]').querySelectorAll('button')].find((b) => text(b) === 'Cancel'));
    expect($('[role=dialog]')).toBe(null);
    expect(api.deleteTeamWorkspaceSkill).not.toHaveBeenCalled();

    await click($('[data-test=tws-delete-skill]'));
    const confirm = [...$('[role=dialog]').querySelectorAll('button')].find((b) => text(b) === 'Delete');
    confirm.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    confirm.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    await settle();
    expect(api.deleteTeamWorkspaceSkill).toHaveBeenCalledTimes(1);
  });

  it("says why a delete was refused, and keeps the skill open", async () => {
    api.deleteTeamWorkspaceSkill.mockRejectedValue(failure(500, 'Could not delete deploy'));
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    await click($('[data-test=tws-delete-skill]'));
    await click([...$('[role=dialog]').querySelectorAll('button')].find((b) => text(b) === 'Delete'));
    expect(toastText()).toContain('Could not delete deploy');
    expect($('[data-test=tws-skill]')).not.toBe(null);
  });

  it('speaks of a skill the server answers without its name as "the skill"', async () => {
    api.getTeamWorkspaceSkill.mockResolvedValue({ skill: { id: 's1', files } });
    api.deleteTeamWorkspaceSkill.mockResolvedValue(null);
    await mount(SkillsView, { path: '/teams/tm1/skills' });
    await click($('[data-test=tws-open]'));
    const run = $$('[data-test=tws-file]').find((f) => text(f).startsWith('scripts/run.sh'));
    await click(run.querySelector('[data-test=tws-file-delete]'));
    expect(text($('[role=dialog]'))).toContain('Deletes scripts/run.sh from the skill.');
    await click([...$('[role=dialog]').querySelectorAll('button')].find((b) => text(b) === 'Cancel'));

    await click($('[data-test=tws-delete-skill]'));
    expect(text($('[role=dialog]'))).toContain('Deletes it for every workspace in the team.');
    await click([...$('[role=dialog]').querySelectorAll('button')].find((b) => text(b) === 'Delete'));
    expect(toastText()).toContain('Deleted the skill for the team');

    await click($('[data-test=tws-open]'));
    await send({ type: 'team.skill.deleted', teamId: 'tm1', payload: { id: 's1' } });
    expect(toastText()).toContain('This skill was deleted');
    expect($('[data-test=tws-skill]')).toBe(null);
  });
});

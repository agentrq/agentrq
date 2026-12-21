// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A team workspace's Git Sync tab: where its skills are pushed, read and
 * changed at the team's version, with the member's own connections.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest';
import { createApp, h } from 'vue';
import { createPinia, setActivePinia } from 'pinia';
import { createMemoryHistory, createRouter } from 'vue-router';

const api = vi.hoisted(() => ({
  getGitSync: vi.fn(),
  saveGitSync: vi.fn(),
  deleteGitSync: vi.fn(),
  getGitHubConnection: vi.fn(),
  getGitLabConnection: vi.fn(),
  getTeamGitSync: vi.fn(),
  saveTeamGitSync: vi.fn(),
  deleteTeamGitSync: vi.fn(),
  getTeam: vi.fn(),
}));
vi.mock('../../../src/api', () => api);
vi.mock('../api', () => api);

const { default: TeamWorkspaceGitSync } = await import('../components/TeamWorkspaceGitSync.vue');
const { toasts } = (await import('../../../src/composables/useToasts')).useToasts();
const { useTeamStore } = await import('../teamStore');

const settle = () => new Promise((r) => setTimeout(r, 20));
const q = (el, t) => el.querySelector(`[data-test="${t}"]`);
const text = (el) => el.textContent.replace(/\s+/g, ' ').trim();
const messages = () => toasts.value.map((t) => t.message);
const modalButton = (label) => [...document.body.querySelectorAll('button')].find((b) => b.textContent.trim() === label);
const apps = [];

async function type(input, value) {
  input.value = value;
  input.dispatchEvent(new Event('input'));
  await settle();
}

async function mount(props) {
  const el = document.createElement('div');
  document.body.append(el);
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:any(.*)*', component: { render: () => null } }] });
  await router.push('/teams/tm1/team-workspaces/tw1/settings?tab=git');
  const app = createApp({ render: () => h(TeamWorkspaceGitSync, props) });
  const pinia = createPinia();
  setActivePinia(pinia);
  useTeamStore().upsert({ id: 'tm1', name: 'Core', version: 3 });
  app.use(pinia);
  app.use(router);
  app.mount(el);
  apps.push(app);
  await settle();
  return el;
}

const GITHUB = { enabled: true, installUrl: 'https://github.com/apps/agentrq/installations/new', installations: [{ installationId: 1, account: 'Acme' }] };
const GITLAB = { enabled: true, host: 'gitlab.example', username: 'ann', canWrite: false, writeAuthorizeUrl: 'https://gitlab.example/oauth/authorize?scope=api' };
const SYNCED = { enabled: true, provider: 'github', repo: 'acme/notes', branch: 'agentrq', lastSyncedAt: '2026-12-01T10:00:00Z', lastCommit: 'abcdef1234567', lastUrl: 'https://github.com/acme/notes/commit/abcdef1234567' };

beforeEach(() => {
  while (apps.length) apps.pop().unmount();
  document.body.innerHTML = '';
  sessionStorage.clear();
  toasts.value = [];
  vi.resetAllMocks();
  api.getGitHubConnection.mockResolvedValue(GITHUB);
  api.getGitLabConnection.mockResolvedValue(GITLAB);
});

describe('a team workspace\'s repository list', () => {
  const REPOS = [
    { provider: 'github', repo: 'acme/notes' },
    { provider: 'github', repo: 'acme/skills' },
    { provider: 'github', repo: 'other/acme-notes' },
    { provider: 'gitlab', repo: 'grp/sub/notes' },
  ];
  const options = (el) => [...el.querySelectorAll('[data-test="git-sync-repo-option"]')];

  it('asks for a team workspace\'s with the member\'s own connections', async () => {
    api.getTeamGitSync.mockResolvedValue({ enabled: false, repositories: REPOS });
    const el = await mount({ teamId: 'tm1', teamWorkspaceId: 'tw1' });
    expect(api.getTeamGitSync).toHaveBeenCalledWith('tm1', 'tw1', { repositories: true });
    q(el, 'git-sync-repo').dispatchEvent(new Event('focus'));
    await settle();
    expect(options(el)).toHaveLength(4);
  });
});

describe('a team workspace\'s Git Sync', () => {
  const team = { teamId: 'tm1', teamWorkspaceId: 'tw1' };

  it('starts and stops a sync from the team\'s version, keeping the one it answers', async () => {
    api.getTeamGitSync.mockResolvedValue({ enabled: false });
    api.saveTeamGitSync.mockResolvedValue({ ...SYNCED, repo: 'acme/skills', version: 4 });
    api.deleteTeamGitSync.mockResolvedValue({ version: 5 });
    const el = await mount(team);
    expect(api.getTeamGitSync).toHaveBeenCalledWith('tm1', 'tw1');
    expect(api.getGitSync).not.toHaveBeenCalled();
    expect(text(el)).toContain("Push this team workspace's skills");

    await type(q(el, 'git-sync-repo'), 'acme/skills');
    q(el, 'git-sync-form').dispatchEvent(new Event('submit'));
    await settle();
    expect(api.saveTeamGitSync).toHaveBeenCalledWith('tm1', 'tw1', 3, { provider: 'github', repo: 'acme/skills', branch: '' });
    expect(useTeamStore().getTeam('tm1').version).toBe(4);
    expect(messages()).toContain("Saved. The team's skills are pushed within seconds.");
    expect(text(q(el, 'git-sync-status'))).toContain('Pushing to acme/skills on agentrq.');

    q(el, 'git-sync-stop').click();
    await settle();
    modalButton('Stop').click();
    await settle();
    expect(api.deleteTeamGitSync).toHaveBeenCalledWith('tm1', 'tw1', 4);
    expect(useTeamStore().getTeam('tm1').version).toBe(5);
    expect(messages()).toContain('Stopped syncing.');
  });

  it('reads the sync again after a teammate\'s change, and says why a change failed', async () => {
    api.getTeamGitSync.mockResolvedValue(SYNCED);
    api.getTeam.mockResolvedValue({ id: 'tm1', name: 'Core', version: 9 });
    api.saveTeamGitSync.mockRejectedValue(Object.assign(new Error('changed'), { status: 409, conflict: true, version: 9 }));
    const el = await mount(team);
    q(el, 'git-sync-form').dispatchEvent(new Event('submit'));
    await settle();
    // Once for the sync and once for its repositories on mount, and the sync again.
    expect(api.getTeamGitSync).toHaveBeenCalledTimes(3);
    expect(useTeamStore().getTeam('tm1').version).toBe(9);

    api.deleteTeamGitSync.mockRejectedValue(new Error('down'));
    q(el, 'git-sync-stop').click();
    await settle();
    modalButton('Stop').click();
    await settle();
    expect(messages()).toContain('down');
    expect(api.getTeamGitSync).toHaveBeenCalledTimes(3);
  });
});

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The Git Sync tab: where a workspace's skills and memory are pushed, whether
 * the account can push there, and starting, pushing and stopping a sync.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest';
import { createApp, h } from 'vue';
import { createPinia } from 'pinia';
import { createMemoryHistory, createRouter } from 'vue-router';

const api = vi.hoisted(() => ({
  getGitSync: vi.fn(),
  saveGitSync: vi.fn(),
  deleteGitSync: vi.fn(),
  getGitHubConnection: vi.fn(),
  getGitLabConnection: vi.fn(),
}));
vi.mock('../src/api', () => api);

const { default: WorkspaceGitSync } = await import('../src/components/WorkspaceGitSync.vue');
const { GITHUB_RETURN_KEY } = await import('../src/utils/githubConnect');
const { GITLAB_RETURN_KEY } = await import('../src/utils/gitlabConnect');
const { toasts } = (await import('../src/composables/useToasts')).useToasts();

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

async function mount(props = { workspaceId: 'ws1' }) {
  const el = document.createElement('div');
  document.body.append(el);
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:any(.*)*', component: { render: () => null } }] });
  await router.push('/workspaces/ws1/settings?tab=git');
  const app = createApp({ render: () => h(WorkspaceGitSync, props) });
  app.use(createPinia());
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

describe('the Git Sync tab', () => {
  it('starts a sync to a GitHub repository the app is installed on', async () => {
    api.getGitSync.mockResolvedValue({ enabled: false });
    api.saveGitSync.mockResolvedValue(SYNCED);
    const el = await mount();
    expect(q(el, 'git-sync-status')).toBeNull();
    expect(q(el, 'git-sync-save').disabled).toBe(true);
    expect(text(q(el, 'git-sync-access'))).toContain('Install the GitHub App');

    await type(q(el, 'git-sync-repo'), 'acme/notes');
    await type(q(el, 'git-sync-branch'), ' main ');
    await type(q(el, 'git-sync-branch'), '');
    expect(text(q(el, 'git-sync-access'))).toContain('Pushes through the GitHub App on acme.');
    expect(q(el, 'git-sync-connect').textContent.trim()).toBe('Manage on GitHub');
    expect(q(el, 'git-sync-save').textContent.trim()).toBe('Start syncing');
    expect(q(el, 'git-sync-save').disabled).toBe(false);

    q(el, 'git-sync-form').dispatchEvent(new Event('submit'));
    await settle();
    expect(api.saveGitSync).toHaveBeenCalledWith('ws1', { provider: 'github', repo: 'acme/notes', branch: '' });
    expect(messages()).toContain('Saved. Skills and memory are pushed within seconds.');
    expect(text(q(el, 'git-sync-status'))).toContain('Pushing to acme/notes on agentrq.');
    expect(q(el, 'git-sync-commit').textContent).toBe('abcdef1');
    expect(q(el, 'git-sync-commit').getAttribute('href')).toBe(SYNCED.lastUrl);
    expect(q(el, 'git-sync-save').textContent.trim()).toBe('Save');
  });

  it('fills the form from a sync, keeping a branch of its own', async () => {
    api.getGitSync.mockResolvedValue({ ...SYNCED, provider: 'gitlab', repo: 'grp/notes', branch: 'memory', lastSyncedAt: null, lastCommit: '' });
    const el = await mount();
    expect(q(el, 'git-sync-repo').value).toBe('grp/notes');
    expect(q(el, 'git-sync-branch').value).toBe('memory');
    expect(q(el, 'git-sync-commit')).toBeNull();
    expect(text(q(el, 'git-sync-status'))).not.toContain('Last sync');
  });

  it('shows a push that failed in the status', async () => {
    api.getGitSync.mockResolvedValue({ ...SYNCED, lastError: 'denied' });
    const el = await mount();
    expect(text(q(el, 'git-sync-error'))).toBe('The last push failed: denied');
  });

  it('says why a save was refused', async () => {
    api.getGitSync.mockResolvedValue(SYNCED);
    api.saveGitSync.mockRejectedValue(new Error('the repository is not valid'));
    const el = await mount();
    q(el, 'git-sync-form').dispatchEvent(new Event('submit'));
    await settle();
    expect(messages()).toContain('the repository is not valid');
  });

  it('offers no push of its own: every push follows a change', async () => {
    api.getGitSync.mockResolvedValue(SYNCED);
    const el = await mount();
    expect(q(el, 'git-sync-push')).toBeNull();
    expect(q(el, 'git-sync-save').textContent.trim()).toBe('Save');
  });

  it('stops syncing once confirmed, and says when it could not', async () => {
    api.getGitSync.mockResolvedValue(SYNCED);
    api.deleteGitSync.mockRejectedValueOnce(new Error('down')).mockResolvedValueOnce({});
    const el = await mount();
    q(el, 'git-sync-stop').click();
    await settle();
    modalButton('Cancel').click();
    await settle();
    expect(api.deleteGitSync).not.toHaveBeenCalled();
    q(el, 'git-sync-stop').click();
    await settle();
    expect(document.body.textContent).toContain('Changes are no longer pushed to acme/notes.');
    modalButton('Stop').click();
    await settle();
    expect(messages()).toContain('down');
    expect(q(el, 'git-sync-status')).not.toBeNull();

    q(el, 'git-sync-stop').click();
    await settle();
    modalButton('Stop').click();
    await settle();
    expect(api.deleteGitSync).toHaveBeenCalledWith('ws1');
    expect(messages()).toContain('Stopped syncing.');
    expect(q(el, 'git-sync-status')).toBeNull();
    expect(q(el, 'git-sync-stop')).toBeNull();
  });

  it('asks GitLab for write access when the connection only reads, remembering this tab', async () => {
    api.getGitSync.mockResolvedValue({ enabled: false });
    const el = await mount();
    q(el, 'git-sync-gitlab').click();
    await settle();
    expect(text(q(el, 'git-sync-access'))).toContain('ann is connected to read only.');
    expect(q(el, 'git-sync-repo').getAttribute('placeholder')).toBe('group/agent-notes');
    expect(text(el)).toContain("The project's path on gitlab.example");
    const link = q(el, 'git-sync-connect');
    expect(link.getAttribute('href')).toBe(GITLAB.writeAuthorizeUrl);
    link.addEventListener('click', (e) => e.preventDefault());
    link.click();
    expect(sessionStorage.getItem(GITLAB_RETURN_KEY)).toBe('/workspaces/ws1/settings?tab=git');
  });

  it('names the GitLab account that pushes, or asks to connect one', async () => {
    api.getGitSync.mockResolvedValue({ enabled: false });
    api.getGitLabConnection.mockResolvedValueOnce({ ...GITLAB, canWrite: true });
    let el = await mount();
    q(el, 'git-sync-gitlab').click();
    await settle();
    expect(text(q(el, 'git-sync-access'))).toBe('Pushes as ann on gitlab.example.');
    expect(q(el, 'git-sync-connect')).toBeNull();

    api.getGitLabConnection.mockResolvedValueOnce({ ...GITLAB, username: '' });
    el = await mount();
    q(el, 'git-sync-gitlab').click();
    await settle();
    expect(text(q(el, 'git-sync-access'))).toBe('Connect GitLab on gitlab.example to push.Connect GitLab');
  });

  it('says when the server cannot reach either host', async () => {
    api.getGitSync.mockResolvedValue({ enabled: false });
    api.getGitHubConnection.mockRejectedValue(new Error('down'));
    api.getGitLabConnection.mockRejectedValue(new Error('down'));
    const el = await mount();
    expect(text(q(el, 'git-sync-access'))).toBe('This server has no GitHub App, so it cannot push to GitHub.');
    expect(text(el)).toContain('owner/name');
    q(el, 'git-sync-gitlab').click();
    await settle();
    expect(text(q(el, 'git-sync-access'))).toBe('This server cannot connect to GitLab, so it cannot push there.');
    expect(text(el)).toContain("The project's path on GitLab");
  });

  it('offers the GitHub App when no installation is listed, remembering this tab', async () => {
    api.getGitSync.mockResolvedValue({ enabled: false });
    api.getGitHubConnection.mockResolvedValue({ ...GITHUB, installations: null });
    const el = await mount();
    await type(q(el, 'git-sync-repo'), 'acme/notes');
    const link = q(el, 'git-sync-connect');
    expect(link.textContent.trim()).toBe('Connect GitHub');
    link.addEventListener('click', (e) => e.preventDefault());
    const set = vi.spyOn(Storage.prototype, 'setItem').mockImplementationOnce(() => { throw new Error('blocked'); });
    expect(() => link.click()).not.toThrow();
    set.mockRestore();
    link.click();
    expect(sessionStorage.getItem(GITHUB_RETURN_KEY)).toBe('/workspaces/ws1/settings?tab=git');
  });

  it('says when the sync could not be read', async () => {
    api.getGitSync.mockRejectedValue(new Error('no such workspace'));
    const el = await mount();
    expect(messages()).toContain('no such workspace');
    expect(q(el, 'git-sync-form')).not.toBeNull();
  });
});

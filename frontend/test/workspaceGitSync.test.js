// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The Git Sync tab: where a workspace's skills and memory, or a team
 * workspace's skills, are pushed, whether the account can push there, and
 * starting, pushing and stopping a sync.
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
vi.mock('../src/api', () => api);

const { default: WorkspaceGitSync } = await import('../src/components/WorkspaceGitSync.vue');
const { default: TeamWorkspaceGitSync } = await import('../src/components/TeamWorkspaceGitSync.vue');
const { GITHUB_RETURN_KEY } = await import('../src/utils/githubConnect');
const { GITLAB_RETURN_KEY } = await import('../src/utils/gitlabConnect');
const { toasts } = (await import('../src/composables/useToasts')).useToasts();
const { useTeamStore } = await import('../src/stores/teamStore');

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
  // A team workspace's through core's team code's target for it.
  const app = createApp({ render: () => h(props.teamId ? TeamWorkspaceGitSync : WorkspaceGitSync, props) });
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

describe('the Git Sync tab', () => {
  describe('the repository list', () => {
    const REPOS = [
      { provider: 'github', repo: 'acme/notes' },
      { provider: 'github', repo: 'acme/skills' },
      { provider: 'github', repo: 'other/acme-notes' },
      { provider: 'gitlab', repo: 'grp/sub/notes' },
    ];
    const options = (el) => [...el.querySelectorAll('[data-test="git-sync-repo-option"]')];
    const key = async (input, k) => {
      input.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }));
      await settle();
    };
    const syncWith = (repos) => api.getGitSync.mockImplementation((_, opts) => Promise.resolve(opts?.repositories ? { enabled: false, repositories: repos } : { enabled: false }));

    it('asks for the repositories after the sync, and says what to do until one is set', async () => {
      syncWith(REPOS);
      const el = await mount();
      expect(api.getGitSync).toHaveBeenCalledWith('ws1');
      expect(api.getGitSync).toHaveBeenCalledWith('ws1', { repositories: true });
      const steps = [...q(el, 'git-sync-steps').querySelectorAll('li')].map(text);
      expect(steps).toHaveLength(4);
      expect(steps[0]).toContain('Connect GitHub or GitLab');
      expect(steps[1]).toContain('Choose the repository');
      expect(steps[3]).toBe('Choose Start syncing.');
    });

    it('drops the steps once a sync is set', async () => {
      api.getGitSync.mockResolvedValue(SYNCED);
      const el = await mount();
      expect(q(el, 'git-sync-steps')).toBeNull();
    });

    it('lists them with their host on focus, narrows them as it is typed, and picks one by click', async () => {
      syncWith(REPOS);
      const el = await mount();
      const input = q(el, 'git-sync-repo');
      expect(q(el, 'git-sync-repo-menu')).toBeNull();
      expect(input.getAttribute('role')).toBe('combobox');
      expect(input.getAttribute('aria-expanded')).toBe('false');
      expect(q(el, 'git-sync-repo-host').dataset.host).toBe('github');

      input.dispatchEvent(new Event('focus'));
      await settle();
      expect(input.getAttribute('aria-expanded')).toBe('true');
      expect(options(el).map((o) => [o.dataset.provider, text(o)])).toEqual(REPOS.map((r) => [r.provider, r.repo]));
      expect(options(el)[3].querySelector('svg').getAttribute('aria-label')).toBe('GitLab');

      // Those starting with it come first.
      await type(input, 'ACME');
      expect(options(el).map(text)).toEqual(['acme/notes', 'acme/skills', 'other/acme-notes']);
      await type(input, 'notes');
      expect(options(el).map(text)).toEqual(['acme/notes', 'other/acme-notes', 'grp/sub/notes']);

      // A GitLab project names its host too.
      options(el)[2].dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }));
      await settle();
      expect(q(el, 'git-sync-repo-menu')).toBeNull();
      expect(input.value).toBe('grp/sub/notes');
      expect(q(el, 'git-sync-repo-host').dataset.host).toBe('gitlab');
      expect(text(q(el, 'git-sync-access'))).toContain('ann is connected to read only.');

      api.saveGitSync.mockResolvedValue(SYNCED);
      q(el, 'git-sync-form').dispatchEvent(new Event('submit'));
      await settle();
      expect(api.saveGitSync).toHaveBeenCalledWith('ws1', { provider: 'gitlab', repo: 'grp/sub/notes', branch: '' });
    });

    it('works from the keyboard, and closes when focus leaves it', async () => {
      syncWith(REPOS);
      const el = await mount();
      const input = q(el, 'git-sync-repo');
      await key(input, 'ArrowDown');
      expect(q(el, 'git-sync-repo-menu')).not.toBeNull();
      expect(options(el)[0].dataset.active).toBe('true');
      expect(input.getAttribute('aria-activedescendant')).toBe(options(el)[0].id);
      await key(input, 'ArrowUp');
      expect(options(el)[3].dataset.active).toBe('true');
      options(el)[1].dispatchEvent(new MouseEvent('mousemove', { bubbles: true }));
      await settle();
      expect(options(el)[1].dataset.active).toBe('true');
      await key(input, 'Enter');
      expect(input.value).toBe('acme/skills');
      expect(q(el, 'git-sync-repo-menu')).toBeNull();

      await key(input, 'Escape');
      input.dispatchEvent(new MouseEvent('click', { bubbles: true }));
      await settle();
      expect(q(el, 'git-sync-repo-menu')).not.toBeNull();
      await key(input, 'Escape');
      expect(q(el, 'git-sync-repo-menu')).toBeNull();

      input.dispatchEvent(new Event('focus'));
      await settle();
      input.dispatchEvent(new FocusEvent('focusout', { bubbles: true, relatedTarget: options(el)[0] }));
      await settle();
      expect(q(el, 'git-sync-repo-menu')).not.toBeNull();
      input.dispatchEvent(new FocusEvent('focusout', { bubbles: true, relatedTarget: null }));
      await settle();
      expect(q(el, 'git-sync-repo-menu')).toBeNull();
    });

    it('shows fifty at a time, saying how many more there are', async () => {
      syncWith(Array.from({ length: 60 }, (_, i) => ({ provider: 'github', repo: `acme/r${i}` })));
      const el = await mount();
      q(el, 'git-sync-repo').dispatchEvent(new Event('focus'));
      await settle();
      expect(options(el)).toHaveLength(50);
      expect(text(q(el, 'git-sync-repo-more'))).toBe('10 more. Keep typing to narrow the list.');
    });

    it('says when nothing matches, and that one can still be typed', async () => {
      syncWith(REPOS);
      const el = await mount();
      await type(q(el, 'git-sync-repo'), 'zzz/none');
      expect(options(el)).toHaveLength(0);
      expect(text(q(el, 'git-sync-repo-empty'))).toContain('A repository typed in full as owner/name works too.');
    });

    it('says it is loading, then how to give the account a repository', async () => {
      let answer;
      api.getGitSync.mockImplementation((_, opts) => (opts?.repositories ? new Promise((r) => { answer = r; }) : Promise.resolve({ enabled: false })));
      api.getGitHubConnection.mockResolvedValue({ ...GITHUB, installations: [] });
      const el = await mount();
      q(el, 'git-sync-repo').dispatchEvent(new Event('focus'));
      await settle();
      expect(text(q(el, 'git-sync-repo-empty'))).toBe('Loading your repositories…');
      answer({ enabled: false });
      await settle();
      expect(text(q(el, 'git-sync-repo-empty'))).toBe('Nothing to list yet. Connect GitHub or GitLab below, then come back to pick a repository.');
    });

    it('names the one host to connect, or what to give the app', async () => {
      const hint = async () => {
        const el = await mount();
        q(el, 'git-sync-repo').dispatchEvent(new Event('focus'));
        await settle();
        return text(q(el, 'git-sync-repo-empty'));
      };
      syncWith([]);
      api.getGitHubConnection.mockResolvedValue({ ...GITHUB, installations: [] });
      api.getGitLabConnection.mockResolvedValue({ enabled: false });
      expect(await hint()).toBe('Nothing to list yet. Choose Connect GitHub below and give the GitHub App a repository.');

      api.getGitHubConnection.mockResolvedValue({ enabled: false });
      api.getGitLabConnection.mockResolvedValue(GITLAB);
      expect(await hint()).toBe('Nothing to list yet. Choose Connect GitLab below to allow pushing.');

      api.getGitHubConnection.mockResolvedValue(GITHUB);
      api.getGitLabConnection.mockResolvedValue({ ...GITLAB, canWrite: true });
      expect(await hint()).toContain('give the GitHub App a repository with Manage on GitHub');
    });

    it('lists none when they cannot be read, keeping the field to type in', async () => {
      api.getGitSync.mockImplementation((_, opts) => (opts?.repositories ? Promise.reject(new Error('down')) : Promise.resolve({ enabled: false })));
      const el = await mount();
      q(el, 'git-sync-repo').dispatchEvent(new Event('focus'));
      await settle();
      expect(options(el)).toHaveLength(0);
      expect(messages()).not.toContain('down');
      await type(q(el, 'git-sync-repo'), 'acme/notes');
      expect(q(el, 'git-sync-save').disabled).toBe(false);
    });

    it('asks for a team workspace\'s with the member\'s own connections', async () => {
      api.getTeamGitSync.mockResolvedValue({ enabled: false, repositories: REPOS });
      const el = await mount({ teamId: 'tm1', teamWorkspaceId: 'tw1' });
      expect(api.getTeamGitSync).toHaveBeenCalledWith('tm1', 'tw1', { repositories: true });
      q(el, 'git-sync-repo').dispatchEvent(new Event('focus'));
      await settle();
      expect(options(el)).toHaveLength(4);
    });
  });

  it('starts a sync to a GitHub repository the app is installed on', async () => {
    api.getGitSync.mockResolvedValue({ enabled: false });
    api.saveGitSync.mockResolvedValue(SYNCED);
    const el = await mount();
    expect(q(el, 'git-sync-status')).toBeNull();
    expect(q(el, 'git-sync-save').disabled).toBe(true);
    expect(q(el, 'git-sync-github')).toBeNull();
    // Before a repository is named, each host's connection.
    const rows = () => [...el.querySelectorAll('[data-test="git-sync-access"]')];
    expect(rows().map((r) => r.dataset.provider)).toEqual(['github', 'gitlab']);
    expect(text(rows()[0])).toContain('The GitHub App is on Acme.');
    expect(text(rows()[1])).toContain('ann is connected to read only.');

    await type(q(el, 'git-sync-repo'), 'other/notes');
    expect(rows()).toHaveLength(1);
    expect(text(q(el, 'git-sync-access'))).toContain('Install the GitHub App on the repository\'s owner');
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
    const row = q(el, 'git-sync-access').nextElementSibling;
    expect(row.dataset.provider).toBe('gitlab');
    expect(text(el)).toContain("a GitLab project's path on gitlab.example can have subgroups");
    const link = row.querySelector('[data-test="git-sync-connect"]');
    expect(link.getAttribute('href')).toBe(GITLAB.writeAuthorizeUrl);
    link.addEventListener('click', (e) => e.preventDefault());
    link.click();
    expect(sessionStorage.getItem(GITLAB_RETURN_KEY)).toBe('/workspaces/ws1/settings?tab=git');
  });

  it('takes a path with a subgroup for a GitLab project, naming the account that pushes or asking to connect one', async () => {
    api.getGitSync.mockResolvedValue({ enabled: false });
    api.getGitLabConnection.mockResolvedValueOnce({ ...GITLAB, canWrite: true });
    api.saveGitSync.mockResolvedValue(SYNCED);
    let el = await mount();
    await type(q(el, 'git-sync-repo'), 'grp/sub/notes');
    expect(q(el, 'git-sync-repo-host').dataset.host).toBe('gitlab');
    expect(text(q(el, 'git-sync-access'))).toBe('Pushes as ann on gitlab.example.');
    expect(q(el, 'git-sync-connect')).toBeNull();
    q(el, 'git-sync-form').dispatchEvent(new Event('submit'));
    await settle();
    expect(api.saveGitSync).toHaveBeenCalledWith('ws1', { provider: 'gitlab', repo: 'grp/sub/notes', branch: '' });

    api.getGitLabConnection.mockResolvedValueOnce({ ...GITLAB, username: '' });
    el = await mount();
    await type(q(el, 'git-sync-repo'), 'grp/sub/notes');
    expect(text(q(el, 'git-sync-access'))).toBe('Connect GitLab on gitlab.example to push.Connect GitLab');
  });

  it('says when the server cannot reach either host', async () => {
    api.getGitSync.mockResolvedValue({ enabled: false });
    api.getGitHubConnection.mockRejectedValue(new Error('down'));
    api.getGitLabConnection.mockRejectedValue(new Error('down'));
    const el = await mount();
    expect(el.querySelectorAll('[data-test="git-sync-access"]')).toHaveLength(1);
    expect(text(q(el, 'git-sync-access'))).toBe('This server has no GitHub App, so it cannot push to GitHub.');
    expect(text(el)).toContain('owner/name');
  });

  it('offers only the host an admin set up', async () => {
    api.getGitSync.mockResolvedValue({ enabled: false });
    api.getGitHubConnection.mockResolvedValue({ enabled: false });
    const el = await mount();
    expect(el.querySelectorAll('[data-test="git-sync-access"]')).toHaveLength(1);
    expect(text(q(el, 'git-sync-access'))).toContain('ann is connected to read only.');
    // A typed owner/name goes to the only host there is.
    await type(q(el, 'git-sync-repo'), 'grp/notes');
    expect(q(el, 'git-sync-repo-host').dataset.host).toBe('gitlab');

    api.getGitLabConnection.mockResolvedValue({ enabled: false });
    api.getGitHubConnection.mockResolvedValue({ ...GITHUB, installations: [] });
    const other = await mount();
    expect(other.querySelectorAll('[data-test="git-sync-access"]')).toHaveLength(1);
    expect(text(q(other, 'git-sync-access'))).toContain('Install the GitHub App on your account or organization');
    // Not offered, a subgroup path still goes to GitHub, which refuses it.
    await type(q(other, 'git-sync-repo'), 'grp/sub/notes');
    expect(q(other, 'git-sync-repo-host').dataset.host).toBe('github');
  });

  it('keeps the host a sync uses after it is no longer set up', async () => {
    api.getGitSync.mockResolvedValue({ ...SYNCED, provider: 'gitlab', repo: 'grp/notes' });
    api.getGitLabConnection.mockResolvedValue({ enabled: false });
    const el = await mount();
    expect(q(el, 'git-sync-repo-host').dataset.host).toBe('gitlab');
    expect(text(q(el, 'git-sync-access'))).toBe('This server cannot connect to GitLab, so it cannot push there.');
  });

  it('keeps GitHub for a sync there after its app is gone', async () => {
    api.getGitSync.mockResolvedValue(SYNCED);
    api.getGitHubConnection.mockResolvedValue({ enabled: false });
    const el = await mount();
    await type(q(el, 'git-sync-repo'), 'grp/other');
    expect(q(el, 'git-sync-repo-host').dataset.host).toBe('github');
    expect(text(q(el, 'git-sync-access'))).toBe('This server has no GitHub App, so it cannot push to GitHub.');
  });

  it('names a listed repository\'s host when it is typed in full', async () => {
    api.getGitSync.mockImplementation((_, opts) => Promise.resolve(opts?.repositories
      ? { enabled: false, repositories: [{ provider: 'gitlab', repo: 'Grp/Notes' }] } : { enabled: false }));
    const el = await mount();
    await type(q(el, 'git-sync-repo'), 'grp/notes');
    expect(q(el, 'git-sync-repo-host').dataset.host).toBe('gitlab');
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

describe('the Git Sync buttons', () => {
  it('sit in the settings card\'s footer band, as Update Workspace does, primary last', async () => {
    api.getGitSync.mockResolvedValue(SYNCED);
    const el = await mount();
    const band = q(el, 'git-sync-actions');
    expect(band.className).toContain('sm:justify-end');
    expect(band.className).toContain('sm:-mx-8');
    expect(band.className).toContain('sm:-mb-8');
    expect([...band.querySelectorAll('button')].map((b) => b.dataset.test)).toEqual(['git-sync-stop', 'git-sync-save']);
    expect(band.previousElementSibling.contains(q(el, 'git-sync-status'))).toBe(true);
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

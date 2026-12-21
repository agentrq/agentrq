// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// A team workspace's mission and self-learning strategy, on the General tab
// of its settings page: edited, or copied from a member's workspace.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createApp, defineComponent, h, nextTick, ref } from 'vue';
import { createPinia, setActivePinia } from 'pinia';
import { createRouter, createMemoryHistory } from 'vue-router';

vi.mock('../../../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
}))
vi.mock('../api', async (importOriginal) => ({
  ...(await importOriginal()),
  getTeam: vi.fn(),
  fetchTeamWorkspaces: vi.fn(),
  getTeamWorkspace: vi.fn(),
  setTeamWorkspace: vi.fn(),
}));

import * as api from '../../../src/api';
import * as teamApi from '../api';
import { useTeamStore } from '../teamStore';
import { useToasts } from '../../../src/composables/useToasts';
import TeamWorkspaceTexts from '../components/TeamWorkspaceTexts.vue';

const flush = async () => {
  for (let i = 0; i < 3; i += 1) {
    await new Promise((resolve) => setTimeout(resolve, 0));
    await nextTick();
  }
};

let app;
let el;
// The team workspace on screen, which a test may change.
let shown;

async function mount(teamWorkspaceId = 't1') {
  el = document.createElement('div');
  document.body.appendChild(el);
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:rest(.*)*', component: { render: () => null } }] });
  await router.push(`/teams/tm1/team-workspaces/${teamWorkspaceId}/settings`);
  await router.isReady();
  const pinia = createPinia();
  setActivePinia(pinia);
  useTeamStore().upsert({ id: 'tm1', name: 'Core', version: 3 });
  await useTeamStore().loadWorkspaces('tm1');
  shown = ref(teamWorkspaceId);
  app = createApp(defineComponent({ render: () => h(TeamWorkspaceTexts, { teamId: 'tm1', teamWorkspaceId: shown.value }) })).use(pinia).use(router);
  app.mount(el);
  await flush();
}

const $ = (sel) => el.querySelector(sel);
const toasts = () => useToasts().toasts.value.map((t) => t.message);

beforeEach(() => {
  vi.clearAllMocks();
  teamApi.fetchTeamWorkspaces.mockResolvedValue({ workspaces: [
    { id: 'w1', name: 'api', sharedName: 'api', teamWorkspaceId: 't1', owner: { name: 'Alice' } },
    { id: 'w2', name: 'api', sharedName: 'api', teamWorkspaceId: 't1', owner: { name: 'Bob' } },
  ] });
  teamApi.getTeamWorkspace.mockResolvedValue({ id: 't1', name: 'api', mission: 'Ship.', selfLearningLoopNote: 'Learn.' });
});

afterEach(() => {
  app?.unmount();
  el?.remove();
  useToasts().toasts.value.splice(0);
});

describe('team workspace texts', () => {
  it('reads them, and saves them against the team\'s version', async () => {
    await mount();
    expect(teamApi.getTeamWorkspace).toHaveBeenCalledWith('tm1', 't1');
    expect($('#tw-mission').value).toBe('Ship.');
    expect($('#tw-note').value).toBe('Learn.');
    expect(el.textContent).toContain('Every workspace shared into api');
    expect([...$('[data-test=tw-from]').options].map((o) => o.textContent)).toEqual(['Copy from a workspace…', "Alice's api", "Bob's api"]);

    const mission = $('#tw-mission');
    mission.value = 'Ship faster.';
    mission.dispatchEvent(new Event('input'));
    const note = $('#tw-note');
    note.value = 'Learn more.';
    note.dispatchEvent(new Event('input'));
    teamApi.setTeamWorkspace.mockResolvedValue({ mission: 'Ship faster.', selfLearningLoopNote: 'Learn more.', version: 4 });
    $('[data-test=tw-save]').click();
    await flush();
    expect(teamApi.setTeamWorkspace).toHaveBeenCalledWith('tm1', 't1', 3, { mission: 'Ship faster.', selfLearningLoopNote: 'Learn more.', fromWorkspaceId: '' });
    expect(useTeamStore().getTeam('tm1').version).toBe(4);
    expect(toasts()).toContain('Saved api');
  });

  it('saves from the settings card\'s footer band, as Update Workspace does', async () => {
    await mount();
    const band = $('[data-test=tw-actions]');
    expect(band.className).toContain('sm:justify-end');
    expect(band.className).toContain('sm:-mb-8');
    expect([...band.querySelectorAll('button')].map((b) => b.dataset.test)).toEqual(['tw-save']);
  });

  it('copies both from a member\'s workspace', async () => {
    await mount();
    expect($('[data-test=tw-copy]').disabled).toBe(true);
    const from = $('[data-test=tw-from]');
    from.value = 'w2';
    from.dispatchEvent(new Event('change'));
    await flush();
    teamApi.setTeamWorkspace.mockResolvedValue({ name: 'api', mission: "Bob's.", selfLearningLoopNote: "Bob's note.", version: 4 });
    $('[data-test=tw-copy]').click();
    await flush();
    expect(teamApi.setTeamWorkspace.mock.calls[0][3].fromWorkspaceId).toBe('w2');
    expect($('#tw-mission').value).toBe("Bob's.");
    expect(toasts()).toContain('Copied into api');
  });

  it('offers no copy when nothing is shared into it, and reads another when shown', async () => {
    teamApi.getTeamWorkspace.mockResolvedValue({});
    await mount('t9');
    expect($('[data-test=tw-from]')).toBe(null);
    expect($('#tw-mission').value).toBe('');
    expect(el.textContent).toContain('Every workspace shared into this team workspace gives');
    teamApi.getTeamWorkspace.mockResolvedValue({ id: 't1', name: 'api', mission: 'Ship.' });
    shown.value = 't1';
    await flush();
    expect(teamApi.getTeamWorkspace).toHaveBeenLastCalledWith('tm1', 't1');
    expect($('#tw-mission').value).toBe('Ship.');
  });

  it('reads it again after someone else\'s change, and says why a read fails', async () => {
    teamApi.getTeam.mockResolvedValue({ id: 'tm1', name: 'Core', version: 9 });
    await mount();
    const reads = teamApi.getTeamWorkspace.mock.calls.length;
    teamApi.setTeamWorkspace.mockRejectedValue(Object.assign(new Error('changed'), { status: 409, conflict: true, version: 9 }));
    $('[data-test=tw-save]').click();
    await flush();
    expect(teamApi.getTeamWorkspace).toHaveBeenCalledTimes(reads + 1);

    teamApi.setTeamWorkspace.mockRejectedValue(new Error('boom'));
    $('[data-test=tw-save]').click();
    await flush();
    expect(teamApi.getTeamWorkspace).toHaveBeenCalledTimes(reads + 1);
    expect(toasts()).toContain('boom');

    app.unmount();
    teamApi.getTeamWorkspace.mockRejectedValue(new Error('gone'));
    await mount();
    expect(toasts()).toContain('gone');
  });
});

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// A team's team workspaces on Team settings › Workspaces: each one's mission
// and self-learning strategy, edited or copied from a member's workspace.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createApp, defineComponent, h, nextTick } from 'vue';
import { createPinia, setActivePinia } from 'pinia';
import { createRouter, createMemoryHistory } from 'vue-router';

vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  getTeam: vi.fn(),
  fetchTeamWorkspaces: vi.fn(),
  getTeamWorkspace: vi.fn(),
  setTeamWorkspace: vi.fn(),
}));

import * as api from '../src/api';
import { useTeamStore } from '../src/stores/teamStore';
import { useToasts } from '../src/composables/useToasts';
import TeamWorkspaceTexts from '../src/components/TeamWorkspaceTexts.vue';

const flush = async () => {
  for (let i = 0; i < 3; i += 1) {
    await new Promise((resolve) => setTimeout(resolve, 0));
    await nextTick();
  }
};

let app;
let el;

async function mount(teamId = 'tm1') {
  el = document.createElement('div');
  document.body.appendChild(el);
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:rest(.*)*', component: { render: () => null } }] });
  await router.push(`/teams/${teamId}/settings`);
  await router.isReady();
  const pinia = createPinia();
  setActivePinia(pinia);
  useTeamStore().upsert({ id: 'tm1', name: 'Core', version: 3 });
  app = createApp(defineComponent({ render: () => h(TeamWorkspaceTexts, { teamId }) })).use(pinia).use(router);
  app.mount(el);
  await flush();
}

const $ = (sel) => el.querySelector(sel);
const toasts = () => useToasts().toasts.value.map((t) => t.message);
async function open() {
  const d = $('[data-test=team-workspace]');
  d.open = true;
  d.dispatchEvent(new Event('toggle'));
  await flush();
}

beforeEach(() => {
  vi.clearAllMocks();
  api.fetchTeamWorkspaces.mockResolvedValue({ workspaces: [
    { id: 'w1', name: 'api', sharedName: 'api', teamWorkspaceId: 't1', owner: { name: 'Alice' } },
    { id: 'w2', name: 'api', sharedName: 'api', teamWorkspaceId: 't1', owner: { name: 'Bob' } },
  ] });
  api.getTeamWorkspace.mockResolvedValue({ id: 't1', mission: 'Ship.', selfLearningLoopNote: 'Learn.' });
});

afterEach(() => {
  app?.unmount();
  el?.remove();
  useToasts().toasts.value.splice(0);
});

describe('team workspace texts', () => {
  it('lists the team workspaces, or says none is shared', async () => {
    api.fetchTeamWorkspaces.mockResolvedValue({ workspaces: [] });
    await mount();
    expect($('[data-test=texts-empty]')).not.toBe(null);
    app.unmount();
    api.fetchTeamWorkspaces.mockRejectedValue(new Error('offline'));
    await mount();
    expect(toasts()).toContain('offline');
  });

  it('reads one when opened, and saves it against the team\'s version', async () => {
    await mount();
    expect($('summary').textContent).toBe('api');
    await open();
    expect(api.getTeamWorkspace).toHaveBeenCalledWith('tm1', 't1');
    expect($('[data-test=tw-mission]').value).toBe('Ship.');
    expect($('[data-test=tw-note]').value).toBe('Learn.');
    expect([...$('[data-test=tw-from]').options].map((o) => o.textContent)).toEqual(['Copy from a workspace…', "Alice's api", "Bob's api"]);

    const mission = $('[data-test=tw-mission]');
    mission.value = 'Ship faster.';
    mission.dispatchEvent(new Event('input'));
    api.setTeamWorkspace.mockResolvedValue({ mission: 'Ship faster.', selfLearningLoopNote: 'Learn.', version: 4 });
    $('[data-test=tw-save]').click();
    await flush();
    expect(api.setTeamWorkspace).toHaveBeenCalledWith('tm1', 't1', 3, { mission: 'Ship faster.', selfLearningLoopNote: 'Learn.', fromWorkspaceId: '' });
    expect(useTeamStore().getTeam('tm1').version).toBe(4);
    expect(toasts()).toContain('Saved api');
  });

  it('copies both from a member\'s workspace', async () => {
    await mount();
    await open();
    expect($('[data-test=tw-copy]').disabled).toBe(true);
    const from = $('[data-test=tw-from]');
    from.value = 'w2';
    from.dispatchEvent(new Event('change'));
    await flush();
    api.setTeamWorkspace.mockResolvedValue({ mission: "Bob's.", selfLearningLoopNote: "Bob's note.", version: 4 });
    $('[data-test=tw-copy]').click();
    await flush();
    expect(api.setTeamWorkspace.mock.calls[0][3].fromWorkspaceId).toBe('w2');
    expect($('[data-test=tw-mission]').value).toBe("Bob's.");
    expect(toasts()).toContain('Copied into api');
  });

  it('reads it again after someone else\'s change, and says why a read fails', async () => {
    api.getTeam.mockResolvedValue({ id: 'tm1', name: 'Core', version: 9 });
    await mount();
    await open();
    const reads = api.getTeamWorkspace.mock.calls.length;
    api.setTeamWorkspace.mockRejectedValue(Object.assign(new Error('changed'), { status: 409, conflict: true, version: 9 }));
    $('[data-test=tw-save]').click();
    await flush();
    expect(api.getTeamWorkspace).toHaveBeenCalledTimes(reads + 1);

    api.setTeamWorkspace.mockRejectedValue(new Error('boom'));
    $('[data-test=tw-save]').click();
    await flush();
    expect(api.getTeamWorkspace).toHaveBeenCalledTimes(reads + 1);
    expect(toasts()).toContain('boom');

    app.unmount();
    api.getTeamWorkspace.mockRejectedValue(new Error('gone'));
    await mount();
    await open();
    expect(toasts()).toContain('gone');
  });

  it('keeps unsaved edits when a panel is closed and opened again', async () => {
    await mount();
    await open();
    const reads = api.getTeamWorkspace.mock.calls.length;
    const mission = $('[data-test=tw-mission]');
    mission.value = 'Draft.';
    mission.dispatchEvent(new Event('input'));
    const d = $('[data-test=team-workspace]');
    d.open = false;
    d.dispatchEvent(new Event('toggle'));
    await open();
    expect(api.getTeamWorkspace).toHaveBeenCalledTimes(reads);
    expect($('[data-test=tw-mission]').value).toBe('Draft.');
  });
});

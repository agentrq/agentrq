// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An add-on's skill group, not the team's: the Skills tab draws it above
 * "Your skills" with its action on each of the workspace's own skills, reads
 * it again on its live events and its changes, and the slash menu offers its
 * skills with its icon. Teams' skills (addons/teams/skillGroup.js) are one
 * more group; their own tests are addons/teams/test/teamWorkspaceSkills.test.js.
 */
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { createApp, defineComponent, h } from 'vue';
import { createPinia } from 'pinia';
import { createMemoryHistory, createRouter } from 'vue-router';

const api = vi.hoisted(() => ({
  fetchUser: vi.fn(() => Promise.resolve({ addons: ['pins'] })),
  fetchWorkspaces: vi.fn(() => Promise.resolve({ workspaces: [] })),
  searchWorkspaceSkills: vi.fn(() => Promise.resolve({ skills: [{ name: 'review', workspaceEnabled: true }] })),
  // Shared into no team workspace: the team's group stays hidden.
  listWorkspaceTeamSkills: vi.fn(() => Promise.resolve({ skills: [], teamWorkspaces: [] })),
  getGitLabConnection: vi.fn(() => Promise.resolve({ host: 'gitlab.com', enabled: false })),
  getGitHubConnection: vi.fn(() => Promise.resolve({ enabled: false, installations: [] })),
}));
vi.mock('../src/api', () => api);
let onEvent = null;
vi.mock('../src/useEventBus', async () => {
  const { ref } = await import('vue');
  return { useEventBus: () => ({ connect: () => {}, disconnect: () => {}, onEvent: (fn) => { onEvent = fn; }, isConnected: ref(false) }) };
});

const loadPins = vi.fn(() => Promise.resolve({ pinned: ['deploy'] }));
const PinsGroup = defineComponent({
  props: { workspaceId: String, group: Object },
  emits: ['update', 'changed'],
  setup: (p, { emit }) => () => h('div', { 'data-test': 'pins-group' }, [
    `${p.workspaceId}: ${p.group.pinned.join(', ')}`,
    h('button', { 'data-test': 'pins-update', onClick: () => emit('update', { pinned: [...p.group.pinned, 'more'] }) }),
    h('button', { 'data-test': 'pins-changed', onClick: () => emit('changed') }),
  ]),
});
const PinAction = defineComponent({
  props: { workspaceId: String, skill: Object, group: Object },
  emits: ['changed'],
  setup: (p, { emit }) => () => h('button', { 'data-test': 'pin-action', onClick: () => emit('changed') }, `pin ${p.skill.name}`),
});
vi.mock('../addons/index.js', () => ({
  default: [{
    name: 'pins',
    skillGroups: [{
      name: 'pins',
      load: (id) => loadPins(id),
      shown: (g) => g.pinned.length > 0,
      component: PinsGroup,
      cardAction: PinAction,
      commands: (g) => g.pinned.map((name) => ({ name, skill: true, icon: 'M2 2', iconLabel: 'Pinned skill' })),
      events: /^pins\./,
    }],
  }],
}));

const { default: SkillsPanel } = await import('../src/components/SkillsPanel.vue');
const { useSkillCommands } = await import('../src/composables/useSlashCommands');

const settle = () => new Promise((r) => setTimeout(r, 30));
const text = (n) => (n?.textContent ?? '').replace(/\s+/g, ' ').trim();
let app;

async function mount() {
  app?.unmount();
  document.body.innerHTML = '';
  const el = document.createElement('div');
  document.body.append(el);
  app = createApp({ render: () => h(SkillsPanel, { workspaceId: 'ws1' }) });
  app.use(createPinia());
  app.use(createRouter({ history: createMemoryHistory(), routes: [{ path: '/:any(.*)*', component: { render: () => null } }] }));
  app.mount(el);
  await settle();
  return el;
}

beforeEach(() => vi.clearAllMocks());

describe('an add-on\'s skill group', () => {
  it('is drawn above your skills, with its action on each', async () => {
    const el = await mount();
    expect(text(el.querySelector('[data-test=pins-group]'))).toBe('ws1: deploy');
    expect(text(el)).toContain('Your skills');
    expect(text(el.querySelector('[data-test=pin-action]'))).toBe('pin review');
    // The team's group, shared into no team workspace, is not.
    expect(el.querySelector('[data-test=skill-card-give]')).toBeNull();
  });

  it('takes the group it is handed, and reads every list again on a change, its own, its action\'s, or a live event', async () => {
    const el = await mount();
    el.querySelector('[data-test=pins-update]').click();
    await settle();
    expect(text(el.querySelector('[data-test=pins-group]'))).toBe('ws1: deploy, more');
    const reads = () => [api.searchWorkspaceSkills.mock.calls.length, loadPins.mock.calls.length];
    const [skills, pins] = reads();
    el.querySelector('[data-test=pins-changed]').click();
    await settle();
    el.querySelector('[data-test=pin-action]').click();
    await settle();
    onEvent({ type: 'pins.changed' });
    onEvent({ type: 'other.changed' });
    onEvent({});
    await settle();
    expect(reads()).toEqual([skills + 3, pins + 3]);
  });

  it('offers its skills in the slash menu with its icon, after the workspace\'s own', async () => {
    const commands = useSkillCommands('ws1');
    await settle();
    expect(commands.value).toEqual([
      { name: 'review', description: '', skill: true },
      { name: 'deploy', skill: true, icon: 'M2 2', iconLabel: 'Pinned skill' },
    ]);
  });
});

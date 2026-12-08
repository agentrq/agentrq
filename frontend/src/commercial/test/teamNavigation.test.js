// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// What Team Projects adds to a team's navigation through src/edition.js: the
// sidebar's Projects, the bar that is not read-only on its pages, and the
// team switch that keeps them.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createApp, defineComponent, h, nextTick } from 'vue';
import { createPinia, setActivePinia } from 'pinia';
import { createRouter, createMemoryHistory } from 'vue-router';

vi.mock('../../api', async (importOriginal) => ({
  ...(await importOriginal()),
  listTeams: vi.fn(),
  listMyInvitations: vi.fn(),
  getTeam: vi.fn(),
  fetchTeamWorkspaces: vi.fn(),
  fetchWorkspaces: vi.fn(),
}));

import * as api from '../../api';
import { TIMELINE } from '../utils/projectGlyphs';
import { useTeamStore, rememberTeam } from '../../stores/teamStore';
import { switchTarget } from '../../composables/useTeamMode';
import TeamSidebar from '../../components/TeamSidebar.vue';
import TeamModeBar from '../../components/TeamModeBar.vue';

const flush = async () => {
  for (let i = 0; i < 3; i += 1) {
    await new Promise((resolve) => setTimeout(resolve, 0));
    await nextTick();
  }
};

let app;
let el;
let router;

async function mount(component, { path = '/', props = {} } = {}) {
  el = document.createElement('div');
  document.body.appendChild(el);
  router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:rest(.*)*', component: { render: () => null } }],
  });
  await router.push(path);
  await router.isReady();
  const pinia = createPinia();
  setActivePinia(pinia);
  const Host = defineComponent({ render: () => h(component, props) });
  app = createApp(Host).use(pinia).use(router);
  app.directive('click-outside', {});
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

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  vi.clearAllMocks();
  api.listTeams.mockResolvedValue({ teams: [] });
  api.listMyInvitations.mockResolvedValue({ invitations: [] });
});

afterEach(() => {
  app?.unmount();
  app = null;
  el?.remove();
  document.body.innerHTML = '';
});

describe('a team\'s Projects in the navigation', () => {
  it('shows Projects, lit on a project\'s page, and hides it where the server has projects off', async () => {
    api.fetchTeamWorkspaces.mockResolvedValue({ workspaces: [] });
    await mount(TeamSidebar, { path: '/teams/tm1/projects/p1', props: { showTooltip: vi.fn(), hideTooltip: vi.fn() } });
    const projects = () => $$('[data-test=team-sidebar] > a').find((a) => text(a) === 'Projects');
    expect(projects().classList.contains('bg-gray-200')).toBe(true);
    // Work laid out over time, on the projects icons' 16px grid and 1px line.
    expect(projects().querySelector('svg').getAttribute('viewBox')).toBe('0 0 16 16');
    expect(projects().querySelector('svg').getAttribute('stroke-width')).toBe('1');
    expect(projects().querySelector('path').getAttribute('d')).toBe(TIMELINE);
    const tasks = $$('[data-test=team-sidebar] > a').find((a) => text(a) === 'Tasks');
    expect(tasks.querySelector('svg').getAttribute('viewBox')).toBe('0 0 24 24');
    // An issue's page is a part of Projects too.
    await router.push('/teams/tm1/issues/PLT-12');
    await flush();
    expect(projects().classList.contains('bg-gray-200')).toBe(true);

    useTeamStore().teams = [{ id: 'tm1', name: 'Core', version: 1, projectsEnabled: false }];
    await flush();
    expect(projects()).toBe(undefined);
    expect($$('[data-test=team-sidebar] > a').map(text)).toEqual(['Tasks', 'Pano']);
  });

  it('drops "(read-only)" from the bar on the Projects and issue pages only, which members change', async () => {
    rememberTeam('tm1');
    await mount(TeamModeBar, { path: '/teams/tm1/projects', props: { name: 'Core' } });
    expect(text($('[data-test=team-mode-bar]'))).toBe('Viewing Core Manage Back to Me');
    expect($('[data-test=team-bar-read-only]')).toBe(null);
    await router.push('/teams/tm1/projects/p1');
    await flush();
    expect($('[data-test=team-bar-read-only]')).toBe(null);
    await router.push('/teams/tm1/issues/PLT-12');
    await flush();
    expect($('[data-test=team-bar-read-only]')).toBe(null);
    await router.push('/teams/tm1/projectsx');
    await flush();
    expect(text($('[data-test=team-bar-read-only]'))).toBe('(read-only)');
  });
});
describe('the team switch on the Projects pages', () => {
  const route = (path) => ({ path, params: {}, query: {} });

  it('keeps Projects from team to team, and leaves them for Me, which has none', () => {
    expect(switchTarget(route('/teams/tm1/projects/p1'), 'tm2')).toEqual({ path: '/teams/tm2/projects' });
    expect(switchTarget(route('/teams/tm1/projects'), 'tm2')).toEqual({ path: '/teams/tm2/projects' });
    expect(switchTarget(route('/teams/tm1/projects/p1'), '').path).not.toContain('projects');
    expect(switchTarget(route('/teams/tm1/issues/PLT-1'), 'tm2')).toEqual({ path: '/teams/tm2/projects' });
  });
});

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Pano docs shared with a team: the owner's switch on a doc, and the team's
// Pano a teammate reads them on, read-only. Mounted for real, against a
// mocked API.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createApp, defineComponent, h, nextTick } from 'vue';
import { createPinia, setActivePinia } from 'pinia';
import { createRouter, createMemoryHistory, RouterView } from 'vue-router';

vi.mock('../../../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
}))
vi.mock('../api', async (importOriginal) => ({
  ...(await importOriginal()),
  listTeams: vi.fn(),
  getTeam: vi.fn(),
  listPanoShares: vi.fn(),
  sharePanoDoc: vi.fn(),
  unsharePanoDoc: vi.fn(),
  listTeamPanoDocs: vi.fn(),
  getTeamPanoDoc: vi.fn(),
}));

import * as api from '../../../src/api';
import * as teamApi from '../api';
import { useTeamStore } from '../teamStore';
import { useToasts } from '../../../src/composables/useToasts';
import { notifyWebMCPChange } from '../../../src/composables/useWebMCPChanges';
import PanoSharing from '../components/PanoSharing.vue';
import TeamPanoShare from '../components/TeamPanoShare.vue';
import TeamPanoView from '../views/TeamPanoView.vue';
import TeamPanoDocView from '../views/TeamPanoDocView.vue';

const flush = async () => {
  for (let i = 0; i < 3; i += 1) {
    await new Promise((resolve) => setTimeout(resolve, 0));
    await nextTick();
  }
};

const failure = (status, message = 'nope') => Object.assign(new Error(message), { status });
const conflict = () => Object.assign(new Error('someone changed this team'), { status: 409, conflict: true, version: 9 });

let app;
let router;

async function mount(component, { path = '/', teams = [], props = {} } = {}) {
  const el = document.createElement('div');
  document.body.appendChild(el);
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/teams/:teamId/pano/:docId', component },
      { path: '/:rest(.*)*', component },
    ],
  });
  await router.push(path);
  await router.isReady();
  const pinia = createPinia();
  setActivePinia(pinia);
  useTeamStore().teams = teams.map((t) => ({ ...t }));
  const Host = defineComponent({ render: () => h(RouterView, null, { default: ({ Component }) => Component && h(Component, props) }) });
  app = createApp(Host).use(pinia).use(router);
  app.mount(el);
  await flush();
  return el;
}

const $ = (sel) => document.body.querySelector(sel);
const $$ = (sel) => [...document.body.querySelectorAll(sel)];
const text = (node) => node?.textContent.replace(/\s+/g, ' ').trim();
const click = async (node) => {
  node.click();
  await flush();
};
const here = () => router.currentRoute.value;
const toasts = () => useToasts().toasts.value.map((t) => t.message);

beforeEach(() => {
  localStorage.clear();
  vi.clearAllMocks();
  useToasts().toasts.value = [];
  teamApi.listTeams.mockResolvedValue({ teams: [] });
});

afterEach(() => {
  app?.unmount();
  app = null;
  document.body.innerHTML = '';
});

describe('sharing a Pano doc', () => {
  const core = { id: 'tm1', name: 'Core', version: 3 };
  const docs = { id: 'tm2', name: 'Docs', version: 1 };

  // Teams' part of a doc on its page (index.js's panoDocParts).
  it('offers the doc to your teams, and only when you are in one', async () => {
    teamApi.listPanoShares.mockResolvedValue({ shares: [{ teamId: 'tm1' }] });
    await mount(TeamPanoShare, { props: { doc: { id: 'd1', title: 'Release plan' } } });
    expect($('[data-test=pano-share]')).toBeNull();
    expect(teamApi.listPanoShares).not.toHaveBeenCalled();
    app.unmount();
    document.body.innerHTML = '';

    await mount(TeamPanoShare, { teams: [core], props: { doc: { id: 'd1', title: 'Release plan' } } });
    expect(teamApi.listPanoShares).toHaveBeenCalledWith('d1');
    expect(text($('[data-test=pano-share]'))).toContain('Share with a team');
    const toggle = $('[data-test=pano-share-switch]');
    expect(toggle.getAttribute('aria-label')).toBe('Share Release plan with Core');
    expect(toggle.getAttribute('aria-checked')).toBe('true');
  });

  const share = (shares, teams = [core, docs]) => {
    teamApi.listPanoShares.mockResolvedValue(shares);
    return mount(PanoSharing, { teams, props: { docId: 'd1', title: 'Plan' } });
  };
  const row = (label) => $$('[data-test=pano-share-row]').find((r) => text(r).startsWith(label));
  const toggle = (label) => row(label).querySelector('[data-test=pano-share-switch]');

  it('lists your teams, the ones it is shared with on', async () => {
    await share({ shares: [{ teamId: 'tm1' }] });
    expect(teamApi.listPanoShares).toHaveBeenCalledWith('d1');
    expect($$('[data-test=pano-share-row]').length).toBe(2);
    expect(toggle('Core').getAttribute('aria-checked')).toBe('true');
    expect(toggle('Docs').getAttribute('aria-checked')).toBe('false');
    expect(toggle('Core').getAttribute('aria-label')).toBe('Share Plan with Core');
  });

  it('reads an answer with no shares as none, and names a team it does not know by nothing', async () => {
    await share(null, [{ id: 'tm3' }]);
    const only = $('[data-test=pano-share-switch]');
    expect(only.getAttribute('aria-checked')).toBe('false');
    expect(only.getAttribute('aria-label')).toBe('Share Plan with ');
  });

  it('shares against the team version, and moves to the one the answer names', async () => {
    teamApi.sharePanoDoc.mockResolvedValue({ teamId: 'tm1', version: 4 });
    await share({ shares: [] });
    await click(toggle('Core'));
    expect(teamApi.sharePanoDoc).toHaveBeenCalledWith('d1', 'tm1', 3);
    expect(useTeamStore().getTeam('tm1').version).toBe(4);
    expect(toggle('Core').getAttribute('aria-checked')).toBe('true');
    expect(toasts()).toContain('Shared Plan with Core');
  });

  it('says why a share failed, and stays off', async () => {
    teamApi.sharePanoDoc.mockRejectedValue(failure(500, 'Share failed'));
    await share({ shares: [] });
    await click(toggle('Core'));
    expect(toasts()).toEqual(['Share failed']);
    expect(toggle('Core').getAttribute('aria-checked')).toBe('false');
    expect(toggle('Core').disabled).toBe(false);
  });

  it('reads the team and the shares again when someone changed the team first', async () => {
    teamApi.sharePanoDoc.mockRejectedValue(conflict());
    teamApi.getTeam.mockResolvedValue({ ...core, version: 9 });
    await share({ shares: [] });
    teamApi.listPanoShares.mockResolvedValue({ shares: [{ teamId: 'tm1' }] });
    await click(toggle('Core'));
    expect(toasts()).toEqual(['Someone changed this team, refreshed']);
    expect(useTeamStore().getTeam('tm1').version).toBe(9);
    expect(teamApi.listPanoShares).toHaveBeenCalledTimes(2);
    expect(toggle('Core').getAttribute('aria-checked')).toBe('true');
  });

  it('asks before it stops sharing, and stops at once on yes', async () => {
    teamApi.unsharePanoDoc.mockResolvedValue({ version: 5 });
    await share({ shares: [{ teamId: 'tm1' }] });
    await click(toggle('Core'));
    expect(document.body.textContent).toContain('Teammates in Core will stop seeing Plan immediately.');
    await click($$('button').find((b) => text(b) === 'Cancel'));
    expect(teamApi.unsharePanoDoc).not.toHaveBeenCalled();

    await click(toggle('Core'));
    await click($$('button').filter((b) => text(b) === 'Stop sharing').pop());
    expect(teamApi.unsharePanoDoc).toHaveBeenCalledWith('d1', 'tm1', 3);
    expect(useTeamStore().getTeam('tm1').version).toBe(5);
    expect(toggle('Core').getAttribute('aria-checked')).toBe('false');
    expect(toasts()).toContain('Stopped sharing Plan with Core');
  });

  it('says so when the shares cannot be read', async () => {
    teamApi.listPanoShares.mockRejectedValue(failure(500, 'Could not read'));
    await mount(PanoSharing, { teams: [core], props: { docId: 'd1', title: 'Plan' } });
    expect(toasts()).toEqual(['Could not read']);
    expect(toggle('Core').disabled).toBe(false);
  });
});

describe('the team Pano', () => {
  const alice = { ownerId: 'u1', ownerName: 'Alice', ownerPicture: 'https://x/a.png' };
  const now = new Date().toISOString();
  const DOCS = [
    { id: 'd1', title: 'Plan', excerpt: '**ship** it', color: 'pink', updatedAt: now, checklistDone: 1, checklistTotal: 2, ...alice },
    { id: 'd2', title: 'Notes', excerpt: '- [ ] [step](/workspaces/w1/tasks/t1 "ongoing")', color: 'blue', updatedAt: now, ownerId: 'u2' },
  ];

  it('lists the docs members shared, each with its owner, opening one in the team', async () => {
    teamApi.listTeamPanoDocs.mockResolvedValue({ docs: DOCS });
    await mount(TeamPanoView, { path: '/teams/tm1/pano' });
    expect(teamApi.listTeamPanoDocs).toHaveBeenCalledWith('tm1');
    const cards = $$('[data-test=team-pano-card]');
    expect(cards.map((c) => c.getAttribute('href'))).toEqual(['/teams/tm1/pano/d1', '/teams/tm1/pano/d2']);
    expect(cards[0].querySelector('[data-test=team-pano-excerpt]').innerHTML).toContain('<strong>ship</strong>');
    expect(text(cards[0])).toContain('Alice · just now');
    expect(cards[0].querySelector('[data-test=owner-avatar] img').getAttribute('src')).toBe('https://x/a.png');
    expect(cards[0].querySelector('[data-test=pano-progress]')).not.toBe(null);
    // An owner with no name yet, and an assigned item whose task is the owner's: no link to it.
    expect(text(cards[1])).toContain('A teammate · just now');
    expect(cards[1].querySelector('a.pano-assignee')).toBe(null);
    // Read-only: no new note, no edit, color or delete.
    expect($('[data-test=pano-new-card]')).toBe(null);
    expect($('[data-test=pano-card-edit]')).toBe(null);
  });

  it('says when nothing is shared, and reads an empty answer as none', async () => {
    teamApi.listTeamPanoDocs.mockResolvedValue({});
    await mount(TeamPanoView, { path: '/teams/tm1/pano' });
    expect(text($('[data-test=team-pano-empty]'))).toContain('Nothing shared yet.');
  });

  it('reads the other team when the switch picks one, and none in Me', async () => {
    teamApi.listTeamPanoDocs.mockResolvedValue({ docs: [] });
    await mount(TeamPanoView, { path: '/teams/tm1/pano' });
    await router.push('/teams/tm2/pano');
    await flush();
    expect(teamApi.listTeamPanoDocs).toHaveBeenLastCalledWith('tm2');
    await router.push('/team/pano');
    await flush();
    expect(teamApi.listTeamPanoDocs).toHaveBeenCalledTimes(2);
  });

  it('reads again quietly on a browser agent change', async () => {
    teamApi.listTeamPanoDocs.mockResolvedValue({ docs: [] });
    await mount(TeamPanoView, { path: '/teams/tm1/pano' });
    teamApi.listTeamPanoDocs.mockResolvedValue({ docs: DOCS });
    notifyWebMCPChange();
    await flush();
    expect($$('[data-test=team-pano-card]').length).toBe(2);
  });

  it('goes back to Me without the team, and says other failures', async () => {
    teamApi.listTeamPanoDocs.mockRejectedValueOnce(failure(500, 'Pano down'));
    await mount(TeamPanoView, { path: '/teams/tm1/pano' });
    expect(toasts()).toContain('Pano down');
    app.unmount();
    teamApi.listTeamPanoDocs.mockRejectedValueOnce(failure(404));
    await mount(TeamPanoView, { path: '/teams/tm1/pano' });
    expect(here().path).toBe('/');
  });
});

describe('a doc shared with the team', () => {
  const DOC = {
    id: 'd1',
    title: 'Plan',
    markdown: '# Goal\n\n- [ ] [step](/workspaces/w1/tasks/t1 "ongoing")\n\n![chart](chart.png)',
    color: 'green',
    updatedAt: '2026-10-13T12:00:00Z',
    expiresAt: new Date(Date.now() + 2 * 24 * 3600 * 1000 + 60000).toISOString(),
    checklistDone: 0,
    checklistTotal: 1,
    ownerId: 'u1',
    ownerName: 'Alice',
    files: [{ id: 'f1', filename: 'chart.png', url: '/api/v1/teams/tm1/pano/d1/files/f1', size: 2048 }],
    attachments: [{ id: 'a1', filename: 'log.txt', url: '/api/v1/teams/tm1/pano/d1/files/a1', size: 10 }],
  };

  it('shows the note, whose it is, and its files by their team links, read-only', async () => {
    teamApi.getTeamPanoDoc.mockResolvedValue({ doc: DOC });
    await mount(TeamPanoDocView, { path: '/teams/tm1/pano/d1' });
    expect(teamApi.getTeamPanoDoc).toHaveBeenCalledWith('tm1', 'd1');
    expect(text($('[data-test=team-pano-title]'))).toBe('Plan');
    expect(text($('[data-test=team-pano-meta]'))).toMatch(/^AAlice · updated \w{3} \d+, \d\d:\d\d( [AP]M)?$/);
    const body = $('[data-test=team-pano-body]');
    expect(body.querySelector('h1').textContent).toBe('Goal');
    expect(body.querySelector('img').getAttribute('src')).toBe('/api/v1/teams/tm1/pano/d1/files/f1');
    expect(body.querySelector('span.pano-assignee')).not.toBe(null);
    expect(body.querySelector('a.pano-assignee')).toBe(null);
    expect(text($('[data-test=team-pano-files]'))).toBe('Linked fileschart.png2.0 KB');
    expect($('[data-test=team-pano-attachments] a').getAttribute('href')).toBe('/api/v1/teams/tm1/pano/d1/files/a1');
    expect(document.body.textContent).toContain('Expires in 2 days');
    expect($('[data-test=team-pano-back]').getAttribute('href')).toBe('/teams/tm1/pano');
    // No editing, comments or tasks: those stay the owner's.
    for (const test of ['pano-edit', 'pano-delete', 'pano-comment-input', 'pano-attach', 'pano-to-task', 'pano-chat']) {
      expect($(`[data-test=${test}]`), test).toBe(null);
    }
  });

  it('enlarges to the page\'s width with its files below, as your own doc does', async () => {
    teamApi.getTeamPanoDoc.mockResolvedValue({ doc: DOC });
    await mount(TeamPanoDocView, { path: '/teams/tm1/pano/d1' });
    const button = $('[data-test=team-pano-enlarge]');
    expect(button.getAttribute('aria-pressed')).toBe('false');
    expect($('[data-test=team-pano-side]').classList.contains('space-y-6')).toBe(true);
    await click(button);
    expect(button.getAttribute('aria-label')).toBe('Shrink');
    expect($('[data-test=team-pano-layout]').dataset.enlarged).toBe('true');
    expect($('[data-test=team-pano-side]').className).toContain('@min-[64rem]:grid-cols-3');
    expect(localStorage.getItem('agentrq:pano-enlarged')).toBe('true');
  });

  it('opens an image of the note in a new window, at its team link on the server', async () => {
    teamApi.getTeamPanoDoc.mockResolvedValue({ doc: DOC });
    await mount(TeamPanoDocView, { path: '/teams/tm1/pano/d1' });
    const windowOpen = vi.spyOn(window, 'open').mockReturnValue(null);
    try {
      await click($('[data-test=team-pano-body] img'));
      expect(windowOpen).toHaveBeenCalledWith(`${window.location.origin}/api/v1/teams/tm1/pano/d1/files/f1`, '_blank', 'noopener');
      await click($('[data-test=team-pano-body] [data-pano-image=open]'));
      expect(windowOpen).toHaveBeenCalledTimes(2);
    } finally {
      windowOpen.mockRestore();
    }
  });

  it('shows an HTML file in the sandboxed preview, by its team link and with no public one', async () => {
    const url = '/api/v1/teams/tm1/pano/d1/files/f2';
    teamApi.getTeamPanoDoc.mockResolvedValue({ doc: { ...DOC, markdown: '[report](report.html)', files: [{ id: 'f2', filename: 'report.html', mimeType: 'text/html', url, size: 9 }] } });
    await mount(TeamPanoDocView, { path: '/teams/tm1/pano/d1' });
    vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})));
    try {
      for (const list of ['team-pano-body', 'team-pano-files']) {
        await click($(`[data-test=${list}] a`));
        expect($('iframe').getAttribute('sandbox')).toBe('allow-scripts');
        expect(fetch).toHaveBeenLastCalledWith(url);
        expect($('[aria-label="Copy link"]')).toBe(null);
        window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }));
        await flush();
        expect($('iframe')).toBe(null);
      }
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('draws an a2ui block as a card, its media by the team link', async () => {
    const card = '```a2ui\n' + JSON.stringify([
      { version: '1.0', createSurface: { surfaceId: 's', catalogId: 'https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json' } },
      { version: '1.0', updateComponents: { surfaceId: 's', components: [{ id: 'root', component: 'Image', url: 'attachment:chart.png' }] } },
    ]) + '\n```';
    teamApi.getTeamPanoDoc.mockResolvedValue({ doc: { ...DOC, markdown: card } });
    await mount(TeamPanoDocView, { path: '/teams/tm1/pano/d1' });
    await new Promise((r) => setTimeout(r, 0));
    const body = $('[data-test=team-pano-body]');
    expect(body.querySelector('[data-test=a2ui-image]').getAttribute('src')).toBe('/api/v1/teams/tm1/pano/d1/files/f1');
  });

  it('shows a doc with no files, by a teammate with no name yet', async () => {
    teamApi.getTeamPanoDoc.mockResolvedValue({ doc: { id: 'd1', title: 'Bare', markdown: 'text', color: 'pink', updatedAt: DOC.updatedAt, expiresAt: DOC.expiresAt } });
    await mount(TeamPanoDocView, { path: '/teams/tm1/pano/d1' });
    expect(text($('[data-test=team-pano-meta]'))).toContain('A teammate');
    expect($('[data-test=team-pano-files]')).toBe(null);
    expect($('[data-test=team-pano-attachments]')).toBe(null);
  });

  it('reads it again on a browser agent change', async () => {
    teamApi.getTeamPanoDoc.mockResolvedValue({ doc: DOC });
    await mount(TeamPanoDocView, { path: '/teams/tm1/pano/d1' });
    teamApi.getTeamPanoDoc.mockResolvedValue({ doc: { ...DOC, title: 'Plan v2' } });
    notifyWebMCPChange();
    await flush();
    expect(text($('[data-test=team-pano-title]'))).toBe('Plan v2');
  });

  it('goes back to the team Pano once it is no longer shared', async () => {
    teamApi.getTeamPanoDoc.mockRejectedValue(failure(404));
    await mount(TeamPanoDocView, { path: '/teams/tm1/pano/d1' });
    expect(toasts()).toContain('That doc is no longer shared with the team');
    expect(here().fullPath).toBe('/teams/tm1/pano');
  });

  it('says any other failure where the note would be', async () => {
    teamApi.getTeamPanoDoc.mockRejectedValue(failure(500, 'Pano down'));
    await mount(TeamPanoDocView, { path: '/teams/tm1/pano/d1' });
    expect(text($('[data-test=team-pano-error]'))).toBe('Pano down');
  });
});

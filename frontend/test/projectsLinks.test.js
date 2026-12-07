// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// The Team Projects UI kit: a project's or an issue's links, in the task
// Links panel's groups.

import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest';
import { createApp, h, nextTick, reactive } from 'vue';
import { createPinia } from 'pinia';

const serverOrigin = vi.fn();
vi.mock('../src/api', () => ({ serverOrigin: (...args) => serverOrigin(...args) }));

const { default: LinkGroups } = await import('../src/components/projects/LinkGroups.vue');
const { LINK_MARKS, groupLinks } = await import('../src/composables/useTaskLinks');

const settle = () => new Promise((resolve) => setTimeout(resolve, 0));
const mounted = [];

function mount(props) {
  const state = reactive({ ...props, removed: [] });
  const el = document.createElement('div');
  document.body.appendChild(el);
  const app = createApp({
    render: () => h(LinkGroups, { links: state.links, teamId: state.teamId, removable: state.removable, empty: state.empty, onRemove: (l) => state.removed.push(l) }),
  });
  app.use(createPinia());
  app.component('RouterLink', { props: ['to'], setup: (p, { slots, attrs }) => () => h('a', { ...attrs, 'data-to': JSON.stringify(p.to) }, slots.default?.()) });
  app.mount(el);
  mounted.push(app);
  const $ = (s) => el.querySelector(s);
  const $$ = (s) => [...el.querySelectorAll(s)];
  return { el, state, $, $$ };
}

beforeEach(() => {
  serverOrigin.mockReset();
  serverOrigin.mockResolvedValue(window.location.origin);
});

afterEach(() => {
  while (mounted.length) mounted.pop().unmount();
  document.body.innerHTML = '';
});

const ada = { userId: 'u1', name: 'Ada' };
const links = [
  { id: 'l1', kind: 'url', url: 'https://example.com/w3c/aria', title: 'ARIA grid pattern', addedBy: ada },
  { id: 'l2', kind: 'url', url: 'https://github.com/agentrq/agentrq/issues/1702', title: 'Team Projects', agent: 'Claude Code', workspace: 'agentrq-code' },
  { id: 'l3', kind: 'pano', targetId: 'd1', title: 'Team Projects: database design (v6)', addedBy: { userId: 'u2', email: 'bea@x.test' } },
  { id: 'l4', kind: 'url', url: 'https://github.com/agentrq/agentrq/pull/1741', agent: 'Codex' },
  { id: 'l5', kind: 'url', url: 'https://gitlab.com/g/sub/repo/-/merge_requests/7', title: 'Fix', removedAt: '2026-12-01T00:00:00Z' },
  { id: 'l6', kind: 'url', url: 'https://gitlab.com/g/repo/-/pipelines/99', title: '' },
  { id: 'l7', kind: 'url', url: `${window.location.origin}/workspaces/w1/tasks/t9`, title: 'Login task' },
  { id: 'l8', kind: 'url', url: 'mailto:someone@x.test', title: 'Mail' },
  { id: 'l9', kind: 'pano', targetId: 'd2', title: '' },
];

describe('groupLinks', () => {
  it('puts read links in the panel\'s groups and order, keeping each group\'s order', () => {
    const got = groupLinks([{ kind: 'external', key: 'a' }, { kind: 'pr', key: 'b' }, { kind: 'external', key: 'c' }]);
    expect(got.total).toBe(3);
    expect(got.groups.map((g) => [g.kind, g.label, g.links.map((l) => l.key)])).toEqual([
      ['pr', 'Pull requests', ['b']],
      ['external', 'External', ['a', 'c']],
    ]);
    expect(groupLinks([])).toEqual({ total: 0, groups: [] });
    expect(Object.keys(LINK_MARKS)).toEqual(['github', 'gitlab']);
  });
});

describe('LinkGroups', () => {
  it('groups the links as a task\'s Links panel does, leaving out the removed and the unlisted', async () => {
    const { $$ } = mount({ links });
    await settle();
    expect($$('h3').map((e) => e.textContent)).toEqual(['Pull requests', 'Issues', 'Actions', 'Pano', 'Tasks', 'External']);
    expect($$('[data-test=link-row]')).toHaveLength(7);
    expect($$('[data-test^=links-]').map((e) => e.getAttribute('data-test')).filter((t) => t !== 'links-empty'))
      .toEqual(['links-pr', 'links-issue', 'links-run', 'links-pano', 'links-task', 'links-external']);
  });

  it('draws a numbered link with the host\'s mark, its number, title and repository', async () => {
    const { $ } = mount({ links });
    await settle();
    const issue = $('[data-test=links-issue] [data-test=link-row]');
    expect(issue.querySelector('[data-test=link-mark-github] path').getAttribute('d')).toBe(LINK_MARKS.github);
    expect(issue.textContent).toContain('#1702');
    expect(issue.querySelector('[data-test=link-title]').textContent).toBe('Team Projects');
    expect(issue.querySelector('[data-test=link-repo]').textContent).toBe('agentrq');
    const a = issue.querySelector('[data-test=link-target]');
    expect(a.getAttribute('href')).toBe('https://github.com/agentrq/agentrq/issues/1702');
    expect(a.getAttribute('target')).toBe('_blank');
    expect(a.getAttribute('rel')).toBe('noopener noreferrer');
    expect(a.getAttribute('title')).toBe('Team Projects');
    // Found by an agent: its icon at the end, and who found it in the tooltip.
    expect(issue.querySelector('[data-test=link-by]').getAttribute('title')).toBe('Found by Claude Code in agentrq-code');
    expect(issue.querySelector('[data-test=link-by] [data-test=agent-icon]')).not.toBeNull();

    const pr = $('[data-test=links-pr] [data-test=link-row]');
    expect(pr.querySelector('[data-test=link-title]')).toBeNull();
    expect(pr.querySelector('[data-test=link-target]').getAttribute('title')).toBe('https://github.com/agentrq/agentrq/pull/1741');
    expect(pr.querySelector('[data-test=link-by]').getAttribute('title')).toBe('Found by Codex');

    const run = $('[data-test=links-run] [data-test=link-row]');
    expect(run.querySelector('[data-test=link-mark-gitlab] path').getAttribute('d')).toBe(LINK_MARKS.gitlab);
    expect(run.textContent).toContain('#99');
    expect(run.querySelector('[data-test=link-by]').getAttribute('title')).toBeNull();
  });

  it('opens a Pano doc and a task inside the app, under the team in team mode', async () => {
    const { $, $$, state } = mount({ links, teamId: 'tm1' });
    await settle();
    const pano = $$('[data-test=links-pano] [data-test=link-row]');
    expect(pano.map((r) => r.querySelector('[data-test=link-label]').textContent)).toEqual(['Team Projects: database design (v6)', 'd2']);
    expect(JSON.parse(pano[0].querySelector('[data-test=link-target]').getAttribute('data-to')).path).toBe('/teams/tm1/pano/d1');
    expect(pano[0].querySelector('[data-test=link-mark-pano]')).not.toBeNull();
    expect(pano[0].querySelector('[data-test=link-by]').getAttribute('title')).toBe('Added by bea@x.test');
    expect(pano[0].querySelector('[data-test=owner-avatar]')).not.toBeNull();
    const task = $('[data-test=links-task] [data-test=link-target]');
    expect(JSON.parse(task.getAttribute('data-to')).path).toBe('/teams/tm1/workspaces/w1/tasks/t9');
    expect(task.textContent).toContain('Login task');

    state.teamId = '';
    await nextTick();
    expect(JSON.parse($('[data-test=links-pano] [data-test=link-target]').getAttribute('data-to')).path).toBe('/pano/d1');
  });

  it('reads a link to a page under a team as that page, not an external site', async () => {
    const { $, $$ } = mount({
      teamId: 'tm1',
      links: [
        { id: 't1', kind: 'url', url: `${window.location.origin}/teams/tm1/pano/d7`, title: 'Plan' },
        { id: 't2', kind: 'url', url: `${window.location.origin}/teams/tm1/workspaces/w1/tasks/t3`, title: 'Fix login' },
        { id: 't3', kind: 'url', url: `${window.location.origin}/teams/tm1`, title: 'Team home' },
      ],
    });
    await settle();
    expect($$('h3').map((e) => e.textContent)).toEqual(['Pano', 'Tasks', 'External']);
    expect(JSON.parse($('[data-test=links-pano] [data-test=link-target]').getAttribute('data-to')).path).toBe('/teams/tm1/pano/d7');
    expect(JSON.parse($('[data-test=links-task] [data-test=link-target]').getAttribute('data-to')).path).toBe('/teams/tm1/workspaces/w1/tasks/t3');
  });

  it('draws any other link by its title and site, with the chain icon', async () => {
    const { $ } = mount({ links: [links[0], { id: 'x', kind: 'url', url: 'https://example.com/' }] });
    await settle();
    const rows = [...document.querySelectorAll('[data-test=links-external] [data-test=link-row]')];
    expect(rows[0].querySelector('[data-test=link-label]').textContent).toBe('ARIA grid pattern');
    expect(rows[0].querySelector('[data-test=link-site]').textContent).toBe('example.com');
    expect(rows[0].querySelector('[data-test=link-mark-link]')).not.toBeNull();
    expect(rows[0].querySelector('[data-test=link-by]').getAttribute('title')).toBe('Added by Ada');
    // A bare site is its own label, shown once.
    expect(rows[1].querySelector('[data-test=link-label]').textContent).toBe('example.com');
    expect(rows[1].querySelector('[data-test=link-site]')).toBeNull();
    expect(rows[1].querySelector('[data-test=link-target]').getAttribute('title')).toBe('https://example.com/');
    expect($('[data-test=link-remove]')).toBeNull();
  });

  it('reads this server\'s links by the server\'s own address in the desktop app', async () => {
    serverOrigin.mockResolvedValue('https://agentrq.example');
    const { $ } = mount({ links: [{ id: 't', kind: 'url', url: 'https://agentrq.example/pano/d7', title: 'Plan' }] });
    await settle();
    expect(JSON.parse($('[data-test=links-pano] [data-test=link-target]').getAttribute('data-to')).path).toBe('/pano/d7');
  });

  it('keeps the page\'s own address when the server\'s cannot be read', async () => {
    serverOrigin.mockRejectedValue(new Error('offline'));
    const { $ } = mount({ links: [{ id: 't', kind: 'url', url: `${window.location.origin}/pano/d7`, title: 'Plan' }] });
    await settle();
    expect($('[data-test=links-pano]')).not.toBeNull();
  });

  it('names the task a link was found in beside it, and who found it there in the tooltip', async () => {
    const ada = { userId: 'u1', name: 'Ada' };
    const { $$ } = mount({
      links: [
        { id: 'f1', kind: 'url', url: 'https://example.com/a', title: 'A', found: true, agent: 'claude-code', workspace: 'api', fromTask: 'Fix login', addedBy: ada },
        { id: 'f2', kind: 'url', url: 'https://example.com/b', title: 'B', found: true, agent: 'codex', addedBy: ada },
        { id: 'f3', kind: 'url', url: 'https://example.com/c', title: 'C', found: true, fromTask: 'Ship it', addedBy: ada },
        { id: 'f4', kind: 'url', url: 'https://example.com/d', title: 'D', found: true },
        { id: 'f5', kind: 'url', url: 'https://example.com/e', title: 'E' },
      ],
    });
    await settle();
    const rows = $$('[data-test=link-row]');
    const by = (r) => r.querySelector('[data-test=link-by]');
    expect(rows.map((r) => by(r).getAttribute('title'))).toEqual([
      'Found by Claude Code in api, in the task “Fix login”',
      'Found by Codex, in a task',
      'Found in the task “Ship it” of Ada',
      'Found in a task',
      null,
    ]);
    // Read aloud as well as hovered, and nothing to read with no one named.
    expect(by(rows[0]).getAttribute('aria-label')).toBe('Found by Claude Code in api, in the task “Fix login”');
    expect(by(rows[0]).getAttribute('role')).toBe('img');
    expect(by(rows[4]).getAttribute('role')).toBeNull();
    const from = rows.map((r) => r.querySelector('[data-test=link-from]'));
    expect(from[0].textContent).toBe('Fix login');
    expect(from[0].getAttribute('title')).toBe('Found by Claude Code in api, in the task “Fix login”');
    expect(from[0].className).toContain('truncate');
    expect(from[2].textContent).toBe('Ship it');
    expect([from[1], from[3], from[4]]).toEqual([null, null, null]);
  });

  it('leaves out a numbered link\'s title when it only says its repository and number again', async () => {
    const { $$ } = mount({
      links: [
        { id: 'n1', kind: 'url', url: 'https://github.com/agentrq/agentrq/pull/1758', title: 'agentrq#1758' },
        { id: 'n2', kind: 'url', url: 'https://github.com/agentrq/agentrq/pull/1759', title: 'Event triggers' },
      ],
    });
    await settle();
    const titles = $$('[data-test=link-row]').map((r) => r.querySelector('[data-test=link-title]')?.textContent ?? null);
    expect(titles).toEqual([null, 'Event triggers']);
  });

  it('says when there are none', async () => {
    const { $, state } = mount({ links: [links[4]] });
    await settle();
    expect($('[data-test=links-empty]').textContent).toBe('No links yet.');
    expect($('[data-test=links-empty]').className).toContain('dark:text-zinc-400');
    state.empty = 'Links from the tasks\' messages show here.';
    await nextTick();
    expect($('[data-test=links-empty]').textContent).toBe('Links from the tasks\' messages show here.');
    expect(mount({}).$('[data-test=links-empty]')).not.toBeNull();
  });

  it('removes a link with a labelled button, handing back the stored link', async () => {
    const { $$, state } = mount({ links, removable: true });
    await settle();
    const buttons = $$('[data-test=link-remove]');
    expect(buttons).toHaveLength(7);
    expect(buttons.map((b) => b.getAttribute('aria-label'))).toEqual([
      'Remove agentrq#1741', 'Remove agentrq#1702', 'Remove repo#99',
      'Remove Team Projects: database design (v6)', 'Remove d2', 'Remove Login task', 'Remove ARIA grid pattern',
    ]);
    expect(buttons[0].className).toContain('group-hover:opacity-100');
    expect(buttons[0].className).toContain('focus-visible:opacity-100');
    expect(buttons[0].className).toContain('pointer-coarse:opacity-100');
    // Whoever found it ends the row, removable or not, so it lines up with
    // the people of the lists beside it rather than a hidden button's width in.
    for (const row of $$('[data-test=link-row]')) {
      expect(row.lastElementChild.getAttribute('data-test')).toBe('link-by');
      expect(row.lastElementChild.className).toContain('mr-2');
    }
    buttons[1].click();
    expect(state.removed).toEqual([links[1]]);
  });

  it('names a link with no words at all as a link', async () => {
    const { $ } = mount({ links: [{ kind: 'pano', targetId: '', title: '' }], removable: true });
    await settle();
    expect($('[data-test=link-remove]').getAttribute('aria-label')).toBe('Remove link');
  });
});

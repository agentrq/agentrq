// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// "Blocked by" between issues: the issue page's two property lists with
// their picker (the real PropertyMenu, searching), the searchable menu
// itself, the blocked mark and its glyph, and the words around them.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createApp, h, nextTick, reactive } from 'vue';
import { createPinia } from 'pinia';
import { createRouter, createMemoryHistory } from 'vue-router';

// The calls stubbed in the module that defines each, core or projects, so a
// core store's call is caught too; ../api re-exports both.
const { stubs, only } = vi.hoisted(() => ({
  stubs: {
    searchIssues: vi.fn(),
    addIssueBlocker: vi.fn(),
    removeIssueBlocker: vi.fn(),
  },
  only: (original, stubs) => ({ ...original, ...Object.fromEntries(Object.entries(stubs).filter(([name]) => name in original)) }),
}));
vi.mock('../../api', async (importOriginal) => only(await importOriginal(), stubs));
vi.mock('../projectApi', async (importOriginal) => only(await importOriginal(), stubs));

import * as api from '../api';
import BlockedMark from '../components/projects/BlockedMark.vue';
import IssueBlockers from '../components/projects/IssueBlockers.vue';
import PropertyMenu from '../components/projects/PropertyMenu.vue';
import { useToasts } from '../../composables/useToasts';
import { useTooltipStore } from '../../stores/tooltipStore';
import { BLOCKED, blockersOf, filtered, historyPhrase, issueQuery } from '../composables/useIssues';
import { SIZES, blockedGlyph } from '../utils/projectGlyphs';
import { blockedTip, isOpenBlocker, issueRowOf, sortBlockers, waitsOnNote } from '../utils/projects';

const mounted = [];
let pinia;

const flush = async () => {
  for (let i = 0; i < 4; i += 1) {
    await new Promise((resolve) => setTimeout(resolve, 0));
    await nextTick();
  }
};
const wait = async (ms) => {
  await new Promise((resolve) => setTimeout(resolve, ms));
  await flush();
};
const failure = (status, message, extra = {}) => Object.assign(new Error(message), { status, ...extra });
const deferred = () => {
  let resolve;
  const promise = new Promise((res) => { resolve = res; });
  return { promise, resolve };
};
const key = (el, k, init = {}) => {
  const e = new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true, ...init });
  el.dispatchEvent(e);
  return e;
};
const type = async (input, value) => {
  input.value = value;
  input.dispatchEvent(new Event('input'));
  await nextTick();
};

function mount(Component, props = {}, { slots = {}, listeners = {} } = {}) {
  const state = reactive({ ...props });
  const el = document.createElement('div');
  document.body.appendChild(el);
  pinia = createPinia();
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:rest(.*)*', component: { render: () => null } }] });
  const app = createApp({ render: () => h(Component, { ...state, ...listeners }, slots) });
  app.use(pinia).use(router);
  app.mount(el);
  mounted.push(app);
  const $ = (s) => el.querySelector(s);
  const $$ = (s) => [...el.querySelectorAll(s)];
  return { el, state, $, $$ };
}

afterEach(() => {
  while (mounted.length) mounted.pop().unmount();
  document.body.innerHTML = '';
});

beforeEach(() => {
  vi.resetAllMocks();
  useToasts().toasts.value = [];
});

const P3 = { id: 'b3', identifier: 'PLT-3', title: 'Schema', status: 'ongoing' };
const P5 = { id: 'b5', identifier: 'PLT-5', title: 'Done one', status: 'completed' };
const P7 = { id: 'b7', identifier: 'PLT-7', title: 'Auth', status: 'backlog' };
const SELF = { id: 'i12', identifier: 'PLT-12', title: 'Fix sync', status: 'ongoing' };

// ---------------------------------------------------------------------------

describe('the blocked-by words', () => {
  it('counts a blocker open until it is completed or rejected, and lists the open ones first', () => {
    for (const s of ['backlog', 'notstarted', 'ongoing', 'blocked']) expect(isOpenBlocker({ status: s })).toBe(true);
    for (const s of ['completed', 'rejected']) expect(isOpenBlocker({ status: s })).toBe(false);
    expect(sortBlockers([P5, P3, { ...P7, status: 'rejected' }, P7]).map((b) => b.identifier)).toEqual(['PLT-3', 'PLT-7', 'PLT-5', 'PLT-7']);
    expect(sortBlockers()).toEqual([]);
  });

  it("names a row's open blockers, else says nothing", () => {
    expect(blockedTip({ openBlockers: ['PLT-3', 'PLT-7'], blockedByOpen: 2 })).toBe('Blocked by PLT-3, PLT-7');
    // A search row names three at most; the rest are counted.
    expect(blockedTip({ openBlockers: ['PLT-3', 'PLT-5', 'PLT-7'], blockedByOpen: 5 })).toBe('Blocked by PLT-3, PLT-5, PLT-7 +2');
    expect(blockedTip({ openBlockers: ['PLT-3'] })).toBe('Blocked by PLT-3');
    expect(blockedTip({})).toBe('');
    expect(issueRowOf({ id: 'i1', blockedByOpen: 2, openBlockers: ['PLT-3', 'PLT-7'] })).toMatchObject({ blockedByOpen: 2, openBlockers: ['PLT-3', 'PLT-7'] });
  });

  it('warns Work on it of the open blockers, naming two and counting the rest', () => {
    expect(waitsOnNote([P3])).toBe('Waits on PLT-3 (Ongoing). You can still start.');
    expect(waitsOnNote([P3, P5, P7])).toBe('Waits on PLT-3 (Ongoing) and PLT-7 (Backlog). You can still start.');
    expect(waitsOnNote([P3, P7, { ...P5, status: 'blocked' }, { id: 'x', identifier: 'PLT-9', status: 'notstarted' }]))
      .toBe('Waits on PLT-3 (Ongoing), PLT-7 (Backlog) and 2 more. You can still start.');
    expect(waitsOnNote([P5])).toBe('');
    expect(waitsOnNote()).toBe('');
  });

  it('reads the blockers beside the issue, open first', () => {
    expect(blockersOf({ blockedBy: [P5, P3], blocks: [P7] })).toEqual({ blockedBy: [P3, P5], blocks: [P7] });
    expect(blockersOf({ issue: {} })).toEqual({ blockedBy: [], blocks: [] });
    expect(blockersOf()).toEqual({ blockedBy: [], blocks: [] });
  });

  it('asks the search for blocked or not, which narrows the list', () => {
    expect(issueQuery({ projectId: 'p1', blocked: BLOCKED.yes })).toEqual({ project: 'p1', blocked: 'true' });
    expect(issueQuery({ projectId: 'p1', blocked: BLOCKED.no })).toEqual({ project: 'p1', blocked: 'false' });
    expect(issueQuery({ projectId: 'p1' })).toEqual({ project: 'p1' });
    expect(filtered({ blocked: BLOCKED.no })).toBe(true);
    expect(filtered({})).toBe(false);
  });

  it('tells the history of a blocker added or removed, either way', () => {
    expect(historyPhrase({ action: 'blockedByAdded', to: 'PLT-3' })).toBe('marked it blocked by PLT-3');
    expect(historyPhrase({ action: 'blockedByAdded' })).toBe('marked it blocked by another issue');
    expect(historyPhrase({ action: 'blockedByRemoved', from: 'PLT-3' })).toBe('marked it no longer blocked by PLT-3');
    expect(historyPhrase({ action: 'blockedByRemoved', to: 'PLT-4' })).toBe('marked it no longer blocked by PLT-4');
    expect(historyPhrase({ action: 'blockedByRemoved' })).toBe('marked it no longer blocked by another issue');
    expect(historyPhrase({ action: 'blocksAdded', to: 'PLT-7' })).toBe('marked it as blocking PLT-7');
    expect(historyPhrase({ action: 'blocksAdded' })).toBe('marked it as blocking another issue');
    expect(historyPhrase({ action: 'blocksRemoved', from: 'PLT-7' })).toBe('marked it no longer blocking PLT-7');
    expect(historyPhrase({ action: 'blocksRemoved', to: 'PLT-8' })).toBe('marked it no longer blocking PLT-8');
    expect(historyPhrase({ action: 'blocksRemoved' })).toBe('marked it no longer blocking another issue');
  });
});

// ---------------------------------------------------------------------------

describe('the blocked mark', () => {
  // Every number a bar or the frame lands on, per master.
  it('draws its own master at 12, 14 and 16px: the frame in line, two 2px bars on whole pixels, centred', () => {
    for (const s of SIZES) {
      const [frame, ...bars] = blockedGlyph(s);
      expect(frame[0]).toBe('path');
      expect(frame[1]['stroke-width']).toBe(1);
      expect(bars).toHaveLength(2);
      const [a, b] = bars.map(([, attrs]) => attrs);
      for (const bar of [a, b]) {
        expect(bar.width).toBe(2);
        expect(Number.isInteger(bar.x) && Number.isInteger(bar.y) && Number.isInteger(bar.height)).toBe(true);
        expect(bar.y + bar.height / 2).toBe(s / 2);
      }
      expect(b.x - (a.x + 2)).toBe(2);
      expect((a.x + b.x + 2) / 2).toBe(s / 2);
    }
    expect(blockedGlyph(99)).toEqual(blockedGlyph(14));
  });

  it('names what it waits on, shows it as a tip, and settles in only for those who want motion', () => {
    const r = mount(BlockedMark, { label: 'Blocked by PLT-3' });
    const svg = r.$('[data-test=blocked-mark]');
    expect(svg.getAttribute('role')).toBe('img');
    expect(svg.getAttribute('aria-label')).toBe('Blocked by PLT-3');
    expect(svg.getAttribute('aria-hidden')).toBeNull();
    expect(svg.getAttribute('data-size')).toBe('14');
    expect(svg.getAttribute('class')).toContain('w-3.5');
    expect(svg.getAttribute('class')).toContain('motion-safe:animate-[hex-arrive');
    expect(svg.getAttribute('class')).toContain('dark:text-orange-400');
    const tip = useTooltipStore(pinia);
    svg.dispatchEvent(new MouseEvent('mouseenter'));
    expect(tip.visible).toBe(true);
    expect(tip.text).toBe('Blocked by PLT-3');
    svg.dispatchEvent(new MouseEvent('mouseleave'));
    expect(tip.visible).toBe(false);
  });

  it('beside words that say it, hides from screen readers and shows no tip; a size it lacks draws 14px', () => {
    const r = mount(BlockedMark, { label: 'Blocked by PLT-3', decorative: true, size: 12 });
    const svg = r.$('[data-test=blocked-mark]');
    expect(svg.getAttribute('aria-hidden')).toBe('true');
    expect(svg.getAttribute('role')).toBeNull();
    expect(svg.getAttribute('aria-label')).toBeNull();
    expect(svg.getAttribute('data-size')).toBe('12');
    const tip = useTooltipStore(pinia);
    svg.dispatchEvent(new MouseEvent('mouseenter'));
    expect(tip.visible).toBe(false);
    tip.visible = true;
    svg.dispatchEvent(new MouseEvent('mouseleave'));
    expect(tip.visible).toBe(true);
    expect(mount(BlockedMark, { label: 'x', size: 20 }).$('[data-test=blocked-mark]').getAttribute('data-size')).toBe('14');
  });
});

// ---------------------------------------------------------------------------

describe('PropertyMenu, searchable', () => {
  const OPTIONS = [{ value: 'b3', prefix: 'PLT-3', label: 'Schema' }, { value: 'b7', prefix: 'PLT-7', label: 'Auth' }];
  function menu(props = {}) {
    const calls = { search: [], picked: [] };
    const r = mount(PropertyMenu, { modelValue: '', options: [], searchable: true, searchLabel: 'Title or PLT-12', ariaLabel: 'Add', ...props }, {
      listeners: { onSearch: (q) => calls.search.push(q), 'onUpdate:modelValue': (v) => calls.picked.push(v) },
    });
    return { ...r, calls, trigger: () => r.$('[data-test=property-menu]'), field: () => r.$('[data-test=property-search]') };
  }

  it('opens with its field focused, says it is searching, and asks the page as it opens and as you type', async () => {
    const r = menu({ emptyText: 'Searching…' });
    r.trigger().click();
    await flush();
    const field = r.field();
    expect(document.activeElement).toBe(field);
    expect(field.getAttribute('role')).toBe('combobox');
    expect(field.getAttribute('aria-label')).toBe('Title or PLT-12');
    expect(field.getAttribute('placeholder')).toBe('Title or PLT-12');
    expect(field.getAttribute('aria-controls')).toBe(r.$('[role=listbox]').id);
    expect(field.getAttribute('aria-activedescendant')).toBeNull();
    expect(r.$('[data-test=property-empty]').textContent).toBe('Searching…');
    expect(r.calls.search).toEqual(['']);
    await type(field, 'auth');
    expect(r.calls.search).toEqual(['', 'auth']);
  });

  it('new choices make the first active; keys move, and letters, a space, Home and End stay the field\'s', async () => {
    const r = menu();
    r.trigger().click();
    await flush();
    r.state.options = OPTIONS;
    await flush();
    const field = r.field();
    expect(field.getAttribute('aria-activedescendant')).toBe(r.$$('[data-test=property-option]')[0].id);
    expect(r.$$('[data-test=property-option-prefix]').map((p) => p.textContent)).toEqual(['PLT-3', 'PLT-7']);
    expect(r.$('[data-test=property-empty]')).toBeNull();
    for (const k of ['a', ' ', 'Home', 'End']) expect(key(field, k).defaultPrevented).toBe(false);
    expect(field.getAttribute('aria-activedescendant')).toBe(r.$$('[data-test=property-option]')[0].id);
    key(field, 'ArrowDown');
    await nextTick();
    expect(field.getAttribute('aria-activedescendant')).toBe(r.$$('[data-test=property-option]')[1].id);
    key(field, 'Enter');
    await flush();
    expect(r.calls.picked).toEqual(['b7']);
    expect(r.$('[data-test=property-options]')).toBeNull();
    expect(document.activeElement).toBe(r.trigger());

    // Opened again: an empty field, asked afresh; nothing to pick leaves none active.
    r.state.options = [];
    r.trigger().click();
    await flush();
    expect(r.field().value).toBe('');
    expect(r.calls.search).toEqual(['', '']);
    r.state.options = OPTIONS;
    await flush();
    r.state.options = [];
    await flush();
    expect(r.field().getAttribute('aria-activedescendant')).toBeNull();
    key(r.field(), 'Escape');
    await flush();
    expect(r.$('[data-test=property-options]')).toBeNull();
  });

  it('a menu without search ignores what it would have typed, and its options change freely', async () => {
    const r = mount(PropertyMenu, { modelValue: 'b3', options: OPTIONS, ariaLabel: 'Pick' });
    r.$('[data-test=property-menu]').click();
    await flush();
    expect(r.$('[data-test=property-search]')).toBeNull();
    r.state.options = [...OPTIONS, { value: 'b9', label: 'Nine' }];
    await flush();
    expect(r.$$('[data-test=property-option]')).toHaveLength(3);
    expect(r.$('[data-test=property-empty]')).toBeNull();
  });
});

// ---------------------------------------------------------------------------

describe('IssueBlockers', () => {
  // A choice's words, without its icon's.
  const optionText = (o) => [...o.querySelectorAll(':scope > span:not([aria-hidden])')].map((x) => x.textContent.trim()).join(' ');
  const linkOf = (i) => `/teams/t1/issues/${i.identifier}`;
  function blockers(props = {}) {
    const changed = [];
    const r = mount(IssueBlockers, { teamId: 't1', issue: SELF, kind: 'blockedBy', list: [P3, P5], linkOf, ...props }, {
      listeners: { onChanged: (e) => changed.push(e) },
    });
    const kind = props.kind || 'blockedBy';
    return {
      ...r,
      changed,
      add: () => r.$(`[data-test=add-${kind}]`),
      rows: () => r.$$('[data-test=blocker-row]'),
      removes: () => r.$$('[data-test=blocker-remove]'),
      open: async () => {
        r.$(`[data-test=add-${kind}]`).click();
        await flush();
      },
    };
  }

  beforeEach(() => {
    api.searchIssues.mockResolvedValue({ issues: [SELF, P3, P7, { id: 'b9', identifier: 'PLT-9', title: 'Nine', status: 'notstarted' }] });
  });

  it('lists each as a link with its status, identifier and title, the resolved ones muted, under its term', () => {
    const r = blockers();
    const term = r.$('dt');
    expect(term.textContent).toBe('Blocked by');
    expect(r.$('ul').getAttribute('aria-labelledby')).toBe(term.id);
    const [open, done] = r.rows();
    expect(open.getAttribute('href')).toBe('/teams/t1/issues/PLT-3');
    expect(open.getAttribute('title')).toBe('PLT-3 Schema');
    expect(open.dataset.open).toBe('true');
    expect(open.querySelector('[data-test=status-icon]').getAttribute('aria-label')).toBe('Ongoing');
    expect(open.textContent.replace(/\s+/g, ' ').trim()).toContain('PLT-3');
    expect(open.lastElementChild.className).toContain('text-gray-800');
    expect(done.dataset.open).toBeUndefined();
    expect(done.lastElementChild.className).toContain('text-gray-400');
    expect(r.removes().map((b) => b.getAttribute('aria-label'))).toEqual(['Remove PLT-3 from blocked by', 'Remove PLT-5 from blocked by']);
    expect(r.removes()[0].className).toContain('focus-visible:opacity-100');
    expect(r.add().getAttribute('aria-label')).toBe('Add an issue it is blocked by');
  });

  it('Blocks names itself, and an empty list shows only Add', () => {
    const r = blockers({ kind: 'blocks', list: [] });
    expect(r.$('dt').textContent).toBe('Blocks');
    expect(r.$('ul')).toBeNull();
    expect(r.add().getAttribute('aria-label')).toBe('Add an issue it blocks');
    expect(r.add().textContent).toContain('Add');
  });

  it('Add searches the whole team, leaving out this issue and those listed, and adds the one picked', async () => {
    const r = blockers();
    await r.open();
    expect(api.searchIssues).toHaveBeenCalledWith('t1', { q: '', limit: 20 });
    expect(r.$('[data-test=property-search]').getAttribute('placeholder')).toBe('Title or PLT-12');
    const labels = r.$$('[data-test=property-option]').map(optionText);
    expect(labels).toEqual(['PLT-7 Auth', 'PLT-9 Nine']);
    expect(r.$$('[data-test=property-option] [data-test=status-icon]').map((s) => s.dataset.status)).toEqual(['backlog', 'notstarted']);

    // Typing searches as it pauses; only the latest answer is shown.
    const slow = deferred();
    api.searchIssues.mockReturnValueOnce(slow.promise).mockResolvedValueOnce({ issues: [P7] });
    await type(r.$('[data-test=property-search]'), 'au');
    await wait(200);
    await type(r.$('[data-test=property-search]'), 'auth ');
    await wait(200);
    expect(api.searchIssues).toHaveBeenLastCalledWith('t1', { q: 'auth', limit: 20 });
    slow.resolve({ issues: [{ id: 'b9', identifier: 'PLT-9', title: 'Nine', status: 'notstarted' }] });
    await flush();
    expect(r.$$('[data-test=property-option]').map(optionText)).toEqual(['PLT-7 Auth']);

    api.addIssueBlocker.mockResolvedValue({ issue: SELF, blockedBy: [P3, P7] });
    key(r.$('[data-test=property-search]'), 'Enter');
    await flush();
    expect(api.addIssueBlocker).toHaveBeenCalledWith('t1', 'i12', 'b7');
    expect(r.changed).toEqual([{ detail: { issue: SELF, blockedBy: [P3, P7] }, own: true }]);
  });

  it('while the search for what is typed is out, only the earlier answer\'s matches are offered, so a quick Enter adds the issue named', async () => {
    const r = blockers();
    await r.open();
    const pending = deferred();
    api.searchIssues.mockReturnValue(pending.promise);
    // Typed and entered before the search for it has even left.
    await type(r.$('[data-test=property-search]'), 'plt-9 ');
    expect(r.$$('[data-test=property-option]').map(optionText)).toEqual(['PLT-9 Nine']);
    api.addIssueBlocker.mockResolvedValue({ issue: SELF, blockedBy: [P3] });
    key(r.$('[data-test=property-search]'), 'Enter');
    await flush();
    expect(api.addIssueBlocker).toHaveBeenCalledWith('t1', 'i12', 'b9');

    // Words the earlier answer has no match for offer nothing, and say it is still searching.
    api.searchIssues.mockResolvedValueOnce({ issues: [P7] });
    await r.open();
    expect(r.$$('[data-test=property-option]').map(optionText)).toEqual(['PLT-7 Auth']);
    await type(r.$('[data-test=property-search]'), 'zzz');
    expect(r.$$('[data-test=property-option]')).toHaveLength(0);
    expect(r.$('[data-test=property-empty]').textContent).toBe('Searching…');
    // Enter then picks nothing, and keeps the menu and what was typed.
    key(r.$('[data-test=property-search]'), 'Enter');
    await flush();
    expect(api.addIssueBlocker).toHaveBeenCalledTimes(1);
    expect(r.$('[data-test=property-search]').value).toBe('zzz');
    await wait(200);
    pending.resolve({ issues: [] });
    await flush();
    expect(r.$('[data-test=property-empty]').textContent).toBe('No issues match');
  });

  it('a search that finds nothing says so, and one that fails says why and offers nothing', async () => {
    const r = blockers();
    api.searchIssues.mockResolvedValueOnce({});
    await r.open();
    expect(r.$('[data-test=property-empty]').textContent).toBe('No issues match');
    key(r.$('[data-test=property-search]'), 'Escape');
    await flush();

    api.searchIssues.mockRejectedValueOnce(failure(500, 'search broke'));
    await r.open();
    expect(r.$('[data-test=property-empty]').textContent).toBe('No issues match');
    expect(useToasts().toasts.value.at(-1).message).toBe('Search broke');

    // A failure older than the newest search changes nothing but says why.
    const slow = deferred();
    api.searchIssues.mockReturnValueOnce(slow.promise.then(() => { throw failure(500, 'late'); })).mockResolvedValueOnce({ issues: [P7] });
    await type(r.$('[data-test=property-search]'), 'a');
    await wait(200);
    await type(r.$('[data-test=property-search]'), 'au');
    await wait(200);
    slow.resolve();
    await flush();
    expect(r.$$('[data-test=property-option]')).toHaveLength(1);
  });

  it('a loop is refused under the picker, naming its path as links; the next opening clears it', async () => {
    const r = blockers();
    await r.open();
    api.addIssueBlocker.mockRejectedValue(failure(422, "PLT-7 already waits on PLT-12 (through PLT-9), so PLT-12 can't wait on PLT-7", { path: ['PLT-7', 'PLT-9', 'PLT-12'] }));
    key(r.$('[data-test=property-search]'), 'Enter');
    await flush();
    const refusal = r.$('[data-test=blocker-refusal]');
    expect(refusal.getAttribute('role')).toBe('alert');
    expect(refusal.querySelector('[data-test=field-error]').textContent).toContain("PLT-7 already waits on PLT-12 (through PLT-9), so PLT-12 can't wait on PLT-7");
    const links = [...refusal.querySelectorAll('[data-test=blocker-path] a')];
    expect(links.map((a) => a.getAttribute('href'))).toEqual(['/teams/t1/issues/PLT-7', '/teams/t1/issues/PLT-9', '/teams/t1/issues/PLT-12']);
    expect(refusal.querySelectorAll('[data-test=blocker-path] [aria-hidden]')).toHaveLength(2);
    expect(r.changed).toEqual([]);

    await r.open();
    expect(r.$('[data-test=blocker-refusal]')).toBeNull();
  });

  it('the cap is refused in its own words, with no path', async () => {
    const r = blockers();
    await r.open();
    api.addIssueBlocker.mockRejectedValue(failure(429, 'this issue already waits on its limit of 50 issues: remove one of its blockers first'));
    key(r.$('[data-test=property-search]'), 'Enter');
    await flush();
    expect(r.$('[data-test=field-error]').textContent).toBe('This issue already waits on its limit of 50 issues: remove one of its blockers first');
    expect(r.$('[data-test=blocker-path]')).toBeNull();
  });

  it('removes one, its tip hidden, and a refused remove says why', async () => {
    const r = blockers();
    const tip = useTooltipStore(pinia);
    r.removes()[0].dispatchEvent(new MouseEvent('mouseenter'));
    expect(tip.text).toBe('Remove');
    r.removes()[0].dispatchEvent(new MouseEvent('mouseleave'));
    tip.visible = true;
    api.removeIssueBlocker.mockResolvedValue({ issue: SELF, blockedBy: [P5] });
    r.removes()[0].click();
    await flush();
    expect(tip.visible).toBe(false);
    expect(api.removeIssueBlocker).toHaveBeenCalledWith('t1', 'i12', 'b3');
    expect(r.changed).toEqual([{ detail: { issue: SELF, blockedBy: [P5] }, own: true }]);

    api.removeIssueBlocker.mockRejectedValue(failure(404, 'not found'));
    r.removes()[1].click();
    await flush();
    expect(useToasts().toasts.value.at(-1).message).toBe('Not found');
    expect(r.changed).toHaveLength(1);
  });

  it('a removal hands the focus to the row now in its place, else the one above, else Add, once the list lets go of it', async () => {
    const P9 = { id: 'b9', identifier: 'PLT-9', title: 'Nine', status: 'notstarted' };
    const r = blockers({ list: [P3, P7, P9] });
    api.removeIssueBlocker.mockResolvedValue({ issue: SELF });
    const removeFocused = async (i) => {
      r.removes()[i].focus();
      r.removes()[i].click();
      await flush();
    };

    await removeFocused(1);
    // A read that still holds it (the page's own, from before) changes nothing yet.
    r.state.list = [P3, P7, P9];
    await flush();
    r.state.list = [P3, P9];
    await flush();
    expect(document.activeElement).toBe(r.rows()[1]);
    expect(document.activeElement.textContent).toContain('PLT-9');

    await removeFocused(1);
    r.state.list = [P3];
    await flush();
    expect(document.activeElement).toBe(r.rows()[0]);

    await removeFocused(0);
    r.state.list = [];
    await flush();
    expect(document.activeElement).toBe(r.add());

    // Focus that went somewhere else meanwhile stays there.
    r.state.list = [P3];
    await flush();
    const elsewhere = document.createElement('input');
    document.body.appendChild(elsewhere);
    r.removes()[0].click();
    await flush();
    elsewhere.focus();
    r.state.list = [];
    await flush();
    expect(document.activeElement).toBe(elsewhere);
  });

  it('Blocks adds and removes on the other issue, with this one as its blocker', async () => {
    const r = blockers({ kind: 'blocks', list: [P7] });
    expect(r.removes()[0].getAttribute('aria-label')).toBe('Remove PLT-7 from blocks');
    await r.open();
    api.addIssueBlocker.mockResolvedValue({ issue: P3 });
    key(r.$('[data-test=property-search]'), 'Enter');
    await flush();
    expect(api.addIssueBlocker).toHaveBeenCalledWith('t1', 'b3', 'i12');
    expect(r.changed.at(-1)).toEqual({ detail: { issue: P3 }, own: false });

    api.removeIssueBlocker.mockResolvedValue({ issue: P7 });
    r.removes()[0].click();
    await flush();
    expect(api.removeIssueBlocker).toHaveBeenCalledWith('t1', 'b7', 'i12');
    expect(r.changed.at(-1)).toEqual({ detail: { issue: P7 }, own: false });
  });

  it('a search still waiting when the list goes away is dropped', async () => {
    const r = blockers();
    await r.open();
    await type(r.$('[data-test=property-search]'), 'x');
    mounted.pop().unmount();
    await wait(200);
    expect(api.searchIssues).toHaveBeenCalledTimes(1);
    expect(r.el.innerHTML).toBe('');
  });
});

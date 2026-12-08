// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

import { describe, it, expect, beforeEach } from 'vitest';
import { createPinia, setActivePinia } from 'pinia';
import {
  ISSUE_STATUSES, PRIORITIES, PROJECT_COLORS, PROJECT_ICONS, PROJECT_STATUSES, TITLE_ACTIONS,
  formatDay, isDay, isPast, issueStatusLabel, longDay, personTip, priorityLabel, progressOf, projectStatusLabel, today,
} from '../utils/projects';
import { useTooltipStore } from '../../stores/tooltipStore';

describe('the Team Projects words', () => {
  it('names every status the API sends, the project ones with archived', () => {
    expect(PROJECT_STATUSES.map((s) => s.value)).toEqual(['backlog', 'notstarted', 'ongoing', 'blocked', 'completed', 'rejected', 'archived']);
    expect(ISSUE_STATUSES.map((s) => s.value)).toEqual(['backlog', 'notstarted', 'ongoing', 'blocked', 'completed', 'rejected']);
    expect(projectStatusLabel('notstarted')).toBe('Not started');
    expect(projectStatusLabel('archived')).toBe('Archived');
    expect(issueStatusLabel('archived')).toBe('archived');
    // A name this build does not know is shown as it came.
    expect(issueStatusLabel('paused')).toBe('paused');
    expect(issueStatusLabel(undefined)).toBe('');
  });

  it('has the priority scale, most pressing first, none when there is none', () => {
    expect(PRIORITIES.map((p) => p.value)).toEqual(['urgent', 'high', 'medium', 'low', 'none']);
    expect(priorityLabel('high')).toBe('High');
    expect(priorityLabel('')).toBe('No priority');
    expect(priorityLabel(null)).toBe('No priority');
  });

  it('keeps the project palette off the status and meter colours', () => {
    expect(PROJECT_COLORS.map((c) => c.value)).toEqual(['blue', 'purple', 'pink', 'red', 'sky', 'gray']);
    for (const c of PROJECT_COLORS) expect(c.text).not.toMatch(/green|amber|orange|yellow|indigo|emerald|lime/);
    expect(PROJECT_ICONS.map((i) => i.value)).toEqual(['stack', 'desktop', 'exchange', 'book', 'sync', 'machine', 'bolt', 'globe',
      'target', 'flask', 'bug', 'spark', 'terminal', 'chat']);
  });
});

describe('TITLE_ACTIONS', () => {
  const classes = TITLE_ACTIONS.split(' ');

  it('hides the header actions at rest, by opacity, so they keep their space and stay in the tab order', () => {
    expect(classes).toContain('opacity-0');
    expect(classes.filter((c) => /^(hidden|invisible|sr-only)$|:(hidden|invisible)$/.test(c))).toEqual([]);
  });

  it('shows them while the pointer is over the header or focus is inside it, and always on touch', () => {
    expect(classes).toEqual(expect.arrayContaining(['group-hover/title:opacity-100', 'group-focus-within/title:opacity-100', 'pointer-coarse:opacity-100']));
  });

  it('fades as the issue board does, and holds still for reduced motion', () => {
    expect(classes).toEqual(expect.arrayContaining(['transition-opacity', 'duration-150', 'motion-reduce:transition-none']));
  });
});

describe('progressOf', () => {
  it('counts completed out of all but the rejected', () => {
    expect(progressOf({ backlog: 4, notstarted: 6, ongoing: 7, blocked: 3, completed: 18, rejected: 4 }))
      .toEqual({ done: 18, total: 38, rejected: 4, ratio: 18 / 38 });
  });

  it('is nothing of nothing, without dividing by zero', () => {
    expect(progressOf()).toEqual({ done: 0, total: 0, rejected: 0, ratio: 0 });
    expect(progressOf({ rejected: 2, completed: null })).toEqual({ done: 0, total: 0, rejected: 2, ratio: 0 });
  });
});

describe('personTip', () => {
  const ada = { userId: 'u1', name: 'Ada' };
  const bea = { userId: 'u2', name: 'Bea' };
  const last = { owner: ada, workspace: 'agentrq-code', agent: 'Claude Code' };

  it('names the last person, their workspace and agent, then the assignee when someone else', () => {
    expect(personTip({ last, assignee: bea })).toBe('Ada · agentrq-code · Claude Code. Assigned to Bea');
    expect(personTip({ last, assignee: ada })).toBe('Ada · agentrq-code · Claude Code');
    expect(personTip({ last })).toBe('Ada · agentrq-code · Claude Code');
  });

  it('leaves out what is not known', () => {
    expect(personTip({ last: { owner: { email: 'c@x.io' } } })).toBe('c@x.io');
    expect(personTip({ last: { owner: null, agent: 'Codex' }, assignee: { email: 'd@x.io' } })).toBe('Someone · Codex. Assigned to d@x.io');
  });

  it('is the assignee, or unassigned, before any task', () => {
    expect(personTip({ assignee: bea })).toBe('Assigned to Bea');
    expect(personTip({})).toBe('Unassigned');
    expect(personTip()).toBe('Unassigned');
  });
});

describe('calendar days', () => {
  const now = new Date(2026, 11, 7, 23, 30);

  it('reads only a real day', () => {
    expect(isDay('2027-01-15')).toBe(true);
    expect(isDay('2027-13-45')).toBe(false);
    // Parsed, it rolls over to Mar 3: a day that does not exist is none.
    expect(isDay('2027-02-31')).toBe(false);
    expect(isDay('2028-02-29')).toBe(true);
    expect(isDay('2027-01-15T10:00')).toBe(false);
    expect(isDay('')).toBe(false);
    expect(isDay(null)).toBe(false);
  });

  it('is today on this device\'s calendar', () => {
    expect(today(now)).toBe('2026-12-07');
    expect(today(new Date(2027, 0, 3))).toBe('2027-01-03');
    expect(today()).toMatch(/^\d{4}-\d{2}-\d{2}$/);
  });

  it('shows a day near today without its year, and one far away with it', () => {
    expect(formatDay('2027-01-15', now)).toBe('Jan 15');
    expect(formatDay('2025-01-15', now)).toBe('Jan 15, 2025');
    expect(formatDay('', now)).toBe('');
    expect(formatDay('soon', now)).toBe('');
    expect(formatDay('2027-01-15')).toMatch(/^Jan 15/);
  });

  it('spells a day out for a tooltip, in UTC so no zone moves it', () => {
    expect(longDay('2027-01-15')).toBe('Fri, Jan 15, 2027');
    expect(longDay('')).toBe('');
  });

  it('says a day before today has passed, and today has not', () => {
    expect(isPast('2026-12-06', now)).toBe(true);
    expect(isPast('2026-12-07', now)).toBe(false);
    expect(isPast('', now)).toBe(false);
    expect(isPast('2000-01-01')).toBe(true);
  });
});

describe('the tooltip store', () => {
  beforeEach(() => setActivePinia(createPinia()));
  const at = { currentTarget: { getBoundingClientRect: () => ({ top: 100, bottom: 120, left: 200, right: 260, width: 60, height: 20 }) } };

  it('places a tip on each side of its point', () => {
    const tip = useTooltipStore();
    tip.show(at, 'left of it', 'left');
    expect(tip.visible).toBe(true);
    expect(tip.text).toBe('left of it');
    expect(tip.style).toEqual({ top: '110px', left: '188px', transform: 'translate(-100%, -50%)' });
    tip.show(at, 'r');
    expect(tip.style).toEqual({ top: '110px', left: '272px', transform: 'translateY(-50%)' });
    tip.show(at, 't', 'top');
    expect(tip.style).toEqual({ top: '92px', left: '230px', transform: 'translate(-50%, -100%)' });
    tip.show(at, 'b', 'bottom');
    expect(tip.style).toEqual({ top: '128px', left: '230px', transform: 'translateX(-50%)' });
    tip.hide();
    expect(tip.visible).toBe(false);
  });
});

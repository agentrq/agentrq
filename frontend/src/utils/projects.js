// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Team Projects: the words and small rules the projects and issues
 * components share. The API sends statuses, priorities and colours by name;
 * a name this file does not know is shown as it came, never dropped.
 */

export const PROJECT_STATUSES = [
  { value: 'backlog', label: 'Backlog' },
  { value: 'notstarted', label: 'Not started' },
  { value: 'ongoing', label: 'Ongoing' },
  { value: 'blocked', label: 'Blocked' },
  { value: 'completed', label: 'Completed' },
  { value: 'rejected', label: 'Rejected' },
  { value: 'archived', label: 'Archived' },
];

export const ISSUE_STATUSES = PROJECT_STATUSES.filter((s) => s.value !== 'archived');

// Linear's scale, most pressing first.
export const PRIORITIES = [
  { value: 'urgent', label: 'Urgent' },
  { value: 'high', label: 'High' },
  { value: 'medium', label: 'Medium' },
  { value: 'low', label: 'Low' },
  { value: 'none', label: 'No priority' },
];

// A project's own colours. None is green, amber or orange, which the status
// icons and the meters already speak with.
export const PROJECT_COLORS = [
  { value: 'blue', label: 'Blue', text: 'text-blue-500 dark:text-blue-400' },
  { value: 'purple', label: 'Purple', text: 'text-purple-500 dark:text-purple-400' },
  { value: 'pink', label: 'Pink', text: 'text-pink-500 dark:text-pink-400' },
  { value: 'red', label: 'Red', text: 'text-red-500 dark:text-red-400' },
  { value: 'sky', label: 'Sky', text: 'text-sky-500 dark:text-sky-400' },
  { value: 'gray', label: 'Gray', text: 'text-gray-500 dark:text-zinc-400' },
];

// A project's icons, as 24-unit outline paths, the app's Heroicons stroke.
export const PROJECT_ICONS = [
  { value: 'cube', label: 'Cube', path: 'M21 7.5l-9-5.25L3 7.5m18 0l-9 5.25m9-5.25v9l-9 5.25M3 7.5l9 5.25M3 7.5v9l9 5.25m0-9v9' },
  { value: 'desktop', label: 'Desktop', path: 'M9 17.25v1.007a3 3 0 01-.879 2.122L7.5 21h9l-.621-.621A3 3 0 0115 18.257V17.25m6-12V15a2.25 2.25 0 01-2.25 2.25H5.25A2.25 2.25 0 013 15V5.25m18 0A2.25 2.25 0 0018.75 3H5.25A2.25 2.25 0 003 5.25m18 0V12a2.25 2.25 0 01-2.25 2.25H5.25A2.25 2.25 0 013 12V5.25' },
  { value: 'exchange', label: 'Exchange', path: 'M7.5 21L3 16.5m0 0L7.5 12M3 16.5h13.5m0-13.5L21 7.5m0 0L16.5 12M21 7.5H7.5' },
  { value: 'book', label: 'Book', path: 'M12 6.042A8.967 8.967 0 006 3.75c-1.052 0-2.062.18-3 .512v14.25A8.987 8.987 0 016 18c2.305 0 4.408.867 6 2.292m0-14.25a8.966 8.966 0 016-2.292c1.052 0 2.062.18 3 .512v14.25A8.987 8.987 0 0018 18a8.967 8.967 0 00-6 2.292m0-14.25v14.25' },
  { value: 'sync', label: 'Sync', path: 'M16.023 9.348h4.992v-.001M2.985 19.644v-4.992m0 0h4.992m-4.993 0l3.181 3.183a8.25 8.25 0 0013.803-3.7M4.031 9.865a8.25 8.25 0 0113.803-3.7l3.181 3.182m0-4.991v4.99' },
  { value: 'machine', label: 'Machine', path: 'M21.75 17.25v-.228a4.5 4.5 0 00-.12-1.03l-2.268-9.64a3.375 3.375 0 00-3.285-2.602H7.923a3.375 3.375 0 00-3.285 2.602l-2.268 9.64a4.5 4.5 0 00-.12 1.03v.228m19.5 0a3 3 0 01-3 3H5.25a3 3 0 01-3-3m19.5 0a3 3 0 00-3-3H5.25a3 3 0 00-3 3m16.5 0h.008v.008h-.008v-.008zm-3 0h.008v.008h-.008v-.008z' },
  { value: 'bolt', label: 'Bolt', path: 'M3.75 13.5l10.5-11.25L12 10.5h8.25L9.75 21.75 12 13.5H3.75z' },
  { value: 'globe', label: 'Globe', path: 'M12 21a9.004 9.004 0 008.716-6.747M12 21a9.004 9.004 0 01-8.716-6.747M12 21c2.485 0 4.5-4.03 4.5-9S14.485 3 12 3m0 18c-2.485 0-4.5-4.03-4.5-9S9.515 3 12 3m0 0a8.997 8.997 0 017.843 4.582M12 3a8.997 8.997 0 00-7.843 4.582m15.686 0A11.953 11.953 0 0112 10.5c-2.998 0-5.74-1.1-7.843-2.918m15.686 0A8.959 8.959 0 0121 12c0 .778-.099 1.533-.284 2.253m0 0A17.919 17.919 0 0112 16.5c-3.162 0-6.133-.815-8.716-2.247m0 0A9.015 9.015 0 013 12c0-1.605.42-3.113 1.157-4.418' },
];

const labelIn = (list) => (value) => list.find((s) => s.value === value)?.label || value || '';
export const projectStatusLabel = labelIn(PROJECT_STATUSES);
export const issueStatusLabel = labelIn(ISSUE_STATUSES);
export const priorityLabel = (value) => labelIn(PRIORITIES)(value || 'none');

/**
 * Completed of all but the rejected, and the share done, of `counts` by
 * status: a turned-down issue is no work left, and no work done either.
 *
 * @param {Record<string, number>} counts
 * @returns {{ done: number, total: number, rejected: number, ratio: number }}
 */
export function progressOf(counts = {}) {
  const rejected = counts.rejected || 0;
  const total = Object.values(counts).reduce((n, c) => n + (c || 0), 0) - rejected;
  const done = counts.completed || 0;
  return { done, total, rejected, ratio: total ? done / total : 0 };
}

const nameOf = (person) => person?.name || person?.email || 'Someone';

/**
 * "Ada · agentrq-code · Claude Code. Assigned to Bea": who an issue's row
 * shows, said in words. `last` is the last task's owner, workspace and agent
 * (the open task, else the most recent); the assignee is named after it when
 * someone else. Before any task, the assignee alone.
 *
 * @param {{ last?: { owner: object, workspace?: string, agent?: string } | null, assignee?: object | null }} who
 */
export function personTip({ last = null, assignee = null } = {}) {
  if (!last) return assignee ? `Assigned to ${nameOf(assignee)}` : 'Unassigned';
  const who = [nameOf(last.owner), last.workspace, last.agent].filter(Boolean).join(' · ');
  const other = assignee && (!last.owner?.userId || assignee.userId !== last.owner.userId);
  return other ? `${who}. Assigned to ${nameOf(assignee)}` : who;
}

// ---------------------------------------------------------------------------
// Calendar days. A project's and an issue's dates are days ("2027-01-15"),
// never moments: they are read and drawn in UTC, so no time zone moves one,
// and they show no clock.

const DAY = /^\d{4}-\d{2}-\d{2}$/;
const dayOf = (d) => new Date(`${d}T00:00:00Z`);
// A day that exists: "2027-02-31" parses, as Mar 3, so it is read back.
export const isDay = (d) => typeof d === 'string' && DAY.test(d) && !Number.isNaN(dayOf(d).getTime()) && dayOf(d).toISOString().slice(0, 10) === d;

const pad = (n) => String(n).padStart(2, '0');

/** Today on this device's calendar, as "YYYY-MM-DD". */
export const today = (now = new Date()) => `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;

/** "Jan 15", with the year when it is not within half a year of today; "" for none. */
export function formatDay(d, now = new Date()) {
  if (!isDay(d)) return '';
  const near = Math.abs(dayOf(d) - dayOf(today(now))) < 182 * 86400000;
  return dayOf(d).toLocaleDateString('en-US', { month: 'short', day: 'numeric', ...(near ? {} : { year: 'numeric' }), timeZone: 'UTC' });
}

/** "Fri, Jan 15, 2027", for a tooltip; "" for none. */
export const longDay = (d) => (isDay(d)
  ? dayOf(d).toLocaleDateString('en-US', { weekday: 'short', month: 'short', day: 'numeric', year: 'numeric', timeZone: 'UTC' })
  : '');

/** Whether a calendar day is before today. */
export const isPast = (d, now = new Date()) => isDay(d) && d < today(now);

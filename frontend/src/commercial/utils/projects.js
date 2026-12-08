// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

/**
 * Team Projects: the words and small rules the projects and issues
 * components share. The API sends statuses, priorities and colours by name;
 * a name this file does not know is shown as it came, never dropped.
 */

import { withClock } from '../../composables/useTimeFormat';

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

// The priority scale, most pressing first.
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

// A project's icons, as outline paths on a 14px grid with a 1px line, the
// language of the status icons (projectGlyphs.js). The first is the default.
// A key once stored keeps its name: `cube` from before draws the stack.
export const PROJECT_ICONS = [
  { value: 'stack', label: 'Stack', path: 'M7 1.5L12.5 4.25L7 7L1.5 4.25Z M1.5 7L7 9.75L12.5 7 M1.5 9.75L7 12.5L12.5 9.75' },
  { value: 'desktop', label: 'Desktop', path: 'M3 2.5H11A1.5 1.5 0 0 1 12.5 4V8A1.5 1.5 0 0 1 11 9.5H3A1.5 1.5 0 0 1 1.5 8V4A1.5 1.5 0 0 1 3 2.5Z M7 9.5V12.5 M4.5 12.5H9.5' },
  { value: 'exchange', label: 'Exchange', path: 'M2.5 4.5H11.5 M9 2L11.5 4.5L9 7 M11.5 9.5H2.5 M5 7L2.5 9.5L5 12' },
  { value: 'book', label: 'Book', path: 'M7 3.5C5.75 2.75 4 2.5 1.5 2.5V11C4 11 5.75 11.25 7 12C8.25 11.25 10 11 12.5 11V2.5C10 2.5 8.25 2.75 7 3.5Z M7 3.5V12' },
  { value: 'sync', label: 'Sync', path: 'M2.5 6.5A4.5 4.5 0 0 1 10.75 4.25 M11.5 1.5V4.5H8.5 M11.5 7.5A4.5 4.5 0 0 1 3.25 9.75 M2.5 12.5V9.5H5.5' },
  { value: 'machine', label: 'Machine', path: 'M2.5 1.5H11.5A1 1 0 0 1 12.5 2.5V5.5A1 1 0 0 1 11.5 6.5H2.5A1 1 0 0 1 1.5 5.5V2.5A1 1 0 0 1 2.5 1.5Z M2.5 7.5H11.5A1 1 0 0 1 12.5 8.5V11.5A1 1 0 0 1 11.5 12.5H2.5A1 1 0 0 1 1.5 11.5V8.5A1 1 0 0 1 2.5 7.5Z M4 4H4.01 M4 10H4.01 M8.5 4H10.5 M8.5 10H10.5' },
  { value: 'bolt', label: 'Bolt', path: 'M8 1.5L3 8H6.75L6 12.5L11 6H7.25Z' },
  { value: 'globe', label: 'Globe', path: 'M12.5 7A5.5 5.5 0 1 1 1.5 7A5.5 5.5 0 1 1 12.5 7Z M7 1.5C5.6 3 4.75 4.9 4.75 7S5.6 11 7 12.5C8.4 11 9.25 9.1 9.25 7S8.4 3 7 1.5Z M1.5 7H12.5' },
  { value: 'target', label: 'Target', path: 'M12.5 7A5.5 5.5 0 1 1 1.5 7A5.5 5.5 0 1 1 12.5 7Z M9.5 7A2.5 2.5 0 1 1 4.5 7A2.5 2.5 0 1 1 9.5 7Z M7 7H7.01' },
  { value: 'flask', label: 'Flask', path: 'M5.5 1.5H8.5 M6 1.5V5.25L2.6 11.1A1 1 0 0 0 3.45 12.5H10.55A1 1 0 0 0 11.4 11.1L8 5.25V1.5 M3.9 9H10.1' },
  { value: 'bug', label: 'Bug', path: 'M10 8.5A3 3.5 0 0 1 4 8.5V7A3 3 0 0 1 10 7Z M5.25 4.5A1.75 1.75 0 0 1 8.75 4.5 M7 6V12 M4 7.5H1.5 M10 7.5H12.5 M4.25 10.5L2.25 12 M9.75 10.5L11.75 12 M4.5 4.25L2.75 2.5 M9.5 4.25L11.25 2.5' },
  { value: 'spark', label: 'Spark', path: 'M7 1.5C7.35 4.55 9.45 6.65 12.5 7C9.45 7.35 7.35 9.45 7 12.5C6.65 9.45 4.55 7.35 1.5 7C4.55 6.65 6.65 4.55 7 1.5Z' },
  { value: 'terminal', label: 'Terminal', path: 'M3 2.5H11A1.5 1.5 0 0 1 12.5 4V10A1.5 1.5 0 0 1 11 11.5H3A1.5 1.5 0 0 1 1.5 10V4A1.5 1.5 0 0 1 3 2.5Z M4.5 5.5L6.5 7L4.5 8.5 M8 8.5H10' },
  { value: 'chat', label: 'Chat', path: 'M3 2.5H11A1.5 1.5 0 0 1 12.5 4V8.5A1.5 1.5 0 0 1 11 10H6.5L3.5 12.5V10H3A1.5 1.5 0 0 1 1.5 8.5V4A1.5 1.5 0 0 1 3 2.5Z' },
];

// Keys stored before the set had its current names, and the icon each draws.
const PROJECT_ICON_ALIASES = { cube: 'stack' };

/** A stored key by its current name; a key this build does not know stays as it is. */
export const projectIconKey = (key) => PROJECT_ICON_ALIASES[key] || key;

/** The PROJECT_ICONS entry a stored key draws; the default for one it does not know. */
export const projectIconOf = (key) => {
  const value = projectIconKey(key);
  return PROJECT_ICONS.find((i) => i.value === value) || PROJECT_ICONS[0];
};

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

// ---------------------------------------------------------------------------
// Issues in a list or on a board.

/**
 * A member as the issue screens show one: a picture, else an initial.
 *
 * @typedef {object} IssueMember
 * @property {string} userId
 * @property {string} [name]
 * @property {string} [email]
 * @property {string} [picture]
 */

/**
 * One issue as a list row or a board card takes it. Names follow the design
 * (Pano 0nCjb0R908y); status and priority are names, never numbers.
 *
 * @typedef {object} IssueRow
 * @property {string} id
 * @property {string} identifier "PLT-12": the team's key and the issue's number in the team
 * @property {string} title
 * @property {string} status backlog, notstarted, ongoing, blocked, completed or rejected
 * @property {string} priority urgent, high, medium, low or none
 * @property {number} sortOrder its place in its status's column, lowest first
 * @property {string} [parentId] the parent issue's id; "" or absent at the top level
 * @property {IssueMember | null} [assignee] the member someone picked; Mine filters by it
 * @property {IssueMember | null} [worker] the last person: the current task's owner, null before any task
 * @property {string} [agent] the agent that last worked in the current task
 * @property {string} [workspaceName] the current task's workspace
 * @property {string} [openTaskId] the open task, while there is one: the status then follows it
 * @property {{ completed: number, total: number }} [subIssues] for an issue with sub-issues
 * @property {{ id: string, name: string } | null} [milestone]
 * @property {string} updatedAt ISO time of its last change
 */

/**
 * What IssuePerson shows for an issue: the last person, their workspace and
 * agent, once work has started; null before.
 *
 * @param {IssueRow} issue
 */
export const lastWorker = (issue) => (issue.worker
  ? { owner: issue.worker, workspace: issue.workspaceName || '', agent: issue.agent || '' }
  : null);

/** Whether a task's status is still open: not completed, rejected or archived. */
export const isOpenTask = (status) => Boolean(status) && !['completed', 'rejected', 'archived'].includes(status);

// The agents the issue screens name, by a word in the id an agent gave
// itself ("claude-code", "codex-mcp-client"); any other is shown as it came.
const AGENT_NAMES = [['claude', 'Claude Code'], ['codex', 'Codex'], ['gemini', 'Gemini CLI'], ['copilot', 'GitHub Copilot'], ['cursor', 'Cursor'], ['opencode', 'OpenCode']];

/** "Claude Code" for "claude-code": an agent's name as people say it. */
export function agentLabel(agent = '') {
  const words = String(agent).toLowerCase().split(/[^a-z0-9]+/);
  return AGENT_NAMES.find(([w]) => words.includes(w))?.[1] || agent;
}

/**
 * The API's issue (a search row, or a detail's issue, parent or sub-issue) as
 * the list, the board and the issue page take it: the one place the two
 * shapes meet. Every field the API sends is kept, so a page can still read
 * `version`, `projectId` or `description`.
 *
 * @returns {IssueRow & Record<string, unknown>}
 */
export function issueRowOf(api) {
  return {
    ...api,
    parentId: api.parentId || '',
    assignee: api.assignee || null,
    worker: api.worker || null,
    agent: agentLabel(api.agent || ''),
    workspaceName: api.workspace?.name || '',
    openTaskId: api.taskId && isOpenTask(api.taskStatus) ? api.taskId : '',
    subIssues: api.subIssues ? { completed: api.subIssuesCompleted || 0, total: api.subIssues } : null,
    milestone: api.milestoneId ? { id: api.milestoneId, name: api.milestoneName || '' } : null,
    blockedByOpen: api.blockedByOpen || 0,
    openBlockers: api.openBlockers || [],
  };
}

/** Whether a blocker still holds an issue up: until it is completed or rejected. */
export const isOpenBlocker = (b) => !['completed', 'rejected'].includes(b.status);

/** Blockers in reading order: the open ones first, each group as it came. */
export const sortBlockers = (list = []) => [...list.filter(isOpenBlocker), ...list.filter((b) => !isOpenBlocker(b))];

/**
 * What a row's blocked mark says: "Blocked by PLT-3, PLT-7" from the open
 * blockers' identifiers (a row names three at most: the rest are "+2");
 * '' when nothing open holds it up.
 */
export function blockedTip(issue) {
  const named = issue.openBlockers || [];
  if (!named.length) return '';
  const more = (issue.blockedByOpen || 0) - named.length;
  return `Blocked by ${named.join(', ')}${more > 0 ? ` +${more}` : ''}`;
}

/**
 * The Work on it dialog's warning: "Waits on PLT-3 (Ongoing). You can still
 * start.", the first two open blockers named, the rest counted; '' with none.
 */
export function waitsOnNote(blockers = []) {
  const open = blockers.filter(isOpenBlocker);
  if (!open.length) return '';
  const named = open.slice(0, 2).map((b) => `${b.identifier} (${issueStatusLabel(b.status)})`);
  const rest = open.length - named.length;
  let list = named.join(rest ? ', ' : ' and ');
  if (rest) list += ` and ${rest} more`;
  return `Waits on ${list}. You can still start.`;
}

/** Whether an issue's status follows an open task, so no hand may move it. */
export const followsTask = (issue) => Boolean(issue.openTaskId);

/** The people filter's own choices; any other value is a member's userId, and '' is anyone. */
export const PEOPLE = { mine: 'mine', worked: 'worked', unassigned: 'unassigned' };

/**
 * A project's or issue's header actions: shown while the pointer is over the header or focus
 * is inside it, and always on touch. Opacity keeps their space, so the title never moves.
 */
export const TITLE_ACTIONS = 'flex items-center gap-1 opacity-0 group-hover/title:opacity-100 group-focus-within/title:opacity-100 pointer-coarse:opacity-100 transition-opacity duration-150 motion-reduce:transition-none';

export const LOCKED_TIP = 'Its status follows its task, so it moves on its own';

/** Lowest `sortOrder` first; equal ones keep the order they came in. */
export const bySortOrder = (a, b) => (a.sortOrder || 0) - (b.sortOrder || 0);

/**
 * A status's issues in reading order, each sub-issue right under its parent
 * when the parent is among them, one step in. A sub-issue whose parent is
 * elsewhere (another status, filtered out) stands at the top level, and so
 * does one whose parent is itself nested: one level, and nothing dropped.
 *
 * @param {IssueRow[]} issues
 * @returns {{ issue: IssueRow, depth: 0 | 1 }[]}
 */
export function nestIssues(issues) {
  const sorted = [...issues].sort(bySortOrder);
  const here = new Map(sorted.map((i) => [i.id, i]));
  const top = (i) => !here.has(i.parentId);
  const nested = (i) => !top(i) && top(here.get(i.parentId));
  const out = [];
  for (const issue of sorted) {
    if (nested(issue)) continue;
    out.push({ issue, depth: 0 });
    for (const sub of sorted) if (sub.parentId === issue.id && nested(sub)) out.push({ issue: sub, depth: 1 });
  }
  return out;
}

/**
 * The `sortOrder` that puts an issue between two neighbours in a column:
 * halfway, or a step past the one neighbour there is, or 0 alone.
 *
 * @param {IssueRow | undefined} before
 * @param {IssueRow | undefined} after
 */
export function orderBetween(before, after) {
  if (before && after) return ((before.sortOrder || 0) + (after.sortOrder || 0)) / 2;
  if (before) return (before.sortOrder || 0) + 1;
  if (after) return (after.sortOrder || 0) - 1;
  return 0;
}

/** "12m", "3h", "2d", "Nov 4": as short as a fixed slot at a row's end allows. */
export function shortAgo(at, now = Date.now()) {
  const ms = now - new Date(at).getTime();
  if (Number.isNaN(ms)) return '';
  // A time just ahead of this clock is the server's clock a little ahead: now.
  const m = Math.floor(Math.max(ms, 0) / 60000);
  if (m < 1) return 'now';
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h}h`;
  const d = Math.floor(h / 24);
  if (d < 30) return `${d}d`;
  return new Date(at).toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
}

/** "Dec 6, 14:05", on the account's clock; "" for no time. */
export function moment(at, format) {
  const d = new Date(at);
  if (!at || Number.isNaN(d.getTime())) return '';
  return `${d.toLocaleDateString('en-US', { month: 'short', day: 'numeric' })}, ${d.toLocaleTimeString('en-US', withClock({ hour: '2-digit', minute: '2-digit' }, format))}`;
}

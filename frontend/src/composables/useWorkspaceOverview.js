// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The workspaces page: each workspace a card with its first few Active tasks,
 * and its forks under it rather than beside it.
 *
 * Kept out of the view so the decisions are plain functions with tests: which
 * card a fork sits under, what a search leaves, which column a card goes in,
 * and what a card's counts say.
 */

import { taskDotClass } from './useTaskStatusStyle';

/** How many tasks a card shows, one fewer than the server's preview holds. */
export const OVERVIEW_TASKS = 3;

/** On a phone a card shows as many. */
export const OVERVIEW_TASKS_NARROW = 3;

const FINISHED = new Set(['completed', 'rejected']);

/**
 * Workspaces as cards: every workspace that is not a fork, each with its forks.
 *
 * A fork whose parent is not in the list (archived, or not loaded yet) stands
 * as a card of its own rather than disappearing.
 *
 * @param {Array<{ id: string, forkOfId?: string }>} workspaces
 * @returns {Array<{ workspace: object, forks: object[] }>}
 */
export function groupWorkspaces(workspaces) {
  const ids = new Set(workspaces.map((w) => w.id));
  const forksOf = new Map();
  for (const w of workspaces) {
    if (w.forkOfId && ids.has(w.forkOfId)) {
      if (!forksOf.has(w.forkOfId)) forksOf.set(w.forkOfId, []);
      forksOf.get(w.forkOfId).push(w);
    }
  }
  return workspaces
    .filter((w) => !(w.forkOfId && ids.has(w.forkOfId)))
    .map((workspace) => ({ workspace, forks: forksOf.get(workspace.id) ?? [] }));
}

/** Whether a workspace's name or description contains the query, ignoring case. */
export function workspaceMatches(workspace, query) {
  const q = query.toLowerCase();
  return workspace.name.toLowerCase().includes(q) || !!workspace.description?.toLowerCase().includes(q);
}

/**
 * The cards a search leaves. A parent that matches keeps all its forks; one
 * that does not stays, dimmed, only to hold the forks that do.
 *
 * @returns {Array<{ workspace: object, forks: object[], dimmed: boolean }>}
 */
export function filterWorkspaceGroups(groups, query) {
  if (!query) return groups.map((g) => ({ ...g, dimmed: false }));
  const result = [];
  for (const g of groups) {
    if (workspaceMatches(g.workspace, query)) {
      result.push({ ...g, dimmed: false });
      continue;
    }
    const forks = g.forks.filter((f) => workspaceMatches(f, query));
    if (forks.length > 0) result.push({ workspace: g.workspace, forks, dimmed: true });
  }
  return result;
}

/**
 * Cards into columns, each into whichever is shortest so far, counting a card
 * with its forks as that many cards. Reading order stays roughly row by row,
 * and a workspace with forks does not leave a gap beside it.
 */
export function splitIntoColumns(groups, columns) {
  const cols = Array.from({ length: columns }, () => []);
  const heights = new Array(columns).fill(0);
  for (const g of groups) {
    const i = heights.indexOf(Math.min(...heights));
    cols[i].push(g);
    heights[i] += 1 + g.forks.length;
  }
  return cols;
}

/**
 * The overview response as a lookup by workspace id. A workspace with no tasks
 * has no entry in the response, and none here.
 *
 * @param {{ workspaces?: Array<{ workspaceId: string, counts: object, tasks: object[] }> }} res
 * @returns {Map<string, { counts: object, tasks: object[] }>}
 */
export function indexOverview(res) {
  return new Map((res?.workspaces ?? []).map((w) => [w.workspaceId, { counts: w.counts ?? {}, tasks: w.tasks ?? [] }]));
}

// Each count's dot is the status dot of the tasks it counts, without the glow
// and the pulse: a row of them would be all motion.
const CHIPS = [
  { key: 'pending', label: 'Action required', short: 'Action', text: 'text-yellow-600 dark:text-yellow-400', dot: 'bg-yellow-400' },
  { key: 'ongoing', label: 'Ongoing', short: 'Ongoing', text: 'text-green-600 dark:text-green-500', dot: 'bg-green-500' },
  { key: 'notstarted', label: 'Not started', short: 'To do', text: 'text-gray-500 dark:text-zinc-400', dot: 'bg-gray-400 dark:bg-zinc-500' },
  { key: 'scheduled', label: 'Scheduled', short: 'Scheduled', text: 'text-cyan-600 dark:text-cyan-400', dot: 'bg-cyan-400' },
];

// The sidebar's mark for a workspace, most urgent first: a task waiting on the
// person's approval, then a blocked one, then one running.
const ACTIVITY = [
  { key: 'pending', label: 'Waiting on you' },
  { key: 'blocked', label: 'Blocked' },
  { key: 'ongoing', label: 'Task ongoing' },
];

/**
 * A sidebar row's activity: the tone of its bullet (null for none) with its
 * dot class and label, and how many tasks are queued for the agent. An ongoing
 * task whose agent is offline pulses red instead of green.
 *
 * @param {Record<string, number>} counts  a workspace's overview counts
 * @param {boolean} [agentConnected=true]  whether the workspace's agent is online
 * @returns {{ tone: string|null, dot: string, label: string, queued: number }}
 */
export function sidebarActivity(counts = {}, agentConnected = true) {
  const hit = ACTIVITY.find((a) => counts[a.key] > 0);
  const tone = hit?.key ?? null;
  const dot = tone === 'ongoing' && !agentConnected
    ? `${taskDotClass('blocked')} animate-pulse`
    : tone ? taskDotClass(tone) : '';
  return { tone, dot, label: hit?.label ?? '', queued: counts.queued > 0 ? counts.queued : 0 };
}

/**
 * A workspace's status dot, the same in the sidebar and the workspace's own
 * header: its activity when it has any, otherwise the agent's state, still.
 * Only a running task moves; an idle agent does not.
 *
 * @param {Record<string, number>} counts  a workspace's overview counts
 * @param {boolean} agentConnected  whether the workspace's agent is online
 * @param {boolean} [asking]  whether its agent's question waits in its terminal
 * @returns {{ dot: string, label: string }}
 */
export function workspaceDot(counts, agentConnected, asking = false) {
  // A question waiting in the agent's terminal needs the person before anything.
  if (asking) return { dot: taskDotClass('pending'), label: 'Waiting for you in its terminal' };
  const activity = sidebarActivity(counts, agentConnected);
  if (activity.tone) return { dot: activity.dot, label: activity.label };
  return agentConnected
    ? { dot: 'bg-green-500 dark:bg-green-400 shadow-[0_0_6px_rgba(34,197,94,0.4)]', label: 'Agent Online' }
    : { dot: 'bg-gray-300 dark:bg-zinc-600', label: 'Agent Offline' };
}

/**
 * The one task a sidebar row names: the ongoing one, else the blocked one, else
 * none. The overview lists a workspace's ongoing tasks first, then its blocked.
 *
 * @param {Array<{ status: string }>} [tasks]  a workspace's overview tasks
 */
export function currentTask(tasks = []) {
  return tasks.find((t) => t.status === 'ongoing') ?? tasks.find((t) => t.status === 'blocked') ?? null;
}

/**
 * A card's counts, the ones that are not zero, in the Active tab's order with
 * what needs the person first.
 */
export function countChips(counts = {}) {
  return CHIPS.filter((c) => counts[c.key] > 0).map((c) => ({ ...c, count: counts[c.key] }));
}

/** Whether a preview row is a finished task, shown greyed. */
export function isFinished(task) {
  return FINISHED.has(task.status);
}

/**
 * Runs `reload` once for any number of calls made while it is running, and
 * once more afterwards if any were: a burst of task events costs two fetches,
 * not one each, and the last one always sees the latest state.
 */
export function coalesce(reload) {
  let running = null;
  let again = false;
  return function run() {
    if (running) {
      again = true;
      return running;
    }
    running = (async () => {
      do {
        again = false;
        try {
          await reload();
        } catch (err) {
          console.error('Refreshing the workspaces overview failed:', err);
        }
      } while (again);
      running = null;
    })();
    return running;
  };
}

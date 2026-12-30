// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The tasks a task waits on: no agent is given it until they are completed.
 * On screen it is "waiting", never "blocked", which already means that the
 * agent needs a person.
 */

import { isOneTime } from './useCron';
import { looksLikeTaskId, matchTasks } from './useTaskFinder';

/** How many tasks one task may wait on; the server refuses more. */
export const MAX_BLOCKERS = 20;

/** What a task may still wait on: one that ended holds nothing back. */
const OPEN = ['notstarted', 'ongoing', 'blocked', 'cron', 'paused'];
export const OPEN_STATUSES = OPEN.join(',');

/** Whether the tasks this one waits on can still be changed. */
export const mayWait = (task) => ['notstarted', 'cron', 'paused'].includes(task?.status);

/** Whether the task runs again and again: it never completes, and waits on none. */
export const repeats = (task) => !!task?.cronSchedule && !isOneTime(task.cronSchedule);

/** "Waiting on 2" for a task held back, '' for any other. */
export const waitingLabel = (task) =>
  (mayWait(task) && task.waitingOn > 0 ? `Waiting on ${task.waitingOn}` : '');

/**
 * The tasks to offer for `query`: the recent ones first, then those only this
 * device's copies know, then the one task a whole ID names.
 *
 * @param {string} query
 * @param {object} from
 * @param {object[]} from.recent the account's recent open tasks
 * @param {string[]} from.exclude ids not to offer
 * @param {(query: string) => Promise<object[]|null>} from.searchSaved
 * @param {(id: string) => Promise<object|null>} from.lookUp
 * @param {number} [limit]
 */
export async function findBlockers(query, { recent, exclude, searchSaved, lookUp }, limit = 8) {
  const seen = new Set(exclude);
  const offered = (tasks) => (tasks || []).filter((t) => {
    if (!t || seen.has(t.id) || !OPEN.includes(t.status) || repeats(t)) return false;
    seen.add(t.id);
    return true;
  });
  // Every recent match, since some of them are not offered.
  const found = offered(matchTasks(recent, query, recent.length));
  if (query.trim()) found.push(...offered(await searchSaved(query)));
  if (!found.length && looksLikeTaskId(query)) found.push(...offered([await lookUp(query.trim())]));
  return found.slice(0, limit);
}

/** The linked tasks, with what a live event says of one of them. */
export function withTaskUpdate(linked, task) {
  if (!linked.some((t) => t.id === task.id && (t.status !== task.status || t.title !== task.title))) return linked;
  return linked.map((t) => (t.id === task.id ? { ...t, title: task.title, status: task.status } : t));
}

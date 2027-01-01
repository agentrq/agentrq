// Copyright 2027 Contextual, Inc. https://agentrq.com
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

/**
 * The open statuses, by the reads they are listed with: the server caps a list
 * after sorting it by status, so in one read many schedules hide the rest.
 */
export const OPEN_READS = ['ongoing,blocked', 'notstarted,paused', 'cron'];

/** Those of them that list the tasks that may still be made to wait. */
export const WAITING_READS = OPEN_READS.slice(1);

/** Whether the tasks this one waits on can still be changed. */
export const mayWait = (task) => ['notstarted', 'cron', 'paused'].includes(task?.status);

/** Whether the task runs again and again: it never completes, and waits on none. */
export const repeats = (task) => !!task?.cronSchedule && !isOneTime(task.cronSchedule);

/** Whether a person may change what the task waits on. */
export const mayChangeWaits = (task) => mayWait(task) && !repeats(task);

/** Whether another task may be made to wait on this one: one that ended holds nothing back. */
export const mayBeNeeded = (task) => OPEN.includes(task?.status) && !repeats(task);

/** "Waiting on 2" for a task held back, '' for any other. */
export const waitingLabel = (task) =>
  (mayWait(task) && task.waitingOn > 0 ? `Waiting on ${task.waitingOn}` : '');

/**
 * What the tasks in `blockedBy` are to the task. "Waiting" only where the
 * server holds it back: not a blocked one, as an import makes them, nor one
 * started all the same.
 */
export function blockedByLabel(task, blockedBy) {
  const open = task.status !== 'completed' && blockedBy.some((t) => t.status !== 'completed');
  return waitingLabel(task) || (open ? 'Needs' : 'Waited on');
}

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
 * @param {boolean} [from.toWait] offer the tasks that may be made to wait, not those to wait on
 * @param {number} [limit]
 */
export async function findBlockers(query, { recent, exclude, searchSaved, lookUp, toWait = false }, limit = 8) {
  const seen = new Set(exclude);
  const offered = (tasks) => (tasks || []).filter((t) => {
    if (!t || seen.has(t.id) || !(toWait ? mayChangeWaits(t) : mayBeNeeded(t))) return false;
    seen.add(t.id);
    return true;
  });
  // Every recent match, since some of them are not offered.
  const found = offered(matchTasks(recent, query, recent.length));
  if (query.trim()) found.push(...offered(await searchSaved(query)));
  if (!found.length && looksLikeTaskId(query)) found.push(...offered([await lookUp(query.trim())]));
  return found.slice(0, limit);
}

/**
 * Whether a live event may have changed what task `id` waits on or what needs
 * it, `linked` being the ids of those it has. No event names a task's links, so
 * a task that waits on anything may be one that has just begun to need this one.
 */
export function mayChangeLinks({ type, payload }, id, linked) {
  if (type === 'task.deleted') return linked.includes(payload?.id);
  if (!['task.created', 'task.updated', 'status.updated'].includes(type) || !payload) return false;
  return payload.id === id || linked.includes(payload.id) || payload.waitingOn > 0;
}

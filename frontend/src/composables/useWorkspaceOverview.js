// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What the sidebar says of each workspace, from the task overview: its dot, its
 * counts and the one task it is on.
 */

import { taskDotClass } from './useTaskStatusStyle';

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
 * The task a fork's row names while it is on none: its next not started one,
 * else the last it completed, else none. The overview lists the not started in
 * queue order, and the finished newest first.
 *
 * @param {Array<{ status: string }>} [tasks]  a workspace's overview tasks
 */
export function nextOrLastTask(tasks = []) {
  return tasks.find((t) => t.status === 'notstarted') ?? tasks.find((t) => t.status === 'completed') ?? null;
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

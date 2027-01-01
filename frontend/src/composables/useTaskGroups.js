// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Which sections a task list shows for a given filter, and what goes in each.
 *
 * The distinction that matters here is **primary** versus **supplementary**
 * sections, because it decides what an empty one does:
 *
 * - A *primary* section is the reason you opened the page. It is always
 *   returned, empty or not, so the list can say "No … tasks found" rather than
 *   rendering a blank column. Ongoing, Not Started, Action Required, Completed
 *   and — on its own page — Scheduled.
 * - A *supplementary* section only appears alongside others on the combined
 *   Active view. Blocked, Rejected, and Scheduled when seen from Active. An
 *   empty one is omitted, because five "nothing here" cards stacked up is
 *   noise, not information.
 *
 * Scheduled is the section that is primary on one page and supplementary on
 * another, and treating it as supplementary everywhere is what left the
 * Scheduled page rendering an entirely empty column.
 *
 * Extracted from TaskListView so this can be tested: the view is a large
 * component wired to a router, a store and network calls, and the project has
 * no component-test harness.
 */

import { listedAs } from './useTaskStatusStyle';
import { waitsOnPerson } from './useWaiting';
import { onlineFirst, workspaceTree } from './useWorkspaceForks';

/**
 * Tasks awaiting something from the person, rather than from the agent.
 *
 * @param {Array<object>} tasks
 */
export function pendingOnHuman(tasks) {
  return tasks.filter(waitsOnPerson);
}

/**
 * @param {Array<object>} tasks
 * @param {string} filter  'active' | 'ongoing' | 'notstarted' | 'pending' | 'completed' | 'scheduled'
 * @param {{ nextRunAt?: (cronSchedule: string, missedAt?: string) => Date }} [options]
 *        nextRunAt orders the scheduled section by when each task next fires.
 *        Injected rather than imported so this stays free of the cron composable.
 * @returns {Array<{ title: string, tasks: Array<object> }>}
 */
export function buildTaskGroups(tasks, filter, { nextRunAt } = {}) {
  const all = Array.isArray(tasks) ? tasks : [];
  const f = filter || 'active';
  const withStatus = (status) => all.filter((t) => listedAs(t) === status);

  const blocked = withStatus('blocked');
  const rejected = withStatus('rejected');
  const groups = [];

  if (f === 'active' || f === 'ongoing') {
    groups.push({ title: 'Ongoing', tasks: withStatus('ongoing') });
    if (blocked.length > 0) groups.push({ title: 'Blocked', tasks: blocked });
  }

  if (f === 'active' || f === 'notstarted') {
    groups.push({ title: 'Not Started', tasks: withStatus('notstarted') });
  }

  if (f === 'pending') {
    groups.push({ title: 'Action Required', tasks: pendingOnHuman(all) });
  }

  if (f === 'completed') {
    groups.push({ title: 'Completed', tasks: withStatus('completed') });
    if (rejected.length > 0) groups.push({ title: 'Rejected', tasks: rejected });
  }

  if (f === 'active' || f === 'scheduled') {
    const scheduled = sortByNextRun(withStatus('cron'), nextRunAt);
    // Primary on its own page, supplementary on Active. Omitting it when empty
    // on the Scheduled page is what left that page with nothing in the column
    // at all — no heading, no count, no empty state.
    if (f === 'scheduled' || scheduled.length > 0) {
      groups.push({ title: 'Scheduled', tasks: scheduled });
    }
  }

  return groups;
}

/**
 * The same tasks by workspace, as the sidebar lists them: in its order, each
 * fork's tasks under its parent. Within one, what needs the person first, then
 * the order of the sections, and finished tasks by when they ended. A workspace with no task is left out; one not in
 * the list goes last, unnamed.
 *
 * @param {Array<{ title: string, tasks: Array<object> }>} groups  from `buildTaskGroups`
 * @param {Array<object>} workspaces
 * @returns {Array<{ id: string, workspace: object|null, forks: Array<object>, tasks: Array<object> }>}
 */
export function groupByWorkspace(groups, workspaces = []) {
  const shown = onlineFirst(workspaceTree(workspaces))
    .map(({ workspace, forks }) => ({ id: String(workspace.id), workspace, forks, tasks: [] }));
  const groupOf = new Map(shown.flatMap((g) => [g.workspace, ...g.forks].map((w) => [String(w.id), g])));
  for (const task of groups.flatMap((g) => g.tasks)) {
    const id = String(task.workspaceId);
    if (!groupOf.has(id)) {
      groupOf.set(id, { id, workspace: null, forks: [], tasks: [] });
      shown.push(groupOf.get(id));
    }
    groupOf.get(id).tasks.push(task);
  }
  const need = (t) => (waitsOnPerson(t) ? 0 : asksPerson(t) ? 1 : 2);
  return shown
    .filter((g) => g.tasks.length > 0)
    .map((g) => ({ ...g, tasks: [...g.tasks].sort((a, b) => need(a) - need(b) || (finished(a) && finished(b) ? changedAt(b) - changedAt(a) : 0)) }));
}

/**
 * The same tasks in one list for every workspace, by what they need now:
 * yours to answer, stuck, being worked on, then the rest by status. One task
 * is in one section, and a section with none is left out. The latest word
 * comes first in the sections of tasks at work; the queue and the schedules
 * keep their own order.
 *
 * @param {Array<{ title: string, tasks: Array<object> }>} groups  from `buildTaskGroups`
 * @param {(task: object) => boolean} online  whether the agent that has it is
 * @returns {Array<{ id: string, title: string, tone: string, hint: string, tasks: Array<object> }>}
 */
export function groupByNeed(groups, online = () => true) {
  const sections = [
    { id: 'needs', title: 'Needs you', tone: 'pending', hint: '' },
    { id: 'stuck', title: 'Stuck', tone: 'blocked', hint: 'Blocked, or the agent is offline' },
    { id: 'ongoing', title: 'Working', tone: 'ongoing', hint: '' },
    { id: 'notstarted', title: 'Not started', tone: 'notstarted', hint: '' },
    { id: 'cron', title: 'Scheduled', tone: 'cron', hint: '' },
  ].map((s) => ({ ...s, tasks: [] }));
  const byId = Object.fromEntries(sections.map((s) => [s.id, s]));
  for (const t of groups.flatMap((g) => g.tasks)) {
    const status = listedAs(t);
    if (waitsOnPerson(t) || asksPerson(t)) byId.needs.tasks.push(t);
    else if (status === 'blocked' || (status === 'ongoing' && !online(t))) byId.stuck.tasks.push(t);
    else byId[status]?.tasks.push(t);
  }
  const lastWord = (t) => Date.parse(lastMessageOf(t)?.at || t.updatedAt) || 0;
  for (const id of ['needs', 'stuck', 'ongoing']) byId[id].tasks.sort((a, b) => lastWord(b) - lastWord(a));
  return sections.filter((s) => s.tasks.length > 0);
}

/**
 * Finished tasks by the day they ended, the latest first: nobody has to act on
 * them, so when is what tells them apart.
 *
 * @param {Array<{ title: string, tasks: Array<object> }>} groups  from `buildTaskGroups`
 * @param {Date} now
 * @returns {Array<{ id: string, title: string, tasks: Array<object> }>}
 */
export function groupByDay(groups, now = new Date()) {
  const daysAgo = (n) => new Date(now.getFullYear(), now.getMonth(), now.getDate() - n).getTime();
  const sections = [
    { id: 'today', title: 'Today', since: daysAgo(0) },
    { id: 'yesterday', title: 'Yesterday', since: daysAgo(1) },
    { id: 'week', title: 'Last 7 days', since: daysAgo(6) },
    { id: 'earlier', title: 'Earlier', since: -Infinity },
  ].map((s) => ({ ...s, tasks: [] }));
  for (const t of groups.flatMap((g) => g.tasks).sort((a, b) => changedAt(b) - changedAt(a))) {
    sections.find((s) => changedAt(t) >= s.since).tasks.push(t);
  }
  return sections.filter((s) => s.tasks.length > 0);
}

const finished = (t) => ['completed', 'rejected'].includes(listedAs(t));
const changedAt = (t) => Date.parse(t.updatedAt) || 0;

/**
 * The last thing written in a task, from the messages it came with: a list
 * sends only the newest, which may be the agent's usage or a notice. Then it is
 * the one a page kept from before, if any.
 */
export function lastMessageOf(task) {
  const m = task.messages?.findLast((x) => !x.metadata?.type || x.metadata.type === 'elicitation_request');
  if (!m) return task.lastMessage || null;
  return { by: m.sender, text: m.text, at: m.createdAt, asks: m.sender === 'agent' && !m.metadata?.type && /\?\s*$/.test(m.text || '') };
}

/** Whether the agent of a task not finished ended its last message on a question to the person. */
export const asksPerson = (task) => !finished(task) && !!lastMessageOf(task)?.asks && !waitsOnPerson(task);

/**
 * Soonest first. Without a way to read the next run time the original order is
 * kept, which is better than throwing inside a computed property.
 */
function sortByNextRun(tasks, nextRunAt) {
  if (typeof nextRunAt !== 'function') return [...tasks];
  return [...tasks].sort(
    (a, b) => nextRunAt(a.cronSchedule, a.missedAt).getTime() - nextRunAt(b.cronSchedule, b.missedAt).getTime()
  );
}

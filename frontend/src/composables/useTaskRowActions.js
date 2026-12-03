// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The buttons a task row offers, for every list that draws one.
 *
 * A workspace's own list and the account-wide lists behind the sidebar links
 * show the same rows, and they drifted: the sidebar's had no edit or delete at
 * all. Deciding it here keeps them one rule.
 */

/** Only a task that has not run yet, or a schedule, can still be edited. */
export function canEditTask(task, archived) {
  return !archived && (task?.status === 'cron' || task?.status === 'notstarted');
}

/** An archived workspace is read-only; everything else can be deleted. */
export function canDeleteTask(task, archived) {
  return !archived && !!task;
}

/** Moving, like deleting, is open to any task outside an archived workspace. */
export function canMoveTask(task, archived) {
  return !archived && !!task;
}

/**
 * The row's buttons as a phone's swipe tray offers them, in the hover row's order.
 * `reorder` and `spinUp` are the list's own call; the rest are the rules above.
 */
export function swipeActions(task, archived, { reorder = false, spinUp = false } = {}) {
  const actions = [];
  if (reorder) actions.push({ key: 'up', label: 'Up' }, { key: 'down', label: 'Down' });
  if (spinUp) actions.push({ key: 'spinUp', label: 'Spin up' });
  if (canMoveTask(task, archived)) actions.push({ key: 'move', label: 'Move' });
  if (canEditTask(task, archived)) actions.push({ key: 'edit', label: 'Edit' });
  if (canDeleteTask(task, archived)) actions.push({ key: 'delete', label: 'Delete' });
  return actions;
}

/** The edit form lives under the task's own workspace, whichever list opened it. */
export function taskEditPath(task) {
  return `/workspaces/${task.workspaceId}/tasks/${task.id}/edit`;
}

/** The list without the task, compared as strings since ids arrive both ways. */
export function withoutTask(tasks, taskId) {
  return tasks.filter((t) => String(t.id) !== String(taskId));
}

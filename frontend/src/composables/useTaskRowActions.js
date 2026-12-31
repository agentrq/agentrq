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

/** What the hover row calls each button. */
export const ROW_ACTION_TITLES = {
  up: 'Move Up', down: 'Move Down', spinUp: 'Spin up in a fork', move: 'Move Task', edit: 'Edit Task', delete: 'Delete Task',
};

export const ROW_ACTION_ICONS = {
  up: 'M5 15l7-7 7 7',
  down: 'M19 9l-7 7-7-7',
  spinUp: 'M13 10V3L4 14h7v7l9-11h-7z',
  move: 'M7.5 21L3 16.5m0 0L7.5 12M3 16.5h13.5m0-13.5L21 7.5m0 0L16.5 12M21 7.5H7.5',
  edit: 'M11 5H6a2 2 0 00-2 2v11a2 2 0 002 2h11a2 2 0 002-2v-5m-1.414-9.414a2 2 0 112.828 2.828L11.828 15H9v-2.828l8.586-8.586z',
  delete: 'M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16',
};

/** The edit form lives under the task's own workspace, whichever list opened it. */
export function taskEditPath(task) {
  return `/workspaces/${task.workspaceId}/tasks/${task.id}/edit`;
}

/** The list without the task, compared as strings since ids arrive both ways. */
export function withoutTask(tasks, taskId) {
  return tasks.filter((t) => String(t.id) !== String(taskId));
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { registeredAddOns } from './addons';
import teamPageMode from './composables/teamPageMode';

/**
 * Page modes: core's task list, board, task page and workspace page shown
 * under a route prefix, of work other than your own. Team mode,
 * `/teams/<id>`, is the first: a team's shared work, read-only.
 *
 * A mode is
 *   name                    its name, 'team'
 *   prefix                  its routes' prefix, '/teams/:teamId'
 *   keyOf(path)             what a path is of under the prefix, its team; ''
 *                           for a path out of the mode
 *   strip(path)             the path without the prefix
 *   to(location, key)       a location ({ path, query }) under key's prefix
 *   routes                  pages of its own under the prefix
 *   readOnly                write controls are hidden, not disabled
 *   hiddenViews             the task views it has not (TaskViewSwitcher's ids)
 *   filters(query)          the page's filters it reads from the query
 *   title(query)            the list's and the board's title, '' for core's
 *   inFilter(task, query)   whether a live task is in the page's filters
 *   event(ev, key)          a live event for its pages, as core's pages name
 *                           it, or null for one that is not
 *   lost(err)               an answer that means key can no longer be shown
 *   use()                   at a page's setup: { leave() }, going back out
 *                           of a key that is lost
 *   listTasks(key, params, query)   a page of tasks: { tasks }
 *   getTask(key, taskId)    { task, workspace, owner, plan, stateTransitions }
 *   fileUrl(att)            a file's link
 *   workspaces(key)         its workspaces, as read; loadWorkspaces(key)
 *                           reads them, loadedWorkspaces(key) whether read
 *   cardWorkspace(key, task)        a board card's workspace name
 *   parts                   components the pages show: actions (in place of
 *                           the list's and board's own controls), empty
 *                           (the list with nothing to show yet, or null),
 *                           taskActions (in place of the task's status menu),
 *                           sidebar (in place of the sidebar's own links,
 *                           given expanded, showTooltip and hideTooltip), bar
 *                           (below every page of the mode)
 *   copy                    its words: board (the board's subtitle), gone
 *                           ({ title, text }: a task it no longer shows)
 */
const modes = [];

/** Adds page modes; one of a name already there is ignored. */
export function addPageModes(list) {
  for (const m of list) {
    if (!modes.some((x) => x.name === m.name)) modes.push(m);
  }
}

// The bundled add-ons' modes, read once they are first asked for: an add-on's
// own modules may import this one.
let addOnModesRead = false;

/** The page modes: core's own, then the bundled add-ons'. */
export function pageModes() {
  if (!addOnModesRead) {
    addOnModesRead = true;
    addPageModes(registeredAddOns().flatMap((a) => a.pageModes ?? []));
  }
  return modes;
}

/** The mode a path is in and its key: { mode: null, key: '' } out of every mode. */
export function pageModeAt(path = '') {
  for (const mode of pageModes()) {
    const key = mode.keyOf(path);
    if (key) return { mode, key };
  }
  return { mode: null, key: '' };
}

/** A path without its mode's prefix: the page it is out of every mode. */
export function stripMode(path = '') {
  const { mode } = pageModeAt(path);
  return mode ? mode.strip(path) : path;
}

/** The core pages a mode shows too, and of a workspace's pages only its task. */
export const MODE_PAGES = ['/tasks/:filter', '/workspaces/:id', '/kanban', '/kanban/chat/:workspaceId/:taskId'];

/** Every mode's routes: core's MODE_PAGES of `routes` under its prefix, then its own pages. */
export function pageModeRoutes(routes) {
  return pageModes().flatMap((mode) => [...routes.filter((r) => MODE_PAGES.includes(r.path)), ...(mode.routes || [])].map((r) => ({
    ...r,
    path: `${mode.prefix}${r.path}`,
    ...(r.path === '/workspaces/:id' && { children: r.children.filter((c) => c.path === 'tasks/:taskId') }),
  })));
}

// Core's own team code is the first mode, as an add-on's would be.
addPageModes([teamPageMode]);

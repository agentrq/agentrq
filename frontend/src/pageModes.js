// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { whileOn } from './addOnRegistry';

/**
 * Page modes: core's task list, board, task page and workspace page shown
 * under a route prefix, of work other than your own, such as a team's shared
 * work under `/teams/<id>`, read-only. The add-ons bring them (their
 * `pageModes`, see src/addons.js, which adds them as it loads, each with its
 * add-on's name as `addOn`).
 *
 * A mode is
 *   name                    its name, such as 'team'
 *   addOn                   the add-on it is of: while that is off, a page
 *                           under its prefix shows what an unknown path
 *                           does, and the shell draws none of its parts
 *   prefix                  its routes' prefix, such as '/teams/:teamId'
 *   keyOf(path)             what a path is of under the prefix, its team; ''
 *                           for a path out of the mode
 *   strip(path)             the path without the prefix
 *   to(location, key)       a location ({ path, query }) under key's prefix
 *   routes                  pages of its own under the prefix
 *   readOnly                write controls are hidden, not disabled
 *                           (but for a task of a workspace of yours, on its
 *                           page: read and written as on your own page)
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

/** The page modes, in the order they were added. */
export const pageModes = () => modes;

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

// A route of a mode of add-on `name`: each of its components drawn only
// while the add-on is on, as an add-on's own page is.
function ofAddOn(r, name, isOn) {
  const on = (c) => whileOn(name, c, isOn);
  return {
    ...r,
    ...(r.component && { component: on(r.component) }),
    ...(r.components && { components: Object.fromEntries(Object.entries(r.components).map(([k, c]) => [k, on(c)])) }),
    ...(r.children && { children: r.children.map((c) => ofAddOn(c, name, isOn)) }),
    meta: { ...r.meta, addOn: name },
  };
}

/**
 * Every mode's routes: core's MODE_PAGES of `routes` under its prefix, then
 * its own pages; an add-on's mode's drawn only while the add-on is on
 * (`isOn(name)`).
 */
export function pageModeRoutes(routes, isOn) {
  return pageModes().flatMap((mode) => [...routes.filter((r) => MODE_PAGES.includes(r.path)), ...(mode.routes || [])].map((r) => {
    const route = {
      ...r,
      path: `${mode.prefix}${r.path}`,
      ...(r.path === '/workspaces/:id' && { children: r.children.filter((c) => c.path === 'tasks/:taskId') }),
    };
    return mode.addOn ? ofAddOn(route, mode.addOn, isOn) : route;
  }));
}

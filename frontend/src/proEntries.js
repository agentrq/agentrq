// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The Pro entries: the Me | Team switch's Team side and a Projects row in the
 * sidebar, drawn by core on a server that does not have the feature, each
 * opening a short note on AgentRQ Pro. No route or page of their own.
 *
 * This module is the one place core names the add-ons `teams` and
 * `projects`, by the product owner's choice: everywhere else, core reads an
 * add-on only through its slots (src/addons.js).
 *
 * An entry shows only while the server's `linkedAddons` (every add-on it
 * has, on or off) lacks its add-on. The bundle cannot tell, as the desktop
 * app bundles every add-on and connects to any server. A server that has the
 * add-on draws nothing here: on, the add-on's own UI fills the place; off,
 * nothing, as for any feature turned off. An older server, which sends no
 * `linkedAddons`, gets nothing either.
 */

/** Where to ask about Pro. */
export const PRO_EMAIL = 'license@agentrq.com';

/** The words of the link that asks about Pro. */
export const PRO_ASK_LABEL = 'Ask about AgentRQ Pro';

/** The Me | Team switch's Team side, and the folded sidebar's team icon. */
export const TEAMS_ENTRY = {
  addOn: 'teams',
  topic: 'teams and projects',
  tip: 'Teams is only available in the AgentRQ Pro edition',
  note: 'Teams and Projects are part of AgentRQ Pro: share workspaces, Pano docs and skills with your team, and plan its work in projects and issues.',
};

/** The sidebar's Projects row, under Workspaces and Pano. */
export const PROJECTS_ENTRY = {
  addOn: 'projects',
  topic: 'projects',
  note: 'Projects is part of AgentRQ Pro: plan your team\'s work in projects and issues.',
};

/** Whether `entry` shows to `user`: their server has no such add-on, on or off. */
export function proEntryShown(user, entry) {
  const linked = user?.linkedAddons;
  return Array.isArray(linked) && !linked.includes(entry.addOn);
}

/** The mail link asking about Pro, for `entry`'s feature. */
export function proMailto(entry) {
  const subject = `AgentRQ Pro: ${entry.topic}`;
  const body = [
    'Hi AgentRQ team,',
    '',
    `We would like to use ${entry.topic} on our server. Please tell us about AgentRQ Pro.`,
    '',
    'Thanks!',
  ].join('\n');
  return `mailto:${PRO_EMAIL}?subject=${encodeURIComponent(subject)}&body=${encodeURIComponent(body)}`;
}

/** A note's panel: the look of the sidebar's menus, as the Me | Team switch's. */
export const PRO_NOTE_PANEL = 'bg-white dark:bg-zinc-900 border border-gray-200/80 dark:border-zinc-700/70 rounded-xl shadow-[0_12px_32px_-8px_rgba(0,0,0,0.18)] dark:shadow-[0_12px_32px_-8px_rgba(0,0,0,0.6)] p-1 z-[110]';

/** The team icon's SVG path, on a 24 grid: two heads and a third behind them. */
export const TEAM_ICON = 'M18 18.72a9.094 9.094 0 003.741-.479 3 3 0 00-4.682-2.72m.94 3.198l.001.031c0 .225-.012.447-.037.666A11.944 11.944 0 0112 21c-2.17 0-4.207-.576-5.963-1.584A6.062 6.062 0 016 18.719m12 0a5.971 5.971 0 00-.941-3.197m0 0A5.995 5.995 0 0012 12.75a5.995 5.995 0 00-5.058 2.772m0 0a3 3 0 00-4.681 2.72 8.986 8.986 0 003.74.477m.94-3.197a5.971 5.971 0 00-.94 3.197M15 6.75a3 3 0 11-6 0 3 3 0 016 0zm6 3a2.25 2.25 0 11-4.5 0 2.25 2.25 0 014.5 0zm-13.5 0a2.25 2.25 0 11-4.5 0 2.25 2.25 0 014.5 0z';

/** The lock on the Team side, on a 24 grid. */
export const LOCK_ICON = 'M12 15v2m-6 4h12a2 2 0 002-2v-6a2 2 0 00-2-2H6a2 2 0 00-2 2v6a2 2 0 002 2zm10-10V7a4 4 0 00-8 0v4h8z';

/**
 * The Projects row's icon: the projects add-on's own, copied from its sidebar
 * row, so the two look the same. On a 16 grid, drawn with a stroke of 1.
 */
export const PROJECTS_ICON = 'M3 1.5H8A1.5 1.5 0 0 1 8 4.5H3A1.5 1.5 0 0 1 3 1.5Z M7 6.5H13A1.5 1.5 0 0 1 13 9.5H7A1.5 1.5 0 0 1 7 6.5Z M5 11.5H9A1.5 1.5 0 0 1 9 14.5H5A1.5 1.5 0 0 1 5 11.5Z';

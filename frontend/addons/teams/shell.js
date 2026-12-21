// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import TeamSwitcher from './components/TeamSwitcher.vue';
import { rememberedTeam, useTeamStore } from './teamStore';
import { rememberPage, teamLanding } from './useTeamMode';

/**
 * Teams' pages (its `pages`): those under /teams/<teamId> that the page mode
 * (pageMode.js) does not show show a team's own things, read-only but its
 * settings; see useTeamMode. Creating one, and the invitations addressed to
 * you, need none.
 */
export const pages = [
  { path: '/team/new', component: () => import('./views/TeamNewView.vue') },
  { path: '/teams/:teamId', redirect: (to) => `${to.path}/tasks/active` },
  // A team's analytics, or one team workspace's (?workspace=).
  { path: '/teams/:teamId/analytics', component: () => import('./views/TeamAnalyticsView.vue') },
  // The Pano docs members shared with the team, and one of them, read-only.
  // Not a team's mirror of /pano: that board and its docs are your own, to write.
  { path: '/teams/:teamId/pano', component: () => import('./views/TeamPanoView.vue') },
  { path: '/teams/:teamId/pano/:docId', component: () => import('./views/TeamPanoDocView.vue'), meta: { remount: true } },
  // A team's settings (?tab=).
  { path: '/teams/:teamId/settings', component: () => import('./views/TeamSettingsView.vue') },
  // A team workspace's settings (?tab=general|git): any member's to change.
  { path: '/teams/:teamId/team-workspaces/:teamWorkspaceId/settings', component: () => import('./views/TeamWorkspaceSettingsView.vue'), meta: { remount: true } },
  { path: '/invitations', component: () => import('./views/InvitationsView.vue') },
  // An invitation link. Public, because it may be opened signed out: the page
  // itself offers the sign-in, and comes back here after it. With Teams off
  // its preview answers 404, and it says the link is not valid.
  { path: '/invite', component: () => import('./views/InvitationAcceptView.vue'), meta: { public: true } },
];

/**
 * Teams' part of the app's shell (its `shell`, see src/shellParts.js): the
 * Me | Team switch, where the first page lands, and the team list read at
 * sign-in.
 */
export default {
  // The invitation link's page signs in.
  signInPaths: ['/invite'],
  // Me | Team. Team mode is the route's /teams/<id>; see useTeamMode.
  switcher: TeamSwitcher,
  // The home page in team mode is the team's tasks, and the first page opened
  // follows the Me | Team switch's last choice in this browser.
  landing: (to, from) => teamLanding(to, from, rememberedTeam()),
  // Where the switch returns to a mode with no page like the one on screen.
  visited: rememberPage,
  // The switch's list and badge.
  signedIn: () => useTeamStore().load(),
};

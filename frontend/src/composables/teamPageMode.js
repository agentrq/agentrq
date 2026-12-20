// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { fetchTeamTasks, getTeamTask, teamFileUrl } from '../api';
import { useTeamStore } from '../stores/teamStore';
import { defineComponent, h } from 'vue';
import TeamEmptyList from '../components/TeamEmptyList.vue';
import TeamModeBar from '../components/TeamModeBar.vue';
import TeamSidebar from '../components/TeamSidebar.vue';
import TeamPageActions from '../components/TeamPageActions.vue';
import TeamTaskActions from '../components/TeamTaskActions.vue';
import { inTeamFilter, lostTeam, mePath, sharedNameOf, teamEvent, teamIdOf, useTeamMode, withTeam } from './useTeamMode';

// The team-mode bar, named for the team on screen.
const TeamBar = defineComponent({
  name: 'TeamBar',
  setup() {
    const { team } = useTeamMode();
    return () => h(TeamModeBar, { name: team.value?.name || 'Team' });
  },
});

const queryText = (query, name) => (typeof query?.[name] === 'string' ? query[name] : '');

/**
 * Team mode as a page mode (see pageModes.js): a team's shared tasks, read
 * through the team, read-only, filtered by member and by team workspace.
 */
export default {
  name: 'team',
  prefix: '/teams/:teamId',
  keyOf: (path) => teamIdOf({ path }),
  strip: mePath,
  to: withTeam,
  // A team workspace's skills. Only a team has a Skills page: your own skills
  // are reached from each workspace, on its Skills tab.
  routes: [
    { path: '/skills', component: () => import('../views/SkillsView.vue') },
    { path: '/skills/:name', component: () => import('../views/SkillsView.vue'), meta: { remount: true } },
  ],
  readOnly: true,
  // No Pending on Me: nothing in a team waits on you.
  hiddenViews: ['pending'],
  filters: (query) => ({ member: queryText(query, 'member'), workspace: queryText(query, 'workspace') }),
  // A team workspace's list and board are titled by its name.
  title: (query) => queryText(query, 'workspace'),
  inFilter: inTeamFilter,
  event: teamEvent,
  lost: lostTeam,
  use() {
    const { leaveTeam } = useTeamMode();
    return { leave: () => leaveTeam() };
  },
  listTasks: (teamId, params, query) => fetchTeamTasks(teamId, { ...params, member: queryText(query, 'member'), workspace: queryText(query, 'workspace') }),
  // Each read through the API at its call, never at load, so a test's mock of
  // the API need not name the team's calls.
  getTask: (teamId, taskId) => getTeamTask(teamId, taskId),
  fileUrl: (att) => teamFileUrl(att),
  workspaces: (teamId) => useTeamStore().workspacesOf(teamId),
  loadedWorkspaces: (teamId) => teamId in useTeamStore().workspacesByTeam,
  loadWorkspaces: (teamId) => useTeamStore().loadWorkspaces(teamId),
  // A card's workspace on the board: the team workspace's shared name.
  cardWorkspace: (teamId, t) => sharedNameOf(useTeamStore().workspacesOf(teamId).find((w) => String(w.id) === String(t.workspaceId))) || t.sharedName,
  parts: { actions: TeamPageActions, empty: TeamEmptyList, taskActions: TeamTaskActions, sidebar: TeamSidebar, bar: TeamBar },
  copy: {
    board: 'Every shared workspace\'s tasks on one board.',
    gone: { title: 'No longer shared', text: 'Its owner stopped sharing this workspace with the team, or archived it.' },
  },
};

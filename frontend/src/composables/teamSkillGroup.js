// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Core's team code's skill group (an add-on's `skillGroups` entry; see
 * addons.js): the team skills a workspace reaches once it is shared into a
 * team workspace, "Give to team" on its own skills, and the team skills its
 * agents load in the slash menu.
 */
import { listWorkspaceTeamSkills } from '../api';
import GiveSkillAction from '../components/GiveSkillAction.vue';
import TeamSkillGroup from '../components/TeamSkillGroup.vue';
import { TEAM_ICON } from '../utils/icons';

/**
 * The team skills the workspace is opted into as menu entries: those `on` and
 * not losing to an account skill of the same name (`clash`), the ones its
 * agents load, each with the team icon.
 */
export function teamSkillCommands(group) {
  const skills = group?.skills;
  if (!Array.isArray(skills)) return [];
  return skills
    .filter((s) => s && typeof s.name === 'string' && s.name !== '' && s.on === true && !s.clash)
    .map((s) => ({ name: s.name, description: s.description || '', skill: true, icon: TEAM_ICON, iconLabel: 'Team skill' }));
}

export default {
  name: 'team',
  // A lazy read, so a test's api mock without it still loads this module.
  load: (workspaceId) => listWorkspaceTeamSkills(workspaceId),
  // Only once the workspace is shared into a team workspace.
  shown: (group) => (group?.teamWorkspaces?.length ?? 0) > 0,
  component: TeamSkillGroup,
  cardAction: GiveSkillAction,
  commands: teamSkillCommands,
  // A teammate's change to a team skill, or another tab's.
  events: /^team\.skill\./,
};

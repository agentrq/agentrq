// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Core's own team code, shaped as an add-on (see src/addons.js) and always
 * on: the slots it fills are the ones Teams fills once it is an add-on of
 * its own, as the server's team code gives its parts.
 */
import { getTeammateMemory, listTeammateMemoryNames } from '../api';
import TeamMemorySources from '../components/TeamMemorySources.vue';
import TeamPanoShare from '../components/TeamPanoShare.vue';
import TeamSharingTab from '../components/TeamSharingTab.vue';
import TeamTextNotice from '../components/TeamTextNotice.vue';
import teamSkillGroup from './teamSkillGroup';
import { TEAM_ID, teamWebMCP } from '../webmcp/teamTools';
import { teamTextInUse } from './useTeamTexts';

const SHARING_ICON = 'M17 20h5v-2a3 3 0 00-5.356-1.857M17 20H7m10 0v-2c0-.656-.126-1.283-.356-1.857M7 20H2v-2a3 3 0 015.356-1.857M7 20v-2c0-.656.126-1.283.356-1.857m0 0a5.002 5.002 0 019.288 0M15 7a3 3 0 11-6 0 3 3 0 016 0zm6 3a2 2 0 11-4 0 2 2 0 014 0zM7 10a2 2 0 11-4 0 2 2 0 014 0z';

export default {
  name: 'teams',
  // Sharing: which of your teams see a workspace, and as what; after Git Sync.
  workspaceSettingsTabs: [{ id: 'sharing', label: 'Sharing', icon: SHARING_ICON, after: 'git', component: TeamSharingTab }],
  // A doc's sharing with your teams.
  panoDocParts: [TeamPanoShare],
  // A team workspace's mission and self-learning note, which a workspace
  // shared into it gets in place of its own: the server marks which in the
  // workspace's teamTexts.
  agentText: (answer, key) => teamTextInUse(answer?.teamTexts, key)?.[key] ?? null,
  workspaceTextNotices: [TeamTextNotice],
  // The team tools of the WebMCP catalogue, and the team ID field every
  // add-on's tools name a team with.
  webmcp: teamWebMCP,
  webmcpKit: { TEAM_ID },
  // The team skills a workspace reaches, and giving yours to the team.
  skillGroups: [teamSkillGroup],
  // A teammate's memory, in a team workspace, read on a workspace's memory page.
  memorySources: [{
    component: TeamMemorySources,
    names: (workspaceId, source) => listTeammateMemoryNames(workspaceId, source),
    read: (workspaceId, source, name) => getTeammateMemory(workspaceId, source, name),
  }],
  adminConfig: {
    features: ['teams'],
    help: {
      teams: 'Teams let accounts read the workspaces their members share with them. Limits here are counted across all instances.',
      'teams.maxInvitesPerDay': 'The invitations one team may create in any 24 hours, revoked ones included. 0 turns invitations off.',
      'teams.maxInvitesPerUserPerDay': 'The invitations one account may create in any 24 hours, across all its teams. 0 is no such cap.',
      'teams.maxTeamsPerUser': 'The teams one account may be in. Past it, creating or joining a team is refused; an account already past it keeps its teams. 0 is no cap.',
      'teams.emailInvites': 'Emails invitations when SMTP is set up. Off, the person inviting shares the link themselves.',
      'teams.maxSkillsPerWorkspace': 'The most skills a team workspace may hold. 0 uses the default, 100.',
    },
  },
};

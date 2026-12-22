// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Teams, the web app's part of the server's `teams` add-on: shown only while
 * the server has it on (see src/addons.js for the slots it fills). Other
 * add-ons add to a team through its registry, the `teams` key of their
 * objects (README.md, registry.js).
 */
import * as teamApi from './api';
import TeamMemorySources from './components/TeamMemorySources.vue';
import TeamPanoShare from './components/TeamPanoShare.vue';
import TeamSharingTab from './components/TeamSharingTab.vue';
import TeamTextNotice from './components/TeamTextNotice.vue';
import teamPageMode from './pageMode';
import { teamPageRoutes } from './registry';
import shell, { pages } from './shell';
import teamSkillGroup from './skillGroup';
import { teamWebMCP } from './webmcp';
import { teamTextInUse } from './useTeamTexts';

// Its REST calls, which its WebMCP tools make: every one but a file's link,
// which a page renders.
const api = Object.fromEntries(Object.entries(teamApi).filter(([name]) => name !== 'teamFileUrl'));

const SHARING_ICON = 'M17 20h5v-2a3 3 0 00-5.356-1.857M17 20H7m10 0v-2c0-.656-.126-1.283-.356-1.857M7 20H2v-2a3 3 0 015.356-1.857M7 20v-2c0-.656.126-1.283.356-1.857m0 0a5.002 5.002 0 019.288 0M15 7a3 3 0 11-6 0 3 3 0 016 0zm6 3a2 2 0 11-4 0 2 2 0 014 0zM7 10a2 2 0 11-4 0 2 2 0 014 0z';

export default {
  name: 'teams',
  // Its pages (shell.js), then the team pages the add-ons give it
  // (registry.js), read once core asks for them: the bundle is handed over
  // as src/addons.js loads, after every add-on.
  get pages() {
    return [...pages, ...teamPageRoutes()];
  },
  shell,
  // Team mode: a team's shared tasks, on core's task pages under /teams/<id>.
  pageModes: [teamPageMode],
  api,
  // Sharing: which of your teams see a workspace, and as what; after Git Sync.
  workspaceSettingsTabs: [{ id: 'sharing', keepId: true, label: 'Sharing', icon: SHARING_ICON, after: 'git', component: TeamSharingTab }],
  // A doc's sharing with your teams.
  panoDocParts: [TeamPanoShare],
  // A team workspace's mission and self-learning note, which a workspace
  // shared into it gets in place of its own: the server marks which in the
  // workspace's teamTexts.
  agentText: (answer, key) => teamTextInUse(answer?.teamTexts, key)?.[key] ?? null,
  workspaceTextNotices: [TeamTextNotice],
  // The team tools of the WebMCP catalogue, with what the add-ons add to them.
  webmcp: teamWebMCP,
  // The team skills a workspace reaches, and giving yours to the team.
  skillGroups: [teamSkillGroup],
  // A teammate's memory, in a team workspace, read on a workspace's memory page.
  memorySources: [{
    component: TeamMemorySources,
    names: (workspaceId, source) => teamApi.listTeammateMemoryNames(workspaceId, source),
    read: (workspaceId, source, name) => teamApi.getTeammateMemory(workspaceId, source, name),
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

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

/**
 * The commercial edition's registry: what Team Projects adds to the app.
 * `@edition` resolves here when VITE_EDITION is `commercial`, and core reads
 * it only through src/edition.js, which names each slot.
 *
 * The pages load when opened, as every page does; what a core page draws
 * itself (the sidebar's glyph, the issue key, the icons of a trigger's
 * project) is here at once, so it never arrives after the page around it.
 */
import * as api from './projectApi';
import { adminConfig } from './adminConfig';
import { projectTools } from './webmcp';
import { TIMELINE } from './utils/projectGlyphs';
import { issueStatusLabel } from './utils/projects';
import { findTriggerProject, loadTriggerTeams } from './composables/useTriggerProjects';
import ProjectIcon from './components/projects/ProjectIcon.vue';
import StatusIcon from './components/projects/StatusIcon.vue';
import TeamIssueKey from './components/projects/TeamIssueKey.vue';

export default {
  edition: 'commercial',
  api,

  teamPages: [
    // A team's projects, and one project. Only a team has projects.
    { path: '/projects', component: () => import('./views/TeamProjectsView.vue') },
    { path: '/projects/:projectId', component: () => import('./views/TeamProjectView.vue'), meta: { remount: true } },
    // One issue, by its identifier ("PLT-12"), whatever project it is in.
    { path: '/issues/:issueRef', component: () => import('./views/TeamIssueView.vue'), meta: { remount: true } },
  ],

  teamSections: [{
    // A project's page and an issue's are Projects too.
    pattern: /^\/(projects|issues)(\/|$)/,
    // Where another team's Projects open.
    landing: '/projects',
    // Any member changes a team's projects, so its bar is not read-only.
    editable: true,
    // Work laid out over time, drawn on the projects icons' 16px grid, unless
    // the server's admin turned projects off.
    nav: { label: 'Projects', to: '/projects', grid: 16, icon: TIMELINE, shown: (team) => team?.projectsEnabled !== false },
  }],

  // The team's issue key, under its name.
  teamSettingsParts: [TeamIssueKey],

  adminConfig,

  // `C` is Chat in a task, New project on the list and New issue in a
  // project: screens never in front together, and the newest registration wins.
  shortcutGroups: [
    {
      scope: 'projects',
      title: "On a team's Projects",
      shortcuts: [
        { id: 'new-project', key: 'c', label: 'New project' },
        { id: 'focus-search', key: '/', label: 'Search', hint: 'Then ↑ ↓ to move through the rows, Enter to open one, Esc to leave' },
      ],
    },
    {
      scope: 'issues',
      title: "In a project's issues",
      shortcuts: [
        { id: 'search-issues', key: '/', label: 'Search issues' },
        { id: 'new-issue', key: 'c', label: 'New issue' },
      ],
    },
    {
      scope: 'issue',
      title: 'On an issue',
      shortcuts: [
        { id: 'work-on-issue', key: 's', label: 'Work on it in my workspace', hint: 'Starts a task on it in one of your workspaces' },
      ],
    },
  ],

  // An event's trigger may create an issue in one of the person's teams' projects.
  triggerTargets: { load: loadTriggerTeams, find: findTriggerProject, Icon: ProjectIcon, StatusIcon, statusLabel: issueStatusLabel },

  webmcp: projectTools,
};

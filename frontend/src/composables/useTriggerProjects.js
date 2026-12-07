// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The projects an event's trigger may create its issues in: every project of
 * every team the person is in, archived ones included, so a trigger into one
 * still shows its project's name. The picker offers only the others.
 */
import { listTeams, searchProjects } from '../api';
import { PROJECT_STATUSES } from '../utils/projects';

// Archived projects come back only when named, so every status is.
const EVERY_STATUS = PROJECT_STATUSES.map((s) => s.value).join(',');
const PAGE = 50;
// A bound on the pages read for one team, past any team's cap on projects.
const MAX_PAGES = 20;

async function teamProjects(teamId, api) {
  const projects = [];
  let cursor = '';
  for (let page = 0; page < MAX_PAGES; page += 1) {
    const rs = await api.searchProjects(teamId, { status: EVERY_STATUS, limit: PAGE, cursor });
    projects.push(...(rs.projects ?? []));
    cursor = rs.nextCursor;
    if (!cursor) break;
  }
  return projects;
}

/**
 * [{ id, name, projects: [{ id, name, icon, color, status, teamId }] }], one
 * per team with projects turned on; none when the teams cannot be read, so the
 * form still offers the workspaces.
 */
export async function loadTriggerTeams(api = { listTeams, searchProjects }) {
  try {
    const { teams = [] } = await api.listTeams();
    const withProjects = teams.filter((t) => t.projectsEnabled);
    const projects = await Promise.all(withProjects.map((t) => teamProjects(t.id, api)));
    return withProjects.map((t, i) => ({ id: t.id, name: t.name, projects: projects[i] }));
  } catch {
    return [];
  }
}

/** A project by its id, with its team's name: { project, team } or null. */
export function findTriggerProject(teams, projectId) {
  for (const team of teams) {
    const project = team.projects.find((p) => p.id === projectId);
    if (project) return { project, team };
  }
  return null;
}

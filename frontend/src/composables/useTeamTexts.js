// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A team workspace's mission and self-learning note, which the agents of the
 * workspaces shared into it get in place of their own, unless a share keeps
 * its own. The server decides which one a workspace's agent gets, and marks
 * it in the workspace's `teamTexts`: `missionInUse`, `selfLearningLoopNoteInUse`.
 */

/** The team workspace whose `key` ('mission' or 'selfLearningLoopNote') the agent gets, or null. */
export function teamTextInUse(teamTexts, key) {
  return (teamTexts || []).find((t) => t[`${key}InUse`]) || null;
}

/** The mission or self-learning note the workspace's agent gets: the team's in use, else its own. */
export function agentText(workspace, key, teamTexts = workspace?.teamTexts) {
  const team = teamTextInUse(teamTexts, key);
  if (team) return team[key];
  return (key === 'mission' ? workspace?.description : workspace?.[key]) || '';
}

/**
 * The team workspaces of a team, from its shared workspaces (readTeams
 * workspaces), by name: each with the members' workspaces shared into it to
 * copy from. A fork follows its parent, so it is no source of its own.
 */
export function teamWorkspacesOf(rows) {
  const byId = new Map();
  for (const w of rows || []) {
    if (!w.teamWorkspaceId) continue;
    const tw = byId.get(w.teamWorkspaceId) || { id: w.teamWorkspaceId, name: w.sharedName || w.name, workspaces: [] };
    if (!w.forkOfId) tw.workspaces.push({ id: w.id, name: w.name, ownerName: w.owner?.name || '' });
    byId.set(w.teamWorkspaceId, tw);
  }
  return [...byId.values()].sort((a, b) => a.name.localeCompare(b.name));
}

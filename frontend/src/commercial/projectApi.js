// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// The REST calls of Team Projects: a team's projects, milestones, links,
// workspaces and issues. They go through the core client's teamCall, so an
// error reads as every other team call's does.
import { teamCall } from '../api';

const enc = encodeURIComponent;

// A DELETE names the version it was made against in its query.
const atVersion = (path, version) => `${path}?version=${enc(version)}`;

// ── Team projects ───────────────────────────────────────────────────────────
// A team's projects, their milestones, links and workspaces
// (docs/PROJECTS.md). Every change to a project or a milestone sends the
// `version` it was read at and is refused (409, `conflict: true`) when someone
// changed it since; a reached cap is 429 in the server's words, naming it.

// The team's issue key, set once (3 capital letters): the team, at its new version.
export function setTeamIssueKey(teamId, issueKey, version) {
  return teamCall(`/teams/${enc(teamId)}`, 'Failed to set the issue key', { method: 'PATCH', body: { issueKey, version } });
}

// A page of the team's projects, without descriptions:
// { projects, nextCursor, caps: { maxProjects, maxActiveProjects, projectCount, activeProjectCount } }.
// `status` is comma-separated statuses, "active" or "all"; archived ones show only when named.
export function searchProjects(teamId, { q = '', status = '', limit = 0, cursor = '' } = {}) {
  const params = new URLSearchParams();
  if (q) params.append('q', q);
  if (status) params.append('status', status);
  if (limit) params.append('limit', limit);
  if (cursor) params.append('cursor', cursor);
  const query = params.toString();
  return teamCall(`/teams/${enc(teamId)}/projects${query ? `?${query}` : ''}`, 'Failed to load the projects');
}

// { project, milestones, links, workspaces, caps }.
export function getProject(teamId, projectId) {
  return teamCall(`/teams/${enc(teamId)}/projects/${enc(projectId)}`, 'Failed to load the project');
}

// `fields`: name, summary, description, icon, color, status, priority,
// leadUserId, startDate, targetDate; with issueKey and teamVersion when the
// team has no key yet. The project as getProject answers it.
export function createProject(teamId, fields) {
  return teamCall(`/teams/${enc(teamId)}/projects`, 'Failed to create the project', { method: 'POST', body: fields });
}

// Only the fields sent change; leadUserId or a date "" clears it. The project.
export function updateProject(teamId, projectId, fields, version) {
  return teamCall(`/teams/${enc(teamId)}/projects/${enc(projectId)}`, 'Failed to save the project', { method: 'PATCH', body: { ...fields, version } });
}

// With its milestones, links and workspaces.
export function deleteProject(teamId, projectId, version) {
  return teamCall(atVersion(`/teams/${enc(teamId)}/projects/${enc(projectId)}`, version), 'Failed to delete the project', { method: 'DELETE' });
}

const projectPath = (teamId, projectId, rest) => `/teams/${enc(teamId)}/projects/${enc(projectId)}/${rest}`;

// `fields`: name, description, targetDate. The milestone.
export function createMilestone(teamId, projectId, fields) {
  return teamCall(projectPath(teamId, projectId, 'milestones'), 'Failed to add the milestone', { method: 'POST', body: fields });
}

export function updateMilestone(teamId, projectId, milestoneId, fields, version) {
  return teamCall(projectPath(teamId, projectId, `milestones/${enc(milestoneId)}`), 'Failed to save the milestone', { method: 'PATCH', body: { ...fields, version } });
}

export function deleteMilestone(teamId, projectId, milestoneId, version) {
  return teamCall(atVersion(projectPath(teamId, projectId, `milestones/${enc(milestoneId)}`), version), 'Failed to delete the milestone', { method: 'DELETE' });
}

// A Pano doc ({ docId }) or a URL ({ url, title }). Linking a doc of yours
// shares it with the team. The link.
export function addProjectLink(teamId, projectId, link) {
  return teamCall(projectPath(teamId, projectId, 'links'), 'Failed to add the link', { method: 'POST', body: link });
}

// Removing a doc's link leaves the doc shared.
export function removeProjectLink(teamId, projectId, linkId) {
  return teamCall(projectPath(teamId, projectId, `links/${enc(linkId)}`), 'Failed to remove the link', { method: 'DELETE' });
}

// One of your workspaces shared with the team, its tasks visible.
export function addProjectWorkspace(teamId, projectId, workspaceId) {
  return teamCall(projectPath(teamId, projectId, 'workspaces'), 'Failed to add the workspace', { method: 'POST', body: { workspaceId } });
}

// Only its owner takes a workspace off a project.
export function removeProjectWorkspace(teamId, projectId, workspaceId) {
  return teamCall(projectPath(teamId, projectId, `workspaces/${enc(workspaceId)}`), 'Failed to remove the workspace', { method: 'DELETE' });
}

// ── Team issues ─────────────────────────────────────────────────────────────
// A team's issues, numbered in the team ("PLT-12"). Reads take the id or the
// identifier; writes take the id and the `version` read (409, `conflict:
// true`, when someone changed it since). Creating is limited per account
// (429, naming the limit).

const issuePath = (teamId, issueId, rest = '') => `/teams/${enc(teamId)}/issues/${enc(issueId)}${rest ? `/${rest}` : ''}`;

// A page of issues, without descriptions: { issues, nextCursor }. `assignee`
// is "me", "unassigned" or a user id; `workedBy` "me" or a user id; `parent`
// an issue id or "none"; `status` and `priority` comma-separated; `blocked`
// "true" (an open blocker) or "false". Each row counts its open blockers,
// `blockedByOpen`.
export function searchIssues(teamId, filters = {}) {
  const params = new URLSearchParams();
  for (const k of ['q', 'project', 'milestone', 'status', 'priority', 'assignee', 'workedBy', 'parent', 'blocked', 'limit', 'cursor']) {
    if (filters[k]) params.append(k, filters[k]);
  }
  const query = params.toString();
  return teamCall(`/teams/${enc(teamId)}/issues${query ? `?${query}` : ''}`, 'Failed to load the issues');
}

// { issue, parent, subIssues, tasks, blockedBy, blocks }, by id or identifier.
export function getIssue(teamId, issueId) {
  return teamCall(issuePath(teamId, issueId), 'Failed to load the issue');
}

// `fields`: projectId and title, required; description, status, priority,
// milestoneId, parentId, assigneeUserId, dueDate. The issue as getIssue answers it.
export function createIssue(teamId, fields) {
  return teamCall(`/teams/${enc(teamId)}/issues`, 'Failed to create the issue', { method: 'POST', body: fields });
}

// Only the fields sent change; "" clears an id or the due date. The issue.
export function updateIssue(teamId, issueId, fields, version) {
  return teamCall(issuePath(teamId, issueId), 'Failed to save the issue', { method: 'PATCH', body: { ...fields, version } });
}

// Its tasks stop working on it; its sub-issues become top level.
export function deleteIssue(teamId, issueId, version) {
  return teamCall(atVersion(issuePath(teamId, issueId), version), 'Failed to delete the issue', { method: 'DELETE' });
}

// A task on the issue in one of your workspaces, put on its project when it
// is not. `fields`: workspaceId; assignee, chosenAgent, chosenModel,
// chosenEffort, allowAllCommands, clearContext, title, body.
// { issue, task, workspace, mappedWorkspaceId }.
export function workOnIssue(teamId, issueId, fields) {
  return teamCall(issuePath(teamId, issueId, 'work'), 'Failed to start the task', { method: 'POST', body: fields });
}

// The task stops working on the issue, which keeps its status.
export function unlinkIssueTask(teamId, issueId, taskId) {
  return teamCall(issuePath(teamId, issueId, `tasks/${enc(taskId)}`), 'Failed to unlink the task', { method: 'DELETE' });
}

// Adds a Pano doc ({ docId }) or a URL ({ url, title }) to the issue: the
// link. A link removed before comes back.
export function addIssueLink(teamId, issueId, link) {
  return teamCall(issuePath(teamId, issueId, 'links'), 'Failed to add the link', { method: 'POST', body: link });
}

// The link stays removed: its tasks mentioning it again do not bring it back.
export function removeIssueLink(teamId, issueId, linkId) {
  return teamCall(issuePath(teamId, issueId, `links/${enc(linkId)}`), 'Failed to remove the link', { method: 'DELETE' });
}

// Marks the issue blocked by another of the team's (`blockerId`: an id or
// "PLT-3"): the issue as getIssue answers it. 409 when it already is; 422
// for itself, another team's or a loop, the loop named in `path`; 429 at the
// cap of blockers an issue may have.
export function addIssueBlocker(teamId, issueId, blockerId) {
  return teamCall(issuePath(teamId, issueId, 'blockers'), 'Failed to add the blocker', { method: 'POST', body: { blockerId } });
}

// The issue no longer waits on `blockerId`: the issue as getIssue answers it.
export function removeIssueBlocker(teamId, issueId, blockerId) {
  return teamCall(issuePath(teamId, issueId, `blockers/${enc(blockerId)}`), 'Failed to remove the blocker', { method: 'DELETE' });
}

// What happened to it, oldest first: { activities, nextCursor }.
export function getIssueHistory(teamId, issueId, { limit = 0, cursor = '' } = {}) {
  const params = new URLSearchParams();
  if (limit) params.append('limit', limit);
  if (cursor) params.append('cursor', cursor);
  const query = params.toString();
  return teamCall(issuePath(teamId, issueId, `history${query ? `?${query}` : ''}`), 'Failed to load the history');
}

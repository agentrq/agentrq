// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Teams' REST calls, each through core's apiCall (src/api.js), so a refusal
 * reads as core's do. Every one but teamFileUrl is a call its WebMCP tools
 * make (webmcp.js): the add-on's `api`.
 */
import { API_BASE_URL, BASE_PATH, apiCall, callError, encodePath, postImport } from '../../src/api';

// ── Teams ───────────────────────────────────────────────────────────────────
// Teams, their members and invitations, and which of your workspaces a team
// may see. Every member may change a team. Every refusal carries its HTTP
// status, because the screens tell them apart: 429 is a daily invitation cap,
// the team's or the inviter's, 410 an invitation that is no longer valid, 403
// one addressed to another email, and 409 with `conflict` a change made
// against a version of the team someone has changed since.

const enc = encodeURIComponent;

// A DELETE names the version it was made against in its query.
const atVersion = (path, version) => `${path}?version=${enc(version)}`;

// Every team the signed-in user is in: { teams: [{ id, name, version, memberCount, createdAt }] }.
export function listTeams() {
  return apiCall('/teams', 'Failed to load teams');
}

// A new team, with the caller in it: { id, name, version, memberCount, createdAt }.
export function createTeam(name) {
  return apiCall('/teams', 'Failed to create the team', { method: 'POST', body: { name } });
}

export function getTeam(teamId) {
  return apiCall(`/teams/${enc(teamId)}`, 'Failed to load the team');
}

// Each change below sends the team's `version` it was made against, and is
// refused (409, `conflict: true`) when someone changed the team since.

// The team, at its new version.
export function renameTeam(teamId, name, version) {
  return apiCall(`/teams/${enc(teamId)}`, 'Failed to rename the team', { method: 'PATCH', body: { name, version } });
}

// Every share to the team goes with it.
export function deleteTeam(teamId, version) {
  return apiCall(atVersion(`/teams/${enc(teamId)}`, version), 'Failed to delete the team', { method: 'DELETE' });
}

// { members: [{ userId, name, email, picture, joinedAt }], version }.
export function listTeamMembers(teamId) {
  return apiCall(`/teams/${enc(teamId)}/members`, 'Failed to load members');
}

// Their shares to the team are removed with them: { version }.
export function removeTeamMember(teamId, userId, version) {
  return apiCall(atVersion(`/teams/${enc(teamId)}/members/${enc(userId)}`, version), 'Failed to remove the member', { method: 'DELETE' });
}

// Your shares to the team are removed; the last member to leave deletes it.
export function leaveTeam(teamId, version) {
  return apiCall(`/teams/${enc(teamId)}/leave`, 'Failed to leave the team', { method: 'POST', body: { version } });
}

// { invitations, version }.
export function listTeamInvitations(teamId) {
  return apiCall(`/teams/${enc(teamId)}/invitations`, 'Failed to load invitations');
}

// { invitation, emailSent, link, version }: the link to share, emailed or not,
// and never shown again. 429 once the team, or the inviter across all
// their teams, has reached its daily cap; the message says which.
export function createTeamInvitation(teamId, email, version) {
  return apiCall(`/teams/${enc(teamId)}/invitations`, 'Failed to send the invitation', { method: 'POST', body: { email, version } });
}

// { version }.
export function revokeTeamInvitation(teamId, invitationId, version) {
  return apiCall(atVersion(`/teams/${enc(teamId)}/invitations/${enc(invitationId)}`, version), 'Failed to revoke the invitation', { method: 'DELETE' });
}

// Every change to the team, newest first: { activities: [{ id, action, actor,
// targetUser, targetEmail, targetWorkspaceId, details, createdAt }], version }.
// `before` is the id of the last one already shown, for the next page.
export function fetchTeamActivities(teamId, { limit = 20, before = '' } = {}) {
  const params = new URLSearchParams();
  params.append('limit', limit);
  if (before) params.append('before', before);
  return apiCall(`/teams/${enc(teamId)}/activities?${params.toString()}`, 'Failed to load the team\'s activity');
}

// Invitations addressed to the signed-in user's email: { invitations }.
export function listMyInvitations() {
  return apiCall('/invitations', 'Failed to load invitations');
}

// What a link's invitation is for, before accepting it. The token goes in the
// body, never a URL, so no server log keeps it.
export function previewInvitation(token) {
  return apiCall('/invitations/preview', 'Failed to read the invitation', { method: 'POST', body: { token } });
}

// By the link's token: the team joined. 403 when it is for another email.
export function acceptInvitation(token) {
  return apiCall('/invitations/accept', 'Failed to accept the invitation', { method: 'POST', body: { token } });
}

// One addressed to you, from the inbox: the team joined.
export function acceptInvitationById(invitationId) {
  return apiCall(`/invitations/${enc(invitationId)}/accept`, 'Failed to accept the invitation', { method: 'POST' });
}

export function declineInvitation(invitationId) {
  return apiCall(`/invitations/${enc(invitationId)}/decline`, 'Failed to decline the invitation', { method: 'POST' });
}

// The teams a workspace is shared with: { shares: [{ teamId, teamName, workspaceId, tasks, memory, autoOptInSkills, teamMission, teamSelfLearningNote, createdAt, updatedAt }] }.
export function listWorkspaceShares(workspaceId) {
  return apiCall(`/workspaces/${enc(workspaceId)}/shares`, 'Failed to load sharing');
}

// The share, with the team's new `version`. `parts` ({ tasks, memory })
// says what the team reads, each shared unless false; on a workspace already
// shared it sets them. `autoOptInSkills`, on unless false, opts the workspace
// in to each team skill it has made no choice about, later ones included.
// `teamMission` and `teamSelfLearningNote`, on unless false, give its agent
// the team workspace's mission and self-learning note in place of its own.
export function shareWorkspace(workspaceId, teamId, version, parts = {}) {
  return apiCall(`/workspaces/${enc(workspaceId)}/shares/${enc(teamId)}`, 'Failed to share the workspace', { method: 'PUT', body: { ...parts, version } });
}

// A team workspace's mission and self-learning note, which the agents of the
// workspaces shared into it get in place of their own:
// { id, teamId, name, mission, selfLearningLoopNote, updatedAt }.
export function getTeamWorkspace(teamId, teamWorkspaceId) {
  return apiCall(`/teams/${enc(teamId)}/team-workspaces/${enc(teamWorkspaceId)}`, 'Failed to load the team workspace');
}

// Sets them from the team's version, or with `fromWorkspaceId` copies both
// from that workspace, shared into it. The team workspace, with the team's new `version`.
export function setTeamWorkspace(teamId, teamWorkspaceId, version, { mission = '', selfLearningLoopNote = '', fromWorkspaceId = '' } = {}) {
  return apiCall(`/teams/${enc(teamId)}/team-workspaces/${enc(teamWorkspaceId)}`, 'Failed to save the team workspace', {
    method: 'PUT', body: { version, mission, selfLearningLoopNote, ...(fromWorkspaceId ? { fromWorkspaceId } : {}) },
  });
}

// Where a team workspace's skills are pushed, as getGitSync answers a
// workspace's, repositories too when asked. Any member reads it.
export function getTeamGitSync(teamId, teamWorkspaceId, { repositories = false } = {}) {
  return apiCall(`/teams/${enc(teamId)}/team-workspaces/${enc(teamWorkspaceId)}/git-sync${repositories ? '?repositories=true' : ''}`, 'Failed to fetch the git sync');
}

// Pushes the team workspace's skills to a branch, with your own connection,
// from the team's version: the sync, with the team's new `version`.
export function saveTeamGitSync(teamId, teamWorkspaceId, version, { provider, repo, branch }) {
  return apiCall(`/teams/${enc(teamId)}/team-workspaces/${enc(teamWorkspaceId)}/git-sync`, 'Failed to save the git sync', {
    method: 'PUT', body: { version, provider, repo, branch },
  });
}

// Stops pushing, from the team's version; the branch keeps what it has. { version }.
export function deleteTeamGitSync(teamId, teamWorkspaceId, version) {
  return apiCall(atVersion(`/teams/${enc(teamId)}/team-workspaces/${enc(teamWorkspaceId)}/git-sync`, version), 'Failed to stop the git sync', { method: 'DELETE' });
}

// { version }.
export function unshareWorkspace(workspaceId, teamId, version) {
  return apiCall(atVersion(`/workspaces/${enc(workspaceId)}/shares/${enc(teamId)}`, version), 'Failed to stop sharing the workspace', { method: 'DELETE' });
}

// The teams a Pano doc of yours is shared with: { shares: [{ teamId, teamName, docId, createdAt }] }.
export function listPanoShares(docId) {
  return apiCall(`/pano/${enc(docId)}/shares`, 'Failed to load sharing');
}

// The share, with the team's new `version`.
export function sharePanoDoc(docId, teamId, version) {
  return apiCall(`/pano/${enc(docId)}/shares/${enc(teamId)}`, 'Failed to share the doc', { method: 'PUT', body: { version } });
}

// { version }: the team's new one.
export function unsharePanoDoc(docId, teamId, version) {
  return apiCall(atVersion(`/pano/${enc(docId)}/shares/${enc(teamId)}`, version), 'Failed to stop sharing the doc', { method: 'DELETE' });
}

// The teammates in the team workspace of one of your workspaces, and whether
// its agent's memory index includes each:
// { teammates: [{ userId, name, picture, workspaceId, updatedAt?, included }] }.
export function listTeammateMemories(workspaceId) {
  return apiCall(`/workspaces/${enc(workspaceId)}/teammate-memories`, "Failed to load teammates' memory");
}

// Includes a teammate's memory in that index, or leaves it out: { teammate }.
export function setTeammateMemory(workspaceId, userId, included) {
  return apiCall(`/workspaces/${enc(workspaceId)}/teammate-memories/${enc(userId)}`, "Failed to change the teammate's memory", { method: 'PUT', body: { included } });
}

// A teammate's memories, read-only, by the workspace of theirs that
// listTeammateMemories names: { memories: [{ name, size, updatedAt }] }.
export function listTeammateMemoryNames(workspaceId, teammateWorkspaceId) {
  return apiCall(`/workspaces/${enc(workspaceId)}/teammate-memories/${enc(teammateWorkspaceId)}/memories`, "Failed to load the teammate's memory");
}

// One of a teammate's memories: { memory }.
export function getTeammateMemory(workspaceId, teammateWorkspaceId, name) {
  return apiCall(`/workspaces/${enc(workspaceId)}/teammate-memories/${enc(teammateWorkspaceId)}/memories/${enc(name)}`, "Failed to load the teammate's memory");
}

// ── Team mode ───────────────────────────────────────────────────────────────
// A team's shared work, read-only: the workspaces its members shared, their
// tasks and skills. Unknown or no-longer-shared answers 404.

// { workspaces: [{ id, name, sharedName, owner: { userId, name, picture }, forkOfId }] }.
// Members' workspaces whose sharedName matches, ignoring case and spaces, are
// one team workspace.
export function fetchTeamWorkspaces(teamId) {
  return apiCall(`/teams/${enc(teamId)}/workspaces`, 'Failed to load the team\'s workspaces');
}

// Newest activity first; each task carries `owner` and `sharedName`.
// `workspace` is a team workspace's shared name.
export function fetchTeamTasks(teamId, { status = '', workspace = '', member = '', limit = 10, offset = 0 } = {}) {
  const params = new URLSearchParams();
  if (status) params.append('status', status);
  if (workspace) params.append('workspace', workspace);
  if (member) params.append('member', member);
  params.append('limit', limit);
  params.append('offset', offset);
  return apiCall(`/teams/${enc(teamId)}/tasks?${params.toString()}`, 'Failed to load the team\'s tasks');
}

// A workspace's analytics, in its shape, summed over the team's workspaces,
// or one team workspace's (its shared name) when `workspace` is set.
export function fetchTeamStats(teamId, range = '7d', from = 0, to = 0, workspace = '') {
  const params = new URLSearchParams();
  params.append('range', range);
  if (from) params.append('from', from);
  if (to) params.append('to', to);
  if (workspace) params.append('workspace', workspace);
  return apiCall(`/teams/${enc(teamId)}/analytics?${params.toString()}`, 'Failed to load the team\'s analytics');
}

// { task, workspace, owner, plan, stateTransitions }: no Pano docs, which stay the owner's.
export function getTeamTask(teamId, taskId) {
  return apiCall(`/teams/${enc(teamId)}/tasks/${enc(taskId)}`, 'Failed to load the task');
}

// A file's link in team mode, as the server gave it: its session-checked team
// route (never the public link), under the app's base path.
export function teamFileUrl(att) {
  return `${BASE_PATH}${att.url}`;
}

// Copies a teammate's task into one of your own workspaces, not started and
// assigned to `assignee`, human or agent: { task }.
export function cloneTeamTask(teamId, taskId, workspaceId, assignee = 'human') {
  return apiCall(`/teams/${enc(teamId)}/tasks/${enc(taskId)}/clone`, 'Failed to clone the task', { method: 'POST', body: { workspaceId, assignee } });
}

// ── Team workspace skills ───────────────────────────────────────────────────
// A team workspace owns skills of its own, which belong to no person. A
// workspace shared into it is opted in to each (its share's autoOptInSkills)
// or out; one of your own skills of the same name, on there, wins (`clash`).
// Each skill is { ...a skill, teamId, teamWorkspaceId, teamWorkspaceName, on,
// clash }; its files have no `url`.

// The team skills a workspace of yours reaches, and the team workspaces it is
// shared into: { skills, teamWorkspaces: [{ id, name, teamId, teamName }] }.
export function listWorkspaceTeamSkills(workspaceId, q = '') {
  const query = q ? `?${new URLSearchParams({ q })}` : '';
  return apiCall(`/workspaces/${enc(workspaceId)}/team-skills${query}`, 'Failed to load the team skills');
}

// Opts the workspace into a team skill, or out of it: { skill }.
export function setWorkspaceTeamSkill(workspaceId, skillId, on) {
  return apiCall(`/workspaces/${enc(workspaceId)}/team-skills/${enc(skillId)}`, on ? 'Failed to turn the team skill on' : 'Failed to turn the team skill off',
    { method: 'PUT', body: { on: !!on } });
}

// Moves one of your skills into a team workspace this workspace is shared
// into: { skill }. 409 when it has a skill of that name; 422 when it is full,
// or the skill is a link to a teammate's.
export function giveSkillToTeam(workspaceId, name, teamWorkspaceId) {
  return apiCall(`/workspaces/${enc(workspaceId)}/skills/${enc(name)}/give`, 'Failed to give the skill to the team',
    { method: 'POST', body: { teamWorkspaceId } });
}

const teamWorkspaceSkillsPath = (teamId, teamWorkspaceId) => `/teams/${enc(teamId)}/team-workspaces/${enc(teamWorkspaceId)}/skills`;
const teamWorkspaceSkillPath = (teamId, teamWorkspaceId, skillId) => `${teamWorkspaceSkillsPath(teamId, teamWorkspaceId)}/${enc(skillId)}`;

// A team workspace's skills, for any member: { skills }.
export function listTeamWorkspaceSkills(teamId, teamWorkspaceId) {
  return apiCall(teamWorkspaceSkillsPath(teamId, teamWorkspaceId), 'Failed to load the team skills');
}

// Creates a team skill from a SKILL.md, named by its frontmatter: { skill, file }.
export function createTeamWorkspaceSkill(teamId, teamWorkspaceId, content) {
  return apiCall(teamWorkspaceSkillsPath(teamId, teamWorkspaceId), 'Failed to create the skill', { method: 'POST', body: { content } });
}

// Imports skills from GitHub or GitLab into a team workspace, as importSkills
// does into the account, `list` and `onProgress` too: { imported, skipped, candidates?, tooLarge?, sourceRepo, sourceRef, sourceCommit }.
export async function importTeamWorkspaceSkills(teamId, teamWorkspaceId, url, overwrite = false, skills = [], list = false, onProgress = undefined) {
  const body = { url, overwrite };
  if (skills?.length) body.skills = skills;
  if (list) body.list = true;
  const res = await postImport(`${API_BASE_URL}${teamWorkspaceSkillsPath(teamId, teamWorkspaceId)}/import`, body, onProgress);
  if (!res.ok) throw await callError(res, 'Failed to import skills');
  return res.json();
}

// { skill }, with its files listed (path, sizeBytes, updatedAt, version).
export function getTeamWorkspaceSkill(teamId, teamWorkspaceId, skillId) {
  return apiCall(teamWorkspaceSkillPath(teamId, teamWorkspaceId, skillId), 'Failed to load the skill');
}

// Deletes the skill for every workspace in the team.
export function deleteTeamWorkspaceSkill(teamId, teamWorkspaceId, skillId) {
  return apiCall(teamWorkspaceSkillPath(teamId, teamWorkspaceId, skillId), 'Failed to delete the skill', { method: 'DELETE' });
}

// { skill, file: { path, sizeBytes, updatedAt, content, version } }.
export function getTeamWorkspaceSkillFile(teamId, teamWorkspaceId, skillId, path) {
  return apiCall(`${teamWorkspaceSkillPath(teamId, teamWorkspaceId, skillId)}/files/${encodePath(path)}`, 'Failed to load the file');
}

// Writes a file: `version` is the one read, to replace it; leave it out to add
// a new file. A version someone has saved over answers 409: { skill, file }.
export function saveTeamWorkspaceSkillFile(teamId, teamWorkspaceId, skillId, path, content, version) {
  const body = version === undefined || version === null ? { content } : { content, version };
  return apiCall(`${teamWorkspaceSkillPath(teamId, teamWorkspaceId, skillId)}/files/${encodePath(path)}`, 'Failed to save the file', { method: 'PUT', body });
}

// { skill }. SKILL.md cannot be deleted (422).
export function deleteTeamWorkspaceSkillFile(teamId, teamWorkspaceId, skillId, path) {
  return apiCall(`${teamWorkspaceSkillPath(teamId, teamWorkspaceId, skillId)}/files/${encodePath(path)}`, 'Failed to delete the file', { method: 'DELETE' });
}

// The Pano docs members shared with the team, newest update first, each with
// its owner (ownerId, ownerName, ownerPicture) and no markdown: { docs }.
export function listTeamPanoDocs(teamId) {
  return apiCall(`/teams/${enc(teamId)}/pano`, 'Failed to load the team\'s Pano');
}

// { doc }: its markdown, files and attachments, each file's `url` its team
// route (see teamFileUrl); no comments or tasks, which stay the owner's.
export function getTeamPanoDoc(teamId, docId) {
  return apiCall(`/teams/${enc(teamId)}/pano/${enc(docId)}`, 'Failed to load the doc');
}

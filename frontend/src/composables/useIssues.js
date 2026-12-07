// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A team's issues: the rules the Issues tab, the issue page and the issue
 * dialogs share, kept out of the views so each is tested alone.
 */

import { CHANGED_ELSEWHERE, workspaceCandidates } from './useProjects';
import { PEOPLE, agentLabel, isOpenTask, issueRowOf, issueStatusLabel, priorityLabel, sortBlockers } from '../utils/projects';

/** One sentence on what an issue is, for a project that has none yet. */
export const ISSUE_ABOUT = 'An issue is one piece of the project\'s work: a member files it, and an agent in one of your workspaces works on it, its status following the task. Your supervisor can file issues and dispatch them to your workspaces too.';

/** The filter menu's own choices after its separator: has an open blocker, or not. */
export const BLOCKED = { yes: 'blocked', no: 'notblocked' };

/**
 * The search a project's Issues tab asks for: its project, and the toolbar's
 * choices. `who` is '' (anyone), PEOPLE.mine (assigned to me), PEOPLE.worked
 * (one of my tasks worked on it), PEOPLE.unassigned, or a member's userId;
 * `blocked` '' or one of BLOCKED.
 */
export function issueQuery({ projectId = '', who = '', priority = '', milestone = '', blocked = '', q = '' } = {}) {
  const query = { project: projectId };
  if (who === PEOPLE.mine) query.assignee = 'me';
  else if (who === PEOPLE.worked) query.workedBy = 'me';
  else if (who === PEOPLE.unassigned) query.assignee = 'unassigned';
  else if (who) query.assignee = who;
  if (priority) query.priority = priority;
  if (milestone) query.milestone = milestone;
  if (blocked) query.blocked = String(blocked === BLOCKED.yes);
  if (q.trim()) query.q = q.trim();
  return query;
}

/** Whether the toolbar narrows the issues at all. */
export const filtered = ({ who = '', priority = '', milestone = '', blocked = '', q = '' } = {}) => Boolean(who || priority || milestone || blocked || q.trim());

/**
 * An issue's blockers, as getIssue or a blocker change answers it:
 * `{ blockedBy, blocks }`, each open first. Read beside the issue, or on it.
 */
export function blockersOf(detail = {}) {
  return {
    blockedBy: sortBlockers(detail.blockedBy || detail.issue?.blockedBy || []),
    blocks: sortBlockers(detail.blocks || detail.issue?.blocks || []),
  };
}

/** Every issue `query` finds, page by page, as rows (`issueRowOf`). */
export async function loadAllIssues(api, teamId, query) {
  const all = [];
  let cursor = '';
  do {
    const page = await api.searchIssues(teamId, { ...query, limit: 50, cursor });
    all.push(...(page.issues || []).map(issueRowOf));
    cursor = page.nextCursor || '';
  } while (cursor);
  return all;
}

/** Every entry of an issue's history, oldest first, page by page. */
export async function loadHistory(api, teamId, issueId) {
  const all = [];
  let cursor = '';
  do {
    const page = await api.getIssueHistory(teamId, issueId, { limit: 100, cursor });
    all.push(...(page.activities || []));
    cursor = page.nextCursor || '';
  } while (cursor);
  return all;
}

/**
 * A refused change in words for the person: a version lost to someone
 * else's change, or the server's own message (a reached cap or limit names
 * itself), its first letter capitalised.
 */
export function issueProblem(err) {
  if (err?.status === 409 && err?.conflict) return CHANGED_ELSEWHERE;
  const message = err?.message || 'Something went wrong';
  return message.charAt(0).toUpperCase() + message.slice(1);
}

/** An issue's tasks, the open one on top, then the newest first. */
export const sortTasks = (tasks = []) => [...tasks].sort((a, b) => (isOpenTask(b.status) - isOpenTask(a.status))
  || (new Date(b.createdAt) - new Date(a.createdAt)));

/** "PLT-6 already has an open task in Ada's agentrq-code"; '' with none open. */
export function openTaskNote(identifier, tasks = []) {
  const open = tasks.find((t) => isOpenTask(t.status));
  if (!open) return '';
  return `${identifier} already has an open task in ${open.owner?.name || 'someone'}'s ${open.workspace?.name || 'workspace'}`;
}

/** What a history row says after who did it ("moved it to Ongoing"). */
export function historyPhrase(a) {
  switch (a.action) {
    case 'created': return 'created the issue';
    case 'statusChanged': return `moved it to ${issueStatusLabel(a.to)}`;
    case 'priorityChanged': return `set the priority to ${priorityLabel(a.to)}`;
    case 'assigneeChanged': return a.to ? `set the assignee to ${a.to}` : 'removed the assignee';
    case 'projectChanged': return `moved it to ${a.to || 'another project'}`;
    case 'milestoneChanged': return a.to ? `added it to ${a.to}` : `took it out of ${a.from || 'its milestone'}`;
    case 'parentChanged': return a.to ? `made it a sub-issue of ${a.to}` : 'made it a top-level issue';
    case 'taskLinked': return `started a task on it in ${a.workspace || 'a workspace'}`;
    case 'taskUnlinked': return `unlinked its task in ${a.workspace || 'a workspace'}`;
    case 'linkAdded': return `linked ${a.linkTitle || a.linkUrl || a.to || 'a link'}`;
    case 'linkRemoved': return `removed the link ${a.linkTitle || a.linkUrl || a.to || ''}`.trimEnd();
    case 'blockerAdded': return `marked it blocked by ${a.to || 'another issue'}`;
    case 'blockerRemoved': return `marked it no longer blocked by ${a.from || a.to || 'another issue'}`;
    case 'blocksAdded': return `marked it as blocking ${a.to || 'another issue'}`;
    case 'blocksRemoved': return `marked it no longer blocking ${a.from || a.to || 'another issue'}`;
    default: return 'edited it';
  }
}

/**
 * Who a history row names: the agent, in the workspace it worked in, when an
 * agent made the change; else the member. `workspaces` names a workspace id
 * (the issue's tasks know theirs). An issue an event trigger created was
 * created by its owner's trigger, not the owner.
 */
export function historyWho(a, workspaces = {}, triggered = false) {
  if (a.action === 'created' && triggered) return { name: `${a.actor?.name || 'A member'}'s event trigger`, where: '' };
  if (!a.agent) return { name: a.actor?.name || 'Someone', where: '' };
  return { name: agentLabel(a.agent), where: workspaces[a.byWorkspaceId] || a.workspace || '' };
}

/**
 * The workspaces Work on it offers, yours alone: those on the project first
 * ("on this project"), then your others shared with the team with tasks
 * visible, which picking adds to the project. `teamWorkspaces` is the team
 * store's list, `onProject` the project's workspaces.
 */
export function workChoices(teamWorkspaces = [], me = '', onProject = []) {
  const mapped = onProject.filter((w) => String(w.owner?.userId) === String(me))
    .map((w) => ({ id: String(w.workspaceId), name: w.name, mapped: true }));
  const others = workspaceCandidates(teamWorkspaces, me, onProject).map((w) => ({ id: String(w.id), name: w.name, mapped: false }));
  return [...mapped, ...others];
}

/**
 * The body a task working on an issue starts from, as the server writes it
 * when none is sent: the identifier and title, a link to the issue's page,
 * and its description.
 */
export function workBody(issue, link) {
  const description = (issue.description || '').trim();
  return `${issue.identifier}: ${issue.title}\n\n${link}\n${description ? `\n${description}\n` : ''}`;
}

/**
 * Calls `fn` once things go quiet for `ms`: a burst of a teammate's changes
 * reads the list once. `.cancel()` drops a pending call.
 */
export function debounced(fn, ms = 250) {
  let timer = null;
  const call = (...args) => {
    clearTimeout(timer);
    timer = setTimeout(() => {
      timer = null;
      fn(...args);
    }, ms);
  };
  call.cancel = () => clearTimeout(timer);
  return call;
}

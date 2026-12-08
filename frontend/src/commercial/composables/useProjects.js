// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

/**
 * A team's Projects pages: the rules the list, the project page and the New
 * project dialog share, kept out of the views so each is tested alone.
 */

import { onMounted, onUnmounted, watch } from 'vue';
import { useEventBus } from '../../useEventBus';
import { teamEvent } from '../../composables/useTeamMode';
import { isPast, progressOf } from '../utils/projects';

/** A team's issue key: exactly 3 capital letters. */
export const KEY_PATTERN = /^[A-Z]{3}$/;

/**
 * The key a team's name suggests: its words' initials, filled up from the
 * last word's consonants, then its vowels, then X ("Platform" → PLT, "Agent
 * Core" → ACR, "Desktop App Team" → DAT).
 */
export function suggestKey(name = '') {
  const words = name.toUpperCase().split(/[^A-Z]+/).filter(Boolean);
  const initials = words.map((w) => w[0]).join('');
  const rest = (words.at(-1) || '').slice(1);
  const consonants = rest.replace(/[AEIOU]/g, '');
  const vowels = rest.replace(/[^AEIOU]/g, '');
  return (initials + consonants + vowels + 'XXX').slice(0, 3);
}

/** What a typed key keeps: capital letters, three at most. */
export const typedKey = (value = '') => value.toUpperCase().replace(/[^A-Z]/g, '').slice(0, 3);

// What is still being worked on: the Active view, and the active cap.
export const ACTIVE_STATUSES = ['backlog', 'notstarted', 'ongoing', 'blocked'];

// The list's groups, most alive first.
export const PROJECT_GROUP_ORDER = ['ongoing', 'blocked', 'notstarted', 'backlog', 'completed', 'rejected', 'archived'];

export const PROJECT_FILTERS = [
  { value: 'active', label: 'Active', test: 'projects-active' },
  { value: 'all', label: 'All', test: 'projects-all' },
  { value: 'archived', label: 'Archived', test: 'projects-archived' },
];

/** Whether project `p` shows in view `filter` (active, all or archived). Archived ones show only in Archived. */
export function inFilter(p, filter) {
  if (filter === 'archived') return p.status === 'archived';
  if (p.status === 'archived') return false;
  return filter === 'all' || ACTIVE_STATUSES.includes(p.status);
}

/** The projects of view `filter` whose name holds `q`, ignoring case, grouped by status in PROJECT_GROUP_ORDER. */
export function groupProjects(projects = [], filter = 'active', q = '') {
  const words = q.trim().toLowerCase();
  const shown = projects.filter((p) => inFilter(p, filter) && (!words || p.name.toLowerCase().includes(words)));
  return PROJECT_GROUP_ORDER
    .map((status) => ({ status, projects: shown.filter((p) => p.status === status) }))
    .filter((g) => g.projects.length);
}

/** A target day gone by while the project is still being worked on: its date turns red. */
export const overdue = (p, now = new Date()) => ACTIVE_STATUSES.includes(p?.status) && isPast(p?.targetDate, now);

/** Whether the team can take no new project: its cap of all projects, or of active ones, reached. */
export function capReached(caps = {}) {
  if (caps.maxProjects > 0 && caps.projectCount >= caps.maxProjects) return 'projects';
  if (caps.maxActiveProjects > 0 && caps.activeProjectCount >= caps.maxActiveProjects) return 'active';
  return '';
}

/** A cap and what it counts, as the server says it in a refusal: "1 project", not "1 projects". */
export const limitOf = (n, plural) => (n === 1 ? `1 ${plural.replace(/s$/, '')}` : `${n} ${plural}`);

/** Every one of the team's projects, archived ones too, page by page. Each
 *  status is named: the API's `all` means no filter, so `all,archived` would
 *  ask for the archived ones alone. */
export async function loadAllProjects(api, teamId) {
  const all = [];
  let cursor = '';
  let caps = {};
  do {
    const page = await api.searchProjects(teamId, { status: PROJECT_GROUP_ORDER.join(','), limit: 50, cursor });
    all.push(...(page.projects || []));
    caps = page.caps || caps;
    cursor = page.nextCursor || '';
  } while (cursor);
  return { projects: all, caps };
}

/**
 * A project's progress: completed issues of all but the rejected, which are
 * counted apart. The server's `progress`, else worked out from `counts`.
 */
export function projectProgress(p = {}) {
  if (!p.progress) return progressOf(p.counts);
  const { completed = 0, total = 0, rejected = 0 } = p.progress;
  return { done: completed, total, rejected, ratio: total ? completed / total : 0 };
}

/** The people working on a project's issues now, as PeopleStack takes them. */
export const workingPeople = (working) => (working?.people || []).map((owner) => ({ owner }));

/** The words a version conflict is shown in. */
export const CHANGED_ELSEWHERE = 'Changed by someone else: reload to see it';

/**
 * A refused change in words for the person: a version lost to someone
 * else's change, a reached cap, or the server's own message, its first
 * letter capitalised.
 */
export function projectProblem(err) {
  if (err?.status === 409 && err?.conflict) return CHANGED_ELSEWHERE;
  const message = err?.message || 'Something went wrong';
  return message.charAt(0).toUpperCase() + message.slice(1);
}

/**
 * A project's or an issue's links as LinkGroups draws them: a Pano doc by its
 * id, anything else by its URL. An issue's link found in a task's reply also
 * carries the agent, its workspace and the task it was found in.
 */
export const linkItems = (links = []) => links.map((l) => {
  const item = l.docId
    ? { id: l.id, kind: 'pano', targetId: l.docId, title: l.title, addedBy: l.addedBy }
    : { id: l.id, kind: 'url', url: l.url, title: l.title, addedBy: l.addedBy };
  if (l.source !== 'auto') return item;
  return { ...item, found: true, agent: l.agent || '', workspace: l.workspace || '', fromTask: l.fromTaskTitle || '' };
});

/**
 * The workspaces working on a project, one row per team workspace, with
 * every owner whose workspace is in it, once.
 */
export function workspaceGroups(workspaces = []) {
  const groups = [];
  for (const w of workspaces) {
    const key = w.teamWorkspaceId || w.sharedName || w.workspaceId;
    let g = groups.find((x) => x.key === key);
    if (!g) {
      g = { key, name: w.sharedName || w.name, owners: [], workspaces: [] };
      groups.push(g);
    }
    g.workspaces.push(w);
    if (!g.owners.some((o) => o.userId === w.owner?.userId)) g.owners.push(w.owner);
  }
  return groups.sort((a, b) => a.name.localeCompare(b.name));
}

/**
 * Your workspaces that can join a project: shared with the team with their
 * tasks visible, not a fork (its parent works for it), and not on it already.
 */
export const workspaceCandidates = (teamWorkspaces = [], me = '', onProject = []) => teamWorkspaces.filter((w) =>
  String(w.owner?.userId) === String(me) && w.tasks && !w.forkOfId
  && !onProject.some((p) => String(p.workspaceId) === String(w.id)));

/**
 * Reloads with `reload` whenever a teammate's change to one of team
 * `teamId()`'s projects arrives on the account stream (`team.project.*`), or
 * the stream comes back after a drop, which nothing replays. `projectId()`,
 * when given, keeps only that project's changes. `issues` also passes on
 * every change to the team's issues (`team.issue.*`), on the same stream.
 */
export function useProjectEvents(teamId, reload, { projectId = () => '', issues = false } = {}) {
  const { connect, disconnect, onEvent, isConnected } = useEventBus('', { buffer: false });
  onMounted(() => {
    onEvent((raw) => {
      const ev = teamEvent(raw, teamId());
      if (issues && ev?.type?.startsWith('issue.')) {
        reload(ev);
        return;
      }
      if (!ev?.type?.startsWith('project.')) return;
      if (projectId() && ev.payload?.id && ev.payload.id !== projectId()) return;
      reload(ev);
    });
    connect();
  });
  // The first open follows the page's own read; a later one is a reconnect.
  let opened = false;
  watch(isConnected, (now) => {
    if (!now) return;
    if (opened) reload(null);
    opened = true;
  });
  onUnmounted(() => disconnect());
}

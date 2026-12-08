// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { computed } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { useTeamStore, rememberedTeam, rememberTeam } from '../stores/teamStore';
import { useWorkspaceStore } from '../stores/workspaceStore';
import { useToasts } from './useToasts';
import { teamSectionAt } from '../edition';

/**
 * Team mode: the same pages, showing a team's shared work, read-only.
 *
 * The team on screen is the route's `/teams/<id>` prefix and nothing else, so
 * a link always says what it shows and the back button leaves team mode the
 * way it entered it. Write controls are hidden (not disabled) while it is set.
 */

const TEAM_PREFIX = /^\/teams\/([^/]+)(?=\/|$)/;

/** The team a route shows, '' in Me mode. */
/** The team icon's SVG path: the Team switch, and a team skill in the `/` menu. */
export const TEAM_ICON = 'M18 18.72a9.094 9.094 0 003.741-.479 3 3 0 00-4.682-2.72m.94 3.198l.001.031c0 .225-.012.447-.037.666A11.944 11.944 0 0112 21c-2.17 0-4.207-.576-5.963-1.584A6.062 6.062 0 016 18.719m12 0a5.971 5.971 0 00-.941-3.197m0 0A5.995 5.995 0 0012 12.75a5.995 5.995 0 00-5.058 2.772m0 0a3 3 0 00-4.681 2.72 8.986 8.986 0 003.74.477m.94-3.197a5.971 5.971 0 00-.94 3.197M15 6.75a3 3 0 11-6 0 3 3 0 016 0zm6 3a2.25 2.25 0 11-4.5 0 2.25 2.25 0 014.5 0zm-13.5 0a2.25 2.25 0 11-4.5 0 2.25 2.25 0 014.5 0z';

/** The workspace icon's SVG path: the sidebar's Workspaces, and a workspace's preset in the `#` menu. */
export const WORKSPACE_ICON = 'M4 6a2 2 0 012-2h2a2 2 0 012 2v2a2 2 0 01-2 2H6a2 2 0 01-2-2V6zM14 6a2 2 0 012-2h2a2 2 0 012 2v2a2 2 0 01-2 2h-2a2 2 0 01-2-2V6zM4 16a2 2 0 012-2h2a2 2 0 012 2v2a2 2 0 01-2 2H6a2 2 0 01-2-2v-2zM14 16a2 2 0 012-2h2a2 2 0 012 2v2a2 2 0 01-2 2h-2a2 2 0 01-2-2v-2z';

/** The machine icon's SVG path: the sidebar's Machines, and a machine to start a session on. */
export const MACHINE_ICON = 'M21.75 17.25v-.228a4.5 4.5 0 00-.12-1.03l-2.268-9.64a3.375 3.375 0 00-3.285-2.602H7.923a3.375 3.375 0 00-3.285 2.602l-2.268 9.64a4.5 4.5 0 00-.12 1.03v.228m19.5 0a3 3 0 01-3 3H5.25a3 3 0 01-3-3m19.5 0a3 3 0 00-3-3H5.25a3 3 0 00-3 3m16.5 0h.008v.008h-.008v-.008zm-3 0h.008v.008h-.008v-.008z';

/** One person's icon: the account's own preset in the `#` menu. */
export const ACCOUNT_ICON = 'M15.75 6a3.75 3.75 0 11-7.5 0 3.75 3.75 0 017.5 0zM4.501 20.118a7.5 7.5 0 0114.998 0A17.933 17.933 0 0112 21.75c-2.676 0-5.216-.584-7.499-1.632z';

export function teamIdOf(route) {
  const m = TEAM_PREFIX.exec(route?.path || '');
  return m ? decodeURIComponent(m[1]) : '';
}

/** A path without its team: the page it is in Me mode. */
export const mePath = (path = '') => path.replace(TEAM_PREFIX, '') || '/';

/** Team `teamId`'s page `rest`, e.g. '/pano' or '/tasks/active'. */
export const teamPath = (teamId, rest = '') => `/teams/${encodeURIComponent(String(teamId))}${rest === '/' ? '' : rest}`;

/**
 * A location in the same mode as `teamId`: the page under the team, or taken
 * out of it for Me ('').
 */
export function withTeam(to, teamId) {
  const loc = typeof to === 'string' ? splitPath(to) : { ...to, query: { ...(to.query || {}) } };
  const path = mePath(loc.path);
  loc.path = teamId ? teamPath(teamId, path) : path;
  return loc;
}

function splitPath(path) {
  const [p, search = ''] = path.split('?');
  return { path: p, query: Object.fromEntries(new URLSearchParams(search)) };
}

/** Where team mode starts: the team's active tasks. */
export const teamHome = (teamId) => ({ path: teamPath(teamId, '/tasks/active') });

/** Where accepting an invitation lands: the team, with its one-time welcome. */
export const joinedHome = (teamId) => ({ path: teamPath(teamId, '/tasks/active'), query: { joined: '1' } });

// The team-only pages a `?team=` link once named by a path of their own.
const LEGACY_TEAM_PAGE = /^\/team(?=\/(analytics|pano|settings)(\/|$))/;

/**
 * Where a link from before team pages had their own paths goes: `?team=<id>`
 * on a page is that page under `/teams/<id>`. Clone notes written then still
 * link that way. undefined for any other link.
 */
export function legacyTeamLink(to) {
  const team = to.query?.team;
  if (typeof team !== 'string' || !team) return undefined;
  const { team: _, ...query } = to.query;
  const path = to.path === '/' ? '/tasks/active' : to.path.replace(LEGACY_TEAM_PAGE, '');
  return { path: teamPath(team, path), query, hash: to.hash, replace: true };
}

/**
 * The redirect, if any, for a navigation: an old `?team=` link goes to its
 * page under the team; and the first time this browser opens the home page it
 * follows the switch's last choice. A deep link is never redirected.
 */
export function teamLanding(to, from, remembered) {
  const legacy = legacyTeamLink(to);
  if (legacy) return legacy;
  if (to.path !== '/') return undefined;
  if (remembered && from.matched.length === 0) return teamHome(remembered);
  return undefined;
}

// The last page seen in Me ('') or in a team, per browser tab.
const LAST_PAGE_KEY = 'agentrq:page:';

/** Keeps `route` as the last page of its mode in this tab. */
export function rememberPage(route, storage = globalThis.sessionStorage) {
  // The sign-in and invitation pages are no mode's.
  if (route.meta?.public) return;
  try {
    storage?.setItem(LAST_PAGE_KEY + teamIdOf(route), route.fullPath);
  } catch {
    // Storage blocked: the switch opens the mode's home.
  }
}

/** The last page seen in team `teamId` ('' for Me) in this tab, '' for none. */
export function lastPage(teamId, storage = globalThis.sessionStorage) {
  try {
    return storage?.getItem(LAST_PAGE_KEY + teamId) || '';
  } catch {
    return '';
  }
}

/**
 * Where the Me | Team switch takes the page on screen, `route`, into team
 * `teamId` ('' for Me): the same page when both modes have it (Kanban, Pano,
 * a task list, a workspace yours or shared under its name; an edition's team
 * section from one team to another), else the last page
 * seen there in this tab, else that mode's home. `mine` is your workspaces,
 * `shared` the target team's.
 */
export function switchTarget(route, teamId, { mine = [], shared = [], storage } = {}) {
  const path = mePath(route.path);
  const into = (rest, query) => ({ path: teamId ? teamPath(teamId, rest) : rest, ...(query && { query }) });
  if (path.startsWith('/kanban')) return into('/kanban');
  if (path.startsWith('/pano')) return into('/pano');
  // Only a team has the edition's team sections: the same section's landing
  // in another team, or Me's last page.
  const section = teamSectionAt(path);
  if (teamId && section) return into(section.landing);
  // The workspace on screen: by its name in a team, by its id in Me.
  const wsId = /^\/workspaces\/([^/]+)/.exec(path)?.[1];
  const ws = wsId ? mine.find((w) => String(w.id) === wsId) : null;
  const name = teamIdOf(route) ? route.query?.workspace : ws?.name;
  if (teamId && name) {
    const group = teamWorkspaceList(shared).find((g) => sameSharedName(g.name, name));
    if (group) return into('/tasks/active', { workspace: group.name });
  }
  if (!teamId && (ws || name)) {
    const own = ws ? String(ws.id) : ownTeamWorkspace(mine, name);
    if (own) return { path: `/workspaces/${own}` };
  }
  if (!name && !wsId && path.startsWith('/tasks/')) return into(path);
  const last = lastPage(teamId, storage);
  if (last) return last;
  return teamId ? teamHome(teamId) : { path: '/' };
}

/**
 * The team workspace a shared workspace is part of: the name it is shared
 * under (its parent's, for a fork), else its own.
 */
export const sharedNameOf = (w) => (w?.sharedName || w?.name || '').trim();

/** Two names are one team workspace when they match ignoring case and spaces. */
export const sameSharedName = (a, b) => (a || '').trim().toLowerCase() === (b || '').trim().toLowerCase();

const ownerKey = (o) => String(o?.userId ?? o?.id ?? '');

/**
 * The team's workspaces as the sidebar draws them: members' workspaces of the
 * same name are one, by name, with each owner whose workspace is in it.
 */
export function teamWorkspaceList(workspaces = []) {
  const byName = new Map();
  for (const w of workspaces) {
    const name = sharedNameOf(w);
    const key = name.toLowerCase();
    if (!byName.has(key)) byName.set(key, { name, owners: [], workspaceIds: [], teamWorkspaceId: '' });
    const g = byName.get(key);
    if (!g.teamWorkspaceId && w.teamWorkspaceId) g.teamWorkspaceId = String(w.teamWorkspaceId);
    g.workspaceIds.push(String(w.id));
    if (w.owner && !g.owners.some((o) => ownerKey(o) === ownerKey(w.owner))) g.owners.push(w.owner);
  }
  return [...byName.values()].sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base' }));
}

/** Every owner with a shared workspace, by name: the member filter. */
export function teamOwners(workspaces = []) {
  const seen = new Map();
  for (const w of workspaces) if (w.owner && !seen.has(ownerKey(w.owner))) seen.set(ownerKey(w.owner), w.owner);
  return [...seen.values()].sort((a, b) => (a.name || '').localeCompare(b.name || ''));
}

/** The member filter's choices: anyone, then each owner with their avatar. */
export const memberChoices = (owners = []) => [
  { value: '', label: 'All members' },
  ...owners.map((o) => ({ value: String(o.userId), label: o.name || o.email || String(o.userId), owner: o })),
];

/** The workspace filter's choices: any, then each team workspace with its owners. */
export const workspaceChoices = (list = []) => [
  { value: '', label: 'All workspaces' },
  ...list.map((g) => ({ value: g.name, label: g.name, owners: g.owners })),
];

/**
 * The workspace of yours a teammate's task is cloned into by default: one with
 * the same name as theirs, else as the team workspace it is in, else the first
 * that is not archived. '' when you have none.
 */
export function preferredWorkspace(mine = [], { workspaceName = '', sharedName = '' } = {}) {
  const open = mine.filter((w) => !w.archivedAt);
  const named = (n) => open.find((w) => n && sameSharedName(w.name, n));
  return String((named(workspaceName) || named(sharedName) || open[0])?.id ?? '');
}

/**
 * Your own workspace in a team workspace: the one of yours, not archived and
 * not a fork, of its name. '' when you have none.
 */
export function ownTeamWorkspace(mine = [], name = '') {
  return String(mine.find((w) => name && !w.archivedAt && !w.forkOfId && sameSharedName(w.name, name))?.id ?? '');
}

/** A change refused because someone changed the team since it was read. */
export const isVersionConflict = (err) => err?.status === 409 && err?.conflict === true;

/** What a conflict tells the person, once the team is read again. */
export const CONFLICT_NOTICE = 'Someone changed this team, refreshed';

/** The team settings page's tabs; `?tab=<tab>` opens it on one. */
export const SETTINGS_TABS = ['members', 'invitations', 'activity', 'workspaces', 'danger'];

/** Team `teamId`'s settings page, on `tab` (its first when none). */
export function teamSettings(teamId, tab = 'members') {
  return { path: teamPath(teamId, '/settings'), query: { tab } };
}

/** The settings tab a route asks for, its first for any other. */
export const settingsTabOf = (route) => (SETTINGS_TABS.includes(route?.query?.tab) ? route.query.tab : 'members');

/** A team workspace's settings page, on `tab`. */
export function teamWorkspaceSettings(teamId, teamWorkspaceId, tab = 'general') {
  return { path: teamPath(teamId, `/team-workspaces/${encodeURIComponent(String(teamWorkspaceId))}/settings`), query: { tab } };
}

const personName = (p) => p?.name || p?.email || 'Someone';

/**
 * One line of a team's activity log: who did what. The workspace or doc a
 * share names is the name it had then, as the server kept it.
 */
// The parts an activity's details say a share lets the team read.
function sharedParts(d) {
  const on = ['tasks', 'memory'].filter((p) => d[p] === 'on');
  return on.length ? on.join(', ') : 'nothing but the workspace';
}

// Whether a share opts its workspace in to new team skills, when the details say.
function autoOptIn(d) {
  if (d.autoOptInSkills === 'on') return '; new team skills are turned on';
  if (d.autoOptInSkills === 'off') return '; new team skills stay off';
  return '';
}

// Which of the team workspace's texts a share keeps its own of, when the details say.
function ownTexts(d) {
  const own = [['teamMission', 'mission'], ['teamSelfLearningNote', 'self-learning strategy']].filter(([k]) => d[k] === 'off').map(([, n]) => n);
  return own.length ? `; keeps its own ${own.join(' and ')}` : '';
}

export function describeActivity(a = {}) {
  const who = personName(a.actor);
  const d = a.details || {};
  const target = a.targetUser ? personName(a.targetUser) : a.targetEmail || '';
  const workspace = d.workspaceName || 'a workspace';
  const doc = d.docTitle ? `the Pano doc ${d.docTitle}` : 'a Pano doc';
  // A team skill, and the team workspace that owns it, by the names they had then.
  const teamSkill = d.skill ? `the team skill ${d.skill}` : 'a team skill';
  const inTeamWorkspace = (prep) => (d.teamWorkspace ? `${prep} ${d.teamWorkspace}` : '');
  switch (a.action) {
    case 'team.created': return `${who} created the team`;
    case 'team.renamed': return d.from && d.to ? `${who} renamed the team from ${d.from} to ${d.to}` : `${who} renamed the team`;
    case 'member.invited': return `${who} invited ${target || 'someone'}`;
    case 'invitation.revoked': return `${who} revoked the invitation to ${target || 'someone'}`;
    case 'invitation.accepted': return `${who} joined`;
    case 'invitation.declined': return `${who} declined the invitation`;
    case 'member.removed': return `${who} removed ${target || 'a member'}`;
    case 'member.left': return `${who} left`;
    case 'workspace.shared': return `${who} shared ${workspace}${d.autoOptInSkills === 'off' ? autoOptIn(d) : ''}`;
    case 'workspace.shareChanged': return `${who} changed what is shared of ${workspace}: ${sharedParts(d)}${autoOptIn(d)}${ownTexts(d)}`;
    case 'teamSkill.created': return `${who} created ${teamSkill}${inTeamWorkspace(' in')}`;
    case 'teamSkill.deleted': return `${who} deleted ${teamSkill}${inTeamWorkspace(' from')}`;
    case 'teamSkill.given': return `${who} gave ${d.skill ? `the skill ${d.skill}` : 'a skill'} to ${d.teamWorkspace || 'a team workspace'}`;
    case 'teamSkill.optedIn': return `${who} opted a workspace into ${teamSkill}`;
    case 'teamSkill.optedOut': return `${who} opted a workspace out of ${teamSkill}`;
    case 'workspace.unshared': return `${who} stopped sharing ${workspace}`;
    case 'teamWorkspace.textsChanged': return `${who} changed the mission and self-learning strategy of ${d.name || 'a team workspace'}`;
    case 'teamWorkspace.gitSyncChanged': return d.repo
      ? `${who} set ${d.name || 'a team workspace'} to push its skills to ${d.repo}${d.branch ? ` (${d.branch})` : ''}`
      : `${who} stopped pushing the skills of ${d.name || 'a team workspace'}`;
    case 'teamWorkspace.created': return d.name ? `${who} started the team workspace ${d.name}` : `${who} started a team workspace`;
    case 'pano.shared': return `${who} shared ${doc}`;
    case 'pano.unshared': return `${who} stopped sharing ${doc}`;
    case 'team.deleted': return `${who} deleted the team`;
    default: return `${who}: ${a.action || 'a change'}`;
  }
}

/** "just now", "12 minutes ago", "3 hours ago", "6 days ago", else the date. */
export function timeAgo(at, now = Date.now()) {
  const ms = now - new Date(at).getTime();
  if (!(ms >= 0)) return '';
  const minutes = Math.floor(ms / 60000);
  if (minutes < 1) return 'just now';
  if (minutes < 60) return `${minutes} minute${minutes === 1 ? '' : 's'} ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} hour${hours === 1 ? '' : 's'} ago`;
  const days = Math.floor(hours / 24);
  if (days < 30) return `${days} day${days === 1 ? '' : 's'} ago`;
  return new Date(at).toLocaleDateString();
}

/** "in 6 days", "in 3 hours", "in 12 minutes", or "expired". */
export function expiresIn(expiresAt, now = Date.now()) {
  const ms = new Date(expiresAt).getTime() - now;
  if (!(ms > 0)) return 'expired';
  const minutes = Math.ceil(ms / 60000);
  if (minutes < 60) return `in ${minutes} minute${minutes === 1 ? '' : 's'}`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `in ${hours} hour${hours === 1 ? '' : 's'}`;
  const days = Math.floor(hours / 24);
  return `in ${days} day${days === 1 ? '' : 's'}`;
}

/**
 * What the invite form says when the server refuses: a daily cap (429), the
 * team's or the inviter's across all their teams, in the server's own words,
 * since it knows which and the number.
 */
export function inviteError(err) {
  if (err?.status === 429) return err.message || 'That is as many invitations as may be sent today. Try again tomorrow.';
  return err?.message || 'Failed to send the invitation';
}

/** Who sent an invitation: its inviter's name, else a member's by id, else the id. */
export function inviterName(invitation, members = []) {
  if (invitation?.invitedByName) return invitation.invitedByName;
  const by = invitation?.invitedBy;
  return members.find((m) => String(m.userId) === String(by))?.name || by || '';
}

/**
 * A teammate's task event on your account stream, as the event the page would
 * get for its own task: `team.task.updated` for team `teamId` reads as
 * `task.updated`. null for any other team's, and for your own events.
 */
export function teamEvent(ev, teamId) {
  if (!teamId || !ev?.type?.startsWith('team.') || String(ev.teamId) !== String(teamId)) return null;
  return { ...ev, type: ev.type.slice('team.'.length) };
}

/** Whether a team task is in the list's workspace and member filters ('' = any). */
export function inTeamFilter(task, { workspace = '', member = '' } = {}) {
  if (member && String(task?.owner?.userId) !== String(member)) return false;
  return !workspace || sameSharedName(task?.sharedName, workspace);
}

/** A team answer that means you can no longer see it: removed, or it is gone. */
export const lostTeam = (err) => err?.status === 404 || err?.status === 403;

/** One of the accept page's states, from what the preview or accept answered. */
export function invitationState(preview, err) {
  if (err?.status === 403) return 'wrongEmail';
  if (err?.status === 404 || err?.status === 410) return 'invalid';
  if (err) return 'error';
  if (preview && preview.emailMatches === false) return 'wrongEmail';
  return preview ? 'ready' : 'loading';
}

// The team being left, while the way back to Me is under way.
let leaving = null;

/** The team on screen, and links that stay in its mode. */
export function useTeamMode() {
  const route = useRoute();
  const router = useRouter();
  const store = useTeamStore();
  const workspaces = useWorkspaceStore();
  const { notifyInfo, notifyError } = useToasts();

  const teamId = computed(() => teamIdOf(route));
  const isTeamMode = computed(() => teamId.value !== '');
  const team = computed(() => (isTeamMode.value ? store.getTeam(teamId.value) : null));

  /** `to` in the mode on screen. */
  const link = (to) => withTeam(to, teamId.value);

  /**
   * Whether team `id` is, or was, one of yours: in your team list (the one
   * read at sign-in, or read now if it is not in yet), or the team this
   * browser last had you in, which only your own choice sets. Removed while
   * away, you were in it; a team you were never in is neither.
   */
  async function isMine(id) {
    if (!store.getTeam(id) && !store.loaded) await store.load();
    return !!store.getTeam(id) || rememberedTeam() === String(id);
  }

  /**
   * You can no longer see the team on screen: forget it and go back to Me,
   * saying so if it was one of yours (§9 of the flows). Someone who was never
   * in it is told nothing untrue: to them it is not found.
   */
  function leaveTeam() {
    const id = teamId.value;
    // A page's reads fail together (its tasks and the team's workspaces):
    // one notice, one way back.
    if (leaving?.id === id) return leaving.done;
    const done = isMine(id).then((mine) => {
      // A fresh page may no longer know its name.
      const name = store.getTeam(id)?.name;
      if (mine) notifyInfo(name ? `You're no longer in ${name}` : "You're no longer in that team");
      store.drop(id);
      rememberTeam('');
      return router.replace('/');
    }).finally(() => { leaving = null; });
    leaving = { id, done };
    return done;
  }

  /**
   * A refused change to team `id`: someone changed it since it was read, and
   * it is read again and said so ('conflict'); the team on screen is no longer
   * yours to see, and you go back to Me ('lost'); anything else is shown in
   * the server's words ('error'). The caller reloads its own lists on a
   * conflict.
   */
  async function changeFailed(err, id = teamId.value) {
    if (isVersionConflict(err)) {
      await store.refresh(id).catch(() => {});
      notifyInfo(CONFLICT_NOTICE);
      return 'conflict';
    }
    if (lostTeam(err) && String(id) === teamId.value) {
      await leaveTeam();
      return 'lost';
    }
    notifyError(err?.message || 'Something went wrong');
    return 'error';
  }

  /**
   * The Me | Team switch: into team `id` ('' for Me), on the page that
   * matches the one on screen (see switchTarget). A team's workspaces are
   * read first only when the page on screen is a workspace.
   */
  async function switchTo(id = '') {
    const target = String(id);
    rememberTeam(target);
    const onWorkspace = route.query.workspace || mePath(route.path).startsWith('/workspaces/');
    const shared = target && onWorkspace
      ? (store.workspacesByTeam[target] || await store.loadWorkspaces(target).catch(() => []))
      : [];
    return router.push(switchTarget(route, target, { mine: workspaces.workspaces, shared }));
  }

  return { teamId, isTeamMode, team, link, isMine, leaveTeam, changeFailed, switchTo };
}

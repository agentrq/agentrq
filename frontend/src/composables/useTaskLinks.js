// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The links a task's description and conversation mention, sorted into what
 * they point at: a pull or merge request, an issue, a GitHub Actions run or
 * GitLab pipeline, a Pano doc, another task, an add-on's page such as a
 * team's project, or anywhere else.
 *
 * Links are read with marked's own lexer, so they are exactly the links the
 * messages render: a URL inside code is not one, and a bare URL ends where the
 * rendered link does, without the full stop after it. An agent's card is read
 * too, where its Text gives a link the title the message's text often lacks.
 */
import { marked } from 'marked';

import '../utils/markedAutolinks';
import { textLinkers } from '../utils/textLinks';
import { GITHUB_MARK } from '../utils/githubConnect';

// The GitLab mark, from Simple Icons (CC0).
const GITLAB_MARK = 'm23.6004 9.5927-.0337-.0862L20.3.9814a.851.851 0 0 0-.3362-.405.8748.8748 0 0 0-.9997.0539.8748.8748 0 0 0-.29.4399l-2.2055 6.748H7.5375l-2.2057-6.748a.8573.8573 0 0 0-.29-.4412.8748.8748 0 0 0-.9997-.0537.8585.8585 0 0 0-.3362.4049L.4332 9.5015l-.0325.0862a6.0657 6.0657 0 0 0 2.0119 7.0105l.0113.0087.03.0213 4.976 3.7264 2.462 1.8633 1.4995 1.1321a1.0085 1.0085 0 0 0 1.2197 0l1.4995-1.1321 2.4619-1.8633 5.006-3.7489.0125-.01a6.0682 6.0682 0 0 0 2.0094-7.003z';

// The app's own mark, for an add-on's page: the A in a hexagon, as in the
// sidebar, filled with the A cut out so it still reads at 12px.
const AGENTRQ_MARK = 'M21.9 16.4V7.6a2.2 2.2 0 0 0-1.1-1.903l-7.7-4.4a2.2 2.2 0 0 0-2.2 0l-7.7 4.4A2.2 2.2 0 0 0 2.1 7.6v8.8a2.2 2.2 0 0 0 1.1 1.903l7.7 4.4a2.2 2.2 0 0 0 2.2 0l7.7-4.4A2.2 2.2 0 0 0 21.9 16.4zM10.6 6.5h2.8l3.8 11h-2.6l-.898-2.6h-3.404L9.4 17.5H6.8zM12 9.97l-.942 2.73h1.884z';

/** The mark a link (`classifyLink`'s `mark`) is drawn with, as a 24-unit fill path. */
export const LINK_MARKS = { github: GITHUB_MARK, gitlab: GITLAB_MARK, agentrq: AGENTRQ_MARK };

/** The chain a link without a host's mark is drawn with, as a 24-unit stroke path. */
export const LINK_ICON = 'M13.828 10.172a4 4 0 00-5.656 0l-4 4a4 4 0 105.656 5.656l1.102-1.101m-.758-4.899a4 4 0 005.656 0l4-4a4 4 0 00-5.656-5.656l-1.1 1.1';

/** The groups, in the order the panel lists them. */
export const LINK_GROUPS = [
  { kind: 'pr', label: 'Pull requests' },
  { kind: 'issue', label: 'Issues' },
  { kind: 'run', label: 'Actions' },
  { kind: 'pano', label: 'Pano' },
  { kind: 'task', label: 'Tasks' },
  // Only an add-on's pages are of this kind (a team's project).
  { kind: 'project', label: 'Projects' },
  { kind: 'external', label: 'External' },
];

const GITHUB_ITEM = /^\/([^/]+)\/([^/]+)\/(pull|issues|actions\/runs)\/(\d+)(?:\/|$)/;
const GITHUB_KINDS = { pull: 'pr', issues: 'issue', 'actions/runs': 'run' };
// GitLab's own `/-/` separator marks a project's page on any host, so a
// self-hosted GitLab is recognised too; the namespace may hold subgroups.
const GITLAB_ITEM = /^\/(.+)\/([^/]+)\/-\/(merge_requests|issues|work_items|pipelines)\/(\d+)(?:\/|$)/;
const GITLAB_KINDS = { merge_requests: 'pr', issues: 'issue', work_items: 'issue', pipelines: 'run' };
// A teammate's task in team mode is the same task (TEAM_PREFIX drops the team).
const TASK_PATHS = [/^\/workspaces\/([^/]+)\/tasks\/([^/]+)\/?$/, /^\/tasks\/[^/]+\/([^/]+)\/([^/]+)\/?$/];
const PANO_PATH = /^\/pano\/([^/]+)\/?$/;
// An id that names nothing to a reader, unlike a key such as `ENG-12`.
const OPAQUE_ID = /^[0-9A-Za-z]{10,}$/;
// A page under a team (`/teams/<id>/pano/<doc>`) is the same page as without it.
const TEAM_PREFIX = /^\/teams\/[^/]+(?=\/)/;

// Messages keep their objects while the task is open, so each is lexed once,
// and again only if its text changes.
const linksByMessage = new WeakMap();

/**
 * Every link in a piece of markdown, in order.
 *
 * @param {string} text
 * @returns {Array<{ href: string, text: string }>}
 */
export function linksInText(text) {
  if (!text) return [];
  const links = [];
  marked.walkTokens(marked.lexer(String(text)), (token) => {
    // Bare text an add-on linked is listed by its page's name, when it has one.
    if (token.type === 'link') links.push({ href: token.href, text: (token.appLink && token.title) || token.text });
  });
  return links;
}

// The literal markdown of a card's Text components; a bound value is left out.
function cardTexts(card) {
  if (!Array.isArray(card)) return [];
  return card
    .flatMap((m) => m?.createSurface?.components ?? m?.updateComponents?.components ?? [])
    .filter((c) => c?.component === 'Text' && typeof c.text === 'string')
    .map((c) => c.text);
}

function messageLinks(message) {
  const card = message.metadata?.messages;
  // What the add-ons can link changes as their data arrives: a message is read again then.
  const linkers = textLinkers();
  const cached = linksByMessage.get(message);
  if (cached && cached.text === message.text && cached.card === card && cached.linkers === linkers) return cached.links;
  const links = [message.text, ...cardTexts(card)].flatMap(linksInText);
  linksByMessage.set(message, { text: message.text, card, linkers, links });
  return links;
}

// Link text worth showing in place of the URL: not empty, and not the URL again.
function readableText(link) {
  const text = String(link.text || '').trim();
  return text && text !== link.href && !/^https?:\/\//i.test(text) ? text : '';
}

const PAGE_EXTENSION = /\.(?:html?|php|aspx?|jsp)$/i;
// A segment that names nothing by itself: a number, a UUID, or a long id or hash.
const LONG_ID = /^(?=[a-z]*\d)[a-z\d]{12,}$/i;
const UUID = /^[\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12}$/i;
const isId = (segment) => /^\d+$/.test(segment) || UUID.test(segment) || LONG_ID.test(segment);

function decoded(segment) {
  try {
    return decodeURIComponent(segment);
  } catch {
    return segment;
  }
}

// A slug in words, without the id some sites end it with (`Release-checklist-2f9c…`).
function words(segment) {
  const parts = decoded(segment).replace(PAGE_EXTENSION, '').split(/[-_+\s]+/).filter(Boolean);
  if (parts.length > 1 && LONG_ID.test(parts.at(-1))) parts.pop();
  return parts.join(' ');
}

/**
 * A short name for a link that has no title: the last part of its path in
 * words (`prompt-caching.html` reads `prompt caching`), after the part before
 * it when the last is only an id (`issues 4821`). Empty for a site's root.
 */
export function pathTitle(pathname) {
  const segments = pathname.split('/').filter(Boolean);
  const last = segments.pop();
  if (!last) return '';
  if (!isId(last)) return words(last) || decoded(last);
  return [segments.length ? words(segments.pop()) : '', last].filter(Boolean).join(' ');
}

/**
 * What one link points at, or null for one the panel does not list (a mail
 * address, a local file, a memory).
 *
 * @param {{ href: string, text?: string }} link
 * @param {string|string[]} origin this server's origin, or every origin of it
 *   (useServerOrigins); a relative link is resolved against the first
 * @param {Array<{ kind: string, pattern: RegExp }>} linkPaths the add-ons' pages of this server, as src/addons.js's `linkPaths` gives them
 */
export function classifyLink(link, origin, linkPaths = []) {
  const origins = [].concat(origin);
  let url;
  try {
    url = new URL(link.href, origins[0]);
  } catch {
    return null;
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') return null;
  const text = readableText(link);

  if (url.hostname === 'github.com' || url.hostname === 'www.github.com') {
    // `repo#123`, the group telling a pull request, an issue and a workflow
    // run apart; a run's job or attempt is the run. The panel shows the number
    // first and cuts a long repository name, never the number.
    const item = url.pathname.match(GITHUB_ITEM);
    if (item) {
      const [, owner, repo, path, number] = item;
      const kind = GITHUB_KINDS[path];
      return { kind, key: `${owner}/${repo}#${number}`, href: url.href, mark: 'github', owner, repo, number, sigil: '#', label: `${repo}#${number}` };
    }
  }

  // GitLab writes a merge request `!12`, and an issue or pipeline `#12`.
  const gitlab = url.pathname.match(GITLAB_ITEM);
  if (gitlab) {
    const [, owner, repo, path, number] = gitlab;
    const kind = GITLAB_KINDS[path];
    const sigil = kind === 'pr' ? '!' : '#';
    return { kind, key: `${url.host}/${owner}/${repo}${sigil}${number}`, href: url.href, mark: 'gitlab', owner, repo, number, sigil, label: `${repo}${sigil}${number}` };
  }

  if (origins.includes(url.origin)) {
    const to = url.pathname + url.search + url.hash;
    const path = url.pathname.replace(TEAM_PREFIX, '');
    for (const pattern of TASK_PATHS) {
      const task = path.match(pattern);
      if (task && task[2] !== 'new') {
        return { kind: 'task', key: `${task[1]}/${task[2]}`, to, taskId: task[2], label: text || task[2] };
      }
    }
    // An add-on's path keeps its team, so it is read before the prefix is dropped.
    for (const { kind, pattern, mark } of linkPaths) {
      const page = url.pathname.match(pattern);
      if (!page) continue;
      const id = page.at(-1);
      const found = { kind, key: page.slice(1).join('/'), to, label: text || id };
      // Drawn with a mark, it leads with its key (`ENG-12`), its title after;
      // an opaque id (a project's) gives way to the title (`code` empty).
      if (mark) Object.assign(found, { mark, code: text && OPAQUE_ID.test(id) ? '' : id, name: text === id ? '' : text });
      return found;
    }
    const pano = path.match(PANO_PATH);
    if (pano && pano[1] !== 'new' && pano[1] !== 'chat') {
      return { kind: 'pano', key: pano[1], to, label: text || pano[1] };
    }
  }

  // The site is shown beside the name, so a title alone never hides where it goes.
  const site = url.host.replace(/^www\./, '');
  const label = text || pathTitle(url.pathname) || site;
  return { kind: 'external', key: url.href, href: url.href, label, site };
}

/**
 * A task's links, grouped and de-duplicated, each in the order it first
 * appears, under the first title any mention of it gives. A link to the task
 * itself is left out. The Pano docs linked to the task come first among its
 * Pano links, by their title, whether or not the conversation mentions them.
 *
 * @param {{ body?: string, messages?: Array<{ text?: string }> }} task
 * @param {{ origin: string|string[], taskId?: string, panoDocs?: Array<{ id: string, title: string }>, linkPaths?: Array<{ kind: string, pattern: RegExp }> }} context
 * @returns {{ total: number, groups: Array<{ kind: string, label: string, links: object[] }> }}
 */
export function taskLinks(task, { origin, taskId, panoDocs = [], linkPaths = [] }) {
  const links = [...linksInText(task?.body), ...(task?.messages || []).flatMap(messageLinks)];
  // Each listed link by kind and key, and whether its label is a title.
  const seen = new Map();
  const byKind = Object.fromEntries(LINK_GROUPS.map((g) => [g.kind, []]));
  for (const doc of panoDocs) {
    if (seen.has(`pano ${doc.id}`)) continue;
    const entry = { kind: 'pano', key: doc.id, to: `/pano/${doc.id}`, label: doc.title || doc.id };
    seen.set(`pano ${doc.id}`, { entry, titled: true });
    byKind.pano.push(entry);
  }
  for (const link of links) {
    const found = classifyLink(link, origin, linkPaths);
    if (!found || (found.kind === 'task' && found.taskId === taskId)) continue;
    const titled = Boolean(readableText(link));
    const listed = seen.get(`${found.kind} ${found.key}`);
    if (listed) {
      // A bare mention came first: a later one's title replaces the name made up for it.
      if (titled && !listed.titled) {
        // A marked chip draws `code` and `name`, not `label`.
        const { label, code, name } = found;
        Object.assign(listed.entry, found.mark ? { label, code, name } : { label });
        listed.titled = true;
      }
      continue;
    }
    seen.set(`${found.kind} ${found.key}`, { entry: found, titled });
    byKind[found.kind].push(found);
  }

  return groupLinks(Object.values(byKind).flat());
}

/**
 * Links already read (each with the `kind` `classifyLink` gives it) in
 * `LINK_GROUPS`' groups and order, each group keeping the links' own order;
 * an empty group is left out.
 *
 * @param {Array<{ kind: string }>} links
 * @returns {{ total: number, groups: Array<{ kind: string, label: string, links: object[] }> }}
 */
export function groupLinks(links) {
  const groups = LINK_GROUPS.map((g) => ({ ...g, links: links.filter((l) => l.kind === g.kind) })).filter((g) => g.links.length);
  return { total: groups.reduce((n, g) => n + g.links.length, 0), groups };
}

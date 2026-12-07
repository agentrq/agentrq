// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The links a task's description and conversation mention, sorted into what
 * they point at: a pull or merge request, an issue, a GitHub Actions run or
 * GitLab pipeline, a Pano doc, another task, or anywhere else.
 *
 * Links are read with marked's own lexer, so they are exactly the links the
 * messages render: a URL inside code is not one, and a bare URL ends where the
 * rendered link does, without the full stop after it. An agent's card is read
 * too, where its Text gives a link the title the message's text often lacks.
 */
import { marked } from 'marked';

import '../utils/markedAutolinks';

/** The groups, in the order the panel lists them. */
export const LINK_GROUPS = [
  { kind: 'pr', label: 'Pull requests' },
  { kind: 'issue', label: 'Issues' },
  { kind: 'run', label: 'Actions' },
  { kind: 'pano', label: 'Pano' },
  { kind: 'task', label: 'Tasks' },
  { kind: 'external', label: 'External' },
];

const GITHUB_ITEM = /^\/([^/]+)\/([^/]+)\/(pull|issues|actions\/runs)\/(\d+)(?:\/|$)/;
const GITHUB_KINDS = { pull: 'pr', issues: 'issue', 'actions/runs': 'run' };
// GitLab's own `/-/` separator marks a project's page on any host, so a
// self-hosted GitLab is recognised too; the namespace may hold subgroups.
const GITLAB_ITEM = /^\/(.+)\/([^/]+)\/-\/(merge_requests|issues|work_items|pipelines)\/(\d+)(?:\/|$)/;
const GITLAB_KINDS = { merge_requests: 'pr', issues: 'issue', work_items: 'issue', pipelines: 'run' };
// A teammate's task in team mode is the same task, so it keys the same.
const TASK_PATHS = [
  /^\/workspaces\/([^/]+)\/tasks\/([^/]+)\/?$/,
  /^\/tasks\/[^/]+\/([^/]+)\/([^/]+)\/?$/,
  /^\/teams\/[^/]+\/workspaces\/([^/]+)\/tasks\/([^/]+)\/?$/,
];
// A team's issue, by its identifier (`ENG-42`).
const ISSUE_PATH = /^\/teams\/([^/]+)\/issues\/([A-Z]{3}-\d+)\/?$/;
const PANO_PATH = /^\/pano\/([^/]+)\/?$/;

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
    if (token.type === 'link') links.push({ href: token.href, text: token.text });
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
  const cached = linksByMessage.get(message);
  if (cached && cached.text === message.text && cached.card === card) return cached.links;
  const links = [message.text, ...cardTexts(card)].flatMap(linksInText);
  linksByMessage.set(message, { text: message.text, card, links });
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
 * @param {string} origin this server's origin; a relative link is resolved against it
 */
export function classifyLink(link, origin) {
  let url;
  try {
    url = new URL(link.href, origin);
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

  if (url.origin === origin) {
    const to = url.pathname + url.search + url.hash;
    for (const pattern of TASK_PATHS) {
      const task = url.pathname.match(pattern);
      if (task && task[2] !== 'new') {
        return { kind: 'task', key: `${task[1]}/${task[2]}`, to, taskId: task[2], label: text || task[2] };
      }
    }
    const issue = url.pathname.match(ISSUE_PATH);
    if (issue) {
      return { kind: 'issue', key: `${issue[1]}/${issue[2]}`, to, label: text || issue[2] };
    }
    const pano = url.pathname.match(PANO_PATH);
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
 * @param {{ origin: string, taskId?: string, panoDocs?: Array<{ id: string, title: string }> }} context
 * @returns {{ total: number, groups: Array<{ kind: string, label: string, links: object[] }> }}
 */
export function taskLinks(task, { origin, taskId, panoDocs = [] }) {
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
    const found = classifyLink(link, origin);
    if (!found || (found.kind === 'task' && found.taskId === taskId)) continue;
    const titled = Boolean(readableText(link));
    const listed = seen.get(`${found.kind} ${found.key}`);
    if (listed) {
      // A bare mention came first: a later one's title replaces the name made up for it.
      if (titled && !listed.titled) {
        listed.entry.label = found.label;
        listed.titled = true;
      }
      continue;
    }
    seen.set(`${found.kind} ${found.key}`, { entry: found, titled });
    byKind[found.kind].push(found);
  }

  const groups = LINK_GROUPS.map((g) => ({ ...g, links: byKind[g.kind] })).filter((g) => g.links.length);
  return { total: groups.reduce((n, g) => n + g.links.length, 0), groups };
}

// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The links a task's description and conversation mention, sorted into what
 * they point at: a pull or merge request, an issue (Jira, Linear and Sentry
 * ones too), a GitHub Actions run or GitLab pipeline, a Pano doc, another
 * task, an add-on's page such as a team's project, or anywhere else, where a
 * Slack message keeps Slack's mark.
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
import { stripMode } from '../pageModes';

// The GitLab mark, from Simple Icons (CC0).
const GITLAB_MARK = 'm23.6004 9.5927-.0337-.0862L20.3.9814a.851.851 0 0 0-.3362-.405.8748.8748 0 0 0-.9997.0539.8748.8748 0 0 0-.29.4399l-2.2055 6.748H7.5375l-2.2057-6.748a.8573.8573 0 0 0-.29-.4412.8748.8748 0 0 0-.9997-.0537.8585.8585 0 0 0-.3362.4049L.4332 9.5015l-.0325.0862a6.0657 6.0657 0 0 0 2.0119 7.0105l.0113.0087.03.0213 4.976 3.7264 2.462 1.8633 1.4995 1.1321a1.0085 1.0085 0 0 0 1.2197 0l1.4995-1.1321 2.4619-1.8633 5.006-3.7489.0125-.01a6.0682 6.0682 0 0 0 2.0094-7.003z';

// The app's own mark, for an add-on's page: the A in a hexagon, as in the
// sidebar, filled with the A cut out so it still reads at 12px.
const AGENTRQ_MARK = 'M21.9 16.4V7.6a2.2 2.2 0 0 0-1.1-1.903l-7.7-4.4a2.2 2.2 0 0 0-2.2 0l-7.7 4.4A2.2 2.2 0 0 0 2.1 7.6v8.8a2.2 2.2 0 0 0 1.1 1.903l7.7 4.4a2.2 2.2 0 0 0 2.2 0l7.7-4.4A2.2 2.2 0 0 0 21.9 16.4zM10.6 6.5h2.8l3.8 11h-2.6l-.898-2.6h-3.404L9.4 17.5H6.8zM12 9.97l-.942 2.73h1.884z';

// Jira's, Linear's and Sentry's marks, from Simple Icons 16.41.0 (CC0).
const JIRA_MARK = 'M11.571 11.513H0a5.218 5.218 0 0 0 5.232 5.215h2.13v2.057A5.215 5.215 0 0 0 12.575 24V12.518a1.005 1.005 0 0 0-1.005-1.005zm5.723-5.756H5.736a5.215 5.215 0 0 0 5.215 5.214h2.129v2.058a5.218 5.218 0 0 0 5.215 5.214V6.758a1.001 1.001 0 0 0-1.001-1.001zM23.013 0H11.455a5.215 5.215 0 0 0 5.215 5.215h2.129v2.057A5.215 5.215 0 0 0 24 12.483V1.005A1.001 1.001 0 0 0 23.013 0Z';
const LINEAR_MARK = 'M2.886 4.18A11.982 11.982 0 0 1 11.99 0C18.624 0 24 5.376 24 12.009c0 3.64-1.62 6.903-4.18 9.105L2.887 4.18ZM1.817 5.626l16.556 16.556c-.524.33-1.075.62-1.65.866L.951 7.277c.247-.575.537-1.126.866-1.65ZM.322 9.163l14.515 14.515c-.71.172-1.443.282-2.195.322L0 11.358a12 12 0 0 1 .322-2.195Zm-.17 4.862 9.823 9.824a12.02 12.02 0 0 1-9.824-9.824Z';
const SENTRY_MARK = 'M13.91 2.505c-.873-1.448-2.972-1.448-3.844 0L6.904 7.92a15.478 15.478 0 0 1 8.53 12.811h-2.221A13.301 13.301 0 0 0 5.784 9.814l-2.926 5.06a7.65 7.65 0 0 1 4.435 5.848H2.194a.365.365 0 0 1-.298-.534l1.413-2.402a5.16 5.16 0 0 0-1.614-.913L.296 19.275a2.182 2.182 0 0 0 .812 2.999 2.24 2.24 0 0 0 1.086.288h6.983a9.322 9.322 0 0 0-3.845-8.318l1.11-1.922a11.47 11.47 0 0 1 4.95 10.24h5.915a17.242 17.242 0 0 0-7.885-15.28l2.244-3.845a.37.37 0 0 1 .504-.13c.255.14 9.75 16.708 9.928 16.9a.365.365 0 0 1-.327.543h-2.287c.029.612.029 1.223 0 1.831h2.297a2.206 2.206 0 0 0 1.922-3.31z';
// Slack's, from Simple Icons 13.21.0 (CC0), the last release that carries it.
const SLACK_MARK = 'M5.042 15.165a2.528 2.528 0 0 1-2.52 2.523A2.528 2.528 0 0 1 0 15.165a2.527 2.527 0 0 1 2.522-2.52h2.52v2.52zM6.313 15.165a2.527 2.527 0 0 1 2.521-2.52 2.527 2.527 0 0 1 2.521 2.52v6.313A2.528 2.528 0 0 1 8.834 24a2.528 2.528 0 0 1-2.521-2.522v-6.313zM8.834 5.042a2.528 2.528 0 0 1-2.521-2.52A2.528 2.528 0 0 1 8.834 0a2.528 2.528 0 0 1 2.521 2.522v2.52H8.834zM8.834 6.313a2.528 2.528 0 0 1 2.521 2.521 2.528 2.528 0 0 1-2.521 2.521H2.522A2.528 2.528 0 0 1 0 8.834a2.528 2.528 0 0 1 2.522-2.521h6.312zM18.956 8.834a2.528 2.528 0 0 1 2.522-2.521A2.528 2.528 0 0 1 24 8.834a2.528 2.528 0 0 1-2.522 2.521h-2.522V8.834zM17.688 8.834a2.528 2.528 0 0 1-2.523 2.521 2.527 2.527 0 0 1-2.52-2.521V2.522A2.527 2.527 0 0 1 15.165 0a2.528 2.528 0 0 1 2.523 2.522v6.312zM15.165 18.956a2.528 2.528 0 0 1 2.523 2.522A2.528 2.528 0 0 1 15.165 24a2.527 2.527 0 0 1-2.52-2.522v-2.522h2.52zM15.165 17.688a2.527 2.527 0 0 1-2.52-2.523 2.526 2.526 0 0 1 2.52-2.52h6.313A2.527 2.527 0 0 1 24 15.165a2.528 2.528 0 0 1-2.522 2.523h-6.313z';

/** The mark a link (`classifyLink`'s `mark`) is drawn with, as a 24-unit fill path. */
export const LINK_MARKS = {
  github: GITHUB_MARK,
  gitlab: GITLAB_MARK,
  agentrq: AGENTRQ_MARK,
  jira: JIRA_MARK,
  linear: LINEAR_MARK,
  sentry: SENTRY_MARK,
  slack: SLACK_MARK,
};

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
// A Jira issue's own page, on Jira Cloud or a Jira of its own; on Jira Cloud
// a board or a project's issue list opened at one names it too.
const JIRA_KEY = '([A-Z][A-Z0-9_]*-\\d+)';
const JIRA_BROWSE = new RegExp(`^/(?:jira/)?browse/${JIRA_KEY}/?$`);
const JIRA_CLOUD_ISSUE = new RegExp(`/issues/${JIRA_KEY}/?$`);
const JIRA_SELECTED = new RegExp(`^${JIRA_KEY}$`);
const LINEAR_ISSUE = /^\/([^/]+)\/issue\/([A-Za-z][A-Za-z0-9]*-\d+)(?:\/([^/]+))?\/?$/;
// sentry.io names the organisation in the host; a Sentry of its own, in the path.
const SENTRY_ISSUE = /^(?:\/organizations\/([^/]+))?\/issues\/(\d+)(?:\/|$)/;
const SLACK_ARCHIVE = /^\/archives\/([A-Z0-9]+)(?:\/(p\d+))?\/?$/;
const SLACK_CLIENT = /^\/client\/[A-Z0-9]+\/([A-Z0-9]+)(?:\/thread\/[A-Z0-9]+-(p?[\d.]+))?\/?$/;
// A teammate's task in team mode is the same task (stripMode drops the team).
const TASK_PATHS = [/^\/workspaces\/([^/]+)\/tasks\/([^/]+)\/?$/, /^\/tasks\/[^/]+\/([^/]+)\/([^/]+)\/?$/];
const PANO_PATH = /^\/pano\/([^/]+)\/?$/;
// An id that names nothing to a reader, unlike a key such as `ENG-12`.
const OPAQUE_ID = /^[0-9A-Za-z]{10,}$/;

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

// A Jira, Linear or Sentry issue, or a Slack message or channel, drawn with
// its service's mark: an issue leads with its key (`ENG-12`) and its title
// after; a Slack link, which has no key a reader knows, shows its title alone.
function trackerLink(url, text) {
  const host = url.hostname;
  const issue = (mark, id, name) => ({ kind: 'issue', key: `${mark} ${url.host}/${id}`, href: url.href, mark, code: id, name, label: text || id });

  const jira = url.pathname.match(JIRA_BROWSE);
  if (jira) return issue('jira', jira[1], text);
  if (host.endsWith('.atlassian.net')) {
    const selected = url.searchParams.get('selectedIssue')?.match(JIRA_SELECTED);
    const opened = selected || url.pathname.match(JIRA_CLOUD_ISSUE);
    if (opened) return issue('jira', opened[1], text);
  }

  if (host === 'linear.app') {
    const linear = url.pathname.match(LINEAR_ISSUE);
    if (linear) return issue('linear', linear[2].toUpperCase(), text || (linear[3] ? words(linear[3]) : ''));
  }

  // Only the issue's number is in its URL, so the organisation is named beside it.
  const sentry = url.pathname.match(SENTRY_ISSUE);
  const org = sentry?.[1] || (host.endsWith('.sentry.io') ? host.slice(0, -'.sentry.io'.length) : '');
  if (sentry && org) return issue('sentry', sentry[2], text || org);

  if (host.endsWith('.slack.com')) {
    const slack = url.pathname.match(SLACK_ARCHIVE) || url.pathname.match(SLACK_CLIENT);
    if (slack) {
      const [, channel, message] = slack;
      const team = host === 'app.slack.com' ? 'Slack' : host.slice(0, -'.slack.com'.length);
      const label = text || `${team} ${message ? 'message' : 'channel'}`;
      return { kind: 'external', key: `slack ${url.host}/${channel}/${message || ''}`, href: url.href, mark: 'slack', code: '', name: '', label };
    }
  }
  return null;
}

// An add-on's name for one of its pages; one that throws leaves the link's own
// text, never the whole list undrawn.
function nameOfPage(name, match) {
  try {
    return name?.(match) || '';
  } catch {
    return '';
  }
}

/**
 * What one link points at, or null for one the panel does not list (a mail
 * address, a local file, a memory).
 *
 * @param {{ href: string, text?: string }} link
 * @param {string|string[]} origin this server's origin, or every origin of it
 *   (useServerOrigins); a relative link is resolved against the first
 * @param {Array<{ kind: string, pattern: RegExp, mark?: string, name?: (m: RegExpMatchArray) => string }>} linkPaths the add-ons' pages of this server, as src/addons.js's `linkPaths` gives them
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

  const tracked = trackerLink(url, text);
  if (tracked) return tracked;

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
    // A page under a page mode (`/teams/<id>/pano/<doc>`) is the same page as without it.
    const path = stripMode(url.pathname);
    for (const pattern of TASK_PATHS) {
      const task = path.match(pattern);
      if (task && task[2] !== 'new') {
        return { kind: 'task', key: `${task[1]}/${task[2]}`, to, taskId: task[2], label: text || task[2] };
      }
    }
    // An add-on's path keeps its team, so it is read before the prefix is dropped.
    for (const { kind, pattern, mark, name: pageName } of linkPaths) {
      const page = url.pathname.match(pattern);
      if (!page) continue;
      const id = page.at(-1);
      // The page's name as the add-on knows it now, before what the link was written as.
      const name = nameOfPage(pageName, page) || (text === id ? '' : text);
      const found = { kind, key: page.slice(1).join('/'), to, label: name || id };
      // Drawn with a mark, it leads with its key (`ENG-12`), its title after;
      // an opaque id (a project's) gives way to the title (`code` empty).
      if (mark) Object.assign(found, { mark, code: name && OPAQUE_ID.test(id) ? '' : id, name });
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
 * itself, or to one of `linked`, the tasks listed apart, is left out. The Pano
 * docs linked to the task come first among its Pano links, by their title,
 * whether or not the conversation mentions them.
 *
 * @param {{ body?: string, messages?: Array<{ text?: string }> }} task
 * @param {{ origin: string|string[], taskId?: string, panoDocs?: Array<{ id: string, title: string }>, linkPaths?: Array<{ kind: string, pattern: RegExp }>, linked?: string[] }} context
 * @returns {{ total: number, groups: Array<{ kind: string, label: string, links: object[] }> }}
 */
export function taskLinks(task, { origin, taskId, panoDocs = [], linkPaths = [], linked = [] }) {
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
    if (!found || (found.kind === 'task' && (found.taskId === taskId || linked.includes(found.taskId)))) continue;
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

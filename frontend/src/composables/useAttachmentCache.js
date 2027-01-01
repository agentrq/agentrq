// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Which requests the service worker may keep, and how much of it.
 *
 * ## Why attachments are not in IndexedDB
 *
 * The UI never renders an attachment from the base64 the API sends inline.
 * Every image, video, PDF and download points at the attachment URL, so a
 * response kept in Cache Storage is served to `<img src>` by the browser with
 * no component change at all. Cache Storage also holds a binary body, where a
 * base64 string in an IndexedDB record would cost a third again on top of the
 * bytes and be paid back on every read of the record holding it.
 *
 * ## Why the API route had to be narrowed
 *
 * The service worker used to keep *every* `/api/` response. Now that the local
 * database owns task data, that would be a second cache with a different
 * lifetime answering the same question — and the two would disagree in a way
 * that looks like a bug in the database rather than in the service worker.
 *
 * So task reads are excluded and everything else is left alone. The workspace
 * and user endpoints still benefit from being cached: they are what the shell
 * needs to render at all, and nothing else claims them.
 */

import { inTurn } from '../utils/sessionLock';

/** Attachment bytes above this are streamed every time rather than kept. */
export const MAX_ATTACHMENT_BYTES = 2 * 1024 * 1024;

/**
 * How much of this device to spend on attachment bytes.
 *
 * The desktop app writes into a partition folder it owns and is under no
 * browser quota pressure, so it can afford an order of magnitude more than a
 * web origin, which shares a quota with everything else on it.
 */
export const WEB_BUDGET_BYTES = 100 * 1024 * 1024;
export const DESKTOP_BUDGET_BYTES = 1024 * 1024 * 1024;

export function budgetFor(platform) {
  return platform === 'desktop' ? DESKTOP_BUDGET_BYTES : WEB_BUDGET_BYTES;
}

/** Where an attachment lives: `/api/v1/workspaces/:id/tasks/:id/attachments/:id`. */
const ATTACHMENT = /\/tasks\/[^/]+\/attachments\/[^/]+$/;

/**
 * A task read the local database now owns.
 *
 * The task list, the global list and a single task. Deliberately not every path
 * containing `/tasks/`: an attachment lives under one, and so do the action
 * endpoints, which are not reads at all.
 */
const TASK_READ = /\/(?:workspaces\/[^/]+\/)?tasks(?:\/[^/]+)?$/;

export function isAttachmentRequest(pathname) {
  return ATTACHMENT.test(String(pathname ?? ''));
}

export function isTaskRead(pathname) {
  const path = String(pathname ?? '');
  return path.includes('/api/') && !isAttachmentRequest(path) && TASK_READ.test(path);
}

/**
 * A live event stream: the account's, or one workspace's.
 *
 * Never through the worker. A stream never finishes, and while the active
 * worker holds a request open the browser will not activate a new one — so
 * "Update now" never reloads, and the page keeps the old version.
 */
const EVENT_STREAM = /\/api\/v1\/(?:events\/stream|workspaces\/[^/]+\/events)$/;

export function isEventStream(pathname) {
  return EVENT_STREAM.test(String(pathname ?? ''));
}

const TERMINAL_TEXT = /\/api\/v1\/workspaces\/[^/]+\/terminal-text$/;

/**
 * Whether the service worker should keep this API response.
 *
 * Everything under `/api/` except the task reads the database owns, the
 * attachments that have a cache of their own, the event streams, and what a
 * terminal showed, which can hold a secret and stays in the server's memory.
 */
export function isCacheableApiRead(pathname) {
  const path = String(pathname ?? '');
  return path.includes('/api/') && !isTaskRead(path) && !isAttachmentRequest(path) && !isEventStream(path) && !TERMINAL_TEXT.test(path);
}

/**
 * Whether a response is small enough to keep.
 *
 * Read from `content-length` rather than by buffering the body: deciding this
 * must not cost the memory it is trying to save, and a response with no length
 * header is kept, because refusing everything unmeasurable would mean caching
 * almost nothing.
 */
export function withinSizeCap(response, max = MAX_ATTACHMENT_BYTES) {
  const declared = Number(response?.headers?.get?.('content-length'));
  if (!Number.isFinite(declared)) return true;
  return declared <= max;
}

/**
 * Which entries to drop to get back under budget, least-recently-used first.
 *
 * `entries` arrives in recency order, oldest first, which is what Cache Storage
 * gives for free: keys come back in insertion order, and the service worker
 * re-inserts an entry when it is served. That turns insertion order into a
 * recency list without a second store to keep in step with the first.
 *
 * Nothing is dropped while the total fits, and the newest entry is never
 * dropped to make room for itself.
 *
 * @param {Array<{url: string, size: number}>} entries oldest first
 * @param {number} budget
 * @returns {string[]} urls to delete
 */
export function evictionPlan(entries, budget) {
  const list = Array.isArray(entries) ? entries : [];
  let total = list.reduce((sum, entry) => sum + (Number(entry?.size) || 0), 0);
  if (total <= budget) return [];

  const doomed = [];
  for (const entry of list) {
    if (total <= budget || doomed.length === list.length - 1) break;
    doomed.push(entry.url);
    total -= Number(entry?.size) || 0;
  }
  return doomed;
}

/**
 * The cached attachment URLs belonging to one task.
 *
 * Deleting a task has to reach its bytes as well as its rows, and both ids are
 * already in the path, so no bookkeeping is needed to find them.
 */
export function attachmentUrlsForTask(urls, workspaceId, taskId) {
  if (!workspaceId || !taskId) return [];
  const needle = `/workspaces/${workspaceId}/tasks/${taskId}/attachments/`;
  return (Array.isArray(urls) ? urls : []).filter((url) => String(url).includes(needle));
}

/**
 * The cached attachment URLs belonging to one workspace.
 *
 * Clearing a workspace has to reach the bytes as well as the rows, and the
 * workspace is in the path, so no extra bookkeeping is needed to find them.
 */
export function attachmentUrlsForWorkspace(urls, workspaceId) {
  if (!workspaceId) return [];
  const needle = `/workspaces/${workspaceId}/`;
  return (Array.isArray(urls) ? urls : []).filter(
    (url) => String(url).includes(needle) && isAttachmentRequest(String(url))
  );
}

/**
 * Re-insert a served entry so it becomes the newest one in the cache.
 *
 * A single `put` is the whole operation: Cache Storage removes the matching
 * record and appends the new one, which is what keeps insertion order a recency
 * list. The delete this used to do first bought nothing and could lose the
 * bytes, because a `put` that fails on quota left no entry behind.
 *
 * The cache is opened from `cacheName` rather than taken from the caller:
 * Workbox's `cachedResponseWillBeUsed` carries no cache, so reaching for one
 * threw on every cache hit, and `CacheFirst` does not guard its cache read — an
 * attachment that had loaded once then never loaded again. Failures are
 * swallowed for the same reason: a recency hint must not cost a served file.
 */
export async function touchCacheEntry({ cacheName, request, response, storage = globalThis.caches }) {
  try {
    const cache = await storage.open(cacheName);
    await cache.put(request, response);
    return true;
  } catch {
    return false;
  }
}

/**
 * An attachment opened by its link, as a page of its own: the server is asked
 * first. It alone knows whether anybody is still signed in, and no app page
 * may have run since a session ended to empty the cache. The cached copy is
 * only for when the server cannot answer: no network, or a 5xx. In a preview's
 * frame, which only a page of the app draws, also when the renewal has no answer.
 *
 * A navigation renews no session by itself, so an aged-out one is renewed here.
 * A refusal to renew it ends the session, and every cache goes.
 *
 * @param {Request} request
 * @param {object} deps
 * @param {string[]} deps.cacheNames  the caches that are a person's, the attachments' first
 * @param {(work: Promise<unknown>) => void} [deps.waitUntil]  keeps the worker
 *   alive while the answer is stored
 * @param {(cacheName: string) => Promise<unknown>} [deps.afterStore]  keeps the
 *   cache within its budget
 */
export async function serveOpenedAttachment(request, { cacheNames, fetchImpl = fetch, caches = globalThis.caches, locks = globalThis.navigator?.locks, waitUntil = () => {}, afterStore = async () => {} }) {
  const cached = async () => (await caches.open(cacheNames[0])).match(request.url);
  const notRenewed = async (answer) => (request.destination === 'iframe' && await cached()) || answer;
  const kept = async (answer) => {
    if (answer.status >= 500) return (await cached()) ?? answer;
    if (answer.status === 200 && withinSizeCap(answer)) {
      waitUntil(touchCacheEntry({ cacheName: cacheNames[0], request: request.url, response: answer.clone(), storage: caches })
        .then(() => afterStore(cacheNames[0])));
    }
    return answer;
  };
  let response;
  try {
    response = await fetchImpl(request);
    if (response.status !== 401) return await kept(response);
    const refreshUrl = `${request.url.split('/api/v1/')[0]}/api/v1/auth/refresh`;
    const refresh = await inTurn(locks, () => fetchImpl(refreshUrl, { method: 'POST', credentials: 'same-origin' }));
    if (refresh.ok) return await kept(await fetchImpl(request));
    if (refresh.status !== 401) return await notRenewed(response);
    await Promise.all(cacheNames.map((name) => caches.delete(name)));
    return response;
  } catch {
    if (response) return notRenewed(response);
    return (await cached()) ?? Response.error();
  }
}

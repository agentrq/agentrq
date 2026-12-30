// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { addPlugins, precacheAndRoute, cleanupOutdatedCaches } from 'workbox-precaching'
import { registerRoute } from 'workbox-routing'
import { CacheFirst, NetworkFirst } from 'workbox-strategies'
import { CacheableResponsePlugin } from 'workbox-cacheable-response'

import {
  attachmentUrlsForTask,
  attachmentUrlsForWorkspace,
  budgetFor,
  evictionPlan,
  isAttachmentRequest,
  isCacheableApiRead,
  serveOpenedAttachment,
  touchCacheEntry,
  withinSizeCap,
} from './composables/useAttachmentCache'
import { PERSON_CACHES, PUSH_DROP_CACHE, PUSH_LAPSED_CACHE } from './utils/personCaches'
import { SHOWN_ASSET_CACHE, isShownAsset } from './utils/shownAssets'
import { accountCacheKey } from './utils/pageAccountNames'
import { claimOpenPages, precacheProgressPlugin, precacheTotal } from './composables/usePwaUpdateProgress'
import { appPath, openNotificationUrl } from './composables/useNotificationClick'
import { refreshBadge } from './composables/useAppBadge'
import { pushContent, shouldShowPush } from './composables/usePushDisplay'

claimOpenPages(self)

self.addEventListener('message', event => {
  if (event.data && event.data.type === 'SKIP_WAITING') self.skipWaiting()
  // Clearing a workspace has to reach the attachment bytes too, and only the
  // worker can reach the cache they live in.
  if (event.data && event.data.type === 'FORGET_WORKSPACE') {
    event.waitUntil(forgetWorkspace(event.data.workspaceId))
  }
  // A deleted task's bytes outlive its rows unless something removes them, and
  // only the worker can reach the cache they are in.
  if (event.data && event.data.type === 'FORGET_TASK') {
    event.waitUntil(forgetTask(event.data.workspaceId, event.data.taskId))
  }
})

// Named once: the build injects the manifest at its only mention, and refuses a second.
const manifest = self.__WB_MANIFEST

// Tells open pages how far the download of a new version has got, for the
// update banner's progress bar. Only an update: a first install has no page
// running an older version to tell.
addPlugins([
  precacheProgressPlugin({
    total: precacheTotal(manifest),
    report: async (message) => {
      if (!self.registration.active) return
      const pages = await self.clients.matchAll({ type: 'window', includeUncontrolled: true })
      for (const page of pages) page.postMessage(message)
    },
  }),
])
precacheAndRoute(manifest)
cleanupOutdatedCaches()

// What the precache leaves out (`precacheGlobs` in chunks.vite.js), kept once
// shown so that it is there offline too.
registerRoute(
  ({ url }) => isShownAsset(url.href, self.registration.scope),
  new CacheFirst({ cacheName: SHOWN_ASSET_CACHE, plugins: [new CacheableResponsePlugin({ statuses: [200] })] })
)

const [ATTACHMENT_CACHE, API_CACHE] = PERSON_CACHES

// Opened by its link: before the route below, which would answer from the
// cache with nobody signed in. A preview's frame is a navigation too.
registerRoute(
  ({ url, request }) => request.mode === 'navigate' && isAttachmentRequest(url.pathname),
  ({ request, event }) => serveOpenedAttachment(request, { cacheNames: PERSON_CACHES, waitUntil: (p) => event.waitUntil(p), afterStore: enforceBudget })
)

/**
 * Attachment bytes.
 *
 * CacheFirst because an attachment is immutable: its id names that exact file,
 * so a cached copy can never be out of date. This is also what makes them work
 * offline with no component change — the page asks for the same URL it always
 * has, and the worker answers it.
 */
registerRoute(
  ({ url }) => isAttachmentRequest(url.pathname),
  new CacheFirst({
    cacheName: ATTACHMENT_CACHE,
    plugins: [
      new CacheableResponsePlugin({ statuses: [0, 200] }),
      {
        // Too large to be worth the space. Returning null tells Workbox to
        // serve the response without keeping it.
        cacheWillUpdate: async ({ response }) => (withinSizeCap(response) ? response : null),
        // Serving an entry makes it the newest, which is what turns Cache
        // Storage's insertion order into a recency list with nothing else to
        // keep in step. Workbox hands this callback a cacheName, never a cache.
        cachedResponseWillBeUsed: async ({ cacheName, request, cachedResponse }) => {
          if (cachedResponse) {
            await touchCacheEntry({ cacheName, request, response: cachedResponse.clone() })
          }
          return cachedResponse
        },
        cacheDidUpdate: async ({ cacheName }) => enforceBudget(cacheName),
      },
    ],
  })
)

/**
 * Everything else under /api/ that nothing else claims.
 *
 * Deliberately no longer the task reads: the local database owns those now, and
 * a second cache with a different lifetime answering the same question disagrees
 * with it in a way that looks like a database bug. Nor the event streams, which
 * would stop every update activating. What is left — the workspace
 * and user endpoints — is what the shell needs to render at all.
 */
registerRoute(
  ({ url }) => isCacheableApiRead(url.pathname),
  new NetworkFirst({
    cacheName: API_CACHE,
    networkTimeoutSeconds: 10,
    plugins: [
      new CacheableResponsePlugin({ statuses: [0, 200] }),
      { cacheKeyWillBeUsed: async ({ request }) => accountCacheKey(request) },
    ],
  })
)

/** Drop the least recently used attachments until the cache fits its budget. */
async function enforceBudget(cacheName) {
  const cache = await caches.open(cacheName)
  const requests = await cache.keys()
  const entries = await Promise.all(
    requests.map(async request => {
      const response = await cache.match(request)
      const declared = Number(response?.headers?.get('content-length'))
      return { url: request.url, size: Number.isFinite(declared) ? declared : 0 }
    })
  )

  // The platform is not knowable from inside the worker, and only the web build
  // registers one at all — so the web budget is the only one that applies here.
  for (const url of evictionPlan(entries, budgetFor('web'))) await cache.delete(url)
}

/** Forget one task's cached attachment bytes. */
async function forgetTask(workspaceId, taskId) {
  const cache = await caches.open(ATTACHMENT_CACHE)
  const urls = (await cache.keys()).map(request => request.url)
  for (const url of attachmentUrlsForTask(urls, workspaceId, taskId)) await cache.delete(url)
}

/** Forget one workspace's cached attachment bytes. */
async function forgetWorkspace(workspaceId) {
  const cache = await caches.open(ATTACHMENT_CACHE)
  const urls = (await cache.keys()).map(request => request.url)
  for (const url of attachmentUrlsForWorkspace(urls, workspaceId)) await cache.delete(url)
}

async function showPush(data) {
  const lapsed = (await Promise.all([PUSH_LAPSED_CACHE, PUSH_DROP_CACHE].map((name) => caches.has(name).catch(() => false)))).some(Boolean)
  const { title, body, url, tag } = pushContent(data, lapsed, appPath(self.registration.scope))
  if (!await shouldShowPush(self.clients, url, self.navigator.userAgent)) return
  await self.registration.showNotification(title, {
    body,
    icon: appPath(self.registration.scope, 'pwa-192x192.png'),
    badge: appPath(self.registration.scope, 'pwa-192x192.png'),
    data: { url },
    tag,
    renotify: true,
  })
}

self.addEventListener('push', event => {
  const data = event.data?.json() ?? {}
  event.waitUntil(Promise.all([
    showPush(data),
    refreshBadge(fetch, self.registration.scope, self.navigator),
  ]))
})

self.addEventListener('notificationclick', event => {
  event.notification.close()
  event.waitUntil(openNotificationUrl(self.clients, event.notification.data?.url || appPath(self.registration.scope)))
})

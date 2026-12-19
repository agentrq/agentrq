// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { ref, onUnmounted, unref, getCurrentInstance, watch } from 'vue';
import { API_BASE_URL, apiFetch } from './api';
import { apiBreaker } from './utils/circuitBreaker';

// Shared across all useEventBus instances — ensures only one auth check fires at a time
// regardless of how many SSE connections error simultaneously.
let sharedAuthCheckPromise = null;

/**
 * How long the page must have been hidden for its return to reopen the stream.
 * iOS suspends a backgrounded Home Screen app within seconds, and its stream
 * often dies without an error: the socket still looks open and carries
 * nothing, so nothing would ever reconnect or re-read what was missed.
 */
export const RESUME_RECONNECT_MS = 5000;

/**
 * How long a stream may stay silent once its server has been heard to ping,
 * every 30 seconds, before it is taken for dead and reopened. A laptop's sleep
 * or a dropped network can kill the connection with no error, and a page
 * waiting on it misses every agent coming or going until it is reloaded.
 */
export const STALL_MS = 75000;

// Through apiFetch, so an access token that aged out is renewed here like on
// any other call: a plain fetch would send a still-renewable session to login.
async function checkAuth() {
  if (sharedAuthCheckPromise) return sharedAuthCheckPromise;
  sharedAuthCheckPromise = apiFetch(`${API_BASE_URL}/auth/user`)
    .then(res => res.status)
    .catch(() => null)
    .finally(() => { sharedAuthCheckPromise = null; });
  return sharedAuthCheckPromise;
}

// Frames that go to onEvent's handlers only, never into events.
const STREAMED_ONLY = new Set(['agent.draft', 'toolCall.activity']);

/**
 * The page's open streams, one per URL, however many components subscribe.
 * A browser holds at most six connections to a host over HTTP/1.1, and every
 * stream keeps one for good: a task page used to open three (the account
 * stream and its workspace's twice), so two tabs on a plain-HTTP server left
 * no connection for any request, which then waited forever.
 */
const streams = new Map();

// The URLs whose server has been heard to ping. Kept past a stream's close, so
// the stream a page reopens is held to the ping from its start, as before.
const pingingUrls = new Set();

function streamUrl(wsId) {
  const cleanBase = (window.__AGENTRQ_BASE_PATH__ || '').replace(/\/$/, '');
  return wsId ? `${cleanBase}/api/v1/workspaces/${wsId}/events` : `${cleanBase}/api/v1/events/stream`;
}

/**
 * One EventSource and everything that keeps it alive, shared by every
 * subscriber to its URL. It closes when the last one leaves.
 */
function createStream(url) {
  const subscribers = new Set();
  let eventSource = null;
  let open = false;
  let reconnectDelay = 1000;
  let reconnectTimer = null;
  let hiddenAt = 0;
  let stallTimer = null;

  function setOpen(value) {
    open = value;
    for (const sub of subscribers) sub.isConnected.value = value;
  }

  // A fresh stream, whose open is the reconnect every `isConnected` watcher
  // already re-reads on. Reached only while subscribed: the last leave drops
  // every listener and timer that calls it.
  function reopen() {
    clearTimeout(stallTimer);
    stallTimer = null;
    if (eventSource) {
      eventSource.close();
      eventSource = null;
      setOpen(false);
    }
    reconnectDelay = 1000;
    start();
  }

  // Anything heard proves the stream alive for another STALL_MS.
  // Only a server that sends the ping can be held to it: an older one is
  // silent between events, and would be reopened every STALL_MS.
  function heard() {
    if (!pingingUrls.has(url)) return;
    clearTimeout(stallTimer);
    stallTimer = setTimeout(reopen, STALL_MS);
  }

  function onVisibilityChange() {
    if (document.visibilityState === 'hidden') {
      hiddenAt = Date.now();
      return;
    }
    const away = hiddenAt ? Date.now() - hiddenAt : 0;
    hiddenAt = 0;
    if (away >= RESUME_RECONNECT_MS) reopen();
  }

  function reconnectIn(ms) {
    if (!subscribers.size) return;
    reconnectTimer = setTimeout(() => {
      reconnectTimer = null;
      start();
    }, ms);
    reconnectDelay = Math.min(reconnectDelay * 2, 30000);
  }

  function start() {
    clearTimeout(reconnectTimer);
    reconnectTimer = null;
    if (eventSource) return;

    for (const sub of subscribers) sub.events.value = [];
    eventSource = new EventSource(url);
    // Held to the ping from the start: a stream that never opens is as dead.
    heard();

    eventSource.addEventListener('ping', () => {
      pingingUrls.add(url);
      heard();
    });

    eventSource.onopen = () => {
      setOpen(true);
      reconnectDelay = 1000;
    };

    eventSource.onerror = async (error) => {
      console.error('EventSource failed:', error);
      clearTimeout(stallTimer);
      stallTimer = null;
      setOpen(false);
      eventSource.close();
      eventSource = null;

      // While the API is backing off, so does the stream: no auth check, and
      // no reconnect before the cooldown is over.
      const busyFor = apiBreaker.retryIn();
      if (busyFor > 0) {
        reconnectIn(Math.max(reconnectDelay, busyFor));
        return;
      }

      const status = await checkAuth();
      if (status === 401) {
        console.warn('Not authenticated. Stopping EventSource reconnection and redirecting to login.');
        const cleanBase = (window.__AGENTRQ_BASE_PATH__ || '').replace(/\/$/, '');
        const loginPath = cleanBase ? `${cleanBase}/login` : '/login';
        const isPublicPage = [...subscribers].some((sub) => sub.isPublicPage());
        if (window.location.pathname !== loginPath && !isPublicPage) {
          window.location.href = loginPath;
        }
        return;
      }

      reconnectIn(reconnectDelay);
    };

    eventSource.onmessage = (e) => {
      heard();
      let payload;
      try {
        payload = JSON.parse(e.data);
      } catch (err) {
        console.error('Error parsing SSE data', err, e.data);
        return;
      }
      for (const sub of subscribers) sub.deliver(payload);
    };
  }

  // Joining again is how a subscriber asks for the stream now: a failed one
  // waiting out its backoff reconnects at once.
  function join(sub) {
    if (!subscribers.size) {
      document.addEventListener('visibilitychange', onVisibilityChange);
      window.addEventListener('online', reopen);
    }
    if (!subscribers.has(sub)) {
      subscribers.add(sub);
      sub.events.value = [];
      sub.isConnected.value = open;
    }
    start();
  }

  function leave(sub) {
    subscribers.delete(sub);
    sub.isConnected.value = false;
    if (subscribers.size) return;
    streams.delete(url);
    document.removeEventListener('visibilitychange', onVisibilityChange);
    window.removeEventListener('online', reopen);
    hiddenAt = 0;
    clearTimeout(stallTimer);
    stallTimer = null;
    clearTimeout(reconnectTimer);
    reconnectTimer = null;
    if (eventSource) {
      eventSource.close();
      eventSource = null;
      open = false;
    }
  }

  return { url, join, leave, reopen };
}

/**
 * Reopen every stream the page holds. A stream carries the session it was
 * opened with, so a sign-out, or a sign-in without a reload, calls this:
 * without it the next person's views would join the last one's stream.
 */
export function reopenStreams() {
  for (const stream of streams.values()) stream.reopen();
}

/**
 * Subscribe to the server's event stream.
 *
 * Every subscriber to one URL shares the page's single connection to it; each
 * keeps its own handlers, buffer and `isConnected`.
 *
 * Two ways to read it, and they are not interchangeable:
 *
 * - `onEvent(fn)` delivers every event exactly once, as it arrives. Anything
 *   that reacts to a *transition* — an agent connecting, a task being deleted —
 *   has to use this. A Vue watcher on the array below is scheduled, so two
 *   events landing in one flush collapse into a single callback and a handler
 *   reading `events[events.length - 1]` silently loses the earlier one.
 * - `events` is the running buffer, for views that re-render from the whole
 *   list rather than acting on each item.
 *
 * `buffer: false` skips the buffer for long-lived subscribers. The shell holds
 * its stream open for the life of the app — days, on the desktop build — and an
 * array nobody reads would grow without bound, making every deep watcher over
 * it a little slower for every event that had ever arrived.
 *
 * `isPublicPage` keeps a signed-out visitor on a page that offers its own
 * sign-in (an invitation link) instead of sending them to the login page.
 *
 * @param {string | import('vue').Ref<string>} [workspaceId]  scope to one workspace; omit for the user-wide stream
 * @param {{ buffer?: boolean, isPublicPage?: () => boolean }} [options]
 */
export function useEventBus(workspaceId, { buffer = true, isPublicPage = () => false } = {}) {
  const events = ref([]);
  const isConnected = ref(false);
  const handlers = new Set();
  // The stream joined, from connect() until disconnect().
  let stream = null;

  const sub = {
    events,
    isConnected,
    isPublicPage,
    deliver(payload) {
      // A draft frame, and a call's activity, come several times a second while
      // an agent works, and only their handlers read them: buffered, every
      // partial would grow the list views watch.
      if (buffer && !STREAMED_ONLY.has(payload?.type)) events.value.push(payload);
      // One bad handler must not stop the others from seeing the event.
      for (const fn of handlers) {
        try {
          fn(payload);
        } catch (err) {
          console.error('SSE handler failed', err, payload);
        }
      }
    },
  };

  /**
   * Call `fn` for each event from now on. Returns an unsubscribe function; the
   * handler is also dropped when the owning component unmounts.
   */
  function onEvent(fn) {
    handlers.add(fn);
    const off = () => handlers.delete(fn);
    if (getCurrentInstance()) onUnmounted(off);
    return off;
  }

  function connect() {
    if (!stream) {
      const url = streamUrl(unref(workspaceId));
      stream = streams.get(url);
      if (!stream) {
        stream = createStream(url);
        streams.set(url, stream);
      }
    }
    stream.join(sub);
  }

  function disconnect() {
    if (!stream) return;
    stream.leave(sub);
    stream = null;
  }

  // A page reused for another workspace moves to that workspace's stream,
  // rather than holding the old one's connection with nobody reading it.
  watch(() => streamUrl(unref(workspaceId)), (url) => {
    if (!stream || stream.url === url) return;
    disconnect();
    connect();
  });

  onUnmounted(() => {
    disconnect();
  });

  return { connect, disconnect, events, isConnected, onEvent };
}

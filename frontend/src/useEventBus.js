// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { accountShown, notePageAccount, pageAccountRead, refusal, withPageAccountParam } from './utils/pageAccount';
import { accountNoter, noteAccount } from './utils/closedAccount';
import { tellNoAccount } from './utils/noAccount';
import { ref, onUnmounted, unref, getCurrentInstance, watch } from 'vue';
import { API_BASE_URL, apiFetch } from './api';
import { apiBreaker, spread } from './utils/circuitBreaker';
import { personEpoch, sessionEnded } from './utils/personState';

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

/**
 * How long a stream shared with other tabs may stay silent once its leading
 * tab comes back, before it is reopened: the server pings every 30 seconds.
 * Reopening it at once, as a stream only this tab holds is, would make every
 * other tab re-read too.
 */
export const RESUME_PING_MS = 40000;

// Through apiFetch, so an access token that aged out is renewed here like on
// any other call: a plain fetch would send a still-renewable session to login.
// It also tells of a session on another account than the page's: this read is
// answered on whichever it is.
async function checkAuth() {
  if (sharedAuthCheckPromise) return sharedAuthCheckPromise;
  const note = accountNoter();
  const since = personEpoch();
  sharedAuthCheckPromise = apiFetch(`${API_BASE_URL}/auth/user`)
    .then(async (res) => {
      // A stream cut because the account closed: noted here, as an idle page
      // asks nothing else.
      const user = res.ok ? await res.json().catch(() => null) : null;
      const closed = user?.closed || null;
      // Forgotten meanwhile, it may be the last person's.
      if (user?.id && since === personEpoch()) {
        notePageAccount(user);
        if (user.noAccount) tellNoAccount();
      }
      // `account` is what to pass on to the other tabs; null, nothing.
      if (user?.noAccount) return { status: res.status, account: { none: true } };
      return { status: res.status, account: user && note(closed) ? { closed } : null };
    })
    .catch(() => ({ status: null, account: null }))
    .finally(() => { sharedAuthCheckPromise = null; });
  return sharedAuthCheckPromise;
}

// Frames that go to onEvent's handlers only, never into events.
const STREAMED_ONLY = new Set(['agent.draft', 'toolCall.activity']);

/**
 * This tab's streams, one per URL, however many components subscribe.
 * A browser holds at most six connections to a host over HTTP/1.1, and every
 * stream keeps one for good: a task page used to open three (the account
 * stream and its workspace's twice), so two tabs on a plain-HTTP server left
 * no connection for any request, which then waited forever.
 */
const streams = new Map();

// The URLs whose server has been heard to ping. Kept past a stream's close, so
// the stream a page reopens is held to the ping from its start, as before.
const pingingUrls = new Set();

function basePath() {
  return (window.__AGENTRQ_BASE_PATH__ || '').replace(/\/$/, '');
}

function streamUrl(wsId) {
  const cleanBase = basePath();
  return wsId ? `${cleanBase}/api/v1/workspaces/${wsId}/events` : `${cleanBase}/api/v1/events/stream`;
}

/**
 * One URL's subscribers in this tab, and what they have been told: whether
 * the stream is open, and its events. The connection itself is the leader's
 * (below), which may be another tab. It closes when the last one leaves.
 */
function createStream(url) {
  const subscribers = new Set();
  let open = false;
  // While another tab leads: how long its silence is borne before this tab
  // asks whether it is still there, as a stream's own silence is borne
  // before it is reopened.
  let leaderTimer = null;

  // A stream opening again is a new connection, which starts its events anew.
  function setOpen(value) {
    if (value && !open) for (const sub of subscribers) sub.events.value = [];
    open = value;
    for (const sub of subscribers) sub.isConnected.value = value;
  }

  function deliver(payload) {
    for (const sub of subscribers) sub.deliver(payload);
  }

  function unauthorized() {
    console.warn('Not authenticated. Stopping EventSource reconnection.');
    // The app goes to the login page from there, without a reload.
    if (![...subscribers].some((sub) => sub.isPublicPage())) sessionEnded();
  }

  function watchLeader(armed) {
    clearTimeout(leaderTimer);
    leaderTimer = armed ? setTimeout(() => askLeader(), STALL_MS) : null;
  }

  // Joining again is how a subscriber asks for the stream now: a failed one
  // waiting out its backoff reconnects at once.
  function join(sub) {
    if (!subscribers.has(sub)) {
      subscribers.add(sub);
      sub.events.value = [];
      sub.isConnected.value = open;
    }
    joined(url);
  }

  function leave(sub) {
    subscribers.delete(sub);
    sub.isConnected.value = false;
    if (subscribers.size) return;
    watchLeader(false);
    streams.delete(url);
    left();
  }

  return { url, join, leave, setOpen, deliver, unauthorized, watchLeader };
}

/**
 * The EventSource for one URL and everything that keeps it alive. Only the
 * leading tab holds connections, one for each URL any tab subscribes to, and
 * tells `sink` all that happens on it.
 */
function createConnection(url, sink) {
  let eventSource = null;
  let open = false;
  let reconnectDelay = 1000;
  let reconnectTimer = null;
  // A connection opened while its tab is hidden is away from its start.
  let hiddenAt = document.visibilityState === 'hidden' ? Date.now() : 0;
  let stallTimer = null;
  let heardAt = 0;
  let closed = false;

  function setOpen(value) {
    open = value;
    sink.open(value);
  }

  // A fresh stream, whose open is the reconnect every `isConnected` watcher
  // already re-reads on.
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
    if (!pingingUrls.has(url)) return false;
    heardAt = Date.now();
    clearTimeout(stallTimer);
    stallTimer = setTimeout(reopen, STALL_MS);
    return true;
  }

  function onVisibilityChange() {
    if (document.visibilityState === 'hidden') {
      hiddenAt = Date.now();
      return;
    }
    const away = hiddenAt ? Date.now() - hiddenAt : 0;
    hiddenAt = 0;
    if (away < RESUME_RECONNECT_MS) return;
    if (!sink.shared()) {
      reopen();
    } else if (pingingUrls.has(url)) {
      // Never later than its silence allows: one already too long reopens now.
      const left = STALL_MS - (Date.now() - heardAt);
      clearTimeout(stallTimer);
      stallTimer = setTimeout(reopen, Math.max(0, Math.min(left, RESUME_PING_MS)));
    }
  }

  function reconnectIn(ms) {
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

    eventSource = new EventSource(withPageAccountParam(url));
    // Held to the ping from the start: a stream that never opens is as dead.
    if (heard()) sink.alive();

    eventSource.addEventListener('ping', () => {
      pingingUrls.add(url);
      heard();
      sink.alive();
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
        reconnectIn(Math.max(spread(reconnectDelay), busyFor));
        return;
      }

      const { status, account } = await checkAuth();
      // Closed while it asked: another tab leads now, or nobody needs it.
      if (closed) return;
      if (account) sink.account(account);
      if (status === 401) {
        sink.unauthorized();
        return;
      }
      reconnectIn(spread(reconnectDelay));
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
      sink.event(payload);
    };
  }

  function close() {
    closed = true;
    document.removeEventListener('visibilitychange', onVisibilityChange);
    window.removeEventListener('online', reopen);
    clearTimeout(stallTimer);
    clearTimeout(reconnectTimer);
    if (eventSource) eventSource.close();
  }

  document.addEventListener('visibilitychange', onVisibilityChange);
  window.addEventListener('online', reopen);

  return { start, reopen, close, isOpen: () => open };
}

/*
 * Tabs share their streams. Every tab of the app would otherwise hold its own,
 * and three tabs on one task fill the six connections, so no other request of
 * theirs is ever sent. One tab leads: it holds one connection for each URL any
 * tab subscribes to, and passes all that happens on it to the others over a
 * BroadcastChannel. When it goes, another tab takes the lead and says hello;
 * every tab tells it the URLs it needs, and sees its streams close and open
 * again, so each re-reads what the handover may have missed. A browser
 * without BroadcastChannel leaves each tab leading its own.
 *
 * The leader is chosen by a Web Lock, which passes on by itself when its tab
 * closes or crashes. A page that is no secure context, as on a plain-HTTP
 * server at any address but localhost, has no Web Locks: there a tab that
 * hears no leader for CLAIM_MS claims the lead, and a leader closing says bye.
 *
 * Every claim's term is later than any the tab has heard, and the latest
 * claim leads: a leader that hears a later one steps down, and a follower
 * heeds only the latest leader it has heard.
 */

/**
 * How long a tab without Web Locks waits to hear a leader before it claims
 * the lead: at most this long, a page's first streams wait on a new tab.
 */
export const CLAIM_MS = 500;

/**
 * How long the leader has to answer a tab that asks for its streams, or that
 * has stopped hearing from it, before that tab takes the lead. A leader that
 * is there answers at once: one that does not is a tab the browser froze.
 */
export const ANSWER_MS = 3000;

/**
 * Without Web Locks, how long the leader keeps the URLs of a tab it has not
 * heard from: a tab tells it again on the pings it passes on, every 30
 * seconds, so one that has crashed, or that the browser discarded, which no
 * pagehide announces, is forgotten after three missed.
 */
export const TAB_EXPIRY_MS = 100000;

// How often, at most, a tab without Web Locks tells the leader again.
const REANNOUNCE_MS = 20000;

/**
 * How often a tab in front, that does not lead, makes sure the leader still
 * answers. The leader is usually a background tab, which the browser may
 * freeze at any moment, and the pings it passes on take STALL_MS to miss.
 */
export const CHECK_MS = 15000;

let sharing = null; // decided at the first connect
let channel = null;
let locks = null;
let hubName = '';
let hubAccount = '';
let hubs = 0; // how many this tab has joined, to drop a left one's late locks
let releaseLead = null;
let releaseTab = null;
let checkTimer = null;
let ready = null; // settles once this tab may ask for streams
let leading = false;
let term = null; // this tab's term while it leads
let lastTime = 0; // the latest time in any term heard
let leaderTerm = null; // the leader a follower heeds
let queued = null; // aborts this tab's waiting request for the lead
let claimTimer = null; // without Web Locks: the claim to make unless a leader is heard
let answerTimer = null; // the lead to take unless the leader answers
let lastHeardAt = 0; // when the leader was last heard
let announcedAt = 0; // when this tab last told the leader its URLs
let hiddenAt = 0;
const tabId = `${Date.now().toString(36)}${Math.random().toString(36).slice(2)}`;
const connections = new Map(); // the leader's, by URL
const wants = new Map(); // the leader's: each other tab's URLs
const watching = new Map(); // the leader's: an abort for each tab it waits on
const seen = new Map(); // the leader's, without Web Locks: when each tab last told it

function initHub() {
  sharing = typeof BroadcastChannel === 'function';
  if (!sharing) {
    leading = true;
    return;
  }
  locks = navigator.locks ?? null;
  const hub = hubs;
  // Each account's tabs share among themselves: a stream is answered for the
  // account its leader names, and is another's to nobody else.
  hubAccount = accountShown();
  hubName = `agentrq-events${basePath()}${hubAccount && `:${hubAccount}`}`;
  channel = new BroadcastChannel(hubName);
  channel.onmessage = (e) => receive(e.data);
  document.addEventListener('visibilitychange', onTabVisibilityChange);
  window.addEventListener('pagehide', onPageHide);
  window.addEventListener('pageshow', onPageShow);
  if (document.visibilityState === 'hidden') hiddenAt = Date.now();
  checkTimer = setTimeout(checkLeader, CHECK_MS);
  if (!locks) {
    ready = Promise.resolve();
    campaign(false);
    return;
  }
  // Held until the tab goes, closed or crashed: the leader waits on it to
  // forget the tab's URLs. Asked for first, so no leader can be waiting
  // on it before it is held, and take this tab for gone. A page that has
  // Web Locks but may not use them elects over the channel alone.
  ready = new Promise((granted) => {
    locks.request(`${hubName}:tab:${tabId}`, () => {
      granted();
      if (hub !== hubs) return undefined;
      return new Promise((release) => { releaseTab = release; });
    }).catch(() => {
      locks = null;
      granted();
    });
  });
  ready.then(() => { if (hub === hubs) campaign(false); });
}

// Gives up the lead and this tab's place among the others, and closes its
// streams: they would be answered for an account the page does not show.
function leaveHub() {
  if (sharing === null) return;
  if (sharing) {
    onPageHide();
    document.removeEventListener('visibilitychange', onTabVisibilityChange);
    window.removeEventListener('pagehide', onPageHide);
    window.removeEventListener('pageshow', onPageShow);
    clearTimeout(checkTimer);
    clearTimeout(claimTimer);
    claimTimer = null;
    clearTimeout(answerTimer);
    answerTimer = null;
    queued?.abort();
    queued = null;
    releaseLead?.();
    releaseTab?.();
    releaseLead = releaseTab = null;
    channel.close();
    channel = null;
  }
  hubs += 1;
  closeConnections();
  for (const stream of streams.values()) {
    stream.watchLeader(false);
    stream.setOpen(false);
  }
  sharing = null;
  leading = false;
  term = leaderTerm = null;
}

function rejoinHub() {
  for (const url of streams.keys()) joined(url);
}

// A refused page hears nothing more, nor leads the tabs that are not refused.
watch(refusal, (now) => (now ? leaveHub() : rejoinHub()));
// The hub is chosen before the user is read, from what storage last said.
watch(pageAccountRead, (read) => {
  if (read === null || !sharing || read === hubAccount) return;
  leaveHub();
  rejoinHub();
});

function post(message) {
  channel?.postMessage({ ...message, from: term });
}

// A term sorts by its time, then by its tab. Its time is later than any
// heard, so a clock set back cannot make a new leader's claim the older.
function newTerm() {
  lastTime = Math.max(Date.now(), lastTime + 1);
  return `${String(lastTime).padStart(16, '0')}.${tabId}`;
}

function later(a, b) {
  return b === null || a > b;
}

// Waits for the lead, or with `steal` takes it from a leader that has gone
// quiet. A request may not both steal and be aborted, so only a waiting one
// can be withdrawn, when this tab steals instead. Without Web Locks, a tab
// claims the lead unless a leader is heard within `wait`.
function campaign(steal, wait = CLAIM_MS) {
  if (!locks) {
    clearTimeout(claimTimer);
    claimTimer = null;
    if (steal) lead(newTerm());
    else claimTimer = setTimeout(() => lead(newTerm()), wait);
    return;
  }
  queued?.abort();
  queued = null;
  const options = {};
  if (steal) {
    options.steal = true;
  } else {
    queued = new AbortController();
    options.signal = queued.signal;
  }
  let myTerm = null;
  const hub = hubs;
  locks.request(hubName, options, () => {
    // Granted to a hub left meanwhile: given straight back.
    if (hub !== hubs) return undefined;
    queued = null;
    myTerm = newTerm();
    lead(myTerm);
    return new Promise((release) => { releaseLead = release; });
  }).catch(() => {
    // Withdrawn, or taken by a tab that stole it.
    if (myTerm && term === myTerm) stepDown();
  });
}

function lead(myTerm) {
  leading = true;
  term = myTerm;
  leaderTerm = null;
  clearTimeout(claimTimer);
  claimTimer = null;
  clearTimeout(answerTimer);
  answerTimer = null;
  post({ t: 'hello' });
  for (const stream of streams.values()) {
    stream.watchLeader(false);
    stream.setOpen(false);
  }
  sync();
}

function stepDown() {
  leading = false;
  term = null;
  closeConnections();
  awaitLeader();
  campaign(false);
}

function closeConnections() {
  for (const connection of connections.values()) connection.close();
  connections.clear();
  for (const stop of watching.values()) stop.abort();
  watching.clear();
  wants.clear();
  seen.clear();
}

// A follower's streams are closed until the leader says otherwise.
function awaitLeader() {
  for (const stream of streams.values()) stream.setOpen(false);
  askLeader();
}

// Tells the leader the streams this tab needs, which it answers at once with
// their state. Asked for one, or after a silence, a leader that does not
// answer within ANSWER_MS is taken for gone. Asking first keeps the tabs of
// a laptop waking from sleep, whose every timer has run out, from all taking
// the lead in turn while the leader reopens its streams.
function askLeader(poke) {
  announce(poke);
  // A tab with no streams needs no leader, and is answered nothing.
  if (answerTimer || !streams.size) return;
  answerTimer = setTimeout(() => {
    answerTimer = null;
    campaign(true);
  }, ANSWER_MS);
}

function heardLeader() {
  lastHeardAt = Date.now();
  clearTimeout(claimTimer);
  claimTimer = null;
  clearTimeout(answerTimer);
  answerTimer = null;
}

function announce(poke) {
  announcedAt = Date.now();
  ready.then(() => post({ t: 'want', tab: tabId, urls: [...streams.keys()], poke }));
}

// A leader closing says so, for another tab to take the lead at once; a
// follower closing gives up its URLs.
function onPageHide() {
  if (leading) post({ t: 'bye' });
  else post({ t: 'want', tab: tabId, urls: [] });
}

// Back from the back/forward cache, after its pagehide: a leader reopens its
// streams, which may have died meanwhile; a follower asks for its URLs again,
// which it gave up, and re-reads on the answer.
function onPageShow(e) {
  if (!e.persisted) return;
  if (leading) reopenConnections();
  else awaitLeader();
}

// Without Web Locks, nothing says a tab has crashed: the leader forgets the
// URLs of one that has not told it again for TAB_EXPIRY_MS.
function forgetSilentTabs() {
  const before = wants.size;
  for (const [tab, at] of seen) {
    if (Date.now() - at <= TAB_EXPIRY_MS) continue;
    seen.delete(tab);
    wants.delete(tab);
  }
  if (wants.size !== before) sync();
}

// The leader's connections: one for each URL this tab or another subscribes to.
function sync() {
  const urls = new Set(streams.keys());
  for (const set of wants.values()) for (const url of set) urls.add(url);
  for (const [url, connection] of connections) {
    if (urls.has(url)) continue;
    connection.close();
    connections.delete(url);
  }
  for (const url of urls) {
    if (connections.has(url)) continue;
    const connection = createConnection(url, sinkFor(url));
    connections.set(url, connection);
    connection.start();
  }
}

function sinkFor(url) {
  return {
    // `answered`: it opened just now, unlike the state a tab is told on asking.
    open(value) {
      if (value) apiBreaker.answered();
      streams.get(url)?.setOpen(value);
      post({ t: 'open', url, open: value, answered: value, pinging: pingingUrls.has(url) });
    },
    event(payload) {
      streams.get(url)?.deliver(payload);
      post({ t: 'event', url, payload });
    },
    alive() {
      post({ t: 'alive', url });
      // After the ping's own work: a sync may close this very connection.
      if (!locks) queueMicrotask(forgetSilentTabs);
    },
    shared() {
      return [...wants.values()].some((urls) => urls.has(url));
    },
    unauthorized() {
      streams.get(url)?.unauthorized();
      post({ t: 'unauthorized', url });
    },
    // Only this tab asks who is signed in after a stream is cut: the others
    // hear from it that the account closed, or opened, or is none of theirs.
    account(account) {
      post({ t: 'account', ...account });
    },
  };
}

function setWants(tab, urls) {
  wants.set(tab, new Set(urls));
  seen.set(tab, Date.now());
  if (locks && !watching.has(tab)) {
    const stop = new AbortController();
    watching.set(tab, stop);
    // Granted once that tab has gone. An abort comes too late once it is
    // granted: a tab that has stepped down since leaves it be.
    locks.request(`${hubName}:tab:${tab}`, { signal: stop.signal }, () => {
      if (watching.get(tab) !== stop) return;
      watching.delete(tab);
      wants.delete(tab);
      sync();
    }).catch(() => {});
  }
  sync();
}

function receive(message) {
  if (message.t === 'want') {
    if (!leading) return;
    setWants(message.tab, message.urls);
    // The URL this tab asked for now, unless it has left it since.
    if (message.poke) connections.get(message.poke)?.start();
    for (const url of message.urls) {
      post({ t: 'open', url, open: connections.get(url).isOpen(), pinging: pingingUrls.has(url) });
    }
    // Answered even with no URLs: a tab that left them all since it asked
    // still waits on an answer.
    post({ t: 'ack' });
    return;
  }
  if (message.t === 'reopen') {
    if (leading) reopenConnections();
    return;
  }
  // From here on, a leader speaks.
  lastTime = Math.max(lastTime, Number(message.from.slice(0, 16)));
  if (leading) {
    // Two tabs claimed at once, or this one was paused while another took
    // over: the later claim leads. One that claimed before this tab is told so.
    if (message.from < term) {
      if (message.t === 'hello') post({ t: 'hello' });
      return;
    }
    stepDown();
  }
  // A new leader's hello, or the first word of one this tab has not heard.
  const switched = later(message.from, leaderTerm);
  if (switched) {
    leaderTerm = message.from;
    awaitLeader();
  }
  if (message.from !== leaderTerm) return;
  heardLeader();
  if (message.t === 'bye') {
    // Closed until the next leader answers: with Web Locks, the next tab
    // holding the lock, which may be frozen. Without, nothing hands the lead
    // on: one tab claims it, at a moment of its own, so that the first to
    // claim is heard by the others.
    awaitLeader();
    if (!locks) campaign(false, Math.random() * CLAIM_MS);
    return;
  }
  if (message.t === 'account') {
    if (message.none) tellNoAccount();
    else noteAccount(message.closed);
    return;
  }
  if (message.pinging || message.t === 'alive') pingingUrls.add(message.url);
  if (!locks && message.t === 'alive' && Date.now() - announcedAt >= REANNOUNCE_MS) announce();
  if (message.answered) apiBreaker.answered();
  const stream = streams.get(message.url);
  if (!stream) return;
  if (message.t === 'unauthorized') {
    // The leader has stopped too, until a sign-in reopens it.
    stream.watchLeader(false);
    stream.unauthorized();
    return;
  }
  stream.watchLeader(pingingUrls.has(message.url));
  if (message.t === 'open') stream.setOpen(message.open);
  // An event from a leader this tab has just switched to, or stepped down
  // for, may be one it already has: it re-reads on the reopen instead.
  else if (message.t === 'event' && !switched) stream.deliver(message.payload);
}

// A tab back after a while that heard nothing from the leader meanwhile may
// have been suspended, and missed what it passed on, or the leader may be a
// background tab the browser suspended: its streams close, and open again on
// the leader's answer, so its views re-read; no answer, and it takes the lead.
function onTabVisibilityChange() {
  if (document.visibilityState === 'hidden') {
    hiddenAt = Date.now();
    return;
  }
  const since = hiddenAt;
  hiddenAt = 0;
  if (leading) return;
  if (since && Date.now() - since >= RESUME_RECONNECT_MS && lastHeardAt <= since) awaitLeader();
  // The leader may have been frozen meanwhile: it answers, or this tab leads.
  else if (streams.size) askLeader();
}

function checkLeader() {
  if (!leading && document.visibilityState === 'visible' && streams.size) askLeader();
  checkTimer = setTimeout(checkLeader, CHECK_MS);
}

function joined(url) {
  if (refusal.value) return;
  if (sharing === null) initHub();
  if (leading) {
    sync();
    const connection = connections.get(url);
    connection.start();
    streams.get(url).setOpen(connection.isOpen());
    return;
  }
  askLeader(url);
}

function left() {
  if (sharing === null) return;
  if (leading) sync();
  else announce();
}

function reopenConnections() {
  for (const connection of connections.values()) connection.reopen();
}

/**
 * Reopen every stream the page holds. A stream carries the session it was
 * opened with, so a sign-out, or a sign-in without a reload, calls this:
 * without it the next person's views would join the last one's stream.
 * Another tab leading reopens them for every tab.
 */
export function reopenStreams() {
  if (refusal.value) return;
  // A tab that has streamed nothing yet, such as one opened on the login page,
  // must reach the leading tab all the same.
  if (sharing === null) initHub();
  if (leading) reopenConnections();
  else post({ t: 'reopen' });
}

/**
 * Subscribe to the server's event stream.
 *
 * Every subscriber to one URL shares one connection to it, held by one tab for
 * all of the browser's tabs; each keeps its own handlers, buffer and
 * `isConnected`.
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
  // A component left while it still loaded connects too late to disconnect.
  let gone = false;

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
    if (gone) return;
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
    gone = true;
    disconnect();
  });

  return { connect, disconnect, events, isConnected, onEvent };
}

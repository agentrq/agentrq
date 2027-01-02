// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { getCurrentScope, onScopeDispose, reactive, ref, watch, effectScope } from 'vue';
import { randomHex } from '../utils/hooks';
import { lastShown, personEpoch, stillTheirs } from '../utils/personState';

/**
 * The messages of a task the server has not accepted yet, held in the browser.
 *
 * The ACP gateway gives a session one turn at a time and chains a second
 * delivery behind the first, so a message posted mid-turn does not reach the
 * agent — it waits in the gateway, unseen and unrecallable. The composer used
 * to answer that by refusing input altogether. This is the other answer: take
 * the message, keep it here, and send nothing until the turn ends.
 *
 * Which is what makes it editable. Nothing has left the browser, so changing
 * your mind is a local edit rather than a retraction — the thing the old
 * locked composer could not offer.
 *
 * The rules the tests exist to hold:
 *
 * - **A queued message belongs to the task it was written in.** The task view
 *   is reused across tasks, so the queue is keyed by task and a send is
 *   addressed to the task the queue was loaded for, never to whatever is on
 *   screen when it fires. `usePendingSend` learned this the hard way.
 * - **They leave one at a time, one per turn.** The head goes when a turn ends
 *   and starts a turn of its own; the rest wait for that one to end. Which is
 *   what keeps them editable — a message only stops being yours to change at
 *   the moment it is actually its turn to go.
 * - **A message leaves the queue once the server has it, never before.** Taken
 *   off first, a send that failed after its task was left, or whose tab was
 *   closed, lost the text. A message sent at once goes through here as well.
 * - **It is sent under one key, however often.** An answer can be lost after
 *   the server took the message, so a failed send may have arrived. The server
 *   takes a key once; for one too old to, the thread is read before a second
 *   try (`arrived`).
 * - **They arrive as written.** One sent at once goes behind any still unsent,
 *   or "no, don't" reaches the agent before what it takes back.
 * - **Each has a storage key of its own.** Tabs see each other's writes late, so
 *   a list they share is written back without what another has just added.
 * - **A Stop holds what is here.** The turn it ends would otherwise send the
 *   first at once; each waits for its own Send Now.
 * - **One counting down for the send delay is here too, held.** Its tab closed
 *   before the end, it waits for the person, who may have wanted it back.
 */

const KEY_PREFIX = 'agentrq:queued';

/** What the storage keys of one task's queue start with, or null when no task is open. */
export function queueStorageKey(workspaceId, taskId) {
  if (!workspaceId || !taskId) return null;
  return `${KEY_PREFIX}:${workspaceId}:${taskId}`;
}

/** The messages on their way from this tab, by key, with what gives each up. */
const sending = reactive(new Map());
// What this tab was sending is for the next one to look after, whichever page
// it was on.
globalThis.addEventListener?.('pagehide', () => sending.forEach((giveUp) => giveUp()));

// Until when another tab's send is taken to be on its way: a little longer than
// respondToTask waits for the answer, which is 30 seconds and one more for every
// 10 kB. Past it, that tab crashed: one closed says so. Not renewed on a timer:
// a hidden tab's are held back, and each write could undo another tab's.
const overdueAt = (item) => Date.now() + 35000 + new Blob([JSON.stringify(item)]).size / 10;

// A tab open since an earlier release knows no `held`, so a held message is
// also marked as refused, which it passes over.

// Not sent by itself: the server refused it, or a Stop holds it back.
const HELD = { held: true, refused: true };
const stuck = (m) => m.refused || m.held;

// No longer on its way, and queued like any other.
const LANDED = { direct: undefined, overdueAt: undefined };

// `held` of one a tab is counting down for. Anything done to it elsewhere
// changes that, and the tab then leaves it alone.
const COUNTING = 'counting';

// How long after its end a countdown is taken to have died with its tab.
const COUNTDOWN_GRACE_MS = 5000;

// What the server will refuse again however often it is sent: malformed, too
// large, not valid.
const REFUSED = [400, 413, 422];

// Queue → what of it storage would not take, by key: attachments are carried as
// base64, so one can be larger than the quota allows. Kept here they still
// outlive their page. They stay when only the session ended, as the ones in
// storage do, and go with those: see forgetStorage.
const unsaved = new Map();

/** How many messages are held in memory, and not in storage. */
export const countUnsaved = () => [...unsaved.values()].reduce((n, held) => n + held.size, 0);

export const forgetUnsaved = () => unsaved.clear();

// Every queue on screen, told of a change made anywhere, in another tab too.
const listeners = new Set();
const changed = (key) => listeners.forEach((listener) => listener(key));

const signature = (text, files) => JSON.stringify([text ?? '', (files ?? []).map((f) => f.filename)]);

// How many messages like this one the thread has.
const alike = (item, messages) => messages.filter(
  (m) => m.sender === 'human' && signature(m.text, m.attachments) === signature(item.text, item.atts),
).length;

// Where a message stands: by when it was written, until it is moved.
const place = (m) => m.order ?? m.id;

function parsed(json) {
  try {
    return JSON.parse(json);
  } catch {
    return null;
  }
}

/**
 * The queue for whichever task `target` names, kept across reloads.
 *
 * @param {object} deps
 * @param {() => {workspaceId?: string, taskId?: string}} deps.target
 * @param {Storage} [deps.storage]
 * @param {() => void} [deps.onOverdue]  another tab's send never ended
 */
export function useQueuedMessages({ target, storage = globalThis.localStorage, onOverdue }) {
  const queued = ref([]);
  let loadedTarget = {};
  let loadedKey = null;

  // Whose page this is. Signed out in another tab, or with somebody else in
  // there, it still has to be left, and queues what was waiting in it: that is
  // neither stored for whoever is next nor sent as them.
  const writer = lastShown.person;
  const signedOutElsewhere = () => !stillTheirs(writer, storage);

  // Every read is defended rather than trusted: a private window can refuse
  // storage outright, and anything on disk may predate the current shape.
  function read(key) {
    if (!key) return [];
    let stored = [];
    try {
      splitList(key);
      stored = Object.keys(storage).filter((k) => k.startsWith(`${key}:`))
        .map((k) => parsed(storage.getItem(k))).filter((m) => m?.key);
    } catch {
      // What is in memory is all there is.
    }
    const held = unsaved.get(key) ?? new Map();
    return [...stored.filter((m) => !held.has(m.key)), ...held.values()].sort((a, b) => place(a) - place(b));
  }

  /** Give each message of a list an earlier release kept a key of its own. */
  function splitList(key) {
    const list = parsed(storage.getItem(key));
    if (!Array.isArray(list)) return;
    // First, as storage may not have room for both.
    storage.removeItem(key);
    let before = Infinity;
    const items = list.map((m) => ({ ...m, key: m.key || randomHex() })).reverse().map((m) => {
      before = Math.min(m.id, before - 1);
      return { ...m, order: before };
    });
    // One there already is newer than the list's.
    write(key, [], items.filter((m) => storage.getItem(`${key}:${m.key}`) === null));
  }

  // Once the server has shown a key, only the key says a message has arrived:
  // one like it, from Slack say, is another. A server too old for keys is asked
  // for one more message like it than there was before it was first sent.
  let takesKeys = false;
  const note = (messages) => { takesKeys ||= messages.some((m) => m.clientKey); };
  function arrived(item, messages) {
    note(messages);
    if (takesKeys) return messages.some((m) => m.clientKey === item.key);
    return item.alike !== undefined && alike(item, messages) > item.alike;
  }

  function store(slot, item) {
    try {
      if (item) storage.setItem(slot, JSON.stringify(item));
      else storage.removeItem(slot);
      return true;
    } catch {
      return false;
    }
  }

  /** Write what changed of a queue, and leave the rest alone. */
  function write(key, before, after) {
    const held = new Map(unsaved.get(key));
    const left = new Set(after.map((m) => m.key));
    for (const m of before.filter((b) => !left.has(b.key))) {
      store(`${key}:${m.key}`);
      held.delete(m.key);
    }
    for (const m of after.filter((a) => held.has(a.key) || !before.includes(a))) {
      held.delete(m.key);
      if (store(`${key}:${m.key}`, m)) continue;
      // Never the copy from before, which would bring back what was changed.
      store(`${key}:${m.key}`);
      held.set(m.key, m);
    }
    if (held.size) unsaved.set(key, held);
    else unsaved.delete(key);
  }

  /** Change a queue as it is now: another tab, or the last person's sign-out, may have been at it. */
  function update(key, change) {
    if (!key || signedOutElsewhere()) return;
    const before = read(key);
    const after = change(before);
    if (after === before) return;
    write(key, before, after);
    changed(key);
  }

  const has = (key, item) => read(key).some((m) => m.key === item.key);
  const without = (key) => (items) => (items.some((m) => m.key === key) ? items.filter((m) => m.key !== key) : items);
  const patch = (key, fields) => (items) => (items.some((m) => m.key === key) ? items.map((m) => (m.key === key ? { ...m, ...fields } : m)) : items);

  // Looks again once what another tab is sending is overdue.
  const now = ref(0);
  let timer;
  function show(items) {
    queued.value = items;
    now.value = Date.now();
    clearTimeout(timer);
    const next = Math.min(...items.map((m) => m.overdueAt).filter((at) => at > now.value));
    if (next < Infinity) {
      timer = setTimeout(() => {
        show(queued.value);
        onOverdue?.();
      }, next - now.value);
    }
  }

  /** Whether a message is on its way, from this tab or, but for `here`, another. */
  const underWay = (m, { here } = {}) => sending.has(m.key) || (!here && now.value < m.overdueAt);
  // One counting down holds up no other.
  const beingSent = (m) => m.held !== COUNTING && underWay(m);

  function load() {
    loadedTarget = target();
    loadedKey = queueStorageKey(loadedTarget.workspaceId, loadedTarget.taskId);
    show(read(loadedKey));
  }

  load();
  watch(
    () => {
      const t = target();
      return queueStorageKey(t.workspaceId, t.taskId);
    },
    load
  );

  const refresh = (key) => { if (key === loadedKey) show(read(key)); };
  const onStorage = (event) => { if (event.key?.startsWith(loadedKey)) refresh(loadedKey); };
  listeners.add(refresh);
  globalThis.addEventListener('storage', onStorage);
  if (getCurrentScope()) {
    onScopeDispose(() => {
      clearTimeout(timer);
      listeners.delete(refresh);
      globalThis.removeEventListener('storage', onStorage);
    });
  }

  // Past the highest id there, so that no two of a queue share one, and never
  // that of one that has left: a page may still be editing it. The fraction tells
  // it from one another tab writes at that moment.
  const message = (items, { text, atts = [] }) => ({
    id: items.reduce((high, m) => Math.max(high, m.id + 1), Date.now()) + Math.random(), key: randomHex(), text, atts,
  });

  /** Hold a message rather than sending it. */
  function enqueue(written) {
    update(loadedKey, (items) => [...items, message(items, written)]);
  }

  /**
   * Rewrite one queued message.
   *
   * Emptying it removes it — an empty message is a deletion expressed the
   * obvious way, and sending one would be worse than honouring it. A message
   * whose text is gone but whose attachment is not is still a message.
   *
   * Rewritten it is another message, with a key of its own: under the old one,
   * a server that has the first would not take the change.
   */
  function edit(id, text) {
    update(loadedKey, (items) => items.flatMap((m) => {
      if (m.id !== id || m.text === text) return [m];
      if (!text.trim() && m.atts.length === 0) return [];
      return [{ id, order: m.order, key: randomHex(), text, atts: m.atts, ...(m.held && HELD) }];
    }));
  }

  /** Drop one queued message unsent. */
  function remove(id) {
    update(loadedKey, (items) => items.filter((m) => m.id !== id));
  }

  /**
   * Move one queued message to the head of the queue, so it is the next to go.
   *
   * What "send now" does with it: the turn is stopped, and the turn's end
   * sends the head as it always does. Sent any earlier, the gateway would chain
   * it behind the turn being stopped, and the end of that turn would send the
   * next queued message into this one.
   */
  function promote(id) {
    update(loadedKey, (items) => {
      const chosen = items.find((m) => m.id === id);
      return chosen ? [{ ...chosen, order: place(items[0]) - 1, refused: undefined, held: undefined }, ...items.filter((m) => m.id !== id)] : items;
    });
  }

  /**
   * Hold back every message not on its way, as Stop does.
   *
   * @returns {() => void} lets go of those it held, for a Stop that failed
   */
  function hold() {
    const key = loadedKey;
    const token = randomHex();
    const mine = new Map(); // key → what was refused before
    update(key, (items) => items.map((m) => {
      if (underWay(m)) return m;
      // Held by two Stops, it is let go by neither: the other may have worked.
      if (m.held) return { ...m, held: true };
      mine.set(m.key, m.refused);
      return { ...m, refused: true, held: token };
    }));
    return () => update(key, (items) => items.map((m) => (
      m.held === token ? { ...m, held: undefined, refused: mine.get(m.key) } : m
    )));
  }

  /**
   * The message at the head of the queue, addressed to its own task.
   *
   * One, not all of them: each starts a turn of its own, so the next goes when
   * that turn ends. Everything still queued therefore stays editable until its
   * own moment comes. None while one is on its way. One the server refused, or
   * a Stop holds, is passed over until it is promoted (a refused one, or
   * edited), or it would hold up the rest.
   *
   * @returns {{item: object, target: object} | null}
   */
  function next() {
    const items = queued.value;
    const item = items.find((m) => !stuck(m));
    if (!item || items.some(beingSent)) return null;
    return { item, target: loadedTarget };
  }

  const countingHere = (key, counted) => read(key).some((m) => m.key === counted && m.held === COUNTING);

  /**
   * Keep a message while its send delay runs. To other tabs it is on its way.
   *
   * @returns {string} its key, for `put` at the end or `takeBack` before it
   */
  function countDown(to, written, seconds) {
    const key = queueStorageKey(to.workspaceId, to.taskId);
    const item = {
      ...message(read(key), written), ...HELD, held: COUNTING, direct: true, overdueAt: Date.now() + seconds * 1000 + COUNTDOWN_GRACE_MS,
    };
    sending.set(item.key, () => {
      sending.delete(item.key);
      if (countingHere(key, item.key)) update(key, patch(item.key, { ...LANDED, ...HELD }));
    });
    update(key, (items) => [...items, item]);
    return item.key;
  }

  /** Take back one counting down. @returns {boolean} false when another tab has seen to it */
  function takeBack(to, counted) {
    const key = queueStorageKey(to.workspaceId, to.taskId);
    sending.delete(counted);
    if (signedOutElsewhere()) return true;
    if (!countingHere(key, counted)) return false;
    update(key, without(counted));
    return true;
  }

  /**
   * A message to send at once.
   *
   * @param {object} to
   * @param {object} written
   * @param {string} [counted]  its key, when its send delay has just ended
   * @returns {object | null | undefined} the one to send now: this one, or the
   *   first its task has still to send; null while one is on its way, or when
   *   another tab has seen to it; undefined when it could not be queued
   */
  function put(to, written, counted) {
    const key = queueStorageKey(to.workspaceId, to.taskId);
    const item = counted ? { key: counted } : { ...message(read(key), written), direct: true };
    if (counted) {
      sending.delete(counted);
      if (!signedOutElsewhere() && !countingHere(key, counted)) return null;
      // Under the key it has had since: should two tabs send it, the server takes one.
      update(key, patch(counted, { ...LANDED, direct: true, held: undefined, refused: undefined }));
    } else {
      update(key, (items) => [...items, item]);
    }
    const items = read(key);
    if (!has(key, item)) return undefined;
    if (items.some(beingSent)) return null;
    return items.find((m) => !stuck(m));
  }

  /** Move what `goes` from one queue to another, unless another tab has. */
  function relocate(from, to, goes) {
    const moving = read(from).filter(goes);
    if (!moving.length) return;
    update(from, (items) => items.filter((m) => !goes(m)));
    update(to, (items) => [...items, ...moving.filter((m) => !items.some((o) => o.key === m.key))]);
  }

  // Queue → that of where its task has moved, for a send that ends after.
  const movedOn = new Map();

  /** Take what is not on its way along to where its task has moved. */
  function carry(to) {
    const key = queueStorageKey(to.workspaceId, to.taskId);
    movedOn.set(loadedKey, key);
    relocate(loadedKey, key, (m) => !underWay(m));
  }

  /** Drop what the thread shows has arrived. */
  function settle(to, messages) {
    if (!messages) return;
    note(messages);
    update(queueStorageKey(to.workspaceId, to.taskId), (items) => {
      const left = items.filter((m) => !arrived(m, messages));
      return left.length === items.length ? items : left;
    });
  }

  /**
   * Send one message to its task. It leaves the queue once the server has it.
   *
   * @param {object} item
   * @param {object} to  the task it was written in
   * @param {object} deps
   * @param {(to: object, item: object) => Promise<{task: object}>} deps.post
   * @param {(to: object) => Promise<{task: object}>} deps.look  reads the task
   * @param {(task: object) => boolean} [deps.idle]  whether the agent is free,
   *   by the task as just read
   * @param {Array} [deps.messages]  its thread as it is known now
   * @returns {Promise<{task?: object, error?: Error, next?: boolean}>} the task
   *   as read or answered, the error when it stays queued, and whether the one
   *   after it may go now, if the agent is free; nothing once its writer has
   *   signed out
   */
  async function send(item, to, { post, look, idle, messages }) {
    const key = queueStorageKey(to.workspaceId, to.taskId);
    const epoch = personEpoch();
    const left = () => signedOutElsewhere() || epoch !== personEpoch();
    sending.set(item.key, () => update(key, patch(item.key, LANDED)));
    try {
      let thread = messages;
      if (item.tried) {
        const { task } = await look(to);
        if (left()) return {};
        thread = task.messages ?? [];
        if (arrived(item, thread)) {
          update(key, without(item.key));
          return { task, next: true };
        }
        // A turn began meanwhile: sent now, it would wait in the gateway,
        // where it cannot be changed. That turn's end sends it.
        if (!idle(task)) return { task };
      }
      // Never as whoever is signed in by now. Or another tab has sent it, deleted
      // it or held it, maybe before its event reached this one.
      const kept = read(key).find((m) => m.key === item.key);
      if (left() || !kept || stuck(kept)) return {};
      // Kept before it goes: the tab may be closed before the answer.
      update(key, patch(item.key, { tried: true, overdueAt: overdueAt(item), alike: thread && alike(item, thread) }));
      const { task } = await post(to, item);
      update(key, without(item.key));
      // One sent since, held behind this, is still to go.
      return left() ? {} : { task, next: !!read(key).find((m) => !stuck(m))?.direct };
    } catch (error) {
      // The thread has shown it since: only its answer was lost.
      if (!has(key, item)) return {};
      const refused = REFUSED.includes(error.status);
      update(key, patch(item.key, { ...LANDED, refused }));
      // Its task has moved meanwhile: kept where the page shows it.
      if (movedOn.has(key)) relocate(key, movedOn.get(key), (m) => m.key === item.key);
      return left() ? {} : { error, next: refused };
    } finally {
      sending.delete(item.key);
    }
  }

  return { queued, underWay, enqueue, edit, remove, promote, hold, next, countDown, takeBack, put, carry, settle, send };
}

/** Whether a failed Stop says nothing was stopped: with the answer lost, or a
 *  server error, the turn may well have been. */
export const stopRefused = (err) => err.status >= 400 && err.status < 500 && err.status !== 408;

/** Stops a task with what this browser has queued for it held, as the task
 *  page's own button does, for a Stop asked from outside the page. */
export async function stopHoldingQueued(to, stop) {
  const scope = effectScope();
  const release = scope.run(() => useQueuedMessages({ target: () => to }).hold());
  scope.stop();
  try {
    return await stop();
  } catch (err) {
    if (stopRefused(err)) release();
    throw err;
  }
}

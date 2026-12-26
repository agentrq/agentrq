// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { getCurrentScope, onScopeDispose, reactive, ref, watch } from 'vue';
import { generateSecret } from '../utils/hooks';
import { onForgetPerson, personEpoch } from '../utils/personState';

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
 */

const KEY_PREFIX = 'agentrq:queued';

/** Where one task's queue is kept, or null when no task is open. */
export function queueStorageKey(workspaceId, taskId) {
  if (!workspaceId || !taskId) return null;
  return `${KEY_PREFIX}:${workspaceId}:${taskId}`;
}

/** The keys of the messages on their way from this tab. */
const sending = reactive(new Set());

// Queues storage would not take: attachments are carried as base64, so one can
// be larger than the quota allows. Kept here they still outlive their page.
const unsaved = new Map();
onForgetPerson(() => unsaved.clear());

/** How many messages are held only in memory. */
export const countUnsaved = () => [...unsaved.values()].reduce((n, items) => n + items.length, 0);

// Every queue on screen, told of a change made anywhere, in another tab too.
const listeners = new Set();
const changed = (key) => listeners.forEach((listener) => listener(key));

const signature = (text, files) => JSON.stringify([text ?? '', (files ?? []).map((f) => f.filename)]);

// How many messages like this one the thread has that came with no key.
const alike = (item, messages) => messages.filter(
  (m) => m.sender === 'human' && !m.clientKey && signature(m.text, m.attachments) === signature(item.text, item.atts),
).length;

/**
 * Whether a message is in its task's thread. A server that takes keys shows
 * them. One too old to is asked for one more message like it than there was
 * before it was first sent.
 */
function arrived(item, messages) {
  if (messages.some((m) => m.clientKey === item.key)) return true;
  return item.alike !== undefined && alike(item, messages) > item.alike;
}

/**
 * The queue for whichever task `target` names, kept across reloads.
 *
 * @param {object} deps
 * @param {() => {workspaceId?: string, taskId?: string}} deps.target
 * @param {Storage} [deps.storage]
 */
export function useQueuedMessages({ target, storage = globalThis.localStorage }) {
  const queued = ref([]);
  let loadedTarget = {};
  let loadedKey = null;

  function read(key) {
    if (!key) return [];
    if (unsaved.has(key)) return unsaved.get(key);
    // Every read is defended rather than trusted: a private window can refuse
    // storage outright, and anything on disk may predate the current shape.
    try {
      const parsed = JSON.parse(storage.getItem(key));
      if (!Array.isArray(parsed)) return [];
      if (parsed.every((m) => m.key)) return parsed;
      // Queued by a page from before messages had keys. Written back, so that
      // it keeps the one it gets.
      const keyed = parsed.map((m) => ({ ...m, key: m.key || generateSecret() }));
      write(key, keyed);
      return keyed;
    } catch {
      return [];
    }
  }

  function write(key, items) {
    try {
      if (items.length === 0) storage.removeItem(key);
      else storage.setItem(key, JSON.stringify(items));
      unsaved.delete(key);
    } catch {
      if (items.length === 0) unsaved.delete(key);
      else unsaved.set(key, items);
    }
  }

  /** Change a queue as it is now: another tab, or the last person's sign-out, may have been at it. */
  function update(key, change) {
    if (!key) return;
    const before = read(key);
    const after = change(before);
    if (after === before) return;
    write(key, after);
    changed(key);
  }

  const without = (key) => (items) => (items.some((m) => m.key === key) ? items.filter((m) => m.key !== key) : items);
  const patch = (key, fields) => (items) => (items.some((m) => m.key === key) ? items.map((m) => (m.key === key ? { ...m, ...fields } : m)) : items);

  function load() {
    loadedTarget = target();
    loadedKey = queueStorageKey(loadedTarget.workspaceId, loadedTarget.taskId);
    queued.value = read(loadedKey);
  }

  load();
  watch(
    () => {
      const t = target();
      return queueStorageKey(t.workspaceId, t.taskId);
    },
    load
  );

  const refresh = (key) => { if (key === loadedKey) queued.value = read(key); };
  const onStorage = (event) => { if (event.key) refresh(event.key); };
  listeners.add(refresh);
  globalThis.addEventListener?.('storage', onStorage);
  if (getCurrentScope()) {
    onScopeDispose(() => {
      listeners.delete(refresh);
      globalThis.removeEventListener?.('storage', onStorage);
    });
  }

  // Past the highest id there, so that no two of a queue share one.
  const message = (items, { text, atts = [] }) => ({
    id: items.reduce((high, m) => Math.max(high, m.id), 0) + 1, key: generateSecret(), text, atts,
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
      return [{ id, key: generateSecret(), text, atts: m.atts }];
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
      return chosen ? [chosen, ...items.filter((m) => m.id !== id)] : items;
    });
  }

  /**
   * The message at the head of the queue, addressed to its own task.
   *
   * One, not all of them: each starts a turn of its own, so the next goes when
   * that turn ends. Everything still queued therefore stays editable until its
   * own moment comes. None while one is on its way.
   *
   * @returns {{item: object, target: object} | null}
   */
  function next() {
    const items = queued.value;
    if (!items.length || items.some((m) => sending.has(m.key))) return null;
    return { item: items[0], target: loadedTarget };
  }

  /** A message to send at once, ahead of what its task has queued. */
  function put(to, written) {
    const key = queueStorageKey(to.workspaceId, to.taskId);
    const item = { ...message(read(key), written), direct: true };
    update(key, (items) => [item, ...items]);
    return item;
  }

  /** Drop what the thread shows has arrived. */
  function settle(to, messages) {
    if (!messages) return;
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
   * @param {Array} [deps.messages]  its thread as it is known now
   * @returns {Promise<{task?: object, error?: Error, already?: boolean}>} the
   *   task as answered, the error when it stays queued, and whether it turned
   *   out to have arrived earlier; nothing once its writer has signed out
   */
  async function send(item, to, { post, look, messages }) {
    const key = queueStorageKey(to.workspaceId, to.taskId);
    const writer = personEpoch();
    const left = () => writer !== personEpoch();
    sending.add(item.key);
    try {
      let thread = messages;
      if (item.tried) {
        const { task } = await look(to);
        if (left()) return {};
        thread = task.messages ?? [];
        if (arrived(item, thread)) {
          update(key, without(item.key));
          return { task, already: true };
        }
      }
      // Another tab has sent it, or it was deleted there.
      if (!read(key).some((m) => m.key === item.key)) return {};
      // Kept before it goes: the tab may be closed before the answer.
      update(key, patch(item.key, { tried: true, alike: thread && alike(item, thread) }));
      const { task } = await post(to, item);
      update(key, without(item.key));
      return left() ? {} : { task };
    } catch (error) {
      update(key, patch(item.key, { direct: undefined }));
      return left() ? {} : { error };
    } finally {
      sending.delete(item.key);
    }
  }

  return { queued, sending, enqueue, edit, remove, promote, next, put, settle, send };
}

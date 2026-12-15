// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Silencing the live stream's toasts for a while, on this device only.
 *
 * Kept in localStorage and never sent to the server: the point is "not on this
 * screen for the next hour", which says nothing about the phone in a pocket or
 * the email and push the workspace sends. One entry for the whole account and
 * one per workspace, each an end time and the kinds of news it holds back; a
 * toast is held back while either entry holds back its kind.
 *
 * Only the stream's toasts are held: what the person just did ("Saved", an
 * error) is the answer to a click, not news.
 */

import { ref } from 'vue';

export const TOAST_SILENCE_KEY = 'agentrq.toastSilence';

// The account-wide entry's key, beside the workspace ids.
const ACCOUNT = '*';

export const SILENCE_DURATIONS = [
  { value: 15, label: '15m' },
  { value: 30, label: '30m' },
  { value: 60, label: '1h' },
  { value: 120, label: '2h' },
  { value: 240, label: '4h' },
  { value: 480, label: '8h' },
];

// What can be silenced, named as the workspace's Event Triggers name them,
// with one more for the agent coming and going, which no trigger covers.
export const SILENCE_TYPES = [
  { key: 'taskCreated', label: 'Task Created' },
  { key: 'taskStatusUpdated', label: 'Status Update' },
  { key: 'taskReceivedMessage', label: 'New Message' },
  { key: 'agentNeedsInput', label: 'Agent Needs You' },
  { key: 'agentConnection', label: 'Agent Connection' },
];
export const ALL_SILENCE_TYPES = SILENCE_TYPES.map((t) => t.key);

// A stream toast's `kind` (useStreamToasts, createPresenceToasts) to the type
// that silences it.
const TYPE_OF_KIND = {
  created: 'taskCreated',
  scheduled: 'taskCreated',
  status: 'taskStatusUpdated',
  reply: 'taskReceivedMessage',
  notice: 'taskReceivedMessage',
  permission: 'agentNeedsInput',
  connected: 'agentConnection',
  disconnected: 'agentConnection',
  failed: 'agentConnection',
};

/** Every stored entry still running, `{ until, types }`; {} when nothing is stored or it cannot be read. */
export function readSilences(now = Date.now(), storage = globalThis.localStorage) {
  let stored;
  try {
    stored = JSON.parse(storage.getItem(TOAST_SILENCE_KEY) || '{}');
  } catch {
    return {};
  }
  if (!stored || typeof stored !== 'object') return {};
  return Object.fromEntries(Object.entries(stored).filter(([, entry]) =>
    Number(entry?.until) > now && Array.isArray(entry.types)));
}

function writeSilences(silences, storage) {
  try {
    storage.setItem(TOAST_SILENCE_KEY, JSON.stringify(silences));
  } catch {
    // Not remembered: private mode or a full storage.
  }
}

/**
 * A scope's running silence, `{ until, types }`, or null. `workspaceId` empty
 * means the account-wide entry.
 */
export function silenceOf(workspaceId = '', now = Date.now(), storage = globalThis.localStorage) {
  return readSilences(now, storage)[workspaceId || ACCOUNT] ?? null;
}

/** Whether a stream toast (`{ kind, workspaceId }`) is held back now. */
export function isToastSilenced(toast, now = Date.now(), storage = globalThis.localStorage) {
  const type = TYPE_OF_KIND[toast?.kind];
  if (!type) return false;
  const silences = readSilences(now, storage);
  const holds = (entry) => Boolean(entry?.types.includes(type));
  return holds(silences[ACCOUNT]) || Boolean(toast.workspaceId && holds(silences[toast.workspaceId]));
}

/** Silences a scope's `types` for `minutes` from now; returns the end time. */
export function silenceToasts(workspaceId, minutes, types = ALL_SILENCE_TYPES, now = Date.now(), storage = globalThis.localStorage) {
  const until = now + minutes * 60_000;
  writeSilences({ ...readSilences(now, storage), [workspaceId || ACCOUNT]: { until, types: [...types] } }, storage);
  return until;
}

/** Ends a scope's silence early. */
export function unsilenceToasts(workspaceId, now = Date.now(), storage = globalThis.localStorage) {
  const silences = readSilences(now, storage);
  delete silences[workspaceId || ACCOUNT];
  writeSilences(silences, storage);
}

/**
 * A settings control's view of one scope: `silence` (`{ until, types }`, or
 * null when not silenced), which turns back to null by itself when the time
 * is up.
 *
 * @param {() => string} workspaceId  the scope; empty for the account
 */
export function useToastSilence(workspaceId = () => '') {
  const current = ref(null);
  let timer = null;

  const refresh = () => {
    clearTimeout(timer);
    current.value = silenceOf(workspaceId());
    // setTimeout's delay is a 32-bit int; the longest choice is well under it.
    if (current.value) timer = setTimeout(refresh, current.value.until - Date.now());
  };

  const silence = (minutes, types) => {
    silenceToasts(workspaceId(), minutes, types);
    refresh();
  };
  const resume = () => {
    unsilenceToasts(workspaceId());
    refresh();
  };
  const stop = () => clearTimeout(timer);

  refresh();
  return { current, silence, resume, refresh, stop };
}

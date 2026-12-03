// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The tool calls of a turn, as the chat shows them: one group per turn under
 * the message that started it, a live row while it runs, then a folded
 * sentence of what it did.
 *
 * What a native agent's call shows as it runs (its kind, its files, its
 * output, a diff) comes on the `toolCall.activity` stream and is never stored:
 * a page opened later has only the stored row, named and iconed from its tool's
 * name as the trajectory does.
 */
import { ref, watch } from 'vue';
import { toolCallKind, describeToolCall } from './useTrajectory';
import { formatElapsed } from './useAgentTurn';

/** The chat's tool activity setting, kept in this browser. */
export const VISIBILITY_KEY = 'agentrq.toolActivity.visibility';
export const VISIBILITY = ['all', 'hideSuccessful', 'hideAll'];
export const VISIBILITY_OPTIONS = [
  { value: 'all', label: 'All', test: 'tool-visibility-all' },
  { value: 'hideSuccessful', label: 'Hide successful', test: 'tool-visibility-hide-successful' },
  { value: 'hideAll', label: 'Hide all', test: 'tool-visibility-hide-all' },
];

/**
 * The visibility setting as a ref, read from and written back to storage.
 *
 * @param {Storage|null} [storage]
 */
export function useActivityVisibility(storage = globalThis.localStorage ?? null) {
  let held = null;
  try {
    held = storage?.getItem(VISIBILITY_KEY);
  } catch {
    // Storage refused (a private window): the default, for this page.
  }
  const visibility = ref(VISIBILITY.includes(held) ? held : 'all');
  watch(visibility, (v) => {
    try {
      storage?.setItem(VISIBILITY_KEY, v);
    } catch {
      // Kept for this page only.
    }
  });
  return visibility;
}

// ACP's kinds, as the icons the chat has.
const KIND_ICONS = { execute: 'run', read: 'read', fetch: 'read', edit: 'edit', delete: 'edit', move: 'edit', search: 'search' };

const COMMAND_KEYS = ['command', 'cmd', 'CommandLine', 'commandLine'];

/**
 * Which icon a call gets: the kind its agent said, else a guess. An ACP
 * agent's name is a title ("Running view_file", "npm test"), so the tool it
 * names and an input that runs a command come before the name's first word.
 */
export function activityKind(call, live) {
  if (live?.kind) return KIND_ICONS[live.kind] ?? 'tool';
  const name = String(call?.toolName ?? '');
  if (/\b(?:edit|write|replace|create|delete|move)_?files?\b/i.test(name)) return 'edit';
  if (/\b(?:view|read|open)_?files?\b/i.test(name)) return 'read';
  const input = inputOf(call);
  if (COMMAND_KEYS.some((k) => typeof input?.[k] === 'string' || Array.isArray(input?.[k]))) return 'run';
  return toolCallKind(call);
}

/** The call's input, parsed, or null when it is not JSON (it may be cut). */
function inputOf(call) {
  try {
    const parsed = JSON.parse(call?.inputPreview ?? '');
    return parsed && typeof parsed === 'object' ? parsed : null;
  } catch {
    return null;
  }
}

// Wrappers a command is run inside, each giving back the command it wraps.
const WRAPPERS = [
  /^(?:\S*\/)?(?:ba|z|da|k)?sh\s+(?:-\w+\s+)*-\w*c\w*\s+(['"])([\s\S]*)\1$/,
  /^(?:\S*\/)?(?:ba|z|da|k)?sh\s+(?:-\w+\s+)*-\w*c\w*\s+()([\s\S]+)$/,
  /^(?:sudo|env|nohup|time|exec|command|nice)(?:\s+-\S+)*()\s+([\s\S]+)$/,
  /^timeout\s+\S+()\s+([\s\S]+)$/,
  /^(?:\w+=\S*\s+)+()([\s\S]+)$/,
  /^cd\s+\S+\s*&&()\s*([\s\S]+)$/,
];

/**
 * A command without what it runs inside: `sh -c 'sudo npm test'` is
 * `npm test`.
 *
 * @param {string} command
 */
export function unwrapCommand(command) {
  let cmd = String(command ?? '').trim();
  for (let found = true; found;) {
    found = false;
    for (const wrapper of WRAPPERS) {
      const m = wrapper.exec(cmd);
      if (m) {
        cmd = m[2].trim();
        found = true;
        break;
      }
    }
  }
  return cmd;
}

/** The command a call ran, unwrapped, or '' when its input names none. */
export function commandOf(call) {
  const input = inputOf(call);
  const command = COMMAND_KEYS.map((k) => input?.[k]).find((c) => c != null);
  if (Array.isArray(command)) return unwrapCommand(command.join(' '));
  return typeof command === 'string' ? unwrapCommand(command) : '';
}

const PATH_KEYS = ['file_path', 'filePath', 'path', 'notebook_path', 'TargetFile', 'AbsolutePath'];

/** The files a call touched: the ones its agent named, else its input's. */
export function filesOf(call, live) {
  const named = (live?.locations ?? []).map((l) => l.path).filter(Boolean);
  if (named.length) return [...new Set(named)];
  const input = inputOf(call);
  const path = PATH_KEYS.map((k) => input?.[k]).find((p) => typeof p === 'string' && p);
  return path ? [path] : [];
}

/** A file as a row names it: an absolute path by its last two parts. */
export function shortPath(path) {
  const parts = path.split('/').filter(Boolean);
  return path.startsWith('/') && parts.length > 2 ? parts.slice(-2).join('/') : path;
}

/** A running call in words: "Running npm test", "Reading src/app.js". */
export function liveLabel(call, live) {
  const kind = activityKind(call, live);
  const file = filesOf(call, live)[0];
  if (kind === 'run') return `Running ${commandOf(call) || call.toolName}`;
  if (kind === 'read' && file) return `Reading ${shortPath(file)}`;
  if (kind === 'edit' && file) return `Editing ${shortPath(file)}`;
  return describeToolCall(call);
}

/** A call's row, in words: the command it ran or the file it read or changed, else as the trajectory says it. */
export function rowLabel(call, live) {
  const kind = activityKind(call, live);
  const file = filesOf(call, live)[0];
  if (kind === 'run' && commandOf(call)) return commandOf(call);
  if (kind === 'read' && file) return `Read ${shortPath(file)}`;
  if (kind === 'edit' && file) return `Edit ${shortPath(file)}`;
  return describeToolCall(call);
}

// A call that ended badly, or waits on a person: its group never folds.
const UNSETTLED = new Set(['failed', 'denied', 'cancelled', 'pending']);
// A call that went as asked: what "Hide successful" hides.
const SUCCESSFUL = new Set(['completed', 'allowed', 'allow', 'allow_always', 'auto_allowed']);

export const isUnsettled = (call) => UNSETTLED.has(call?.status);

/**
 * Whether a call runs now. A call asked about keeps its verdict as its
 * status, so the stream says whether it runs; a call that ended, or waits on a
 * person, says so itself.
 */
export function isRunning(call, live) {
  if (call?.status === 'completed' || isUnsettled(call)) return false;
  return (live?.status ?? call?.status) === 'running';
}

/** The calls a group lists under a visibility setting. */
export function visibleCalls(calls, visibility) {
  if (visibility === 'hideAll') return [];
  if (visibility === 'hideSuccessful') return calls.filter((c) => !SUCCESSFUL.has(c.status));
  return calls;
}

const ms = (t) => new Date(t).getTime();
const isPerson = (m) => m?.sender === 'human' && !m._pending && !m._queued;

/**
 * The tool calls of each turn, keyed by the person's message that started it
 * (`start` for the calls before any), each with when it began and ended: the
 * later of its last call and the agent's last word in it.
 *
 * @param {Array<object>} messages the thread, oldest first
 * @param {Array<object>} toolCalls oldest first
 * @returns {Map<string, {key: string, calls: object[], startedAt: number, endedAt: number, last: boolean}>}
 */
export function groupTurns(messages, toolCalls) {
  const people = (messages ?? []).filter(isPerson);
  const groups = new Map();
  for (const call of toolCalls ?? []) {
    const at = ms(call.createdAt);
    const anchor = people.findLast((m) => ms(m.createdAt) <= at);
    const key = anchor ? String(anchor.id) : 'start';
    if (!groups.has(key)) {
      groups.set(key, { key, calls: [], startedAt: anchor ? ms(anchor.createdAt) : at, endedAt: at, last: false });
    }
    const group = groups.get(key);
    group.calls.push(call);
    group.endedAt = Math.max(group.endedAt, at);
  }
  const keys = [...groups.keys()];
  for (const group of groups.values()) {
    const next = people.find((m) => ms(m.createdAt) > group.startedAt);
    const until = next ? ms(next.createdAt) : Infinity;
    for (const m of messages ?? []) {
      const at = ms(m.createdAt);
      if (m.sender !== 'human' && at > group.endedAt && at < until) group.endedAt = at;
    }
  }
  if (keys.length) groups.get(keys[keys.length - 1]).last = true;
  return groups;
}

const plural = (n, one, many) => `${n} ${n === 1 ? one : many}`;

/**
 * What a turn did, in one sentence: "Read 4 files, changed 2 files, ran 3
 * commands". Files are counted once, however many calls touched them.
 *
 * @param {object[]} calls
 * @param {Record<string, object>} live the streamed activity, by call id
 */
export function summarize(calls, live = {}) {
  const files = { read: new Set(), edit: new Set() };
  const counts = { read: 0, edit: 0, run: 0, search: 0, tool: 0 };
  for (const call of calls) {
    const kind = activityKind(call, live[call.id]);
    counts[kind] += 1;
    if (kind === 'read' || kind === 'edit') {
      for (const f of filesOf(call, live[call.id])) files[kind].add(f);
    }
  }
  const parts = [];
  if (counts.read) parts.push(`read ${plural(files.read.size || counts.read, 'file', 'files')}`);
  if (counts.edit) parts.push(`changed ${plural(files.edit.size || counts.edit, 'file', 'files')}`);
  if (counts.run) parts.push(`ran ${plural(counts.run, 'command', 'commands')}`);
  if (counts.search) parts.push(`searched ${plural(counts.search, 'time', 'times')}`);
  if (counts.tool) parts.push(`used ${plural(counts.tool, 'tool', 'tools')}`);
  const sentence = parts.join(', ');
  return sentence.charAt(0).toUpperCase() + sentence.slice(1);
}

/** "Worked for 1m 12s · Read 4 files, ran 3 commands". */
export function groupTitle(group, live, now) {
  const until = group.running ? now : group.endedAt;
  return `Worked for ${formatElapsed(Math.max(0, until - group.startedAt))} · ${summarize(group.calls, live)}`;
}

// ESC [ … letter: colour and cursor codes a terminal draws and a page cannot.
// eslint-disable-next-line no-control-regex
const ANSI = /\u001b\[[0-9;?]*[A-Za-z]/g;

/** A call's output as text, without a terminal's colour codes. */
export function plainOutput(text) {
  return String(text ?? '').replace(ANSI, '');
}

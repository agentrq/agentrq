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
import { toolCallKind, describeToolCall, isCancelled, isRefused, isUndone, sayCall, firstLine } from './useTrajectory';
import { formatElapsed, isAPlainReply } from './useAgentTurn';
import { isMobileDevice } from './useNativeDictation';

/** Whether the chat shows the agent's tool calls, kept in this browser. */
export const ACTIVITY_SHOWN_KEY = 'agentrq.toolActivity.shown';

/**
 * The setting as a ref, read from and written back to storage. Until it is
 * turned off or on, it is off on a phone or tablet and on elsewhere.
 *
 * @param {Storage|null} [storage]
 * @param {boolean} [mobile]
 */
export function useActivityShown(storage = globalThis.localStorage ?? null, mobile = isMobileDevice()) {
  let held = null;
  try {
    held = storage?.getItem(ACTIVITY_SHOWN_KEY);
  } catch {
    // Storage refused (a private window): the default, for this page.
  }
  const shown = ref(held === 'on' || (held !== 'off' && !mobile));
  watch(shown, (v) => {
    try {
      storage?.setItem(ACTIVITY_SHOWN_KEY, v ? 'on' : 'off');
    } catch {
      // Kept for this page only.
    }
  });
  return shown;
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

/**
 * The command a call ran, unwrapped, or '' when its input names none. One not
 * known to have run is whole: a `sudo` or a `cd` is part of what was asked for.
 */
export function commandOf(call) {
  const input = inputOf(call);
  const given = COMMAND_KEYS.map((k) => input?.[k]).find((c) => c != null);
  const command = Array.isArray(given) ? given.join(' ') : given;
  if (typeof command !== 'string') return '';
  return isUndone(call) ? command.trim() : unwrapCommand(command);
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
  // pi, through pi-acp, sends a command only as the call's title, which the
  // row keeps as its description.
  if (kind === 'run') return `Running ${firstLine(commandOf(call) || call.description || call.toolName)}`;
  if (kind === 'read' && file) return `Reading ${shortPath(file)}`;
  if (kind === 'edit' && file) return `${CHANGING[changeOf(call, live)]} ${shortPath(file)}`;
  return describeToolCall(call);
}

// Only the start of a name, past an MCP server's prefix: a path or a title
// after it may say "delete" about a file that is only edited.
const CHANGE_NAME = /^(?:mcp__.+?__)?(delete|move)(?:_?files?)?(?![a-z])/i;
const CHANGING = { edit: 'Editing', delete: 'Deleting', move: 'Moving' };

/** What a call does to its file: delete and move share edit's icon, not its word. */
export function changeOf(call, live) {
  const kind = live?.kind ?? CHANGE_NAME.exec(call.toolName ?? '')?.[1].toLowerCase();
  return kind === 'delete' || kind === 'move' ? kind : 'edit';
}

/**
 * A call's row, in words: the command it ran or the file it read or changed,
 * else as the trajectory says it. One that has not run says so.
 */
export function rowLabel(call, live) {
  const kind = activityKind(call, live);
  const file = filesOf(call, live)[0];
  const command = kind === 'run' ? firstLine(commandOf(call)) : '';
  if (command) return sayCall(call, command, `run ${command}`);
  if (kind === 'read' && file) return sayCall(call, `Read ${shortPath(file)}`, `read ${shortPath(file)}`);
  if (kind === 'edit' && file) {
    const change = `${changeOf(call, live)} ${shortPath(file)}`;
    return sayCall(call, change.charAt(0).toUpperCase() + change.slice(1), change);
  }
  return describeToolCall(call);
}

// A call that ended badly, or waits on a person: its group never folds.
const UNSETTLED = new Set(['failed', 'denied', 'cancelled', 'cancel', 'pending']);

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

const ms = (t) => new Date(t).getTime();
const isPerson = (m) => m?.sender === 'human' && !m._pending && !m._queued;
// What a group sits under: a person's message, or the agent's reply, after
// which what it does next is a new group rather than more of the last one.
const isAnchor = (m) => isPerson(m) || isAPlainReply(m);

/**
 * The tool calls of the thread, keyed by the message they follow: a person's,
 * or the agent's reply (`start` for the calls before any). Each has when it
 * began, at that message, and when it ended: the later of its last call and
 * the agent's last word before the next person or reply, that reply included.
 * `answered` is whether the agent replied after its last call.
 *
 * @param {Array<object>} messages the thread, oldest first
 * @param {Array<object>} toolCalls oldest first
 * @returns {Map<string, {key: string, calls: object[], startedAt: number, endedAt: number, last: boolean, answered: boolean}>}
 */
export function groupTurns(messages, toolCalls) {
  const anchors = (messages ?? []).filter(isAnchor);
  const groups = new Map();
  for (const call of toolCalls ?? []) {
    const at = ms(call.createdAt);
    const anchor = anchors.findLast((m) => ms(m.createdAt) <= at);
    const key = anchor ? String(anchor.id) : 'start';
    if (!groups.has(key)) {
      groups.set(key, { key, calls: [], startedAt: anchor ? ms(anchor.createdAt) : at, endedAt: at, last: false, answered: false });
    }
    const group = groups.get(key);
    group.calls.push(call);
    group.endedAt = Math.max(group.endedAt, at);
  }
  const keys = [...groups.keys()];
  for (const group of groups.values()) {
    const next = anchors.find((m) => String(m.id) !== group.key && ms(m.createdAt) > group.startedAt);
    const until = next ? ms(next.createdAt) : Infinity;
    for (const m of messages ?? []) {
      const at = ms(m.createdAt);
      if (m.sender !== 'human' && at > group.endedAt && at <= until) group.endedAt = at;
    }
  }
  // The agent's reply after a turn's last call is the message that ends it.
  const replies = (messages ?? []).filter(isAPlainReply).map((m) => ms(m.createdAt));
  for (const group of groups.values()) {
    const lastCall = Math.max(...group.calls.map((c) => ms(c.createdAt)));
    group.answered = replies.some((at) => at >= lastCall);
  }
  if (keys.length) groups.get(keys[keys.length - 1]).last = true;
  return groups;
}

const plural = (n, one, many) => `${n} ${n === 1 ? one : many}`;

/**
 * What a turn did, in one sentence: "Read 4 files, changed 2 files, ran 3
 * commands". Files are counted once, however many calls touched them. A call
 * that waits for a person, was refused or was cancelled is counted as that,
 * not as work done.
 *
 * @param {object[]} calls
 * @param {Record<string, object>} live the streamed activity, by call id
 */
export function summarize(calls, live = {}) {
  const files = { read: new Set(), edit: new Set() };
  const counts = { read: 0, edit: 0, run: 0, search: 0, tool: 0 };
  const waiting = calls.filter((c) => c.status === 'pending');
  const refused = calls.filter(isRefused);
  const cancelled = calls.filter(isCancelled);
  for (const call of calls) {
    if (isUndone(call)) continue;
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
  if (waiting.length) parts.push(`${waiting.length} waiting for you`);
  if (refused.length) parts.push(`${refused.length} not allowed`);
  if (cancelled.length) parts.push(`${cancelled.length} cancelled`);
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

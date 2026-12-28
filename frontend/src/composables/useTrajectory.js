// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Where a task's activity belongs: the conversation, or the trajectory.
 *
 * The chat thread is what was *said* — what a person asked for, what the agent
 * answered, and anything still waiting on a human. Everything else is how the
 * agent got there: its reasoning, and every tool it ran. That record is worth
 * keeping, but reading it inline means scrolling past a hundred resolved
 * permission cards to find the sentence that mattered, so it lives in the
 * trajectory instead — the one place where it can be filtered and searched.
 *
 * A card only leaves the thread once it has nothing left to ask of anyone: a
 * permission request stays put until it has a verdict, because it is the thing
 * the human is being asked to act on.
 *
 * The logic lives here rather than in TrajectoryPanel.vue so it can be tested:
 * the project has no component-test harness.
 */

import { onScopeDispose, ref, watch } from 'vue';
import {
  agentTelemetryKind,
  isAgentTelemetry,
  noticeLine,
  noticeSeverity,
  planContent,
  planProgress,
  telemetryText,
  thoughtPreview,
} from './useAgentTelemetry';
import { visible } from './useToolInput';

/**
 * The trajectory's categories, in the order they are shown.
 *
 * A lane is the category an entry is filed under; an entry can still carry a
 * more specific badge of its own — a plan sits in THINKING but says PLAN, an
 * elicitation sits in TOOLS but says ASK.
 */
export const TRAJECTORY_LANES = [
  { key: 'input', label: 'INPUT' },
  { key: 'agent', label: 'AGENT' },
  { key: 'thought', label: 'THINKING' },
  { key: 'tool', label: 'TOOLS' },
  { key: 'notice', label: 'NOTICES' },
];

/** A permission request that has been decided one way or the other. */
function isResolvedPermissionRequest(message) {
  if (message?.metadata?.type !== 'permission_request') return false;
  return (message.metadata.status ?? 'pending') !== 'pending';
}

/**
 * Whether a message belongs in the chat thread.
 *
 * Plans are the one piece of telemetry that stays: an agent publishes a plan
 * to tell the human what it intends to do, and revises the same card as it
 * works, so it reads as part of the conversation rather than a trace of it.
 *
 * @param {object} message
 * @returns {boolean}
 */
export function belongsInThread(message) {
  if (isAgentTelemetry(message)) return agentTelemetryKind(message) === 'plan';
  return !isResolvedPermissionRequest(message);
}

/** Collapses whitespace and clips to a single readable line. */
function truncate(text, len) {
  if (!text) return '';
  const t = String(text).trim().replace(/\s+/g, ' ');
  return t.length > len ? `${t.slice(0, len)}…` : t;
}

/** The status a verdict on a permission request reads as in the tool lane. */
function permissionStatus(status) {
  switch (status) {
    case 'allow': return 'allowed';
    case 'allow_always': return 'auto_allowed';
    case 'deny': return 'denied';
    default: return status || 'pending';
  }
}

/**
 * How a tool call is recognised as the one a permission request is asking
 * about.
 *
 * Both records are written from the same notification, so the tool and its
 * input identify the pair — but only the tool call's input is truncated for
 * storage, so the comparison is made on a prefix short enough that both sides
 * always have it.
 */
const MATCH_PREFIX = 200;
function toolIdentity(toolName, inputPreview) {
  return `${toolName} ${(inputPreview ?? '').slice(0, MATCH_PREFIX)}`;
}

/**
 * Counts each tool call by identity, so a permission request can find the row
 * that already stands for it. A count rather than a set: an agent that runs
 * the same command twice has two of everything, and each request should pair
 * with one row rather than all of them collapsing into one.
 */
function toolCallIdentities(toolCalls) {
  const counts = new Map();
  for (const call of toolCalls) {
    const key = toolIdentity(call?.toolName, call?.inputPreview);
    counts.set(key, (counts.get(key) ?? 0) + 1);
  }
  return counts;
}

function byCreatedAt(a, b) {
  return new Date(a?.createdAt) - new Date(b?.createdAt);
}

/** The API sends camelCase; messages written before that have snake_case. */
function permissionToolName(metadata) {
  return metadata.toolName || metadata.tool_name || 'Permission Request';
}

function permissionInputPreview(metadata) {
  return metadata.inputPreview || metadata.input_preview;
}

/** A one-line summary of a plan: how far along it is, and what it is on. */
function planPreview(message) {
  const plan = planContent(message);
  const progress = planProgress(message);
  if (!progress) return truncate(plan.type === 'markdown' ? plan.content : telemetryText(message), 140);
  const current = plan.entries.find((entry) => entry.active)
    ?? plan.entries.find((entry) => !entry.done)
    ?? plan.entries[plan.entries.length - 1];
  return truncate(`${progress.done}/${progress.total} · ${current.content}`, 140);
}

/**
 * One message as a trajectory entry, or null if it does not belong there.
 *
 * The counters are the one thing kept out: they describe the session as a
 * whole and are shown as a gauge on the composer, so a running total of them
 * down the trajectory would say nothing the reader can use.
 */
function messageEntry(message, matchedToolCalls, answerers) {
  const kind = agentTelemetryKind(message);
  if (kind === 'usage') return null;

  const base = { id: `m-${message.id}`, createdAt: message.createdAt, raw: message };

  if (kind === 'thought') {
    return {
      ...base,
      lane: 'thought',
      laneLabel: 'THINKING',
      label: 'Thinking',
      preview: thoughtPreview(message, 140) || '(empty)',
      raw: { ...message, text: telemetryText(message) },
    };
  }
  if (kind === 'plan') {
    return {
      ...base,
      lane: 'thought',
      laneLabel: 'PLAN',
      label: 'Plan',
      preview: planPreview(message),
      raw: { ...message, text: telemetryText(message) },
    };
  }

  const metadata = message.metadata ?? {};
  // A notice is the agent program saying something about the session — a
  // server it could not reach, a model it fell back from — not part of the
  // conversation, so it has a lane of its own, badged by how serious it is.
  if (kind === 'notice') {
    const severity = noticeSeverity(message);
    return {
      ...base,
      lane: 'notice',
      laneLabel: severity.toUpperCase(),
      label: metadata.title || 'Notice',
      preview: truncate(noticeLine(message), 140) || '(empty)',
      raw: { ...message, text: telemetryText(message), severity },
    };
  }

  if (metadata.type === 'permission_request') {
    const toolName = permissionToolName(metadata);
    const inputPreview = permissionInputPreview(metadata);
    // The tool call recorded alongside this request already stands for it, and
    // carries the verdict as it changes — so the request is only shown when
    // nothing was recorded, as on tasks that predate tool calls being kept.
    const key = toolIdentity(toolName, inputPreview);
    const unmatched = matchedToolCalls.get(key) ?? 0;
    if (unmatched > 0) {
      matchedToolCalls.set(key, unmatched - 1);
      // The call stands for the request, so it takes who answered it: in
      // order, as requests and calls are both read oldest first.
      if (!answerers.has(key)) answerers.set(key, []);
      answerers.get(key).push(message.personName);
      return null;
    }
    return {
      ...base,
      lane: 'tool',
      laneLabel: 'TOOL',
      label: toolName,
      preview: truncate(`${toolName} ${inputPreview || metadata.description || ''}`, 140),
      raw: {
        ...message,
        toolName,
        description: metadata.description,
        inputPreview,
        status: permissionStatus(metadata.status),
      },
    };
  }

  if (metadata.type === 'elicitation_request') {
    const label = metadata.message || (metadata.mode === 'url' ? 'Open link' : 'Answer question');
    const payload = metadata.mode === 'form'
      ? { mode: 'form', requestedSchema: metadata.requestedSchema }
      : { mode: 'url', url: metadata.url };
    if (metadata.content) payload.answer = metadata.content;
    return {
      ...base,
      lane: 'tool',
      laneLabel: 'ASK',
      label,
      preview: truncate(label, 140),
      raw: {
        ...message,
        toolName: label,
        inputPreview: JSON.stringify(payload),
        status: metadata.status || 'pending',
      },
    };
  }

  const isAgent = message.sender === 'agent';
  const isSlack = message.sender === 'slack';
  return {
    ...base,
    lane: isAgent ? 'agent' : 'input',
    laneLabel: isAgent ? 'AGENT' : (isSlack ? 'SLACK' : 'INPUT'),
    label: isAgent ? 'Agent' : (isSlack ? 'Slack' : message.personName ?? 'You'),
    preview: truncate(message.text, 140) || '(no text)',
  };
}

function toolCallEntry(call) {
  return {
    id: `t-${call.id}`,
    lane: 'tool',
    laneLabel: 'TOOL',
    createdAt: call.createdAt,
    label: call.toolName,
    preview: truncate(`${call.toolName} ${call.inputPreview || call.description || ''}`, 140),
    raw: call,
    toolCall: true,
  };
}

/**
 * Everything that happened in a task, oldest first.
 *
 * @param {Array<object>} messages
 * @param {Array<object>} toolCalls
 * @returns {Array<object>} entries carrying {id, lane, laneLabel, label, preview, createdAt, raw}
 */
export function buildTrajectory(messages, toolCalls) {
  const calls = Array.isArray(toolCalls) ? [...toolCalls].sort(byCreatedAt) : [];
  const unmatched = toolCallIdentities(calls);
  const entries = Array.isArray(messages) ? [...messages].sort(byCreatedAt) : [];

  const fromMessages = [];
  const answerers = new Map();
  for (const message of entries) {
    const entry = messageEntry(message, unmatched, answerers);
    if (entry) fromMessages.push(entry);
  }
  const fromCalls = calls.map((call) => {
    const personName = answerers.get(toolIdentity(call?.toolName, call?.inputPreview))?.shift();
    return toolCallEntry(personName ? { ...call, personName } : call);
  });
  return [...fromMessages, ...fromCalls].sort(byCreatedAt);
}

/**
 * The messages to trace beside a task's loaded tool calls, from `since` on.
 * While older calls are unloaded, earlier messages wait for them: a permission
 * request folds into its call only once the call is loaded.
 *
 * @param {Array<object>} messages
 * @param {string|null} since the oldest loaded call's createdAt, or null for all
 */
export function messagesSince(messages, since) {
  if (!since) return messages;
  const from = new Date(since).getTime();
  return messages.filter((m) => new Date(m.createdAt).getTime() >= from);
}

/**
 * The tab an entry opens on.
 *
 * A tool's summary is the interesting part — what ran, and whether it was
 * allowed, neither of which the payload says. Everything else in a trajectory
 * is something that was written — a request, an answer, a piece of reasoning,
 * a plan — and its summary knows only who wrote it and when. Opening those on
 * the summary costs a second click to reach the words the reader came for, so
 * they open on the content instead.
 *
 * @param {object|null} item
 * @returns {'summary'|'content'}
 */
export function defaultDetailTab(item) {
  if (!item) return 'summary';
  return item.lane === 'tool' ? 'summary' : 'content';
}

/**
 * The detail tab a key press in the list asks for, or null: the tab whose
 * hint is the key, as S for the summary.
 *
 * @param {KeyboardEvent} event
 * @param {Array<{ key: string, hint: string }>} tabs the selected entry's tabs
 * @returns {string | null}
 */
export function detailTabForKey(event, tabs) {
  if (!tabs?.length || event.metaKey || event.ctrlKey || event.altKey) return null;
  const key = event.key?.toUpperCase();
  return tabs.find((tab) => tab.hint === key)?.key ?? null;
}

/**
 * How many entries each lane holds, so the filter can say what it would show
 * before it is clicked.
 *
 * @param {Array<object>} items
 * @returns {Record<string, number>}
 */
export function trajectoryLaneCounts(items) {
  const counts = Object.fromEntries(TRAJECTORY_LANES.map((lane) => [lane.key, 0]));
  for (const item of items ?? []) {
    if (item?.lane in counts) counts[item.lane] += 1;
  }
  return counts;
}

/** The filter that keeps only the tool calls that failed. */
export const FAILED_FILTER = 'failed';

/** Whether an entry is a tool call that failed. */
export function isFailedCall(item) {
  return item?.lane === 'tool' && item.raw?.status === 'failed';
}

/**
 * The entries a lane filter and a search leave visible.
 *
 * @param {Array<object>} items
 * @param {{lane?: string|null, query?: string}} [filter] a null lane is every
 *   lane, and FAILED_FILTER the failed tool calls
 * @returns {Array<object>}
 */
export function filterTrajectory(items, { lane = null, query = '' } = {}) {
  const needle = query.trim().toLowerCase();
  return (items ?? []).filter((item) => {
    if (lane === FAILED_FILTER ? !isFailedCall(item) : lane && item.lane !== lane) return false;
    if (!needle) return true;
    return [item.label, item.preview, item.raw?.description]
      .some((field) => field?.toLowerCase().includes(needle));
  });
}

/**
 * The entry `delta` rows away from `currentId`, stopping at either end. With
 * nothing selected yet, or the selection filtered out, it starts from the newest.
 *
 * @param {Array<object>} items
 * @param {string|null} currentId
 * @param {number} delta
 * @returns {string|null}
 */
export function stepTrajectory(items, currentId, delta) {
  if (!items?.length) return null;
  const i = items.findIndex((it) => it.id === currentId);
  if (i < 0) return items[items.length - 1].id;
  return items[Math.min(items.length - 1, Math.max(0, i + delta))].id;
}

/** How long Follow leaves each row up before moving to the next one. */
export const FOLLOW_STEP_MS = 1500;

/**
 * Follow: the selection keeps up with the stream on its own.
 *
 * Turning it on jumps to the newest row. Rows that arrive after that are shown
 * one at a time, FOLLOW_STEP_MS apart, rather than jumping to the last of a
 * burst, so each can be read. A pending step is never restarted by new rows,
 * or a busy stream would hold the selection still.
 *
 * @param {import('vue').Ref<Array<object>>} items the visible rows, oldest first
 * @param {import('vue').Ref<string|null>} selectedId
 * @param {{delay?: number, following?: import('vue').Ref<boolean>}} [options]
 *   following: an outside ref to keep the switch in, so it outlives the panel
 */
export function useTrajectoryFollow(items, selectedId, { delay = FOLLOW_STEP_MS, following = ref(false) } = {}) {
  let timer = null;

  function cancel() {
    clearTimeout(timer);
    timer = null;
  }

  function schedule() {
    if (!following.value) return cancel();
    if (timer) return;
    const list = items.value;
    if (!list.length) return;
    const last = list[list.length - 1].id;
    if (selectedId.value === last) return;
    if (!list.some((it) => it.id === selectedId.value)) {
      selectedId.value = last;
      return;
    }
    timer = setTimeout(() => {
      timer = null;
      if (following.value) selectedId.value = stepTrajectory(items.value, selectedId.value, 1);
    }, delay);
  }

  function setFollowing(on) {
    following.value = on;
    if (on && items.value.length) selectedId.value = items.value[items.value.length - 1].id;
  }

  watch([following, items, selectedId], schedule);
  onScopeDispose(cancel);

  return { following, setFollowing };
}

// An emoji with its joiners and selectors: a label keeps it whole.
const EMOJI = /(\p{Extended_Pictographic}\p{Emoji_Modifier}?\uFE0F?(?:\u200D\p{Extended_Pictographic}\p{Emoji_Modifier}?\uFE0F?)*)/u;

/** A value as its first line and how many follow, so no line reads as part of the one before. */
export function firstLine(value, len = Infinity) {
  const marked = String(value).replace(/\r\n/g, '\n').split(EMOJI).map((part, i) => (i % 2 ? part : visible(part))).join('');
  // trimEnd, not /\s+$/, which takes time squared on a long run of spaces.
  const lines = marked.replace(/^\s*\n/, '').trimEnd().split('\n');
  const more = lines.length - 1;
  const first = truncate(lines[0], len);
  return more ? `${first} (and ${more.toLocaleString('en-US')} more line${more > 1 ? 's' : ''})` : first;
}

/** The input fields worth showing, most telling first. */
const TOOL_INPUT_KEYS = ['command', 'file_path', 'filePath', 'path', 'url', 'query', 'pattern', 'description', 'prompt'];

/** What a tool call was given, as one short string: the field that says it, or the raw preview. */
function toolInputGist(inputPreview) {
  if (!inputPreview) return '';
  let parsed = null;
  try {
    parsed = JSON.parse(inputPreview);
  } catch {
    // Truncated for storage, so often not JSON at all: shown as it is.
  }
  if (parsed && typeof parsed === 'object') {
    for (const key of TOOL_INPUT_KEYS) {
      if (typeof parsed[key] === 'string' && parsed[key]) return firstLine(parsed[key], 80);
    }
    const first = Object.values(parsed).find((v) => typeof v === 'string' && v);
    return first ? firstLine(first, 80) : '';
  }
  return firstLine(inputPreview, 80);
}

/** "GetTask" and "get_task" both read "Get task". */
function humanizeToolName(name) {
  const words = String(name).replace(/([a-z0-9])([A-Z])/g, '$1 $2').replace(/[_-]+/g, ' ').trim().toLowerCase();
  return words.charAt(0).toUpperCase() + words.slice(1);
}

// [name pattern, what it did, what it asks to do, icon kind]. WebSearch is
// before Search-like names so the longer phrase wins.
const TOOL_VERBS = [
  [/^websearch/i, 'Searched the web for', 'search the web for', 'search'],
  [/^(bash|shell|exec|execute|run)/i, 'Ran', 'run', 'run'],
  [/^read/i, 'Read', 'read', 'read'],
  [/^(multi)?edit/i, 'Edited', 'edit', 'edit'],
  [/^(write|create)/i, 'Wrote', 'write', 'edit'],
  [/^delete(_?files?)?$/i, 'Deleted', 'delete', 'edit'],
  [/^move(_?files?)?$/i, 'Moved', 'move', 'edit'],
  [/^(grep|glob|search|find)/i, 'Searched for', 'search for', 'search'],
  [/^(web)?fetch/i, 'Fetched', 'fetch', 'read'],
  [/^(task|agent)$/i, 'Delegated', 'delegate', 'tool'],
];

/** Whether a call was refused: it never ran. */
export const isRefused = (call) => call?.status === 'denied' || call?.status === 'deny';

/**
 * Whether a call was stopped before it ended: by a Stop, a timeout or a moved
 * task. A native agent's may have been running, so it is not "never ran".
 */
export const isCancelled = (call) => call?.status === 'cancelled' || call?.status === 'cancel';

/** Whether a call cannot be said to have run: waiting, refused or cancelled. */
export const isUndone = (call) => call?.status === 'pending' || isRefused(call) || isCancelled(call);

/**
 * A call in words that say whether it ran: `did` once it was allowed, "Wants
 * to ..." while it waits for a person, "Not allowed to ..." when refused,
 * "Cancelled: ..." when stopped.
 *
 * @param {{status?: string}} call
 * @param {string} did
 * @param {string} todo what it does, as in "run npm test"
 */
export function sayCall(call, did, todo) {
  if (call?.status === 'pending') return `Wants to ${todo}`;
  if (isCancelled(call)) return `Cancelled: ${todo}`;
  return isRefused(call) ? `Not allowed to ${todo}` : did;
}

/** Which icon a tool call gets: what kind of thing it did. */
export function toolCallKind(call) {
  const raw = String(call?.toolName ?? '').trim();
  return TOOL_VERBS.find(([pattern]) => pattern.test(raw))?.[3] ?? 'tool';
}

/**
 * A tool call as a person would say it: "Ran npm test", "Read src/app.js",
 * "Get task (agentrq-workspace)". The agent's tool names are for machines. One
 * that waits for a person, was refused or was cancelled says so: see sayCall.
 *
 * @param {{toolName?: string, inputPreview?: string, description?: string, status?: string}} call
 * @returns {string}
 */
export function describeToolCall(call) {
  const raw = String(call?.toolName ?? '').trim();
  if (!raw) return sayCall(call, 'Used a tool', 'use a tool');
  // For a tool that is only named.
  const use = (name) => sayCall(call, name, `use ${name}`);
  // A call the agent gave neither a name nor a kind is recorded as "Unknown
  // Tool", its title kept as the description: say the title, such as Kiro's
  // "Tool Load", rather than "Unknown tool: Tool Load".
  if (raw === 'Unknown Tool' && call.description && call.description !== raw) return use(firstLine(call.description, 80));
  // A description that only repeats the name says nothing more.
  const gist = toolInputGist(call.inputPreview) || (call.description === raw ? '' : firstLine(call.description ?? '', 80));

  const mcp = /^mcp__(.+?)__(.+)$/.exec(raw);
  if (mcp) {
    // A tool that takes an action, like AgentRQ's task and pano, is named
    // with it: "Task update status", not just "Task". Read from the text, as
    // the preview may be cut off.
    const action = /"action"\s*:\s*"([A-Za-z]+)"/.exec(call.inputPreview ?? '')?.[1];
    const tool = action ? `${mcp[2]} ${action}` : mcp[2];
    return use(`${humanizeToolName(tool)} (${mcp[1].replace(/^claude_ai_/, '').replace(/_/g, ' ')})`);
  }

  if (/^todowrite$/i.test(raw)) return sayCall(call, 'Updated the to-do list', 'update the to-do list');
  const verb = TOOL_VERBS.find(([pattern]) => pattern.test(raw));
  if (verb) return sayCall(call, ...[verb[1], verb[2]].map((words) => (gist ? `${words} ${gist}` : words)));
  return use(gist ? `${humanizeToolName(raw)}: ${gist}` : humanizeToolName(raw));
}

/**
 * The last few tool calls of the turn being worked on, newest last, each
 * described. Calls from before the turn began are left out, so a quiet start
 * does not show the previous turn's tools as if they were this one's.
 *
 * @param {Array<object>} toolCalls
 * @param {number|null} since ms timestamp the turn began, or null for all
 * @param {number} limit
 */
export function recentToolCalls(toolCalls, since = null, limit = 5) {
  const list = Array.isArray(toolCalls) ? toolCalls : [];
  return list
    .filter((call) => since === null || new Date(call.createdAt).getTime() >= since)
    .sort(byCreatedAt)
    .slice(-limit)
    .map((call) => ({ id: call.id, text: describeToolCall(call), kind: toolCallKind(call) }));
}

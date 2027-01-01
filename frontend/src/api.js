// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

const cleanBase = (window.__AGENTRQ_BASE_PATH__ || '').replace(/\/$/, '');
// The app's base path, '' at the root: the prefix of a link the server gives
// as a path, such as an add-on's file route.
export const BASE_PATH = cleanBase;
export const API_BASE_URL = `${cleanBase}/api/v1`;
// The operator's API, apart from the users': it takes the admin session.
export const ADMIN_BASE_URL = `${cleanBase}/admin/v1`;

import { createAuthedFetch } from './composables/useAuthedFetch';
import { whileSaving } from './utils/whileSaving';
import { apiBreaker } from './utils/circuitBreaker';
import { watchForLock } from './utils/licenseLock';
import { namePageAccount, notePageAccount } from './utils/pageAccount';
import { watchForDatabase } from './utils/databaseAway';
import { watchForMaintenance } from './utils/maintenance';
import { watchForClosed } from './utils/closedAccount';
import { watchForNoAccount } from './utils/noAccount';
import { onForgetPerson, sessionEnded } from './utils/personState';
import { tooManyAttempts } from './utils/tooManyAttempts';

/**
 * Every call in this module goes through here rather than through fetch.
 *
 * An expired access token comes back as a 401, which this renews once and
 * replays — so a session that is still valid does not drop the user at the
 * login screen just because the short-lived half of it aged out.
 *
 * Underneath, the breaker backs off a server that is overloaded or throttling
 * the app, so every call here — the session renewal included — waits it out
 * rather than hammering it.
 */
const authedFetch = createAuthedFetch({
  fetchImpl: watchForNoAccount(watchForClosed(watchForLock(apiBreaker.wrap(watchForMaintenance(watchForDatabase(namePageAccount((input, init) => fetch(input, init), API_BASE_URL))))))),
  refreshUrl: `${API_BASE_URL}/auth/refresh`,
  onSessionEnded: sessionEnded,
});

// A PUT or a PATCH is a save, so the tab asks before it leaves one unanswered.
export const apiFetch = (input, init) => (
  init?.method === 'PUT' || init?.method === 'PATCH' ? whileSaving(authedFetch(input, init)) : authedFetch(input, init)
);

// A failed read, with the status a page tells "gone" from "not now" by.
function readError(res, message) {
  return Object.assign(new Error(message), { status: res.status });
}

export async function fetchWorkspaces(includeArchived = false) {
  const url = includeArchived ? `${API_BASE_URL}/workspaces?archived=true` : `${API_BASE_URL}/workspaces`;
  const res = await apiFetch(url);
  if (!res.ok) throw readError(res, 'Failed to fetch workspaces');
  return res.json();
}

let _userCache = null;
let _userFetchPromise = null;

export async function fetchUser() {
  if (_userCache) return _userCache;
  if (_userFetchPromise) return _userFetchPromise;

  const reading = (async () => {
    try {
      const res = await apiFetch(`${API_BASE_URL}/auth/user`);
      if (!res.ok) {
        if (res.status === 401) return null;
        throw Object.assign(new Error('Failed to fetch user'), { status: res.status });
      }
      const user = await res.json();
      // Forgotten meanwhile, it may be the last person's.
      if (_userFetchPromise === reading) {
        notePageAccount(user);
        _userCache = user;
      }
      return user;
    } finally {
      if (_userFetchPromise === reading) _userFetchPromise = null;
    }
  })();
  _userFetchPromise = reading;

  return reading;
}

// Has the next fetchUser read who is signed in now.
export function forgetUser() {
  _userCache = _userFetchPromise = null;
}
onForgetPerson(forgetUser);


export async function createWorkspace(name, description, icon = '', selfLearningLoopNote = '', workingDirectory = '') {
  const res = await apiFetch(`${API_BASE_URL}/workspaces`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ workspace: { name, description, icon, selfLearningLoopNote, workingDirectory } })
  });
  if (!res.ok) throw new Error('Failed to create workspace');
  return res.json();
}

let openMerged = null;
/** Has `open(id, into)` open the page of a workspace at the one it was merged into. */
export function onMergedWorkspace(open) { openMerged = open; }

export async function getWorkspace(id) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${id}`);
  if (!res.ok) throw readError(res, 'Failed to fetch workspace');
  const body = await res.json();
  // Before it is answered: what is read next is read of the page's own.
  const into = body.workspace?.id;
  if (into && String(into) !== String(id)) await openMerged?.(String(id), String(into));
  return body;
}

// The server's answer as an Error, its own message when it gave one. Every
// reader of the API's error shape goes through here.
async function responseError(res, fallback) {
  const body = await res.json().catch(() => null);
  const error = new Error(body?.error?.message || fallback);
  // A start or approval refused for another task names it: see ongoingTaskLink.
  if (body?.error?.ongoingTask) error.ongoingTask = body.error.ongoingTask;
  if (body?.error?.reason) error.reason = body.error.reason;
  if (body?.error?.retryAt) error.retryAt = new Date(body.error.retryAt);
  return error;
}

// A refusal that says why — a parent that still has forks, a fork that is
// merged rather than deleted — is worth showing as the server wrote it, and so
// is a 503, which says to try again. Any other 5xx says only "internal server
// error", which is worth less than the fallback.
async function refusal(res, fallback) {
  const error = res.status < 500 || res.status === 503 ? await responseError(res, fallback) : new Error(fallback);
  return Object.assign(error, { status: res.status });
}

export async function deleteWorkspace(id) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${id}`, { method: 'DELETE' });
  if (!res.ok) throw await refusal(res, 'Failed to delete workspace');
  return true;
}

// Gives the workspace a new id, revoking every MCP token issued for the old
// one; its MCP URL stays the same. Answers { id }, the new id. A file that
// cannot be copied to the new id refuses it (409, on the error's status);
// skipUncopiedFiles resets anyway and leaves those files out of the workspace.
export async function resetWorkspaceId(id, { skipUncopiedFiles = false } = {}) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${id}/reset-id`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ skipUncopiedFiles })
  });
  if (!res.ok) throw Object.assign(await refusal(res, 'Failed to reset workspace id'), { status: res.status });
  return res.json();
}

// A workspace fork: a workspace of its own, with its own queue and agent, that
// inherits the parent's settings and is merged back into it. With no name the
// server calls it "<parent>-fork".
export async function forkWorkspace(workspaceId, { name = '' } = {}) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/forks`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name })
  });
  if (!res.ok) throw await refusal(res, 'Failed to fork workspace');
  return res.json();
}

// Moves every task of a fork back into its parent and removes the fork.
// Answers { parentId, movedTasks }; refused (409) while a task is unfinished.
// With deleteFolder the fork's folder is deleted from its machine too, and the
// merge is refused (409) when that machine cannot be told.
export async function mergeFork(workspaceId, { deleteFolder = false } = {}) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/merge`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ deleteFolder })
  });
  if (!res.ok) throw await refusal(res, 'Failed to merge fork');
  return res.json();
}

// `withForks` lists the tasks of the workspace's forks with its own.
export async function fetchTasks(workspaceId, { status, filter, limit = 10, offset = 0, withForks } = {}) {
  const params = new URLSearchParams();
  if (status) params.append('status', status);
  if (filter) params.append('filter', filter);
  if (limit) params.append('limit', limit);
  if (offset) params.append('offset', offset);
  if (withForks) params.append('withForks', 'true');

  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks?${params.toString()}`);
  if (!res.ok) throw readError(res, 'Failed to fetch tasks');
  return res.json();
}

export async function fetchGlobalTasks({ status, filter, limit = 10, offset = 0 } = {}) {
  const params = new URLSearchParams();
  if (status) params.append('status', status);
  if (filter) params.append('filter', filter);
  if (limit) params.append('limit', limit);
  if (offset) params.append('offset', offset);
  
  const res = await apiFetch(`${API_BASE_URL}/tasks?${params.toString()}`);
  if (!res.ok) throw readError(res, 'Failed to fetch global tasks');
  return res.json();
}

// `limitMs` is how long it may take, for a read that something waits on.
export async function getTask(workspaceId, taskId, { limitMs } = {}) {
  const read = async (signal) => {
    const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}`, ...(signal ? [{ signal }] : []));
    if (!res.ok) throw readError(res, 'Failed to fetch task');
    return res.json();
  };
  return limitMs ? within(limitMs, RESPOND_NO_ANSWER, read) : read();
}

// A page of a task's tool calls made before the call `before`, oldest first. A
// task is read with only its latest; this pages in the rest.
export async function listTaskToolCalls(workspaceId, taskId, { before = '', limit = 0 } = {}) {
  const params = new URLSearchParams();
  if (before) params.append('before', before);
  if (limit) params.append('limit', limit);
  const query = params.toString();
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/tool-calls${query ? `?${query}` : ''}`);
  if (!res.ok) throw new Error('Failed to fetch tool calls');
  return res.json();
}

// The people a task names by id: who created it, wrote in it, answered its
// cards or changed its status.
export async function getTaskPeople(workspaceId, taskId) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/people`);
  if (!res.ok) throw new Error('Failed to fetch people');
  return res.json();
}

// The plan a task's agent is working to, as markdown, or null when it has none.
export async function getTaskPlan(workspaceId, taskId) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/plan`);
  if (!res.ok) throw new Error('Failed to fetch plan');
  const body = await res.json();
  return body?.plan ?? null;
}

// The trailing eventId/workflowId are mutually exclusive: they are the two
// forms of "what fires when this completes", and the form only lets one be set.
// panoDocId links the task to a Pano doc as it is created. choice, when
// given, is the { agent, model, effort } the task is to run on.
export async function createTask(workspaceId, title, body, assignee = 'agent', attachments = [], status = 'notstarted', cronSchedule = '', allowAllCommands = false, eventId = '', workflowId = '', clearContext = false, panoDocId = '', choice = null, blockerTaskIds = []) {
  const task = { title, body, createdBy: 'human', assignee, attachments, status, cronSchedule, allowAllCommands, clearContext, ...chosenFields(choice) };
  if (eventId) task.eventId = eventId;
  if (workflowId) task.workflowId = workflowId;
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ task, ...(panoDocId && { panoDocId }), ...(blockerTaskIds.length && { blockerTaskIds }) })
  });
  if (!res.ok) throw await refusal(res, 'Failed to create task');
  return res.json();
}

/**
 * How long a message send may wait for its answer, plus a second for every
 * RESPOND_BYTES_PER_SECOND it uploads, a weak phone uplink. A request the
 * browser never sends, as when every connection to a plain-HTTP server is
 * held, waits forever and says nothing: past this it fails, and the composer
 * gets the message back. A slow server may still have taken it, which the
 * error says, but for a message with a key: sent again, it is taken once.
 */
export const RESPOND_TIMEOUT_MS = 30000;
export const RESPOND_BYTES_PER_SECOND = 10000;
export const RESPOND_TIMED_OUT = 'no answer from the server in time. It may not have arrived: check the thread before sending it again';
export const RESPOND_NO_ANSWER = 'no answer from the server in time';

// Runs a request, failing with `message` once it has taken `ms`, or until it
// calls `answered`.
async function within(ms, message, request) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), ms);
  try {
    return await request(controller.signal, () => clearTimeout(timer));
  } catch (err) {
    if (controller.signal.aborted) throw new Error(message);
    throw err;
  } finally {
    clearTimeout(timer);
  }
}

// `clientKey` names the message, so that the server takes the same one once
// however often it is sent. A server older than the key ignores it.
export async function respondToTask(workspaceId, taskId, action, text = '', attachments = [], clientKey = undefined) {
  const body = JSON.stringify({ response: { action, text, attachments, clientKey } });
  const limit = RESPOND_TIMEOUT_MS + Math.floor(new Blob([body]).size / RESPOND_BYTES_PER_SECOND) * 1000;
  return within(limit, clientKey ? RESPOND_NO_ANSWER : RESPOND_TIMED_OUT, async (signal, answered) => {
    const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/respond`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body,
      signal,
    });
    // Answered: the server has the message, however long its body takes.
    answered();
    if (!res.ok) {
      // An approval refused for another task says which. No other send waits
      // for a body: the timeout is cleared, and it would hold the queue.
      const refused = res.status === 409 && action.startsWith('allow') ? await responseError(res, 'Failed to respond to task') : null;
      if (refused?.ongoingTask) throw Object.assign(refused, { status: res.status });
      throw readError(res, res.status === 413 ? 'its files are larger than this server takes' : 'Failed to respond to task');
    }
    return res.json();
  });
}

// Copies a task's conversation, up to and including messageId, into a new
// task. The answer's task is ongoing when the agent took it on at once, and
// notstarted when it is waiting for the agent to be free.
export async function forkTask(workspaceId, taskId, messageId) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/fork`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ messageId })
  });
  if (!res.ok) throw new Error('Failed to fork task');
  return res.json();
}

export async function updateTaskStatus(workspaceId, taskId, value) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/status`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ status: { value } })
  });
  if (!res.ok) throw await responseError(res, 'Failed to update task status');
  return res.json();
}

export async function updateTaskOrder(workspaceId, taskId, value) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/order`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ order: { value } })
  });
  if (!res.ok) throw new Error('Failed to update task order');
  return res.json();
}

export async function updateTaskAssignee(workspaceId, taskId, value) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/assignee`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ assignee: { value } })
  });
  if (!res.ok) throw new Error('Failed to update task assignee');
  return res.json();
}

// Renames a task in any status, within 7 days of its creation; past that the
// server refuses with a sentence saying so.
export async function updateTaskTitle(workspaceId, taskId, value) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/title`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ title: { value } })
  });
  if (!res.ok) throw await refusal(res, 'Failed to rename task');
  return res.json();
}

/** Changes which tasks a task waits on, by id. Answers { task, blockedBy, blocks }. */
export async function updateTaskBlockers(workspaceId, taskId, { addTaskIds = [], removeTaskIds = [] }) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/blockers`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ addTaskIds, removeTaskIds })
  });
  if (!res.ok) throw await refusal(res, 'Failed to change what the task waits on');
  return res.json();
}

export async function moveTask(workspaceId, taskId, destinationWorkspaceId) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/workspace`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ workspace: { value: destinationWorkspaceId } })
  });
  if (!res.ok) throw await refusal(res, 'Failed to move task');
  return res.json();
}

// Hands a task to another agent, to run on model at effort, with text for it
// to read first: the task starts over as not started, and the agent reads the
// thread. The server refuses with a sentence saying why.
export async function handOffTask(workspaceId, taskId, { agent, model = '', effort = '', text = '' }) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/handoff`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ agent, model, effort, text })
  });
  if (!res.ok) throw await refusal(res, 'Failed to hand the task off');
  return res.json();
}

export async function updateTaskAllowAllCommands(workspaceId, taskId, value) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/allow_all`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ allowAll: { value } })
  });
  if (!res.ok) throw new Error('Failed to update task allow all commands flag');
  return res.json();
}

export async function deleteTask(workspaceId, taskId) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}`, {
    method: 'DELETE'
  });
  if (!res.ok) throw new Error('Failed to delete task');
  return true;
}

// The account's supervisor workspace, made with signup's defaults when it has
// been deleted: the Pano's chat talks to it.
export async function ensureSupervisorWorkspace() {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/supervisor`, { method: 'POST' });
  if (!res.ok) throw await refusal(res, 'Failed to set up the supervisor workspace');
  return res.json();
}

export async function archiveWorkspace(id) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${id}/archive`, { method: 'POST' });
  if (!res.ok) throw await refusal(res, 'Failed to archive workspace');
  return true;
}

// ── Machines ─────────────────────────────────────────────────────────────────
//
// A machine is a computer running agentrqd, enrolled against this account.
// Machines belong to the account rather than to a workspace, which is why none
// of these take a workspace id.

export async function fetchMachines() {
  const res = await apiFetch(`${API_BASE_URL}/machines`);
  if (!res.ok) throw new Error('Failed to fetch machines');
  return res.json();
}

export async function getMachine(id) {
  const res = await apiFetch(`${API_BASE_URL}/machines/${id}`);
  if (!res.ok) throw new Error('Failed to fetch machine');
  return res.json();
}

/**
 * Rename a machine, or turn it off.
 *
 * Only the fields passed are changed, which is why the caller sends one key
 * rather than a whole machine: sending everything would mean a rename could
 * silently re-enable a machine somebody had deliberately turned off.
 */
export async function updateMachine(id, changes) {
  const res = await apiFetch(`${API_BASE_URL}/machines/${id}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(changes)
  });
  if (!res.ok) throw new Error('Failed to update machine');
  return res.json();
}

export async function deleteMachine(id) {
  const res = await apiFetch(`${API_BASE_URL}/machines/${id}`, { method: 'DELETE' });
  if (!res.ok) throw new Error('Failed to delete machine');
  return true;
}

/**
 * Mint a short code to type on the machine being enrolled.
 *
 * Returned once and stored only as a hash, so it cannot be shown again — the
 * caller has to keep it or ask for another.
 */
export async function createEnrolmentCode() {
  const res = await apiFetch(`${API_BASE_URL}/machines/codes`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({})
  });
  if (!res.ok) throw new Error('Failed to create an enrolment code');
  return res.json();
}

/**
 * Restart a machine's agentrqd, updating it first when given a version.
 *
 * Every session on that machine is stopped and started again, as the same
 * sessions in new terminals. The version, when there is one, must be the
 * release the machine offered, so that "yes" means yes to that release rather
 * than to whatever the feed offers by the time the daemon looks.
 *
 * Answers 202: the daemon has been asked, and its next connection is what says
 * it came back.
 */
export async function restartDaemon(machineId, version = '') {
  const res = await apiFetch(`${API_BASE_URL}/machines/${machineId}/restart`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(version ? { version } : {})
  });
  if (!res.ok) {
    const body = await res.json().catch(() => null);
    throw new Error(body?.error?.message || body?.error || 'Failed to restart the machine');
  }
  return true;
}

/**
 * Say a machine held after somebody left the account is yours. connectedFrom is
 * the address that was shown: it is refused if the machine connects from
 * elsewhere by now.
 */
export async function confirmMachine(machineId, connectedFrom) {
  const res = await apiFetch(`${API_BASE_URL}/machines/${machineId}/confirm`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ connectedFrom })
  });
  if (!res.ok) {
    const body = await res.json().catch(() => null);
    throw new Error(body?.error?.message || body?.error || 'Failed to confirm the machine');
  }
  return true;
}

/**
 * One agent session.
 *
 * The terminal page reads this so it can say what it is showing and whether it
 * is still running. A finished session is removed, so a 404 here is the
 * ordinary way a page learns its agent has ended rather than a failure.
 */
export async function getSession(sessionId) {
  const res = await apiFetch(`${API_BASE_URL}/sessions/${sessionId}`);
  if (res.status === 404) return null;
  if (!res.ok) throw new Error('Failed to fetch the session');
  return res.json();
}

export async function fetchMachineSessions(machineId) {
  const res = await apiFetch(`${API_BASE_URL}/machines/${machineId}/sessions`);
  if (!res.ok) throw new Error('Failed to fetch sessions');
  return res.json();
}

/**
 * The agent running for a workspace, or null.
 *
 * The workspace page knows an agent is *connected* — that arrives over the
 * event stream — but a connection is not something you can open. This is what
 * turns it into a session id, which is how the terminal page is addressed.
 *
 * Null is the ordinary answer and not a failure: most workspaces have no agent
 * most of the time. Asking per machine instead would mean one request for
 * every machine somebody owns, to find at most one row.
 */
export async function fetchWorkspaceSession(workspaceId) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/session`);
  if (!res.ok) throw readError(res, 'Failed to fetch the workspace session');
  const body = await res.json();
  return body?.session ?? null;
}

/**
 * What the workspace's agent terminals showed, as plain text: `question`, one
 * waiting there, and `screen`, the last screen of a stopped agent. Empty for
 * one who may not open the terminal, or when this server holds nothing.
 */
export async function getTerminalText(workspaceId) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/terminal-text`);
  if (!res.ok) throw readError(res, 'Failed to read the terminal text');
  return res.json();
}

/** Every agent session live for a workspace, one per agent, newest first. */
export async function fetchWorkspaceSessions(workspaceId) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/session`);
  if (!res.ok) throw new Error('Failed to fetch the workspace sessions');
  const body = await res.json();
  return body?.sessions ?? [];
}

/**
 * Start an agent for a workspace on a chosen machine.
 *
 * Answers 202: the daemon has been asked, and the session's own state report —
 * which arrives over the event stream — says whether it started. Callers must
 * not treat this resolving as the agent running.
 */
export async function launchAgent(workspaceId, { machineId, kind, model = '', effort = '', autocompact = '', agent = '', mode = '', allowUnverified = false, acpVersion = '', cols = 0, rows = 0 }) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/agent`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ machineId, kind, model, effort, autocompact, agent, mode, allowUnverified, acpVersion, cols, rows })
  });
  if (!res.ok) {
    // The server says why it refused — the workspace already has an agent, the
    // folder is not set, the machine is not connected — and that reason is
    // worth more than "failed".
    const body = await res.json().catch(() => null);
    throw new Error(body?.error?.message || body?.error || 'Failed to launch the agent');
  }
  return res.json();
}

/**
 * The acp-gateway agents a machine can run, for the launch form's
 * autocomplete.
 *
 * Always resolves — a machine that is offline, not yours, or a daemon that
 * could not be asked all come back as `{ agents: [] }` rather than a thrown
 * error, because this only ever backs a suggestion behind a free-text field.
 * `fetchWorkspaces`-style throwing would make every caller handle a failure
 * that means nothing more than "nothing to suggest".
 */
export async function fetchAcpAgents(machineId) {
  const res = await apiFetch(`${API_BASE_URL}/machines/${machineId}/acp-agents`);
  if (!res.ok) return { agents: [] };
  return res.json();
}

/**
 * A machine's custom ACP agents: ones the registry does not list, kept by
 * agentrqd on that machine with the command that starts each. Answers
 * `{ agents, unavailable }`, where `unavailable` is "offline" or "outdated"
 * when the machine cannot be asked.
 */
export async function fetchMachineCustomAgents(machineId) {
  const res = await apiFetch(`${API_BASE_URL}/machines/${machineId}/custom-agents`);
  if (!res.ok) throw await responseError(res, 'Failed to load custom agents');
  return res.json();
}

/**
 * Add a custom ACP agent to a machine, or replace the one with that id. The
 * machine refuses a program it does not have, and the error says so.
 */
export async function saveMachineCustomAgent(machineId, id, { name = '', command = [] }) {
  const res = await apiFetch(`${API_BASE_URL}/machines/${machineId}/custom-agents/${encodeURIComponent(id)}`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name, command })
  });
  if (!res.ok) throw await responseError(res, 'Failed to save the custom agent');
  return res.json();
}

/** Remove a custom ACP agent from a machine. */
export async function removeMachineCustomAgent(machineId, id) {
  const res = await apiFetch(`${API_BASE_URL}/machines/${machineId}/custom-agents/${encodeURIComponent(id)}`, {
    method: 'DELETE'
  });
  if (!res.ok) throw await responseError(res, 'Failed to remove the custom agent');
  return res.json();
}

/**
 * The acp-gateway a machine runs for this account: `{ program, default,
 * unavailable, error }`. `program` is the account's own setting, blank when it
 * has none, and `default` what runs then, blank for npx. `unavailable` is
 * "offline" or "outdated" when the machine cannot be asked.
 */
export async function fetchMachineAcpGateway(machineId) {
  const res = await apiFetch(`${API_BASE_URL}/machines/${machineId}/acp-gateway`);
  if (!res.ok) throw await responseError(res, 'Failed to load the acp-gateway setting');
  return res.json();
}

/**
 * Name the acp-gateway a machine runs for this account, by its full path
 * there, or blank to go back to the machine's own. The machine refuses a
 * program it does not have, and the error says so.
 */
export async function setMachineAcpGateway(machineId, program) {
  const res = await apiFetch(`${API_BASE_URL}/machines/${machineId}/acp-gateway`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ program })
  });
  if (!res.ok) throw await responseError(res, 'Failed to save the acp-gateway setting');
  return res.json();
}

/**
 * The official ACP registry's agents — the ids acp-gateway accepts — for the
 * launch forms' agent list.
 *
 * Always resolves, like `fetchAcpAgents`: a registry the server could not
 * reach comes back as `{ agents: [] }`.
 */
export async function fetchAcpRegistryAgents() {
  const res = await apiFetch(`${API_BASE_URL}/acp-registry/agents`);
  if (!res.ok) return { agents: [] };
  return res.json();
}

/**
 * The models one acp-gateway agent supports, for the same autocomplete once
 * an agent has been chosen.
 *
 * Needs a workspace because the gateway needs a real `.mcp.json` to find in
 * its working directory — a workspace with no folder set, or one nothing has
 * ever launched from yet, answers `{ agent, models: [] }` the same as any
 * other reason this could come back empty. This call alone can take a while:
 * the gateway fetches the agent's own package on a cold cache before it can
 * report anything.
 */
export async function fetchAcpModels(workspaceId, machineId, agent) {
  const params = new URLSearchParams({ machineId, agent });
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/acp-models?${params}`);
  if (!res.ok) return { agent, models: [] };
  return res.json();
}

/**
 * The ways an agent can be signed in on a machine from here, at most two:
 * `{ agent, ways: [{ id, kind: 'link' | 'key', name, keyLabel, keyLink, saved }] }`.
 * A `link` way runs the agent's own login on the machine and is finished in
 * this browser; a `key` way keeps an API key on the machine. Throws the
 * server's reason for a machine that is offline or whose agentrqd is too old.
 */
export async function fetchAgentSignIn(machineId, agent) {
  const params = new URLSearchParams({ agent });
  const res = await apiFetch(`${API_BASE_URL}/machines/${machineId}/agent-sign-in?${params}`);
  if (!res.ok) throw await responseError(res, 'Could not ask the machine how the agent signs in');
  return res.json();
}

/**
 * Start a `link` way: the machine runs the agent's own login in a session,
 * whose output carries the link and whose input takes the code back.
 */
export async function startAgentSignIn(workspaceId, { machineId, agent, way, allowUnverified = false, cols = 0, rows = 0 }) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/agent/sign-in`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ machineId, agent, way, allowUnverified, cols, rows })
  });
  if (!res.ok) throw await responseError(res, 'Could not start the sign-in');
  return res.json();
}

/**
 * Keep an API key for an agent on a machine, or remove it with an empty key,
 * answering the ways as they now stand. The server passes it on and keeps
 * nothing.
 */
export async function saveAgentKey(machineId, { agent, way, key }) {
  const res = await apiFetch(`${API_BASE_URL}/machines/${machineId}/agent-sign-in/key`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ agent, way, key })
  });
  if (!res.ok) throw await responseError(res, 'Could not save the key');
  return res.json();
}

/**
 * Ask the daemon to end a session.
 *
 * Answers 202 for the same reason as launching: the daemon reports what
 * actually happened, and a UI that marked the session dead on its own would be
 * a kill switch that lies about having worked.
 */
export async function killSession(sessionId) {
  const res = await apiFetch(`${API_BASE_URL}/sessions/${sessionId}`, { method: 'DELETE' });
  if (!res.ok) {
    const body = await res.json().catch(() => null);
    throw new Error(body?.error?.message || body?.error || 'Failed to stop the session');
  }
  return true;
}

/** Types Esc into a session's terminal, as a person at it would. */
export async function interruptSession(sessionId) {
  const res = await apiFetch(`${API_BASE_URL}/sessions/${sessionId}/interrupt`, { method: 'POST' });
  if (!res.ok) {
    const body = await res.json().catch(() => null);
    throw new Error(body?.error?.message || body?.error || 'Failed to interrupt the agent');
  }
}

/**
 * Stop a session's agent and start it again in its place.
 *
 * One call, so the server knows it is a restart: it takes no new place under a
 * limit on how many agents run, and whatever would refuse the start does so
 * before anything is stopped. Answers once the old agent has ended, with the
 * new session.
 */
export async function restartSession(sessionId, size = {}) {
  const res = await apiFetch(`${API_BASE_URL}/sessions/${sessionId}/restart`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(size),
  });
  const body = await res.json().catch(() => null);
  if (!res.ok) throw new Error(body?.error?.message || body?.error || 'Failed to restart the session');
  return body;
}

/**
 * Where the server actually is.
 *
 * Almost nothing needs this — the API is addressed with same-origin relative
 * URLs, which is what makes the desktop build work at all. The two callers
 * that do need it need it for the same reason: they are producing something
 * that has to reach the server from *outside* the renderer. The desktop app's
 * page is served from `app://`, so its own origin is not an address anything
 * else can use, and the shell is asked instead.
 *
 * Async because asking the shell is IPC.
 */
export async function serverOrigin() {
  if (window.agentrq?.connection?.get) {
    const { serverUrl } = (await window.agentrq.connection.get()) || {};
    if (serverUrl) return new URL(serverUrl).origin;
  }
  return window.location.origin;
}

/**
 * A credential for one terminal socket, good for about a minute.
 *
 * The socket cannot use the `at` cookie in every build that has one, which is
 * why this exists. Every other call in this module is a same-origin relative
 * URL, and that is what lets the desktop app forward it through its `app://`
 * handler with the cookie attached in the main process. A WebSocket cannot be
 * forwarded that way — a custom scheme's handler never sees an upgrade — so the
 * socket's URL is necessarily absolute, its upgrade is a cross-site request,
 * and the browser withholds a SameSite=Lax cookie from it. The desktop
 * terminal therefore never connected at all.
 *
 * This request *is* relative, so it is forwarded like everything else and the
 * cookie is applied where it works. The ticket it returns is something the
 * page can hand to the socket explicitly.
 */
export async function terminalTicket(sessionId) {
  const res = await apiFetch(`${API_BASE_URL}/sessions/${sessionId}/terminal/ticket`, { method: 'POST' });
  if (!res.ok) {
    throw new Error('Could not get permission to watch that terminal');
  }
  const { ticket } = await res.json();
  if (!ticket) throw new Error('Could not get permission to watch that terminal');
  return ticket;
}

/**
 * The WebSocket a terminal session is watched over.
 *
 * This is one of the two **absolute** URLs in the frontend, and a deliberate
 * exception to the rule in AGENTS.md rather than an oversight: the desktop
 * app's `app://` handler — which forwards every other API call to the
 * configured server — does not intercept WebSockets, so a relative URL would
 * resolve to `app://` and simply fail to open.
 *
 * Call this again for every connection attempt rather than keeping the answer.
 * The ticket in it expires in about a minute, so a URL held across a reconnect
 * an hour later is one the server will refuse — and the whole point of the
 * short lifetime is that nothing reuses one.
 */
export async function terminalSocketUrl(sessionId) {
  const url = new URL(`${API_BASE_URL}/sessions/${sessionId}/terminal`, await serverOrigin());
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
  url.searchParams.set('ticket', await terminalTicket(sessionId));
  return url.toString();
}

export function getAttachmentUrl(workspaceId, taskId, attachmentId) {
  return `${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/attachments/${attachmentId}`;
}

export async function getWorkspaceToken(id) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${id}/token`);
  if (!res.ok) throw new Error('Failed to fetch workspace token');
  return res.json();
}

export async function unarchiveWorkspace(id) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${id}/unarchive`, { method: 'POST' });
  if (!res.ok) throw new Error('Failed to unarchive workspace');
  return true;
}

export async function updateWorkspace(id, workspace) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${id}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ workspace })
  });
  if (!res.ok) throw await refusal(res, 'Failed to update workspace');
  return res.json();
}

export async function replyToTask(workspaceId, taskId, text, attachments = []) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/reply`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ reply: { text, attachments } })
  });
  if (!res.ok) throw new Error('Failed to send reply');
  return res.json();
}

// messageId is the card that was answered, and says which request. requestId is
// for a server from before it did: agents use that id again.
export async function sendPermissionVerdict(workspaceId, taskId, requestId, behavior, messageId) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/permission`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ messageId, requestId, behavior })
  });
  if (!res.ok) throw await refusal(res, 'Failed to send verdict');
  return res;
}

/**
 * Ask the workspace's connected agent to switch to a different model.
 *
 * Answers 202 rather than 200: the agent has been asked, and only its own next
 * models notification — which arrives over the event stream — says whether it
 * switched. Callers must not treat this resolving as the model having changed.
 * `agent`, the id of one of the workspace's `agents`, names which to switch
 * when several are attached; left out, the first that offers a choice.
 */
export async function setAgentModel(workspaceId, modelId, agent) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/agent/model`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(agent ? { modelId, agent } : { modelId })
  });
  if (!res.ok) {
    // The server says why it refused — most usefully that the connected agent
    // cannot be told to switch, or that it never offered this model — and that
    // reason is worth more than "failed".
    const body = await res.json().catch(() => null);
    throw new Error(body?.error?.message || body?.error || 'Failed to change the model');
  }
  return res.json();
}

/**
 * Ask the workspace's connected agent to switch reasoning level. Like the model
 * switch, resolving means asked: the agent's next report says whether it did.
 * `agent` names which agent, as for the model.
 */
/** Asks a native ACP agent to switch its session to one of the modes it offers. */
export async function setAgentMode(workspaceId, mode, agent) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/agent/mode`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(agent ? { mode, agent } : { mode })
  });
  if (!res.ok) {
    const body = await res.json().catch(() => null);
    throw new Error(body?.error?.message || body?.error || 'Failed to change the mode');
  }
  return res.json();
}

export async function setAgentEffort(workspaceId, effort, agent) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/agent/effort`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(agent ? { effort, agent } : { effort })
  });
  if (!res.ok) {
    const body = await res.json().catch(() => null);
    throw new Error(body?.error?.message || body?.error || 'Failed to change the reasoning level');
  }
  return res.json();
}

export async function stopTask(workspaceId, taskId, { keepWaiting } = {}) {
  // Send Now has a route of its own: an older server must not read it as a Stop.
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/${keepWaiting ? 'end-turn' : 'stop'}`, { method: 'POST' });
  if (!res.ok) {
    // The server says why when it refuses — most usefully that whatever is
    // connected has no stop — and that reason is worth more than "failed".
    const body = await res.json().catch(() => null);
    throw Object.assign(new Error(body?.error?.message || body?.error || 'Failed to stop the task'), { status: res.status });
  }
  return res.json();
}

// Sends the agent a message a Stop left undelivered.
export async function sendHeldMessage(workspaceId, taskId, messageId) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/messages/${messageId}/send`, {
    method: 'POST'
  });
  if (!res.ok) {
    const body = await res.json().catch(() => null);
    throw new Error(body?.error?.message || body?.error || 'Failed to send the message');
  }
  return res.json();
}

export async function respondToElicitation(workspaceId, taskId, requestId, action, content) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/elicitation`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ requestId, action, content })
  });
  if (!res.ok) {
    // The server says why — most usefully that nobody is waiting for the
    // answer any more — and that reason is worth more than "failed".
    const body = await res.json().catch(() => null);
    const err = new Error(body?.error?.message || body?.error || 'Failed to send response');
    // Nobody was waiting, and the question was past its deadline: the server
    // closed it instead.
    err.closed = !!body?.closed;
    throw err;
  }
  return res;
}
// sendA2uiAction answers an agent's card with a click on one of its Buttons:
// {messageId, surfaceId, name, sourceComponentId, context, userMessage,
// dataModel}, the last what the person picked, which the answered card shows. The
// server posts it as the person's reply; a card already answered is refused
// with 409, which the error's status carries.
export async function sendA2uiAction(workspaceId, taskId, action) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/a2ui/actions`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(action),
  });
  if (!res.ok) {
    const err = await refusal(res, 'Failed to send the answer');
    err.status = res.status;
    throw err;
  }
  return res.json();
}
/** A task's chosen agent, model, effort and mode as the API names them; none for no choice. */
function chosenFields(choice) {
  if (!choice?.agent) return {};
  return { chosenAgent: choice.agent, chosenModel: choice.model || '', chosenEffort: choice.effort || '', chosenMode: choice.mode || '' };
}

// choice replaces the { agent, model, effort } the task's runs are on; none clears it.
// With `changed`, only the fields it names are sent ('choice' being the chosen
// agent), for a server that keeps the rest.
export async function updateScheduledTask(workspaceId, taskId, title, body, assignee, cronSchedule, allowAllCommands, clearContext = false, choice = null, changed) {
  const fields = { title, body, assignee, cronSchedule, allowAllCommands, clearContext };
  const task = changed ? {} : { ...fields, ...chosenFields(choice) };
  for (const key of changed ?? []) {
    if (key === 'choice') Object.assign(task, { chosenAgent: '', chosenModel: '', chosenEffort: '', chosenMode: '' }, chosenFields(choice));
    else task[key] = fields[key];
  }
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/scheduled`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(changed ? { keepOmitted: true, task } : { task })
  });
  if (!res.ok) throw await refusal(res, 'Failed to update scheduled task');
  return res.json();
}

export async function fetchTaskCounts(workspaceId, { withForks } = {}) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/counts${withForks ? '?withForks=true' : ''}`);
  if (!res.ok) throw readError(res, 'Failed to fetch task counts');
  return res.json();
}

export async function fetchWorkspaceStats(id, range = '7d', from = 0, to = 0) {
  const params = new URLSearchParams();
  params.append('range', range);
  if (from) params.append('from', from);
  if (to) params.append('to', to);
  
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${id}/stats?${params.toString()}`);
  if (!res.ok) throw new Error('Failed to fetch workspace stats');
  return res.json();
}

// The same statistics as fetchWorkspaceStats, summed across every workspace the
// signed-in user owns, plus a per-workspace breakdown. There is no id to pass:
// the scope is the session.
export async function fetchUserStats(range = '7d', from = 0, to = 0) {
  const params = new URLSearchParams();
  params.append('range', range);
  if (from) params.append('from', from);
  if (to) params.append('to', to);

  const res = await apiFetch(`${API_BASE_URL}/stats?${params.toString()}`);
  if (!res.ok) throw new Error('Failed to fetch account stats');
  return res.json();
}

function taskLatencyParams(range, from, to, aggregate) {
  const params = new URLSearchParams({ range, aggregate });
  if (from) params.append('from', from);
  if (to) params.append('to', to);
  return params.toString();
}

// How long a workspace's closed tasks took over a range — start to close,
// worked, blocked and needing input, in seconds — per bucket and in total, as
// the p50, min or max.
export async function fetchWorkspaceTaskLatency(id, range = '7d', from = 0, to = 0, aggregate = 'p50') {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${id}/stats/latency?${taskLatencyParams(range, from, to, aggregate)}`);
  if (!res.ok) throw new Error('Failed to fetch task latency');
  return res.json();
}

// fetchWorkspaceTaskLatency across every workspace the signed-in user owns.
export async function fetchUserTaskLatency(range = '7d', from = 0, to = 0, aggregate = 'p50') {
  const res = await apiFetch(`${API_BASE_URL}/stats/latency?${taskLatencyParams(range, from, to, aggregate)}`);
  if (!res.ok) throw new Error('Failed to fetch account task latency');
  return res.json();
}

export async function setWorkspaceSlackChannel(id, channelId, channelName) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${id}/slack`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ channelId, channelName })
  });
  if (!res.ok) throw await responseError(res, 'Failed to set workspace Slack channel');
  return res.json();
}

// Finishes a connect with what Slack sent back to /slack/callback.
export async function connectSlack(id, code, state) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${encodeURIComponent(id)}/slack`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ code, state }),
  });
  if (!res.ok) {
    throw Object.assign(await refusal(res, 'Slack did not finish the connection. Choose Add to Slack to try again.'), { status: res.status });
  }
  return true;
}

export async function removeWorkspaceSlackChannel(id) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${id}/slack`, {
    method: 'DELETE'
  });
  if (!res.ok) throw new Error('Failed to remove workspace Slack channel');
  return true;
}

// A workspace's memories, as the settings screen lists them. The content is
// deliberately absent here — each memory is up to 16 KiB, and the list only
// needs names and sizes.
export async function fetchWorkspaceMemories(workspaceId) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/memories`);
  if (!res.ok) throw new Error('Failed to fetch workspace memories');
  return res.json();
}

export async function getWorkspaceMemory(workspaceId, name) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/memories/${encodeURIComponent(name)}`);
  if (!res.ok) throw new Error('Failed to fetch memory');
  return res.json();
}

// Presets: messages the composer puts in place of #name. A workspace's and
// the account's own share these, each under its own base URL.
async function listPresets(base) {
  const res = await apiFetch(base);
  if (!res.ok) throw new Error('Failed to fetch presets');
  return res.json();
}

// Refused with the server's sentence: a name taken, unusable, or a body too
// long.
async function createPreset(base, name, body) {
  const res = await apiFetch(base, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name, body }),
  });
  if (!res.ok) {
    const data = await res.json().catch(() => ({}));
    throw new Error(data?.error?.message || 'Failed to save preset');
  }
  return res.json();
}

// Gives the preset called name a new name and body. Refused with the
// server's sentence, as createPreset is.
async function updatePreset(base, name, newName, body) {
  const res = await apiFetch(`${base}/${encodeURIComponent(name)}`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name: newName, body }),
  });
  if (!res.ok) {
    const data = await res.json().catch(() => ({}));
    throw new Error(data?.error?.message || 'Failed to save preset');
  }
  return res.json();
}

async function deletePreset(base, name) {
  const res = await apiFetch(`${base}/${encodeURIComponent(name)}`, {
    method: 'DELETE',
  });
  if (!res.ok) throw new Error('Failed to remove preset');
  return true;
}

const workspacePresets = (workspaceId) => `${API_BASE_URL}/workspaces/${workspaceId}/presets`;
const ACCOUNT_PRESETS = `${API_BASE_URL}/account/presets`;

// A workspace's presets. A fork has its parent's.
export function listWorkspacePresets(workspaceId) {
  return listPresets(workspacePresets(workspaceId));
}

export function createWorkspacePreset(workspaceId, name, body) {
  return createPreset(workspacePresets(workspaceId), name, body);
}

export function updateWorkspacePreset(workspaceId, name, newName, body) {
  return updatePreset(workspacePresets(workspaceId), name, newName, body);
}

export function deleteWorkspacePreset(workspaceId, name) {
  return deletePreset(workspacePresets(workspaceId), name);
}

// The account's own presets, offered in every workspace. Where a workspace
// has one of the same name, the workspace's wins.
export function listAccountPresets() {
  return listPresets(ACCOUNT_PRESETS);
}

export function createAccountPreset(name, body) {
  return createPreset(ACCOUNT_PRESETS, name, body);
}

export function updateAccountPreset(name, newName, body) {
  return updatePreset(ACCOUNT_PRESETS, name, newName, body);
}

export function deleteAccountPreset(name) {
  return deletePreset(ACCOUNT_PRESETS, name);
}

// The settings that hold in every workspace of the account, in groups:
// { display: { timeFormat } }, which is 'browser', '12h' or '24h'.
export async function fetchAccountSettings() {
  const res = await apiFetch(`${API_BASE_URL}/account/settings`);
  if (!res.ok) throw Object.assign(new Error('Failed to fetch account settings'), { status: res.status });
  return res.json();
}

// Saves the fields it is sent, as { display: { timeFormat: '12h' } }; a group
// or field left out keeps its value. Answers them all. Refused with the
// server's sentence.
export async function updateAccountSettings(settings) {
  const res = await apiFetch(`${API_BASE_URL}/account/settings`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(settings),
  });
  if (!res.ok) {
    const data = await res.json().catch(() => ({}));
    throw new Error(data?.error?.message || 'Failed to save account settings');
  }
  return res.json();
}

// What an import would not take of an exported file: sentences, none when it
// takes it all.
function exportNotes(res) {
  try {
    return JSON.parse(res.headers.get('X-Agentrq-Export-Notes')) ?? [];
  } catch {
    return [];
  }
}

async function exportFile(path, filename) {
  const res = await apiFetch(`${API_BASE_URL}${path}`);
  if (!res.ok) {
    const err = await responseError(res, 'Failed to export your data');
    // A server up to v0.35.1 says it in a Retry-After instead.
    const wait = Number(res.headers.get('Retry-After'));
    if (!err.retryAt && res.status === 429 && wait > 0) err.retryAt = new Date(Date.now() + wait * 1000);
    throw err;
  }
  const named = /filename="([^"]+)"/.exec(res.headers.get('Content-Disposition') || '');
  return { blob: await res.blob(), filename: named?.[1] || filename, notes: exportNotes(res) };
}

// Everything the account owns, as the gzipped JSON file the server names:
// { blob, filename, notes }, notes what to know of it, each { text, link,
// linkText }. Read through the session like every other call, so it
// downloads in the desktop app too, where a plain link carries no cookie.
// Past the server's daily cap the error carries `retryAt`, a Date.
export async function exportAccountData() {
  return exportFile('/account/export', 'agentrq-export.json.gz');
}

// Where an add-on's own kind of file is exported and imported, such as a
// team's: of is the thing's id, '' for one the import makes.
const dataFilePath = (kind, what, of) => `/data/${encodeURIComponent(kind)}/${what}${of ? `?of=${encodeURIComponent(of)}` : ''}`;

// exportAccountData of an add-on's own kind of file.
export async function exportDataFile(kind, of) {
  return exportFile(dataFilePath(kind, 'export', of), `agentrq-${kind}.json.gz`);
}

// The most an import's file may be on a server that does not say: the default
// of one that does.
const IMPORT_MAX_UPLOAD = 16 * 1024 * 1024;
export const IMPORT_TOO_LARGE = 'This file is larger than this server takes. Write to the people who run it: they can let it take larger ones';

// Sends file, the .json.gz Export my data downloads, as it is, for the server
// to check: { status: 'checked', counts }, where counts says what it would
// bring in, how many records it leaves as they are (`unchanged`) and why it
// leaves out each of `skipped`; `notes` say what to know before. With confirm, once the person approved that,
// and the `approval` it was answered with,
// the server checks it again and imports it in the background: { id, status:
// 'queued' }. A refusal carries every reason the file has (`reasons`), and,
// when it may be tried again later, when (`retryAt`).
export async function importAccountData(file, options) {
  return sendApproval('/account/import', file, options);
}

// importAccountData of an add-on's own kind of file, into of.
export async function importDataFile(kind, of, file, options) {
  return sendApproval(dataFilePath(kind, 'import', of), file, options);
}

// One text of a checked file that was too long for the check's answer: the one
// at that place in counts.agentTexts. The file is sent again, as the server
// kept nothing of it.
export async function importAccountText(file, { at, approval }) {
  return (await sendImport('/account/import', file, { text: at, approval })).text;
}

// importAccountText of an add-on's own kind of file.
export async function importDataFileText(kind, of, file, { at, approval }) {
  return (await sendImport(dataFilePath(kind, 'import', of), file, { text: at, approval })).text;
}

async function sendApproval(path, file, { confirm = false, approval = '' } = {}) {
  return (await sendImport(path, file, confirm ? { confirm, approval } : {})).import;
}

async function sendImport(path, file, query) {
  const search = new URLSearchParams(query).toString();
  const res = await apiFetch(`${API_BASE_URL}${path}${search && `${path.includes('?') ? '&' : '?'}${search}`}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/gzip' },
    body: file,
  });
  const body = await res.json().catch(() => null);
  if (res.ok) return body;
  // A proxy in front may refuse the size itself, with no words of ours.
  const err = new Error(body?.error?.message || (res.status === 413 ? IMPORT_TOO_LARGE : 'Failed to import your data'));
  if (body?.error?.retryAt) err.retryAt = new Date(body.error.retryAt);
  throw Object.assign(err, { status: res.status, reasons: body?.error?.reasons ?? [] });
}

// { last, maxBytes }: the account's newest import, null for none, as { id,
// status, createdAt, finishedAt, counts, reasons }, and the most a file may be.
export async function getAccountImport() {
  return lastImport('/account/import');
}

// getAccountImport of an add-on's own kind of file, the newest into of.
export async function getDataFileImport(kind, of) {
  return lastImport(dataFilePath(kind, 'import', of));
}

// Fetches no more files for the account's imports; those that are in stay.
// Answers what getAccountImport does, whose last.files say how far they are.
export async function stopAccountImportFiles() {
  return answeredImport(await apiFetch(`${API_BASE_URL}/account/import/files/stop`, { method: 'POST' }), 'Failed to stop fetching the files');
}

async function lastImport(path) {
  return answeredImport(await apiFetch(`${API_BASE_URL}${path}`), 'Failed to read your import');
}

async function answeredImport(res, failed) {
  if (!res.ok) throw await refusal(res, failed);
  const body = await res.json();
  return { last: body.import, maxBytes: body.maxBytes ?? IMPORT_MAX_UPLOAD };
}

// What people who left the account had waiting, for its admins:
// { tasks, total }, the longest paused first.
export async function fetchPausedTasks() {
  const res = await apiFetch(`${API_BASE_URL}/account/paused-tasks`);
  if (!res.ok) throw await refusal(res, 'Failed to load the paused work');
  return res.json();
}

// Starts paused tasks again, as the signed-in person's from then on: the ids
// given, or all of them. Answers { started }, the ids that were.
export async function startPausedTasks({ taskIds, all } = {}) {
  const res = await apiFetch(`${API_BASE_URL}/account/paused-tasks/start`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(all ? { all: true } : { taskIds }),
  });
  if (!res.ok) throw await refusal(res, 'Failed to start the paused work');
  return res.json();
}

// The paused event triggers and workflow steps, what an agent made that nobody
// is known for, and, once somebody has left, the hook addresses and Slack
// channels: { paused, agentMade, hooks, slackChannels, leftUserIds }. A server without the
// route has none of them, and an older one sends no leftUserIds.
export async function fetchPausedWork() {
  const res = await apiFetch(`${API_BASE_URL}/account/paused-work`);
  if (res.status === 404) return { paused: [], total: 0, agentMade: [], hooks: [], slackChannels: [], leftUserIds: [] };
  if (!res.ok) throw await refusal(res, 'Failed to load the paused work');
  return { leftUserIds: [], ...(await res.json()) };
}

// Starts paused triggers and steps again, as the signed-in person's from then
// on: the ids given, or all of them. Answers { started }, the ids that were.
export async function startPausedWork({ triggerIds, stepIds, all } = {}) {
  const res = await apiFetch(`${API_BASE_URL}/account/paused-work/start`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(all ? { all: true } : { triggerIds, stepIds }),
  });
  if (!res.ok) throw await refusal(res, 'Failed to start the paused work');
  return res.json();
}

// Deletes the account with everything it owns, for good. `confirmation` is what
// the person typed, which the server checks too. Every session of the account
// stops working, this one included.
export async function deleteAccount(confirmation) {
  const res = await apiFetch(`${API_BASE_URL}/account`, {
    method: 'DELETE',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ confirmation }),
  });
  if (!res.ok) throw await responseError(res, 'Failed to delete your account');
}

// Skills belong to the account. Read through a workspace, each also says
// whether it is on there (`workspaceEnabled`).
// A skill's name is one URL segment and a file's path several, each encoded on
// its own so its slashes stay separators.
const accountSkillPath = (name) => `${API_BASE_URL}/skills/${encodeURIComponent(name)}`;
const skillPath = (workspaceId, name) => `${API_BASE_URL}/workspaces/${workspaceId}/skills/${encodeURIComponent(name)}`;
export const encodePath = (path) => String(path).split('/').map(encodeURIComponent).join('/');

// A refusal from the skills API says what was wrong — a bad link, a name
// taken — and is worth showing as it is.
// The status travels with it, so a missing skill can be told from a failure.
async function skillError(res, fallback) {
  return Object.assign(await responseError(res, fallback), { status: res.status });
}

// q (at least 3 characters) matches a skill's name or description; with no
// limit every match comes back. The answer carries `total` either way.
function skillQuery({ q, limit, offset } = {}) {
  const params = new URLSearchParams();
  if (q) params.set('q', q);
  if (limit) params.set('limit', limit);
  if (offset) params.set('offset', offset);
  const query = params.toString();
  return query ? `?${query}` : '';
}

export async function searchSkills(options) {
  const res = await apiFetch(`${API_BASE_URL}/skills${skillQuery(options)}`);
  if (!res.ok) throw await skillError(res, 'Failed to fetch skills');
  return res.json();
}

export async function getSkill(name) {
  const res = await apiFetch(accountSkillPath(name));
  if (!res.ok) throw await skillError(res, 'Failed to fetch skill');
  return res.json();
}

export async function getSkillFile(name, path) {
  const res = await apiFetch(`${accountSkillPath(name)}/files/${encodePath(path)}`);
  if (!res.ok) throw await skillError(res, 'Failed to fetch skill file');
  return res.json();
}

// `skills` names the skills to import by their directory, as the `candidates`
// of a listing or of a repository too large to import whole give them;
// `workspaceIds` are the workspaces to turn them on in. With `list`, nothing is
// imported: the repository's skills come back as `candidates`, with
// `tooLarge` when an import of it must name them. `onProgress`, when given, is
// told `{ done, total }` as the import's files are stored.
export async function importSkills(url, overwrite = false, skills = [], workspaceIds = [], list = false, onProgress = undefined) {
  const body = { url, overwrite };
  if (skills?.length) body.skills = skills;
  if (workspaceIds?.length) body.workspaceIds = workspaceIds;
  if (list) body.list = true;
  const res = await postImport(`${API_BASE_URL}/skills/import`, body, onProgress);
  if (!res.ok) throw await skillError(res, 'Failed to import skills');
  return res.json();
}

// postImport asks for an import. With onProgress the server streams the
// import's progress, `progress` events of { done, total }, and ends with a
// `result` event, { status, body }: the answer is made of it, as plain JSON
// would have given it. A refusal before the import starts comes as JSON.
export async function postImport(url, body, onProgress) {
  const headers = { 'Content-Type': 'application/json' };
  if (onProgress) headers.Accept = 'text/event-stream';
  const res = await apiFetch(url, { method: 'POST', headers, body: JSON.stringify(body) });
  if (!onProgress || !String(res.headers.get('Content-Type')).startsWith('text/event-stream')) return res;
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffered = '';
  let result = null;
  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    buffered += decoder.decode(value, { stream: true });
    let end;
    while ((end = buffered.indexOf('\n\n')) >= 0) {
      const [event, data] = buffered.slice(0, end).split('\n');
      buffered = buffered.slice(end + 2);
      const parsed = JSON.parse(data.slice('data: '.length));
      if (event === 'event: progress') onProgress(parsed);
      else result = parsed;
    }
  }
  if (!result) throw new Error('The import was cut off before it finished. It may still complete: look for the skills again in a moment.');
  return new Response(JSON.stringify(result.body), { status: result.status, headers: { 'Content-Type': 'application/json' } });
}

// The GitLab host skills are imported from and, when the server's GitLab
// application is set up, where to connect and the GitLab account connected:
// { host, enabled, authorizeUrl?, username? }.
export async function getGitLabConnection() {
  const res = await apiFetch(`${API_BASE_URL}/gitlab`);
  if (!res.ok) throw await skillError(res, 'Failed to fetch the GitLab connection');
  return res.json();
}

// Finishes a connect with what GitLab sent back to /gitlab/callback.
export async function connectGitLab(code, state) {
  const res = await apiFetch(`${API_BASE_URL}/gitlab/connection`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ code, state }),
  });
  if (!res.ok) throw await skillError(res, 'Failed to connect GitLab');
  return res.json();
}

// Forgets the account's GitLab connection, and revokes it on GitLab.
export async function disconnectGitLab() {
  const res = await apiFetch(`${API_BASE_URL}/gitlab/connection`, { method: 'DELETE' });
  if (!res.ok) throw await skillError(res, 'Failed to disconnect GitLab');
  return true;
}

// Where a workspace's skills and memory are pushed, on GitHub or GitLab, and
// how the last push went: { enabled, provider?, repo?, branch?, lastSyncedAt?,
// lastCommit?, lastUrl?, lastError? }. With { repositories: true }, also the
// repositories your connections can push to: repositories [{ provider, repo }].
export async function getGitSync(workspaceId, { repositories = false } = {}) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${encodeURIComponent(workspaceId)}/git-sync${repositories ? '?repositories=true' : ''}`);
  if (!res.ok) throw await skillError(res, 'Failed to fetch the git sync');
  return res.json();
}

// Pushes the workspace's skills and memory to a branch, now and on every
// change; answers the sync after its first push.
export async function saveGitSync(workspaceId, { provider, repo, branch }) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${encodeURIComponent(workspaceId)}/git-sync`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ provider, repo, branch }),
  });
  if (!res.ok) throw await skillError(res, 'Failed to save the git sync');
  return res.json();
}

// Stops pushing; the branch keeps what it has.
export async function deleteGitSync(workspaceId) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${encodeURIComponent(workspaceId)}/git-sync`, { method: 'DELETE' });
  if (!res.ok) throw await skillError(res, 'Failed to stop the git sync');
  return true;
}

// Whether the server's GitHub App is offered, where to install it, and the
// GitHub accounts this account imports private skills from through it.
export async function getGitHubConnection() {
  const res = await apiFetch(`${API_BASE_URL}/github`);
  if (!res.ok) throw await skillError(res, 'Failed to fetch the GitHub connection');
  return res.json();
}

// Finishes a connect with what GitHub sent back to /github/callback.
export async function connectGitHub(code, state) {
  const res = await apiFetch(`${API_BASE_URL}/github/installations`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ code, state }),
  });
  if (!res.ok) throw await skillError(res, 'Failed to connect GitHub');
  return res.json();
}

// Stops importing through one installation; the app stays installed on GitHub.
export async function disconnectGitHub(installationId) {
  const res = await apiFetch(`${API_BASE_URL}/github/installations/${encodeURIComponent(installationId)}`, { method: 'DELETE' });
  if (!res.ok) throw await skillError(res, 'Failed to disconnect GitHub');
  return true;
}

// Deletes it from the account, so every workspace loses it.
export async function deleteSkill(name) {
  const res = await apiFetch(accountSkillPath(name), { method: 'DELETE' });
  if (!res.ok) throw await skillError(res, 'Failed to delete skill');
  return true;
}

// The account-wide switch: off, no workspace's agents see the skill, whichever
// workspaces it is on in.
export async function setSkillEnabled(name, enabled) {
  const res = await apiFetch(accountSkillPath(name), {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ enabled: !!enabled }),
  });
  if (!res.ok) throw await skillError(res, enabled ? 'Failed to turn skill on' : 'Failed to turn skill off');
  return res.json();
}

// Every skill of the account, each with whether it is on in this workspace.
export async function searchWorkspaceSkills(workspaceId, options) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/skills${skillQuery(options)}`);
  if (!res.ok) throw await skillError(res, 'Failed to fetch workspace skills');
  return res.json();
}

export async function getWorkspaceSkill(workspaceId, name) {
  const res = await apiFetch(skillPath(workspaceId, name));
  if (!res.ok) throw await skillError(res, 'Failed to fetch skill');
  return res.json();
}

export async function getWorkspaceSkillFile(workspaceId, name, path) {
  const res = await apiFetch(`${skillPath(workspaceId, name)}/files/${encodePath(path)}`);
  if (!res.ok) throw await skillError(res, 'Failed to fetch skill file');
  return res.json();
}

// Turns a skill on or off in one workspace; its agents see it only while this
// and the account-wide switch are both on. A fork's switch is its parent's.
export async function setWorkspaceSkillEnabled(workspaceId, name, enabled) {
  const res = await apiFetch(skillPath(workspaceId, name), {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ enabled: !!enabled }),
  });
  if (!res.ok) throw await skillError(res, enabled ? 'Failed to turn skill on' : 'Failed to turn skill off');
  return res.json();
}

// The Pano: markdown docs every workspace of the account reads and writes,
// and the person too. What the person writes is recorded as theirs, not a
// workspace's. A refusal says what was wrong — a file not linked from the
// markdown, a title too long — and is shown as it is, like a skill's.
const panoPath = (id) => `${API_BASE_URL}/pano${id ? `/${encodeURIComponent(id)}` : ''}`;
const panoError = skillError;

// The signed-in route to a doc's file: its public link may be on another
// origin, where the page cannot read it.
export function getPanoFileUrl(docId, fileId) {
  return `${panoPath(docId)}/files/${encodeURIComponent(fileId)}`;
}

export async function listPanoDocs() {
  const res = await apiFetch(panoPath());
  if (!res.ok) throw await panoError(res, 'Failed to fetch the Pano');
  return res.json();
}

export async function getPanoDoc(id) {
  const res = await apiFetch(panoPath(id));
  if (!res.ok) throw await panoError(res, 'Failed to fetch the Pano doc');
  return res.json();
}

// `files` are linked files, `{ filename, mimeType, data }` with data base64:
// each must be linked from the markdown by its filename. A `ttlDays` of 0,
// or no `color`, keeps the doc's own: the server's default and yellow for a new doc.
// Replacing a doc sends the `version` it was read at; the server refuses (409)
// a write on a doc that has changed since.
function panoDocBody({ title, markdown, ttlDays, color, files, version }) {
  return JSON.stringify({ version: version || 0, title, markdown, ttlDays: ttlDays || 0, color: color || '', files: files || [] });
}

export async function createPanoDoc(doc) {
  const res = await apiFetch(panoPath(), {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: panoDocBody(doc),
  });
  if (!res.ok) throw await panoError(res, 'Failed to create the Pano doc');
  return res.json();
}

export async function updatePanoDoc(id, doc) {
  const res = await apiFetch(panoPath(id), {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: panoDocBody(doc),
  });
  if (!res.ok) throw await panoError(res, 'Failed to save the Pano doc');
  return res.json();
}

export async function deletePanoDoc(id) {
  const res = await apiFetch(panoPath(id), { method: 'DELETE' });
  if (!res.ok) throw await panoError(res, 'Failed to delete the Pano doc');
  return true;
}

export async function addPanoComment(id, body) {
  const res = await apiFetch(`${panoPath(id)}/comments`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ body }),
  });
  if (!res.ok) throw await panoError(res, 'Failed to comment on the Pano doc');
  return res.json();
}

// Attachments are listed with the doc and need no link from its markdown.
export async function attachPanoFiles(id, files) {
  const res = await apiFetch(`${panoPath(id)}/attachments`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ files: files || [] }),
  });
  if (!res.ok) throw await panoError(res, 'Failed to attach files to the Pano doc');
  return res.json();
}

export async function fetchGlobalTaskStats() {
  const res = await apiFetch(`${API_BASE_URL}/tasks/stats`);
  if (!res.ok) throw readError(res, 'Failed to fetch global task stats');
  return res.json();
}

// Every workspace's task counts and first few Active tasks, in one call: what
// the sidebar says of each workspace.
export async function fetchTaskOverview() {
  const res = await apiFetch(`${API_BASE_URL}/tasks/overview`);
  if (!res.ok) throw readError(res, 'Failed to fetch the task overview');
  return res.json();
}

export async function fetchEvents() {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 10000);
  try {
    const res = await apiFetch(`${API_BASE_URL}/events`, { signal: controller.signal });
    if (!res.ok) throw readError(res, 'Failed to fetch events');
    return res.json();
  } finally {
    clearTimeout(timer);
  }
}

export async function createEvent(name, payloadGuidelines) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 10000);
  try {
    const res = await apiFetch(`${API_BASE_URL}/events`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name, payloadGuidelines }),
      signal: controller.signal
    });
    if (!res.ok) {
      const body = await res.json().catch(() => ({}));
      throw new Error(body.error?.message || body.error || `Failed to create event (${res.status})`);
    }
    return res.json();
  } finally {
    clearTimeout(timer);
  }
}

export async function getEvent(id) {
  const res = await apiFetch(`${API_BASE_URL}/events/${id}`);
  if (!res.ok) throw new Error('Failed to fetch event');
  return res.json();
}

export async function updateEvent(id, payloadGuidelines) {
  const res = await apiFetch(`${API_BASE_URL}/events/${id}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ payloadGuidelines }),
  });
  if (!res.ok) throw new Error('Failed to update event');
  return res.json();
}

export async function deleteEvent(id) {
  const res = await apiFetch(`${API_BASE_URL}/events/${id}`, { method: 'DELETE' });
  if (!res.ok) throw new Error('Failed to delete event');
  return true;
}

export async function fetchEventTriggers(eventId) {
  const res = await apiFetch(`${API_BASE_URL}/events/${eventId}/triggers`);
  if (!res.ok) throw new Error('Failed to fetch event triggers');
  return res.json();
}

// A trigger names a workspace, where it creates a task, or an add-on's target
// (targetKind, targetId), where the add-on creates its own work; never both.
// A target takes no assignee, schedule, YOLO mode or event to fire, so its
// trigger sends none.
function triggerPayload({ workspaceId = '', targetKind = '', targetId = '', title, body, assignee = 'agent', cronSchedule = '', allowAllCommands = false, emitEventId = '' }) {
  if (targetKind) return { targetKind, targetId, title, body };
  const payload = { workspaceId, title, body, assignee, cronSchedule, allowAllCommands };
  if (emitEventId) payload.emitEventId = emitEventId;
  return payload;
}

export async function createEventTrigger(eventId, trigger) {
  const payload = triggerPayload(trigger);
  const res = await apiFetch(`${API_BASE_URL}/events/${eventId}/triggers`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
  if (!res.ok) throw await refusal(res, 'Failed to create event trigger');
  return res.json();
}

// With `keepOmitted`, only what `trigger` names is written; else it is the whole
// trigger, as a server without `updatesKeepOmitted` takes it.
export async function updateEventTrigger(eventId, triggerId, trigger) {
  const payload = trigger.keepOmitted ? trigger : triggerPayload(trigger);
  const res = await apiFetch(`${API_BASE_URL}/events/${eventId}/triggers/${triggerId}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
  if (!res.ok) throw await refusal(res, 'Failed to update event trigger');
  return res.json();
}

export async function deleteEventTrigger(eventId, triggerId) {
  const res = await apiFetch(`${API_BASE_URL}/events/${eventId}/triggers/${triggerId}`, { method: 'DELETE' });
  if (!res.ok) throw new Error('Failed to delete event trigger');
  return true;
}

// ── Hooks ──────────────────────────────────────────────────────────────────
// A hook turns a request from an outside service into the account's events; a
// registration is one use of a hook, with its own URL.

async function hookJSON(path, init, fallback) {
  const res = await apiFetch(`${API_BASE_URL}/hooks${path}`, init);
  if (!res.ok) throw await responseError(res, fallback);
  return res.status === 204 ? true : res.json();
}

function jsonInit(method, body) {
  return { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) };
}

// The hooks the account may register, and whether it may add its own.
export async function fetchAvailableHooks() {
  return hookJSON('', undefined, 'Failed to fetch hooks');
}

// Adds one of the account's own hooks from its .wasm file, or with an id
// upgrades that hook. Sent gzipped: a hook built with Go is over the server's
// request size.
export async function uploadHook(file, id = '') {
  const body = await new Response(new Response(file).body.pipeThrough(new CompressionStream('gzip'))).blob();
  return hookJSON(id ? `/${id}` : '', {
    method: id ? 'PUT' : 'POST',
    headers: { 'Content-Type': 'application/wasm', 'Content-Encoding': 'gzip' },
    body
  }, 'Failed to upload the hook');
}

// Deletes one of the account's own hooks that nothing registers.
export async function deleteHook(id) {
  return hookJSON(`/${id}`, { method: 'DELETE' }, 'Failed to delete the hook');
}

export async function fetchHookRegistrations() {
  return hookJSON('/registrations', undefined, 'Failed to fetch hook registrations');
}

export async function getHookRegistration(id) {
  return hookJSON(`/registrations/${id}`, undefined, 'Failed to fetch the hook registration');
}

// Registers a hook. The answer's urlWithToken is the only time the token is
// shown. inputs maps each of the hook's inputs to its value; routes maps each
// of the hook's events to the id of the account's event it fires.
export async function createHookRegistration({ hookId, name, enabled = true, inputs = {}, routes = {} }) {
  return hookJSON('/registrations', jsonInit('POST', { hookId, name, enabled, inputs, routes }), 'Failed to register the hook');
}

// Changes a registration. A field left out is kept, and so is a secret input
// left out of inputs.
export async function updateHookRegistration(id, changes) {
  return hookJSON(`/registrations/${id}`, jsonInit('PATCH', changes), 'Failed to update the hook registration');
}

export async function deleteHookRegistration(id) {
  return hookJSON(`/registrations/${id}`, { method: 'DELETE' }, 'Failed to delete the hook registration');
}

// Gives a registration a new token: the old URL stops working at once. The
// answer's urlWithToken is the only time the new one is shown.
export async function rotateHookToken(id) {
  return hookJSON(`/registrations/${id}/rotateToken`, { method: 'POST' }, 'Failed to rotate the token');
}

// A page of a registration's deliveries, newest first; before is the last id
// of the page already shown.
export async function fetchHookDeliveries(id, { before = '', limit = 50 } = {}) {
  const query = new URLSearchParams({ limit: String(limit) });
  if (before) query.set('before', before);
  return hookJSON(`/registrations/${id}/deliveries?${query}`, undefined, 'Failed to fetch deliveries');
}

// Queues a failed delivery again.
export async function replayHookDelivery(id, deliveryId) {
  return hookJSON(`/registrations/${id}/deliveries/${deliveryId}/replay`, { method: 'POST' }, 'Failed to replay the delivery');
}

export async function fetchEventTasks(eventId) {
  const res = await apiFetch(`${API_BASE_URL}/events/${eventId}/tasks`);
  if (!res.ok) throw new Error('Failed to fetch event tasks');
  return res.json();
}

// ── Workflows (experimental) ─────────────────────────────────────────────────

export async function fetchWorkflows() {
  const res = await apiFetch(`${API_BASE_URL}/workflows`);
  if (!res.ok) throw readError(res, 'Failed to fetch workflows');
  return res.json();
}

export async function getWorkflow(id) {
  const res = await apiFetch(`${API_BASE_URL}/workflows/${id}`);
  if (!res.ok) throw new Error('Failed to fetch workflow');
  return res.json();
}

export async function createWorkflow({ name, description = '', startEventId = '' }) {
  const payload = { name, description };
  if (startEventId) payload.startEventId = startEventId;
  const res = await apiFetch(`${API_BASE_URL}/workflows`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
  if (!res.ok) {
    const body = await res.json().catch(() => ({}));
    throw new Error(body.error?.message || body.error || `Failed to create workflow (${res.status})`);
  }
  return res.json();
}

// Fields are omitted rather than sent empty so a layout save cannot blank the
// name; the backend treats an absent field as unchanged.
export async function updateWorkflow(id, { name, description, startEventId, layout } = {}) {
  const payload = {};
  if (name !== undefined) payload.name = name;
  if (description !== undefined) payload.description = description;
  if (startEventId !== undefined) payload.startEventId = startEventId;
  if (layout !== undefined) payload.layout = layout;
  const res = await apiFetch(`${API_BASE_URL}/workflows/${id}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
  if (!res.ok) {
    // 409 is a name another workflow has, 422 one the rules refuse: the form says which.
    const body = await res.json().catch(() => ({}));
    throw new Error(body.error?.message || body.error || `Failed to update workflow (${res.status})`);
  }
  return res.json();
}

export async function deleteWorkflow(id) {
  const res = await apiFetch(`${API_BASE_URL}/workflows/${id}`, { method: 'DELETE' });
  if (!res.ok) throw new Error('Failed to delete workflow');
  return true;
}

export async function fetchWorkflowSteps(workflowId) {
  const res = await apiFetch(`${API_BASE_URL}/workflows/${workflowId}/steps`);
  if (!res.ok) throw new Error('Failed to fetch workflow steps');
  return res.json();
}

export async function createWorkflowStep(workflowId, { eventId, workspaceId, emitEventId = '', title, body = '', assignee = 'agent', allowAllCommands = false }) {
  const payload = { eventId, workspaceId, title, body, assignee, allowAllCommands };
  if (emitEventId) payload.emitEventId = emitEventId;
  const res = await apiFetch(`${API_BASE_URL}/workflows/${workflowId}/steps`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
  if (!res.ok) {
    // 409 is a rejected cycle: surface the backend's reason so the editor can
    // explain which connection was refused, not just that something failed.
    const body = await res.json().catch(() => ({}));
    throw new Error(body.error?.message || body.error || `Failed to create workflow step (${res.status})`);
  }
  return res.json();
}

// Writes only what `changes` names of a step.
export async function updateWorkflowStep(workflowId, stepId, changes) {
  const res = await apiFetch(`${API_BASE_URL}/workflows/${workflowId}/steps/${stepId}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(changes)
  });
  if (!res.ok) throw await callError(res, 'Failed to update workflow step');
  return res.json();
}

export async function deleteWorkflowStep(workflowId, stepId) {
  const res = await apiFetch(`${API_BASE_URL}/workflows/${workflowId}/steps/${stepId}`, { method: 'DELETE' });
  if (!res.ok) throw new Error('Failed to delete workflow step');
  return true;
}

export async function fetchWorkflowTasks(workflowId) {
  const res = await apiFetch(`${API_BASE_URL}/workflows/${workflowId}/tasks`);
  if (!res.ok) throw new Error('Failed to fetch workflow tasks');
  return res.json();
}

export async function fetchWorkflowText(workflowId) {
  const res = await apiFetch(`${API_BASE_URL}/workflows/${workflowId}/text`);
  if (!res.ok) throw new Error('Failed to fetch workflow text');
  return res.json();
}

// Rejects with a `.line` property when the backend reports a parse error, so
// the editor can mark the offending row. With `version`, the one `text` was
// edited from, a workflow changed since is refused, with a `.current` of its
// `{ text, version }`.
export async function replaceWorkflowFromText(workflowId, text, version) {
  const res = await apiFetch(`${API_BASE_URL}/workflows/${workflowId}/text`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ text, version })
  });
  if (!res.ok) {
    const body = await res.json().catch(() => ({}));
    const err = new Error(body.error?.message || body.error || `Failed to save workflow (${res.status})`);
    if (body.error?.line) err.line = body.error.line;
    if (res.status === 409 && body.version) err.current = { text: body.text, version: body.version };
    throw err;
  }
  return res.json();
}

// Telemetry action names the backend accepts. Anything else is rejected there,
// so these strings must match its allowlist exactly.
export const TELEMETRY_LOCAL_AI_TITLE_GENERATE = 'local_ai_title_generate';
export const TELEMETRY_LOCAL_AI_RECORDING_END = 'local_ai_recording_end';

// Interface usage. Reported for the same reason as the local-AI actions: a
// keypress, a search and a copy all begin and end in the tab, so nothing
// server-side would otherwise know they happened. See `useUiTelemetry`, which
// is how these are sent.
export const TELEMETRY_UI_SHORTCUT_USE = 'ui_shortcut_use';
export const TELEMETRY_UI_SEARCH = 'ui_search';
export const TELEMETRY_UI_SEARCH_OPEN = 'ui_search_open';
export const TELEMETRY_UI_COPY_LINK = 'ui_copy_link';
export const TELEMETRY_UI_COPY_MARKDOWN = 'ui_copy_markdown';
export const TELEMETRY_UI_COPY_CODE = 'ui_copy_code';
export const TELEMETRY_UI_TRAJECTORY_VIEW = 'ui_trajectory_view';
export const TELEMETRY_UI_PLAN_COMMENT = 'ui_plan_comment';
// A link followed from a task's links panel.
export const TELEMETRY_UI_TASK_LINK_OPEN = 'ui_task_link_open';
// A task opened from its workspace's row in the sidebar.
export const TELEMETRY_UI_OVERVIEW_TASK_OPEN = 'ui_overview_task_open';
// A preset put into the composer with #name.
export const TELEMETRY_UI_PRESET_INSERT = 'ui_preset_insert';
// Autoscroll paused for a task from its chat minimap.
export const TELEMETRY_UI_AUTOSCROLL_PAUSE = 'ui_autoscroll_pause';
// Text selected in an agent's message, quoted into the reply or copied.
export const TELEMETRY_UI_SELECTION_QUOTE = 'ui_selection_quote';
export const TELEMETRY_UI_SELECTION_COPY = 'ui_selection_copy';
export const TELEMETRY_UI_SPIN_UP = 'ui_spin_up';
// A dictation done by a phone's own speech recognition rather than Whisper.
export const TELEMETRY_UI_DICTATION_END = 'ui_dictation_end';
// The desktop side panel opening, from wherever it was opened.
export const TELEMETRY_UI_SIDE_PANEL_OPEN = 'ui_side_panel_open';
// A link in a task or message opened in the side panel rather than a browser.
export const TELEMETRY_UI_SIDE_PANEL_LINK = 'ui_side_panel_link';
// A reaction sent from a message's quick-reaction menu. On the server it is an
// ordinary reply, so only the browser knows it was a reaction.
export const TELEMETRY_UI_MESSAGE_REACT = 'ui_message_react';
// An agent picked from the ACP registry's list in a launch form. The launch
// carries only the id, so only the browser knows it was picked, not typed.
export const TELEMETRY_UI_ACP_AGENT_PICK = 'ui_acp_agent_pick';
// An agent's session restarted from its terminal or its machine's page. The
// server sees a stop and a launch; only the browser knows they were one.
export const TELEMETRY_UI_SESSION_RESTART = 'ui_session_restart';
// A tool call opened in the chat's activity group, and that group's visibility
// changed: both happen only in the browser.
export const TELEMETRY_UI_TOOL_ACTIVITY_INSPECT = 'ui_tool_activity_inspect';
export const TELEMETRY_UI_TOOL_ACTIVITY_VISIBILITY = 'ui_tool_activity_visibility';
// An issue report handed on to GitHub: the server never sees it go.
export const TELEMETRY_UI_ISSUE_REPORT = 'ui_issue_report';

// Records one local-AI feature use. Never throws and never blocks the caller:
// a metric is not worth failing a user's click over, so a rejected or
// unreachable report is dropped rather than surfaced.
export function recordTelemetry(action, workspaceId) {
  if (!action || !workspaceId) return;
  apiFetch(`${API_BASE_URL}/telemetry`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ action, workspaceId }),
    keepalive: true
  }).catch(() => {});
}

// Puts the browser's session on another account the person may work on, or with
// '' on their own, and answers the account as the server names it. Plain fetch:
// the refresh cookie says who asks, and no page's account goes with it.
export function changeAccount(accountId) {
  return authedFetch.switching(async () => {
    const res = await fetch(`${API_BASE_URL}/auth/refresh/account`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Requested-With': 'fetch' },
      body: JSON.stringify({ accountId })
    });
    if (!res.ok) throw await responseError(res, 'Failed to switch account');
    return (await res.json()).accountId ?? '';
  });
}

// The operator's admin session. Plain fetch rather than apiFetch: it is its own
// short-lived token, set as a cookie from the root access token, so a 401 means
// signed out of admin and there is no user session to renew.
export async function adminLogin(rootToken) {
  const post = (headers) => fetch(`${cleanBase}/auth/admin/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...headers },
    body: JSON.stringify({ rootToken })
  });
  let res = await post();
  // Behind a proxy that changes the Host the server may take its own page for
  // another site's. That uses up no try, and no other site can send this header.
  if (res.status === 403) res = await post({ 'X-Requested-With': 'fetch' });
  if (res.status === 429) throw new Error(tooManyAttempts(res));
  if (res.status === 401) throw new Error('Invalid root access token');
  if (!res.ok) throw new Error('Failed to sign in');
}

export async function adminLogout() {
  await fetch(`${cleanBase}/auth/admin/logout`, { method: 'POST' });
}

// What the admin sign-in page offers: oidc, the admins' provider besides the
// root token, { name, icon }, or null while it is off; closed is true while the
// server has no usable root token, so nobody can sign in.
export async function fetchAdminSignIn() {
  const res = await fetch(`${cleanBase}/auth/admin/config`);
  if (!res.ok) throw await responseError(res, 'Failed to fetch the sign-in options');
  return res.json();
}

// Where a sign-in with that provider starts.
export const ADMIN_OIDC_LOGIN_URL = `${cleanBase}/auth/admin/oidc/login`;

// Who is signed in to the admin pages, { id, role }: sys_superadmin or sys_admin; null
// once the admin session has ended, as for every call below.
export async function fetchAdminSession() {
  const res = await fetch(`${ADMIN_BASE_URL}/session`);
  if (res.status === 401) return null;
  if (!res.ok) throw await responseError(res, 'Failed to fetch the session');
  return res.json();
}

// The admins who sign in with OIDC, the deleted ones too.
export async function fetchAdmins() {
  const res = await fetch(`${ADMIN_BASE_URL}/admins`);
  if (res.status === 401) return null;
  if (!res.ok) throw await responseError(res, 'Failed to fetch the admins');
  return (await res.json()).admins;
}

// Adds an admin; only the superadmin can.
export async function createAdmin(email) {
  const res = await fetch(`${ADMIN_BASE_URL}/admins`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ email })
  });
  if (res.status === 401) return null;
  if (!res.ok) throw await responseError(res, 'Failed to add the admin');
  return res.json();
}

// Deletes an admin, which ends its sessions at once; false once signed out.
export async function deleteAdmin(id) {
  const res = await fetch(`${ADMIN_BASE_URL}/admins/${id}`, { method: 'DELETE' });
  if (res.status === 401) return false;
  if (!res.ok) throw await responseError(res, 'Failed to delete the admin');
  return true;
}

// The OIDC provider admins sign in with. Its client secret is never sent,
// only whether one is set.
export async function fetchAdminOidc() {
  const res = await fetch(`${ADMIN_BASE_URL}/oidc`);
  if (res.status === 401) return null;
  if (!res.ok) throw await responseError(res, 'Failed to fetch the provider');
  return res.json();
}

// Replaces the provider, which takes effect at once. An empty clientSecret
// keeps the stored one.
export async function updateAdminOidc(provider) {
  const res = await fetch(`${ADMIN_BASE_URL}/oidc`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(provider)
  });
  if (res.status === 401) return null;
  if (!res.ok) throw await responseError(res, 'Failed to save the provider');
  return res.json();
}

// Whether maintenance lasts: { active, message, endsAt }. Plain fetch, past the
// breaker, as every other call is refused meanwhile.
export async function fetchMaintenance() {
  const res = await fetch(`${API_BASE_URL}/maintenance`, { cache: 'no-store' });
  if (!res.ok) throw readError(res, 'Failed to read whether maintenance is over');
  return res.json();
}

// Maintenance mode as the server stands: phase off, closing or on, and whether
// the database is quiet. Each answers it anew, or null once the admin session
// has ended.
async function adminMaintenance(path, method, body, failed) {
  const res = await fetch(`${ADMIN_BASE_URL}/maintenance${path}`, {
    method,
    ...(body ? { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) } : {}),
  });
  if (res.status === 401) return null;
  if (!res.ok) throw await responseError(res, failed);
  return res.json();
}

export async function fetchAdminMaintenance() {
  return adminMaintenance('', 'GET', undefined, 'Failed to read whether maintenance is on');
}

export async function startAdminMaintenance({ message, endsAt }) {
  return adminMaintenance('/start', 'POST', { message, endsAt }, 'Failed to switch maintenance on');
}

export async function updateAdminMaintenance({ message, endsAt }) {
  return adminMaintenance('', 'PUT', { message, endsAt }, 'Failed to save the text');
}

export async function endAdminMaintenance() {
  return adminMaintenance('/end', 'POST', undefined, 'Failed to switch maintenance off');
}

// The built-in hooks every account can register; null once the admin session
// has ended.
export async function fetchAdminHooks() {
  const res = await fetch(`${ADMIN_BASE_URL}/hooks`);
  if (res.status === 401) return null;
  if (!res.ok) throw await responseError(res, 'Failed to fetch hooks');
  return (await res.json()).hooks;
}

// Adds a built-in hook from its .wasm file, or with an id upgrades that hook.
// Sent gzipped: a hook built with Go is over the server's request size. The
// hook as stored, or null once the admin session has ended.
export async function uploadAdminHook(file, id = '') {
  const body = await new Response(new Response(file).body.pipeThrough(new CompressionStream('gzip'))).blob();
  const res = await fetch(`${ADMIN_BASE_URL}/hooks${id ? `/${id}` : ''}`, {
    method: id ? 'PUT' : 'POST',
    headers: { 'Content-Type': 'application/wasm', 'Content-Encoding': 'gzip' },
    body
  });
  if (res.status === 401) return null;
  if (!res.ok) throw await responseError(res, 'Failed to upload the hook');
  return res.json();
}

// Turns a built-in hook on or off for every account; null once signed out.
export async function setAdminHookEnabled(id, enabled) {
  const res = await fetch(`${ADMIN_BASE_URL}/hooks/${id}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ enabled })
  });
  if (res.status === 401) return null;
  if (!res.ok) throw await responseError(res, 'Failed to update the hook');
  return res.json();
}

// Removes a built-in hook nothing registers; false once signed out.
export async function deleteAdminHook(id) {
  const res = await fetch(`${ADMIN_BASE_URL}/hooks/${id}`, { method: 'DELETE' });
  if (res.status === 401) return false;
  if (!res.ok) throw await responseError(res, 'Failed to delete the hook');
  return true;
}

// The server's config, one block per yaml namespace, as the database holds it;
// null once the admin session has ended.
export async function fetchAdminConfigurations() {
  const res = await fetch(`${ADMIN_BASE_URL}/configurations`);
  if (res.status === 401) return null;
  // With its status, which tells a server that is restarting from an answer.
  if (!res.ok) throw Object.assign(await responseError(res, 'Failed to fetch the config'), { status: res.status });
  return (await res.json()).configurations;
}

// How sending the server's email stands: { setUp, failingSince, lastFailedAt,
// reason, testAddress }; null once the admin session has ended.
export async function fetchAdminMailStatus() {
  const res = await fetch(`${ADMIN_BASE_URL}/email`);
  if (res.status === 401) return null;
  // With its status, which tells a server that is restarting from an answer.
  if (!res.ok) throw Object.assign(await responseError(res, 'Failed to read how email stands'), { status: res.status });
  return res.json();
}

// Sends a test email to the admin's own address, or for one with none to `to`:
// { sentTo }; null once the admin session has ended.
export async function sendAdminTestEmail(to) {
  const res = await fetch(`${ADMIN_BASE_URL}/email/test`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ to: to || undefined })
  });
  if (res.status === 401) return null;
  if (!res.ok) throw await responseError(res, 'Failed to send the test email');
  return res.json();
}

// An email to every account. Each answers null once the admin session has
// ended.
async function adminMailing(path, method, body, failed) {
  const res = await fetch(`${ADMIN_BASE_URL}/email/mailings${path}`, {
    method,
    headers: body && { 'Content-Type': 'application/json' },
    body: body && JSON.stringify(body)
  });
  if (res.status === 401) return null;
  // With its status, which tells a server that is restarting from an answer.
  if (!res.ok) throw Object.assign(await responseError(res, failed), { status: res.status });
  return res.json();
}

// { setUp, testAddress, recipients, perMinute, mailings }.
export async function fetchAdminMailings() {
  return adminMailing('', 'GET', undefined, 'Failed to read the emails to all');
}

// The email a text { kind, subject, body } makes: { subject, text, html }.
export async function previewAdminMailing(mail) {
  return adminMailing('/preview', 'POST', mail, 'Failed to show the email');
}

// Sends the text to the admin's own address, or for one with none to `to`:
// { id, sentTo, recipients }. The id sends that text to all.
export async function testAdminMailing(mail, to) {
  return adminMailing('/test', 'POST', { ...mail, to: to || undefined }, 'Failed to send the test');
}

export async function sendAdminMailing(id) {
  return adminMailing(`/${id}/send`, 'POST', undefined, 'Failed to start sending');
}

export async function stopAdminMailing(id) {
  return adminMailing(`/${id}/stop`, 'POST', undefined, 'Failed to stop sending');
}

export async function setAdminMailingRate(perMinute) {
  return adminMailing('/rate', 'PUT', { perMinute }, 'Failed to set the rate');
}

// Cluster mode as it is in effect on the instance that answers; false when
// cluster mode is off, as the route is then absent, and null once the admin
// session has ended.
export async function fetchAdminCluster() {
  const res = await fetch(`${ADMIN_BASE_URL}/cluster`);
  if (res.status === 401) return null;
  if (res.status === 404) return false;
  if (!res.ok) throw await responseError(res, 'Failed to read cluster mode');
  return res.json();
}

// The server's license: its edition, how its key stands and what the key
// grants, and whether an admin has yet to choose one; null once the admin
// session has ended.
// The license notice the signed-in user is given, read fresh, past the
// cached user: null while the license holds.
export async function fetchLicenseNotice() {
  const res = await apiFetch(`${API_BASE_URL}/auth/user`);
  if (!res.ok) return null;
  return (await res.json()).license ?? null;
}

export async function fetchAdminLicense() {
  const res = await fetch(`${ADMIN_BASE_URL}/license`);
  if (res.status === 401) return null;
  if (!res.ok) throw await responseError(res, 'Failed to fetch the license');
  return res.json();
}

// Replaces one block, which takes effect when the server next starts. A value
// the server could not start with is refused, saying which setting. The reason,
// if there is one, is kept in the config's history. Given the
// revision the change was made to, the server refuses it once the block has
// another. The block as stored, or null once the admin session has ended.
export async function updateAdminConfiguration(key, value, reason, revision) {
  const res = await fetch(`${ADMIN_BASE_URL}/configurations/${encodeURIComponent(key)}`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ value, reason: reason || undefined, revision })
  });
  if (res.status === 401) return null;
  // The status tells a value the server refused from a save that failed.
  if (!res.ok) throw Object.assign(await responseError(res, 'Failed to save the config'), { status: res.status });
  return res.json();
}

// The config's version, and the ones it replaced that the server still keeps,
// newest first: { currentVersion, histories }; null once the admin session
// has ended.
export async function fetchAdminConfigurationHistories() {
  const res = await fetch(`${ADMIN_BASE_URL}/configuration-histories`);
  if (res.status === 401) return null;
  if (!res.ok) throw await responseError(res, 'Failed to fetch the history');
  return res.json();
}

// Puts a replaced version of the config back, as a new version; false once
// signed out.
export async function rollbackAdminConfiguration(version, reason) {
  const res = await fetch(`${ADMIN_BASE_URL}/configuration-histories/${version}/rollback`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ reason: reason || undefined })
  });
  if (res.status === 401) return false;
  if (!res.ok) throw await responseError(res, 'Failed to roll back the config');
  return true;
}

// Uploads a sign-in provider's icon, which the server crops square and
// resizes, and returns its public link; null once the admin session has ended.
export async function uploadAdminLoginIcon(file) {
  const res = await fetch(`${ADMIN_BASE_URL}/login-icons`, {
    method: 'POST',
    headers: { 'Content-Type': file.type || 'application/octet-stream' },
    body: file
  });
  if (res.status === 401) return null;
  if (!res.ok) throw await responseError(res, 'Failed to upload the icon');
  return (await res.json()).url;
}

// ── JSON calls ──────────────────────────────────────────────────────────────

// The server's answer, { error: { message, code } } (a version conflict adds
// `conflict` and the current `version`), as an Error with its status, in the
// server's own words. Exported for the add-ons' calls that read their answer
// themselves, such as an import's.
export async function callError(res, fallback) {
  const body = await res.json().catch(() => null);
  const message = body?.error?.message || (typeof body?.error === 'string' ? body.error : '');
  const err = new Error(message || fallback);
  err.status = res.status;
  if (body?.conflict === true) {
    err.conflict = true;
    err.version = body.version;
  }
  // A refusal that names a path (a change that would close a loop) keeps it.
  if (Array.isArray(body?.error?.path)) err.path = body.error.path;
  // A refusal a screen tells apart from others of its status, such as an
  // add-on's limit, names its reason.
  if (typeof body?.error?.reason === 'string') err.reason = body.error.reason;
  return err;
}

// apiCall calls the server's JSON API at `path`: the answer's JSON, null for
// 204, or callError's Error. Every add-on's JSON call goes through here, so a
// refusal reads the same whatever made it.
export async function apiCall(path, fallback, { method = 'GET', body } = {}) {
  const init = { method };
  if (body !== undefined) {
    init.headers = { 'Content-Type': 'application/json' };
    init.body = JSON.stringify(body);
  }
  const res = await apiFetch(`${API_BASE_URL}${path}`, init);
  if (!res.ok) throw await callError(res, fallback);
  return res.status === 204 ? null : res.json();
}

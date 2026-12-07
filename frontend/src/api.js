// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

const cleanBase = (window.__AGENTRQ_BASE_PATH__ || '').replace(/\/$/, '');
export const API_BASE_URL = `${cleanBase}/api/v1`;
// The operator's API, apart from the users': it takes the admin session.
export const ADMIN_BASE_URL = `${cleanBase}/admin/v1`;

import { createAuthedFetch } from './composables/useAuthedFetch';
import { apiBreaker } from './utils/circuitBreaker';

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
export const apiFetch = createAuthedFetch({
  fetchImpl: apiBreaker.wrap((input, init) => fetch(input, init)),
  refreshUrl: `${API_BASE_URL}/auth/refresh`,
});

export async function fetchWorkspaces(includeArchived = false) {
  const url = includeArchived ? `${API_BASE_URL}/workspaces?archived=true` : `${API_BASE_URL}/workspaces`;
  const res = await apiFetch(url);
  if (!res.ok) {
    throw new Error('Failed to fetch workspaces');
  }
  return res.json();
}

let _userCache = null;
let _userFetchPromise = null;

export async function fetchUser() {
  if (_userCache) return _userCache;
  if (_userFetchPromise) return _userFetchPromise;

  _userFetchPromise = (async () => {
    try {
      const res = await apiFetch(`${API_BASE_URL}/auth/user`);
      if (!res.ok) {
        if (res.status === 401) return null;
        throw new Error('Failed to fetch user');
      }
      _userCache = await res.json();
      return _userCache;
    } finally {
      _userFetchPromise = null;
    }
  })();

  return _userFetchPromise;
}


export async function createWorkspace(name, description, icon = '', selfLearningLoopNote = '', workingDirectory = '') {
  const res = await apiFetch(`${API_BASE_URL}/workspaces`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ workspace: { name, description, icon, selfLearningLoopNote, workingDirectory } })
  });
  if (!res.ok) throw new Error('Failed to create workspace');
  return res.json();
}

export async function getWorkspace(id) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${id}`);
  if (!res.ok) throw new Error('Failed to fetch workspace');
  return res.json();
}

// The server's answer as an Error, its own message when it gave one. Every
// reader of the API's error shape goes through here.
async function responseError(res, fallback) {
  const body = await res.json().catch(() => null);
  return new Error(body?.error?.message || fallback);
}

// A refusal that says why — a parent that still has forks, a fork that is
// merged rather than deleted — is worth showing as the server wrote it. A 5xx
// says only "internal server error", which is worth less than the fallback.
async function refusal(res, fallback) {
  return res.status < 500 ? responseError(res, fallback) : new Error(fallback);
}

export async function deleteWorkspace(id) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${id}`, { method: 'DELETE' });
  if (!res.ok) throw await refusal(res, 'Failed to delete workspace');
  return true;
}

// Gives the workspace a new id, revoking every MCP token issued for the old
// one: its MCP URL changes. Answers { id }, the new id.
export async function resetWorkspaceId(id) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${id}/reset-id`, { method: 'POST' });
  if (!res.ok) throw await refusal(res, 'Failed to reset workspace id');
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

export async function fetchTasks(workspaceId, { status, filter, limit = 10, offset = 0 } = {}) {
  const params = new URLSearchParams();
  if (status) params.append('status', status);
  if (filter) params.append('filter', filter);
  if (limit) params.append('limit', limit);
  if (offset) params.append('offset', offset);

  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks?${params.toString()}`);
  if (!res.ok) throw new Error('Failed to fetch tasks');
  return res.json();
}

export async function fetchGlobalTasks({ status, filter, limit = 10, offset = 0 } = {}) {
  const params = new URLSearchParams();
  if (status) params.append('status', status);
  if (filter) params.append('filter', filter);
  if (limit) params.append('limit', limit);
  if (offset) params.append('offset', offset);
  
  const res = await apiFetch(`${API_BASE_URL}/tasks?${params.toString()}`);
  if (!res.ok) throw new Error('Failed to fetch global tasks');
  return res.json();
}

export async function getTask(workspaceId, taskId) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}`);
  if (!res.ok) throw new Error('Failed to fetch task');
  return res.json();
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
export async function createTask(workspaceId, title, body, assignee = 'agent', attachments = [], status = 'notstarted', cronSchedule = '', allowAllCommands = false, eventId = '', workflowId = '', clearContext = false, panoDocId = '', choice = null) {
  const task = { title, body, createdBy: 'human', assignee, attachments, status, cronSchedule, allowAllCommands, clearContext, ...chosenFields(choice) };
  if (eventId) task.eventId = eventId;
  if (workflowId) task.workflowId = workflowId;
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(panoDocId ? { task, panoDocId } : { task })
  });
  if (!res.ok) throw new Error('Failed to create task');
  return res.json();
}

export async function respondToTask(workspaceId, taskId, action, text = '', attachments = []) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/respond`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ response: { action, text, attachments } })
  });
  if (!res.ok) throw new Error('Failed to respond to task');
  return res.json();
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
  if (!res.ok) throw new Error('Failed to fetch the workspace session');
  const body = await res.json();
  return body?.session ?? null;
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
export async function launchAgent(workspaceId, { machineId, kind, model = '', effort = '', autocompact = '', agent = '', allowUnverified = false, acpVersion = '', cols = 0, rows = 0 }) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/agent`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ machineId, kind, model, effort, autocompact, agent, allowUnverified, acpVersion, cols, rows })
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

export async function sendPermissionVerdict(workspaceId, taskId, requestId, behavior) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/permission`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ requestId, behavior })
  });
  if (!res.ok) throw new Error('Failed to send verdict');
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
    throw new Error(body?.error || 'Failed to change the model');
  }
  return res.json();
}

/**
 * Ask the workspace's connected agent to switch reasoning level. Like the model
 * switch, resolving means asked: the agent's next report says whether it did.
 * `agent` names which agent, as for the model.
 */
export async function setAgentEffort(workspaceId, effort, agent) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/agent/effort`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(agent ? { effort, agent } : { effort })
  });
  if (!res.ok) {
    const body = await res.json().catch(() => null);
    throw new Error(body?.error || 'Failed to change the reasoning level');
  }
  return res.json();
}

export async function stopTask(workspaceId, taskId) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/stop`, {
    method: 'POST'
  });
  if (!res.ok) {
    // The server says why when it refuses — most usefully that whatever is
    // connected has no stop — and that reason is worth more than "failed".
    const body = await res.json().catch(() => null);
    throw new Error(body?.error || 'Failed to stop the task');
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
    const err = new Error(body?.error || 'Failed to send response');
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
/** A task's chosen agent, model and effort as the API names them; none for no choice. */
function chosenFields(choice) {
  if (!choice?.agent) return {};
  return { chosenAgent: choice.agent, chosenModel: choice.model || '', chosenEffort: choice.effort || '' };
}

// choice replaces the { agent, model, effort } the task's runs are on; none clears it.
export async function updateScheduledTask(workspaceId, taskId, title, body, assignee, cronSchedule, allowAllCommands, clearContext = false, choice = null) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/${taskId}/scheduled`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      task: {
        title,
        body,
        assignee,
        cronSchedule,
        allowAllCommands,
        clearContext,
        ...chosenFields(choice)
      }
    })
  });
  if (!res.ok) throw new Error('Failed to update scheduled task');
  return res.json();
}

export async function fetchTaskCounts(workspaceId) {
  const res = await apiFetch(`${API_BASE_URL}/workspaces/${workspaceId}/tasks/counts`);
  if (!res.ok) throw new Error('Failed to fetch task counts');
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
  if (!res.ok) throw new Error('Failed to set workspace Slack channel');
  return res.json();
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
  if (!res.ok) throw new Error('Failed to fetch account settings');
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

// Everything the account owns, as the gzipped JSON file the server names:
// { blob, filename }. Read through the session like every other call, so it
// downloads in the desktop app too, where a plain link carries no cookie.
// Past the server's daily cap the error carries `retryAt`, a Date, from the
// Retry-After the server answers with.
export async function exportAccountData() {
  const res = await apiFetch(`${API_BASE_URL}/account/export`);
  if (!res.ok) {
    const err = await responseError(res, 'Failed to export your data');
    const wait = Number(res.headers.get('Retry-After'));
    if (res.status === 429 && wait > 0) err.retryAt = new Date(Date.now() + wait * 1000);
    throw err;
  }
  const named = /filename="([^"]+)"/.exec(res.headers.get('Content-Disposition') || '');
  return { blob: await res.blob(), filename: named?.[1] || 'agentrq-export.json.gz' };
}

// Skills belong to the account. Read through a workspace, each also says
// whether it is on there (`workspaceEnabled`).
// A skill's name is one URL segment and a file's path several, each encoded on
// its own so its slashes stay separators.
const accountSkillPath = (name) => `${API_BASE_URL}/skills/${encodeURIComponent(name)}`;
const skillPath = (workspaceId, name) => `${API_BASE_URL}/workspaces/${workspaceId}/skills/${encodeURIComponent(name)}`;
const encodePath = (path) => String(path).split('/').map(encodeURIComponent).join('/');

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
async function postImport(url, body, onProgress) {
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
  if (!res.ok) throw new Error('Failed to fetch global task stats');
  return res.json();
}

// Every workspace's task counts and first few Active tasks, in one call: what
// the workspaces page shows on each card.
export async function fetchTaskOverview() {
  const res = await apiFetch(`${API_BASE_URL}/tasks/overview`);
  if (!res.ok) throw new Error('Failed to fetch the task overview');
  return res.json();
}

export async function fetchEvents() {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 10000);
  try {
    const res = await apiFetch(`${API_BASE_URL}/events`, { signal: controller.signal });
    if (!res.ok) throw new Error('Failed to fetch events');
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

// A trigger names a workspace, where it creates a task, or a team's project,
// where it creates an issue; never both. An issue has no assignee, schedule,
// YOLO mode or event to fire, so a project's trigger sends none.
function triggerPayload({ workspaceId = '', projectId = '', title, body, assignee = 'agent', cronSchedule = '', allowAllCommands = false, emitEventId = '' }) {
  if (projectId) return { projectId, title, body };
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
  if (!res.ok) throw new Error('Failed to create event trigger');
  return res.json();
}

export async function updateEventTrigger(eventId, triggerId, trigger) {
  const payload = triggerPayload(trigger);
  const res = await apiFetch(`${API_BASE_URL}/events/${eventId}/triggers/${triggerId}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
  if (!res.ok) throw new Error('Failed to update event trigger');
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
  if (!res.ok) throw new Error('Failed to fetch workflows');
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
  if (!res.ok) throw new Error('Failed to update workflow');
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
// the editor can mark the offending row.
export async function replaceWorkflowFromText(workflowId, text) {
  const res = await apiFetch(`${API_BASE_URL}/workflows/${workflowId}/text`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ text })
  });
  if (!res.ok) {
    const body = await res.json().catch(() => ({}));
    const err = new Error(body.error?.message || body.error || `Failed to save workflow (${res.status})`);
    if (body.error?.line) err.line = body.error.line;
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
// A task opened from its workspace's card on the workspaces page.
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
  fetch(`${API_BASE_URL}/telemetry`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ action, workspaceId }),
    keepalive: true
  }).catch(() => {});
}

// The operator's admin session. Plain fetch rather than apiFetch: it is its own
// short-lived token, set as a cookie from the root access token, so a 401 means
// signed out of admin and there is no user session to renew.
export async function adminLogin(rootToken) {
  const res = await fetch(`${cleanBase}/auth/admin/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ rootToken })
  });
  if (res.status === 429) {
    const minutes = Math.ceil(Number(res.headers.get('Retry-After') || 600) / 60);
    throw new Error(`Too many attempts. Try again in ${minutes} minute${minutes === 1 ? '' : 's'}.`);
  }
  if (res.status === 401) throw new Error('Invalid root access token');
  if (!res.ok) throw new Error('Failed to sign in');
}

export async function adminLogout() {
  await fetch(`${cleanBase}/auth/admin/logout`, { method: 'POST' });
}

// The operator's per-user figures; null once the admin session has ended.
export async function fetchAdminStats() {
  const res = await fetch(`${ADMIN_BASE_URL}/stats`);
  if (res.status === 401) return null;
  if (!res.ok) throw new Error('Failed to fetch admin stats');
  return res.json();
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
  if (!res.ok) throw await responseError(res, 'Failed to fetch the config');
  return (await res.json()).configurations;
}

// Replaces one block, which takes effect when the server next starts. A value
// the server could not start with is refused, saying which setting. The block
// as stored, or null once the admin session has ended.
export async function updateAdminConfiguration(key, value) {
  const res = await fetch(`${ADMIN_BASE_URL}/configurations/${encodeURIComponent(key)}`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ value })
  });
  if (res.status === 401) return null;
  if (!res.ok) throw await responseError(res, 'Failed to save the config');
  return res.json();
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

// ── Teams ───────────────────────────────────────────────────────────────────
// Teams, their members and invitations, and which of your workspaces a team
// may see. Every member may change a team. Every refusal carries its HTTP
// status, because the screens tell them apart: 429 is a daily invitation cap,
// the team's or the inviter's, 410 an invitation that is no longer valid, 403
// one addressed to another email, and 409 with `conflict` a change made
// against a version of the team someone has changed since.

// The server's answer, { error: { message, code } } (a version conflict adds
// `conflict` and the team's current `version`), as an Error with its status,
// in the server's own words.
async function teamError(res, fallback) {
  const body = await res.json().catch(() => null);
  const message = body?.error?.message || (typeof body?.error === 'string' ? body.error : '');
  const err = new Error(message || fallback);
  err.status = res.status;
  if (body?.conflict === true) {
    err.conflict = true;
    err.version = body.version;
  }
  // A refused "blocked by" that would close a loop names the loop.
  if (Array.isArray(body?.error?.path)) err.path = body.error.path;
  return err;
}

async function teamCall(path, fallback, { method = 'GET', body } = {}) {
  const init = { method };
  if (body !== undefined) {
    init.headers = { 'Content-Type': 'application/json' };
    init.body = JSON.stringify(body);
  }
  const res = await apiFetch(`${API_BASE_URL}${path}`, init);
  if (!res.ok) throw await teamError(res, fallback);
  return res.status === 204 ? null : res.json();
}

const enc = encodeURIComponent;

// A DELETE names the version it was made against in its query.
const atVersion = (path, version) => `${path}?version=${enc(version)}`;

// Every team the signed-in user is in: { teams: [{ id, name, version, memberCount, createdAt }] }.
export function listTeams() {
  return teamCall('/teams', 'Failed to load teams');
}

// A new team, with the caller in it: { id, name, version, memberCount, createdAt }.
export function createTeam(name) {
  return teamCall('/teams', 'Failed to create the team', { method: 'POST', body: { name } });
}

export function getTeam(teamId) {
  return teamCall(`/teams/${enc(teamId)}`, 'Failed to load the team');
}

// Each change below sends the team's `version` it was made against, and is
// refused (409, `conflict: true`) when someone changed the team since.

// The team, at its new version.
export function renameTeam(teamId, name, version) {
  return teamCall(`/teams/${enc(teamId)}`, 'Failed to rename the team', { method: 'PATCH', body: { name, version } });
}

// Every share to the team goes with it.
export function deleteTeam(teamId, version) {
  return teamCall(atVersion(`/teams/${enc(teamId)}`, version), 'Failed to delete the team', { method: 'DELETE' });
}

// { members: [{ userId, name, email, picture, joinedAt }], version }.
export function listTeamMembers(teamId) {
  return teamCall(`/teams/${enc(teamId)}/members`, 'Failed to load members');
}

// Their shares to the team are removed with them: { version }.
export function removeTeamMember(teamId, userId, version) {
  return teamCall(atVersion(`/teams/${enc(teamId)}/members/${enc(userId)}`, version), 'Failed to remove the member', { method: 'DELETE' });
}

// Your shares to the team are removed; the last member to leave deletes it.
export function leaveTeam(teamId, version) {
  return teamCall(`/teams/${enc(teamId)}/leave`, 'Failed to leave the team', { method: 'POST', body: { version } });
}

// { invitations, version }.
export function listTeamInvitations(teamId) {
  return teamCall(`/teams/${enc(teamId)}/invitations`, 'Failed to load invitations');
}

// { invitation, emailSent, link, version }: the link to share, emailed or not,
// and never shown again. 429 once the team, or the inviter across all
// their teams, has reached its daily cap; the message says which.
export function createTeamInvitation(teamId, email, version) {
  return teamCall(`/teams/${enc(teamId)}/invitations`, 'Failed to send the invitation', { method: 'POST', body: { email, version } });
}

// { version }.
export function revokeTeamInvitation(teamId, invitationId, version) {
  return teamCall(atVersion(`/teams/${enc(teamId)}/invitations/${enc(invitationId)}`, version), 'Failed to revoke the invitation', { method: 'DELETE' });
}

// Every change to the team, newest first: { activities: [{ id, action, actor,
// targetUser, targetEmail, targetWorkspaceId, details, createdAt }], version }.
// `before` is the id of the last one already shown, for the next page.
export function fetchTeamActivities(teamId, { limit = 20, before = '' } = {}) {
  const params = new URLSearchParams();
  params.append('limit', limit);
  if (before) params.append('before', before);
  return teamCall(`/teams/${enc(teamId)}/activities?${params.toString()}`, 'Failed to load the team\'s activity');
}

// Invitations addressed to the signed-in user's email: { invitations }.
export function listMyInvitations() {
  return teamCall('/invitations', 'Failed to load invitations');
}

// What a link's invitation is for, before accepting it. The token goes in the
// body, never a URL, so no server log keeps it.
export function previewInvitation(token) {
  return teamCall('/invitations/preview', 'Failed to read the invitation', { method: 'POST', body: { token } });
}

// By the link's token: the team joined. 403 when it is for another email.
export function acceptInvitation(token) {
  return teamCall('/invitations/accept', 'Failed to accept the invitation', { method: 'POST', body: { token } });
}

// One addressed to you, from the inbox: the team joined.
export function acceptInvitationById(invitationId) {
  return teamCall(`/invitations/${enc(invitationId)}/accept`, 'Failed to accept the invitation', { method: 'POST' });
}

export function declineInvitation(invitationId) {
  return teamCall(`/invitations/${enc(invitationId)}/decline`, 'Failed to decline the invitation', { method: 'POST' });
}

// The teams a workspace is shared with: { shares: [{ teamId, teamName, workspaceId, tasks, memory, autoOptInSkills, teamMission, teamSelfLearningNote, createdAt, updatedAt }] }.
export function listWorkspaceShares(workspaceId) {
  return teamCall(`/workspaces/${enc(workspaceId)}/shares`, 'Failed to load sharing');
}

// The share, with the team's new `version`. `parts` ({ tasks, memory })
// says what the team reads, each shared unless false; on a workspace already
// shared it sets them. `autoOptInSkills`, on unless false, opts the workspace
// in to each team skill it has made no choice about, later ones included.
// `teamMission` and `teamSelfLearningNote`, on unless false, give its agent
// the team workspace's mission and self-learning note in place of its own.
export function shareWorkspace(workspaceId, teamId, version, parts = {}) {
  return teamCall(`/workspaces/${enc(workspaceId)}/shares/${enc(teamId)}`, 'Failed to share the workspace', { method: 'PUT', body: { ...parts, version } });
}

// A team workspace's mission and self-learning note, which the agents of the
// workspaces shared into it get in place of their own:
// { id, teamId, name, mission, selfLearningLoopNote, updatedAt }.
export function getTeamWorkspace(teamId, teamWorkspaceId) {
  return teamCall(`/teams/${enc(teamId)}/team-workspaces/${enc(teamWorkspaceId)}`, 'Failed to load the team workspace');
}

// Sets them from the team's version, or with `fromWorkspaceId` copies both
// from that workspace, shared into it. The team workspace, with the team's new `version`.
export function setTeamWorkspace(teamId, teamWorkspaceId, version, { mission = '', selfLearningLoopNote = '', fromWorkspaceId = '' } = {}) {
  return teamCall(`/teams/${enc(teamId)}/team-workspaces/${enc(teamWorkspaceId)}`, 'Failed to save the team workspace', {
    method: 'PUT', body: { version, mission, selfLearningLoopNote, ...(fromWorkspaceId ? { fromWorkspaceId } : {}) },
  });
}

// Where a team workspace's skills are pushed, as getGitSync answers a
// workspace's, repositories too when asked. Any member reads it.
export function getTeamGitSync(teamId, teamWorkspaceId, { repositories = false } = {}) {
  return teamCall(`/teams/${enc(teamId)}/team-workspaces/${enc(teamWorkspaceId)}/git-sync${repositories ? '?repositories=true' : ''}`, 'Failed to fetch the git sync');
}

// Pushes the team workspace's skills to a branch, with your own connection,
// from the team's version: the sync, with the team's new `version`.
export function saveTeamGitSync(teamId, teamWorkspaceId, version, { provider, repo, branch }) {
  return teamCall(`/teams/${enc(teamId)}/team-workspaces/${enc(teamWorkspaceId)}/git-sync`, 'Failed to save the git sync', {
    method: 'PUT', body: { version, provider, repo, branch },
  });
}

// Stops pushing, from the team's version; the branch keeps what it has. { version }.
export function deleteTeamGitSync(teamId, teamWorkspaceId, version) {
  return teamCall(atVersion(`/teams/${enc(teamId)}/team-workspaces/${enc(teamWorkspaceId)}/git-sync`, version), 'Failed to stop the git sync', { method: 'DELETE' });
}

// { version }.
export function unshareWorkspace(workspaceId, teamId, version) {
  return teamCall(atVersion(`/workspaces/${enc(workspaceId)}/shares/${enc(teamId)}`, version), 'Failed to stop sharing the workspace', { method: 'DELETE' });
}

// The teams a Pano doc of yours is shared with: { shares: [{ teamId, teamName, docId, createdAt }] }.
export function listPanoShares(docId) {
  return teamCall(`/pano/${enc(docId)}/shares`, 'Failed to load sharing');
}

// The share, with the team's new `version`.
export function sharePanoDoc(docId, teamId, version) {
  return teamCall(`/pano/${enc(docId)}/shares/${enc(teamId)}`, 'Failed to share the doc', { method: 'PUT', body: { version } });
}

// { version }: the team's new one.
export function unsharePanoDoc(docId, teamId, version) {
  return teamCall(atVersion(`/pano/${enc(docId)}/shares/${enc(teamId)}`, version), 'Failed to stop sharing the doc', { method: 'DELETE' });
}

// The teammates in the team workspace of one of your workspaces, and whether
// its agent's memory index includes each:
// { teammates: [{ userId, name, picture, workspaceId, updatedAt?, included }] }.
export function listTeammateMemories(workspaceId) {
  return teamCall(`/workspaces/${enc(workspaceId)}/teammate-memories`, "Failed to load teammates' memory");
}

// Includes a teammate's memory in that index, or leaves it out: { teammate }.
export function setTeammateMemory(workspaceId, userId, included) {
  return teamCall(`/workspaces/${enc(workspaceId)}/teammate-memories/${enc(userId)}`, "Failed to change the teammate's memory", { method: 'PUT', body: { included } });
}

// A teammate's memories, read-only, by the workspace of theirs that
// listTeammateMemories names: { memories: [{ name, size, updatedAt }] }.
export function listTeammateMemoryNames(workspaceId, teammateWorkspaceId) {
  return teamCall(`/workspaces/${enc(workspaceId)}/teammate-memories/${enc(teammateWorkspaceId)}/memories`, "Failed to load the teammate's memory");
}

// One of a teammate's memories: { memory }.
export function getTeammateMemory(workspaceId, teammateWorkspaceId, name) {
  return teamCall(`/workspaces/${enc(workspaceId)}/teammate-memories/${enc(teammateWorkspaceId)}/memories/${enc(name)}`, "Failed to load the teammate's memory");
}

// ── Team mode ───────────────────────────────────────────────────────────────
// A team's shared work, read-only: the workspaces its members shared, their
// tasks and skills. Unknown or no-longer-shared answers 404.

// { workspaces: [{ id, name, sharedName, owner: { userId, name, picture }, forkOfId }] }.
// Members' workspaces whose sharedName matches, ignoring case and spaces, are
// one team workspace.
export function fetchTeamWorkspaces(teamId) {
  return teamCall(`/teams/${enc(teamId)}/workspaces`, 'Failed to load the team\'s workspaces');
}

// Newest activity first; each task carries `owner` and `sharedName`.
// `workspace` is a team workspace's shared name.
export function fetchTeamTasks(teamId, { status = '', workspace = '', member = '', limit = 10, offset = 0 } = {}) {
  const params = new URLSearchParams();
  if (status) params.append('status', status);
  if (workspace) params.append('workspace', workspace);
  if (member) params.append('member', member);
  params.append('limit', limit);
  params.append('offset', offset);
  return teamCall(`/teams/${enc(teamId)}/tasks?${params.toString()}`, 'Failed to load the team\'s tasks');
}

// A workspace's analytics, in its shape, summed over the team's workspaces,
// or one team workspace's (its shared name) when `workspace` is set.
export function fetchTeamStats(teamId, range = '7d', from = 0, to = 0, workspace = '') {
  const params = new URLSearchParams();
  params.append('range', range);
  if (from) params.append('from', from);
  if (to) params.append('to', to);
  if (workspace) params.append('workspace', workspace);
  return teamCall(`/teams/${enc(teamId)}/analytics?${params.toString()}`, 'Failed to load the team\'s analytics');
}

// { task, workspace, owner, plan, stateTransitions }: no Pano docs, which stay the owner's.
export function getTeamTask(teamId, taskId) {
  return teamCall(`/teams/${enc(teamId)}/tasks/${enc(taskId)}`, 'Failed to load the task');
}

// A file's link in team mode, as the server gave it: its session-checked team
// route (never the public link), under the app's base path.
export function teamFileUrl(att) {
  return `${cleanBase}${att.url}`;
}

// Copies a teammate's task into one of your own workspaces, not started and
// assigned to `assignee`, human or agent: { task }.
export function cloneTeamTask(teamId, taskId, workspaceId, assignee = 'human') {
  return teamCall(`/teams/${enc(teamId)}/tasks/${enc(taskId)}/clone`, 'Failed to clone the task', { method: 'POST', body: { workspaceId, assignee } });
}

// ── Team workspace skills ───────────────────────────────────────────────────
// A team workspace owns skills of its own, which belong to no person. A
// workspace shared into it is opted in to each (its share's autoOptInSkills)
// or out; one of your own skills of the same name, on there, wins (`clash`).
// Each skill is { ...a skill, teamId, teamWorkspaceId, teamWorkspaceName, on,
// clash }; its files have no `url`.

// The team skills a workspace of yours reaches, and the team workspaces it is
// shared into: { skills, teamWorkspaces: [{ id, name, teamId, teamName }] }.
export function listWorkspaceTeamSkills(workspaceId, q = '') {
  const query = q ? `?${new URLSearchParams({ q })}` : '';
  return teamCall(`/workspaces/${enc(workspaceId)}/team-skills${query}`, 'Failed to load the team skills');
}

// Opts the workspace into a team skill, or out of it: { skill }.
export function setWorkspaceTeamSkill(workspaceId, skillId, on) {
  return teamCall(`/workspaces/${enc(workspaceId)}/team-skills/${enc(skillId)}`, on ? 'Failed to turn the team skill on' : 'Failed to turn the team skill off',
    { method: 'PUT', body: { on: !!on } });
}

// Moves one of your skills into a team workspace this workspace is shared
// into: { skill }. 409 when it has a skill of that name; 422 when it is full,
// or the skill is a link to a teammate's.
export function giveSkillToTeam(workspaceId, name, teamWorkspaceId) {
  return teamCall(`/workspaces/${enc(workspaceId)}/skills/${enc(name)}/give`, 'Failed to give the skill to the team',
    { method: 'POST', body: { teamWorkspaceId } });
}

const teamWorkspaceSkillsPath = (teamId, teamWorkspaceId) => `/teams/${enc(teamId)}/team-workspaces/${enc(teamWorkspaceId)}/skills`;
const teamWorkspaceSkillPath = (teamId, teamWorkspaceId, skillId) => `${teamWorkspaceSkillsPath(teamId, teamWorkspaceId)}/${enc(skillId)}`;

// A team workspace's skills, for any member: { skills }.
export function listTeamWorkspaceSkills(teamId, teamWorkspaceId) {
  return teamCall(teamWorkspaceSkillsPath(teamId, teamWorkspaceId), 'Failed to load the team skills');
}

// Creates a team skill from a SKILL.md, named by its frontmatter: { skill, file }.
export function createTeamWorkspaceSkill(teamId, teamWorkspaceId, content) {
  return teamCall(teamWorkspaceSkillsPath(teamId, teamWorkspaceId), 'Failed to create the skill', { method: 'POST', body: { content } });
}

// Imports skills from GitHub or GitLab into a team workspace, as importSkills
// does into the account, `list` and `onProgress` too: { imported, skipped, candidates?, tooLarge?, sourceRepo, sourceRef, sourceCommit }.
export async function importTeamWorkspaceSkills(teamId, teamWorkspaceId, url, overwrite = false, skills = [], list = false, onProgress = undefined) {
  const body = { url, overwrite };
  if (skills?.length) body.skills = skills;
  if (list) body.list = true;
  const res = await postImport(`${API_BASE_URL}${teamWorkspaceSkillsPath(teamId, teamWorkspaceId)}/import`, body, onProgress);
  if (!res.ok) throw await teamError(res, 'Failed to import skills');
  return res.json();
}

// { skill }, with its files listed (path, sizeBytes, updatedAt, version).
export function getTeamWorkspaceSkill(teamId, teamWorkspaceId, skillId) {
  return teamCall(teamWorkspaceSkillPath(teamId, teamWorkspaceId, skillId), 'Failed to load the skill');
}

// Deletes the skill for every workspace in the team.
export function deleteTeamWorkspaceSkill(teamId, teamWorkspaceId, skillId) {
  return teamCall(teamWorkspaceSkillPath(teamId, teamWorkspaceId, skillId), 'Failed to delete the skill', { method: 'DELETE' });
}

// { skill, file: { path, sizeBytes, updatedAt, content, version } }.
export function getTeamWorkspaceSkillFile(teamId, teamWorkspaceId, skillId, path) {
  return teamCall(`${teamWorkspaceSkillPath(teamId, teamWorkspaceId, skillId)}/files/${encodePath(path)}`, 'Failed to load the file');
}

// Writes a file: `version` is the one read, to replace it; leave it out to add
// a new file. A version someone has saved over answers 409: { skill, file }.
export function saveTeamWorkspaceSkillFile(teamId, teamWorkspaceId, skillId, path, content, version) {
  const body = version === undefined || version === null ? { content } : { content, version };
  return teamCall(`${teamWorkspaceSkillPath(teamId, teamWorkspaceId, skillId)}/files/${encodePath(path)}`, 'Failed to save the file', { method: 'PUT', body });
}

// { skill }. SKILL.md cannot be deleted (422).
export function deleteTeamWorkspaceSkillFile(teamId, teamWorkspaceId, skillId, path) {
  return teamCall(`${teamWorkspaceSkillPath(teamId, teamWorkspaceId, skillId)}/files/${encodePath(path)}`, 'Failed to delete the file', { method: 'DELETE' });
}

// The Pano docs members shared with the team, newest update first, each with
// its owner (ownerId, ownerName, ownerPicture) and no markdown: { docs }.
export function listTeamPanoDocs(teamId) {
  return teamCall(`/teams/${enc(teamId)}/pano`, 'Failed to load the team\'s Pano');
}

// { doc }: its markdown, files and attachments, each file's `url` its team
// route (see teamFileUrl); no comments or tasks, which stay the owner's.
export function getTeamPanoDoc(teamId, docId) {
  return teamCall(`/teams/${enc(teamId)}/pano/${enc(docId)}`, 'Failed to load the doc');
}

// ── Team projects ───────────────────────────────────────────────────────────
// A team's projects, their milestones, links and workspaces
// (docs/PROJECTS.md). Every change to a project or a milestone sends the
// `version` it was read at and is refused (409, `conflict: true`) when someone
// changed it since; a reached cap is 429 in the server's words, naming it.

// The team's issue key, set once (3 capital letters): the team, at its new version.
export function setTeamIssueKey(teamId, issueKey, version) {
  return teamCall(`/teams/${enc(teamId)}`, 'Failed to set the issue key', { method: 'PATCH', body: { issueKey, version } });
}

// A page of the team's projects, without descriptions:
// { projects, nextCursor, caps: { maxProjects, maxActiveProjects, projectCount, activeProjectCount } }.
// `status` is comma-separated statuses, "active" or "all"; archived ones show only when named.
export function searchProjects(teamId, { q = '', status = '', limit = 0, cursor = '' } = {}) {
  const params = new URLSearchParams();
  if (q) params.append('q', q);
  if (status) params.append('status', status);
  if (limit) params.append('limit', limit);
  if (cursor) params.append('cursor', cursor);
  const query = params.toString();
  return teamCall(`/teams/${enc(teamId)}/projects${query ? `?${query}` : ''}`, 'Failed to load the projects');
}

// { project, milestones, links, workspaces, caps }.
export function getProject(teamId, projectId) {
  return teamCall(`/teams/${enc(teamId)}/projects/${enc(projectId)}`, 'Failed to load the project');
}

// `fields`: name, summary, description, icon, color, status, priority,
// leadUserId, startDate, targetDate; with issueKey and teamVersion when the
// team has no key yet. The project as getProject answers it.
export function createProject(teamId, fields) {
  return teamCall(`/teams/${enc(teamId)}/projects`, 'Failed to create the project', { method: 'POST', body: fields });
}

// Only the fields sent change; leadUserId or a date "" clears it. The project.
export function updateProject(teamId, projectId, fields, version) {
  return teamCall(`/teams/${enc(teamId)}/projects/${enc(projectId)}`, 'Failed to save the project', { method: 'PATCH', body: { ...fields, version } });
}

// With its milestones, links and workspaces.
export function deleteProject(teamId, projectId, version) {
  return teamCall(atVersion(`/teams/${enc(teamId)}/projects/${enc(projectId)}`, version), 'Failed to delete the project', { method: 'DELETE' });
}

const projectPath = (teamId, projectId, rest) => `/teams/${enc(teamId)}/projects/${enc(projectId)}/${rest}`;

// `fields`: name, description, targetDate. The milestone.
export function createMilestone(teamId, projectId, fields) {
  return teamCall(projectPath(teamId, projectId, 'milestones'), 'Failed to add the milestone', { method: 'POST', body: fields });
}

export function updateMilestone(teamId, projectId, milestoneId, fields, version) {
  return teamCall(projectPath(teamId, projectId, `milestones/${enc(milestoneId)}`), 'Failed to save the milestone', { method: 'PATCH', body: { ...fields, version } });
}

export function deleteMilestone(teamId, projectId, milestoneId, version) {
  return teamCall(atVersion(projectPath(teamId, projectId, `milestones/${enc(milestoneId)}`), version), 'Failed to delete the milestone', { method: 'DELETE' });
}

// A Pano doc ({ docId }) or a URL ({ url, title }). Linking a doc of yours
// shares it with the team. The link.
export function addProjectLink(teamId, projectId, link) {
  return teamCall(projectPath(teamId, projectId, 'links'), 'Failed to add the link', { method: 'POST', body: link });
}

// Removing a doc's link leaves the doc shared.
export function removeProjectLink(teamId, projectId, linkId) {
  return teamCall(projectPath(teamId, projectId, `links/${enc(linkId)}`), 'Failed to remove the link', { method: 'DELETE' });
}

// One of your workspaces shared with the team, its tasks visible.
export function addProjectWorkspace(teamId, projectId, workspaceId) {
  return teamCall(projectPath(teamId, projectId, 'workspaces'), 'Failed to add the workspace', { method: 'POST', body: { workspaceId } });
}

// Only its owner takes a workspace off a project.
export function removeProjectWorkspace(teamId, projectId, workspaceId) {
  return teamCall(projectPath(teamId, projectId, `workspaces/${enc(workspaceId)}`), 'Failed to remove the workspace', { method: 'DELETE' });
}

// ── Team issues ─────────────────────────────────────────────────────────────
// A team's issues, numbered in the team ("PLT-12"). Reads take the id or the
// identifier; writes take the id and the `version` read (409, `conflict:
// true`, when someone changed it since). Creating is limited per account
// (429, naming the limit).

const issuePath = (teamId, issueId, rest = '') => `/teams/${enc(teamId)}/issues/${enc(issueId)}${rest ? `/${rest}` : ''}`;

// A page of issues, without descriptions: { issues, nextCursor }. `assignee`
// is "me", "unassigned" or a user id; `workedBy` "me" or a user id; `parent`
// an issue id or "none"; `status` and `priority` comma-separated; `blocked`
// "true" (an open blocker) or "false". Each row counts its open blockers,
// `blockedByOpen`.
export function searchIssues(teamId, filters = {}) {
  const params = new URLSearchParams();
  for (const k of ['q', 'project', 'milestone', 'status', 'priority', 'assignee', 'workedBy', 'parent', 'blocked', 'limit', 'cursor']) {
    if (filters[k]) params.append(k, filters[k]);
  }
  const query = params.toString();
  return teamCall(`/teams/${enc(teamId)}/issues${query ? `?${query}` : ''}`, 'Failed to load the issues');
}

// { issue, parent, subIssues, tasks, blockedBy, blocks }, by id or identifier.
export function getIssue(teamId, issueId) {
  return teamCall(issuePath(teamId, issueId), 'Failed to load the issue');
}

// `fields`: projectId and title, required; description, status, priority,
// milestoneId, parentId, assigneeUserId, dueDate. The issue as getIssue answers it.
export function createIssue(teamId, fields) {
  return teamCall(`/teams/${enc(teamId)}/issues`, 'Failed to create the issue', { method: 'POST', body: fields });
}

// Only the fields sent change; "" clears an id or the due date. The issue.
export function updateIssue(teamId, issueId, fields, version) {
  return teamCall(issuePath(teamId, issueId), 'Failed to save the issue', { method: 'PATCH', body: { ...fields, version } });
}

// Its tasks stop working on it; its sub-issues become top level.
export function deleteIssue(teamId, issueId, version) {
  return teamCall(atVersion(issuePath(teamId, issueId), version), 'Failed to delete the issue', { method: 'DELETE' });
}

// A task on the issue in one of your workspaces, put on its project when it
// is not. `fields`: workspaceId; assignee, chosenAgent, chosenModel,
// chosenEffort, allowAllCommands, clearContext, title, body.
// { issue, task, workspace, mappedWorkspaceId }.
export function workOnIssue(teamId, issueId, fields) {
  return teamCall(issuePath(teamId, issueId, 'work'), 'Failed to start the task', { method: 'POST', body: fields });
}

// The task stops working on the issue, which keeps its status.
export function unlinkIssueTask(teamId, issueId, taskId) {
  return teamCall(issuePath(teamId, issueId, `tasks/${enc(taskId)}`), 'Failed to unlink the task', { method: 'DELETE' });
}

// Adds a Pano doc ({ docId }) or a URL ({ url, title }) to the issue: the
// link. A link removed before comes back.
export function addIssueLink(teamId, issueId, link) {
  return teamCall(issuePath(teamId, issueId, 'links'), 'Failed to add the link', { method: 'POST', body: link });
}

// The link stays removed: its tasks mentioning it again do not bring it back.
export function removeIssueLink(teamId, issueId, linkId) {
  return teamCall(issuePath(teamId, issueId, `links/${enc(linkId)}`), 'Failed to remove the link', { method: 'DELETE' });
}

// Marks the issue blocked by another of the team's (`blockerId`: an id or
// "PLT-3"): the issue as getIssue answers it. 409 when it already is; 422
// for itself, another team's or a loop, the loop named in `path`; 429 at the
// cap of blockers an issue may have.
export function addIssueBlocker(teamId, issueId, blockerId) {
  return teamCall(issuePath(teamId, issueId, 'blockers'), 'Failed to add the blocker', { method: 'POST', body: { blockerId } });
}

// The issue no longer waits on `blockerId`: the issue as getIssue answers it.
export function removeIssueBlocker(teamId, issueId, blockerId) {
  return teamCall(issuePath(teamId, issueId, `blockers/${enc(blockerId)}`), 'Failed to remove the blocker', { method: 'DELETE' });
}

// What happened to it, oldest first: { activities, nextCursor }.
export function getIssueHistory(teamId, issueId, { limit = 0, cursor = '' } = {}) {
  const params = new URLSearchParams();
  if (limit) params.append('limit', limit);
  if (cursor) params.append('cursor', cursor);
  const query = params.toString();
  return teamCall(issuePath(teamId, issueId, `history${query ? `?${query}` : ''}`), 'Failed to load the history');
}

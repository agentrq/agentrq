// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { defineStore } from 'pinia';
import { ref } from 'vue';
import { onForgetPerson } from '../utils/personState';
import { fetchWorkspaces as apiFetchWorkspaces, getWorkspace as apiGetWorkspace } from '../api';

/**
 * The one copy of the workspace list every view reads.
 *
 * `agentConnected` in particular has to live in exactly one place. It changes
 * from outside the app — an agent attaches or drops its MCP stream — and five
 * separate surfaces render it: the sidebar dot, the agent pickers, the task
 * list rows, the workspace header, and the reply box's disabled state. When a
 * view kept its own copy, the copy it fetched on mount was the only value it
 * ever showed, so the indicator went stale the moment an agent connected and
 * stayed stale until that view was mounted again.
 */
/** Whether this is the account's supervisor workspace: a fork may take its name. */
export const isSupervisor = (w) => w.name === 'supervisor' && !w.forkOfId;
// It leads the list; the rest follow by name.
export const byName = (a, b) => isSupervisor(b) - isSupervisor(a)
  || a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: 'base' });

export const useWorkspaceStore = defineStore('workspace', () => {
  const workspaces = ref([]);
  const loading = ref(false);
  // Whether any workspace is archived; `workspaces` holds none of those.
  const hasArchived = ref(false);

  // A quiet agent is said again at each heartbeat, every 15 seconds. One not
  // said for this long is dropped: its machine sleeps, its session is gone, or
  // the word that it answers again was lost.
  const NO_ANSWER_KEPT_MS = 75_000;
  const noAnswerTimers = new Map();
  function keepNoAnswer(workspaceId, since) {
    const key = String(workspaceId);
    clearTimeout(noAnswerTimers.get(key));
    noAnswerTimers.delete(key);
    if (since) noAnswerTimers.set(key, setTimeout(() => updateNoAnswer(key, null), NO_ANSWER_KEPT_MS));
  }

  // Reads overlap — a form re-reads the list after its own change, and the
  // stream's `workspaces.changed` asks for the same — so only the latest one
  // may write: an older reply landing last would undo the change.
  let latestFetch = 0;
  let latestAnswer = null;
  async function newerAnswer() {
    for (let last; last !== latestAnswer;) await (last = latestAnswer);
  }

  // `rethrow` is for a page that tries again: it does so out here, so leaving
  // the page drops its next try and never an answer. Overtaken by a newer
  // read, it stands or falls with that one.
  async function fetchWorkspaces({ rethrow = false } = {}) {
    const fetchId = ++latestFetch;
    loading.value = true;
    try {
      const answer = apiFetchWorkspaces();
      latestAnswer = answer;
      const res = await answer;
      if (fetchId !== latestFetch) {
        if (rethrow) await newerAnswer();
        return;
      }
      const list = res.workspaces || [];
      workspaces.value = list.sort(byName);
      // An older server does not say, and may have some.
      hasArchived.value = res.hasArchived !== false;
      for (const w of list) keepNoAnswer(w.id, w.noAnswerSince);
    } catch (err) {
      if (rethrow && fetchId !== latestFetch) return newerAnswer();
      if (rethrow) throw err;
      if (fetchId === latestFetch) console.error('Failed to fetch workspaces:', err);
    } finally {
      if (fetchId === latestFetch) loading.value = false;
    }
  }

  function updateWorkspaceMetadata(updatedWs) {
    const idx = findIndex(updatedWs?.id);
    if (idx !== -1) {
      workspaces.value[idx] = { ...workspaces.value[idx], ...updatedWs };
      workspaces.value.sort(byName);
      if (updatedWs.noAnswerSince) keepNoAnswer(updatedWs.id, updatedWs.noAnswerSince);
    }
  }

  /**
   * Record whether a workspace's agent is attached.
   *
   * IDs are compared as strings because they arrive from two directions: a
   * route parameter is always a string, while a payload field is whatever the
   * backend serialised. Coercing both sides is what keeps a mismatch from
   * silently dropping the update, which is how this indicator broke before.
   */
  function updateAgentStatus(workspaceId, connected) {
    const idx = findIndex(workspaceId);
    if (idx !== -1) {
      // An agent that is gone says nothing of the one that comes next; a
      // quiet one that only dropped is said again at its next heartbeat.
      workspaces.value[idx] = { ...workspaces.value[idx], agentConnected: connected, ...(connected ? {} : { noAnswerSince: undefined, noAnswerSessionId: undefined, noAnswerTaskIds: undefined }) };
    }
  }

  /**
   * Record the slash commands a workspace's agent is offering.
   *
   * Lives here for the same reason `agentConnected` does: it changes from
   * outside the app — an agent advertises its commands once its session is up,
   * long after any page load — and the composer is not the only surface that
   * will want them. IDs are compared as strings for the reason `findIndex`
   * gives.
   */
  function updateAgentCommands(workspaceId, commands) {
    const idx = findIndex(workspaceId);
    if (idx !== -1) {
      const agentCommands = Array.isArray(commands) && commands.length > 0 ? { commands } : undefined;
      workspaces.value[idx] = { ...workspaces.value[idx], agentCommands };
    }
  }

  /**
   * Record the models a workspace's agent is offering.
   *
   * Lives here for the same reason `agentCommands` does: it changes from
   * outside the app — an agent reports its models when its session comes up,
   * and again every time one is switched — and the name in the composer
   * was otherwise fixed at whatever the last page load fetched. IDs are
   * compared as strings for the reason `findIndex` gives.
   *
   * An empty list clears the field rather than storing an empty object, so
   * `agentModels` keeps meaning "there is a choice here" — which is what the
   * REST payload means by omitting it, and what every reader already assumes.
   */
  function updateAgentModels(workspaceId, models) {
    const idx = findIndex(workspaceId);
    if (idx !== -1) {
      const list = Array.isArray(models?.models) ? models.models : [];
      const agentModels = list.length > 0
        ? {
            configId: models.configId,
            currentModel: models.currentModel,
            // Carried through explicitly, and defaulted to false rather than
            // left undefined: this is what decides whether a picker is offered
            // at all, and an event that dropped it would take the picker away
            // from an agent that can still be told to switch.
            canSet: models.canSet === true,
            models: list,
          }
        : undefined;
      workspaces.value[idx] = { ...workspaces.value[idx], agentModels };
      if (agentModels) learnAgentClient(workspaceId);
    }
  }

  /**
   * Read the name of a workspace's agent once it reports what it offers.
   *
   * A native agent's models and effort come live, but its name only with the
   * workspace: a page loaded before it came up would draw its picker with an
   * initial for an icon until the next read. It has named itself by the time
   * it reports them, so one read finds it; the two reports arriving together
   * share it.
   */
  const clientReads = new Map();
  function learnAgentClient(workspaceId) {
    const key = String(workspaceId);
    if (getWorkspace(key)?.agentClient || clientReads.has(key)) return;
    const read = Promise.resolve()
      .then(() => apiGetWorkspace(key))
      .then((res) => {
        const agentClient = res?.workspace?.agentClient;
        const idx = findIndex(key);
        if (agentClient && idx !== -1) workspaces.value[idx] = { ...workspaces.value[idx], agentClient };
      })
      .catch(() => {})
      .finally(() => clientReads.delete(key));
    clientReads.set(key, read);
  }

  /**
   * Record the reasoning levels a workspace's agent offers. An empty list
   * clears the field, which is how a model without levels hides the picker.
   */
  /**
   * Record every agent attached to a workspace, each with what its own session
   * offers. An empty list clears the field, as the REST payload omits it.
   */
  function updateAgents(workspaceId, agents) {
    const idx = findIndex(workspaceId);
    if (idx === -1) return;
    workspaces.value[idx] = { ...workspaces.value[idx], agents: Array.isArray(agents) && agents.length > 0 ? agents : undefined };
  }

  /**
   * Whether Stop reaches the workspace's agents, and whether every one ends its
   * turns with the usage footer. Both change only as agents arrive and leave,
   * so the agents event carries them: a page loaded earlier would otherwise
   * keep the answers of its last load.
   */
  function updateAgentTurns(workspaceId, { supportsStop, endsTurns }) {
    const idx = findIndex(workspaceId);
    if (idx === -1) return;
    workspaces.value[idx] = { ...workspaces.value[idx], agentSupportsStop: supportsStop === true, agentEndsTurns: endsTurns === true };
  }

  /** Whether the workspace's agent has a question waiting in its terminal. */
  function updateAgentAsking(workspaceId, asking) {
    const idx = findIndex(workspaceId);
    if (idx === -1) return;
    // One that asks waits for a person, and is not said to give no answer.
    const answered = asking === true ? { noAnswerSince: undefined, noAnswerSessionId: undefined, noAnswerTaskIds: undefined } : {};
    workspaces.value[idx] = { ...workspaces.value[idx], ...answered, agentAsking: asking === true };
  }

  /** Since when the workspace's agent has not answered; null while it does. */
  function updateNoAnswer(workspaceId, since, sessionId, taskIds) {
    const idx = findIndex(workspaceId);
    if (idx === -1) return;
    workspaces.value[idx] = { ...workspaces.value[idx], noAnswerSince: since || undefined, noAnswerSessionId: (since && sessionId) || undefined, noAnswerTaskIds: (since && taskIds) || undefined };
    keepNoAnswer(workspaceId, since);
  }

  function updateAgentEffort(workspaceId, effort) {
    const idx = findIndex(workspaceId);
    if (idx === -1) return;
    const list = Array.isArray(effort?.efforts) ? effort.efforts : [];
    const agentEffort = list.length > 0
      ? { configId: effort.configId, currentEffort: effort.currentEffort, canSet: effort.canSet === true, efforts: list }
      : undefined;
    workspaces.value[idx] = { ...workspaces.value[idx], agentEffort };
    if (agentEffort) learnAgentClient(workspaceId);
  }

  // Tasks whose agent session is being taken up again, after a reconnect or
  // to put it on a newly picked model, by task ID. Only ever live: the
  // agent.session event says when it starts and when it is ready, and a
  // stream that drops loses the ready, so it forgets them all.
  const resumingTasks = ref(new Set());

  function updateAgentSession(taskId, state) {
    const next = new Set(resumingTasks.value);
    if (state === 'resuming') next.add(taskId);
    else next.delete(taskId);
    resumingTasks.value = next;
  }

  /** Forget every resuming task: the stream they were told on has dropped. */
  function clearAgentSessions() {
    if (resumingTasks.value.size > 0) resumingTasks.value = new Set();
  }

  /** Whether the task's agent session is being taken up again. */
  function isResuming(taskId) {
    return resumingTasks.value.has(taskId);
  }

  /** The workspace with this ID, or undefined. */
  function getWorkspace(workspaceId) {
    const idx = findIndex(workspaceId);
    return idx === -1 ? undefined : workspaces.value[idx];
  }

  /** Whether this workspace's agent is attached right now. Unknown reads false. */
  function isAgentConnected(workspaceId) {
    return getWorkspace(workspaceId)?.agentConnected === true;
  }

  /** The forks of this workspace, in list order. IDs compared as strings, as `findIndex` explains. */
  function forksOf(workspaceId) {
    if (workspaceId === undefined || workspaceId === null) return [];
    const wanted = String(workspaceId);
    return workspaces.value.filter(w => w.forkOfId && String(w.forkOfId) === wanted);
  }

  function findIndex(workspaceId) {
    if (workspaceId === undefined || workspaceId === null) return -1;
    const wanted = String(workspaceId);
    return workspaces.value.findIndex(w => String(w.id) === wanted);
  }

  onForgetPerson(() => {
    latestFetch += 1;
    workspaces.value = [];
    hasArchived.value = false;
    loading.value = false;
    resumingTasks.value = new Set();
    clientReads.clear();
    noAnswerTimers.forEach(clearTimeout);
    noAnswerTimers.clear();
  });

  return {
    workspaces,
    hasArchived,
    loading,
    fetchWorkspaces,
    updateWorkspaceMetadata,
    updateAgentStatus,
    updateAgentCommands,
    updateAgentModels,
    updateAgentEffort,
    updateAgents,
    updateAgentTurns,
    updateAgentSession,
    clearAgentSessions,
    isResuming,
    updateAgentAsking,
    updateNoAnswer,
    getWorkspace,
    forksOf,
    isAgentConnected
  };
});

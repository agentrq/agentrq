// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Workspace forks, as the interface sees them.
 *
 * A fork is an ordinary workspace with `forkOfId` set: its own queue and agent,
 * the parent's settings, memory and skills. It is left one way only — merged
 * back, which moves its tasks to the parent — so a fork offers no Delete and no
 * Archive anywhere, and a fork cannot itself be forked. The server refuses all
 * of those too; deciding them here is what keeps the buttons from being offered
 * only to be refused.
 */

import { reactive } from 'vue';
import * as api from '../api';
import { useFormat } from './useFormat';
import { byName, isSupervisor } from '../stores/workspaceStore';

const { toKebabCase } = useFormat();

/** The width of a workspace's name on the server, in characters. */
export const MAX_WORKSPACE_NAME = 128;

export function isFork(ws) {
  return !!ws?.forkOfId;
}

/** The id of the workspace whose task list holds this one's: a fork's parent. */
export function listWorkspaceId(ws) {
  return String(ws?.forkOfId || ws?.id || '');
}

/** Whether this workspace may be forked: not a fork, not archived. */
export function canFork(ws) {
  return !!ws && !isFork(ws) && !ws.archivedAt;
}

/**
 * A name cut to what the server accepts, counted in characters rather than
 * UTF-16 units so an emoji is not split in half. Trimmed, as the server trims.
 */
export function fitName(name, max = MAX_WORKSPACE_NAME) {
  const chars = Array.from(String(name ?? '').trim());
  return chars.slice(0, max).join('').trim();
}

/** A name as the workspace form makes one: kebab-case, cut to fit. */
export function kebabName(name, max = MAX_WORKSPACE_NAME) {
  return toKebabCase(fitName(toKebabCase(String(name ?? '')), max));
}

/**
 * What the name prompt starts on: "<parent>-forkNNN", one past the highest
 * number a workspace in the list already carries, so it is never a name in use.
 * Three digits, as a parent can have hundreds of forks; the thousandth is
 * "-fork1000".
 */
export function defaultForkName(parentName, workspaces = []) {
  const base = kebabName(parentName, MAX_WORKSPACE_NAME - '-fork0000'.length);
  const head = base ? `${base}-fork` : 'fork';
  // base is kebab-case, [a-z0-9-] only: nothing in it to escape.
  const taken = new RegExp(`^${head}(\\d+)$`);
  let last = 0;
  for (const w of workspaces) {
    const m = taken.exec(w.name);
    if (m) last = Math.max(last, Number(m[1]));
  }
  return head + String(last + 1).padStart(3, '0');
}

/** The parent's name for a fork: the list carries it, the store is the fallback. */
export function parentName(fork, workspaces = []) {
  if (fork?.forkOf?.name) return fork.forkOf.name;
  const parent = workspaces.find((w) => String(w.id) === String(fork?.forkOfId));
  return parent?.name ?? 'its parent';
}

/**
 * A fork's name under its parent, without the parent's name in front:
 * "ops-try" under "ops" reads "try". The whole name when it does not start
 * with the parent's, or nothing would be left.
 */
export function forkShortName(fork, parent) {
  const name = toKebabCase(fork?.name);
  const prefix = toKebabCase(parent?.name) + '-';
  return prefix.length > 1 && name.startsWith(prefix) && name.length > prefix.length
    ? name.slice(prefix.length)
    : name;
}

/**
 * The workspaces as the sidebar draws them: each parent, then its forks.
 *
 * A fork whose parent is not in the list — archived, or not loaded yet — is
 * shown at the top level rather than hidden, because a fork nobody can see is
 * a fork nobody can merge.
 */
export function workspaceTree(workspaces = []) {
  const ids = new Set(workspaces.map((w) => String(w.id)));
  const forks = new Map();
  for (const w of workspaces) {
    if (isFork(w) && ids.has(String(w.forkOfId))) {
      const key = String(w.forkOfId);
      if (!forks.has(key)) forks.set(key, []);
      forks.get(key).push(w);
    }
  }
  return workspaces
    .filter((w) => !isFork(w) || !ids.has(String(w.forkOfId)))
    .map((w) => ({ workspace: w, forks: forks.get(String(w.id)) ?? [] }));
}

/**
 * A tree with the online above the offline, each part in the order it came,
 * and so each workspace's forks. A workspace is as online as any of its forks,
 * or a fork at work would sink with it; the supervisor leads either way.
 */
export function onlineFirst(tree) {
  const split = (list, up) => [...list.filter(up), ...list.filter((x) => !up(x))];
  const online = (w) => !!w.agentConnected;
  return split(tree, ({ workspace: w, forks }) => isSupervisor(w) || online(w) || forks.some(online))
    .map((g) => ({ ...g, forks: split(g.forks, online) }));
}

/**
 * The workspaces by name, flat, each fork right under its parent. A fork's row carries `fork: true`.
 */
export function sidebarOrder(workspaces = []) {
  return workspaceTree([...workspaces].sort(byName))
    .flatMap((g) => [g.workspace, ...g.forks.map((f) => ({ ...f, fork: true }))]);
}

/**
 * The open workspace's family as tabs: the parent first, then its forks by
 * name, each named as the sidebar names it, the open one `active`. A fork whose
 * parent is not in the list stands alone. None when the workspace is not in it.
 */
export function workspaceTabs(workspaces = [], id) {
  const same = (a) => (w) => String(w.id) === String(a);
  const current = workspaces.find(same(id));
  if (!current) return [];
  const root = (isFork(current) && workspaces.find(same(current.forkOfId))) || current;
  const forks = workspaces.filter((w) => isFork(w) && String(w.forkOfId) === String(root.id)).sort(byName);
  return [
    { workspace: root, label: toKebabCase(root.name), active: root === current },
    ...forks.map((f) => ({ workspace: f, label: forkShortName(f, root), active: f === current })),
  ];
}

/** "1 task is not finished" / "2 tasks are not finished". */
export function unfinishedLabel(n) {
  return n === 1 ? '1 task is not finished' : `${n} tasks are not finished`;
}

/**
 * Why this fork cannot be merged right now, or '' when it can.
 *
 * The count comes from the workspace list and can be a moment old; the server
 * counts again inside the merge and refuses, and that refusal is shown as-is.
 */
export function mergeBlockedReason(fork) {
  const n = Number(fork?.unfinishedTasks) || 0;
  return n > 0 ? unfinishedLabel(n) : '';
}

/**
 * A workspace's forks that can go: the agent offline and no task unfinished.
 * A fork whose agent is online is left out even when idle, as a merge stops it.
 */
export function inactiveForks(parent, workspaces = []) {
  return workspaces
    .filter((w) => isFork(w) && String(w.forkOfId) === String(parent?.id) && !w.agentConnected && !mergeBlockedReason(w))
    .sort(byName);
}

const countOf = (n, one) => `${n} ${n === 1 ? one : `${one}s`}`;

/** What the confirmation of Merge forks says will happen. */
export function mergeForksConfirmMessage(forks, parent, deleteFolders = false) {
  const one = forks.length === 1;
  const moves = `${countOf(forks.length, 'inactive fork')} ${one ? 'is' : 'are'} removed, and ${one ? 'its' : 'their'} tasks move back to ${parent}.`;
  if (!forks.some((f) => f.workingDirectory)) return moves;
  return `${moves} ${deleteFolders
    ? 'Folders on the machines are deleted with any uncommitted changes, and their git branches are kept. A folder that cannot be deleted now is left as it is.'
    : 'Folders on the machines are left as they are.'}`;
}

/** The toast after Merge forks. */
export function mergedForksMessage({ merged, movedTasks }, parent) {
  return `Merged ${countOf(merged, 'fork')} into ${parent}: ${countOf(movedTasks, 'task')} moved back`;
}

/** The toast beside it, as a toast cuts a longer text: the folders it could not delete. */
export function keptFoldersMessage(n) {
  return `${countOf(n, 'folder')} could not be deleted and ${n === 1 ? 'was' : 'were'} kept`;
}

/** What the merge confirmation says will happen. */
export function mergeConfirmMessage(fork, parent, deleteFolder = false) {
  const n = fork?.taskCount;
  const tasks = typeof n === 'number' ? `${n} ${n === 1 ? 'task moves' : 'tasks move'}` : 'its tasks move';
  let folder = 'It has no folder on a machine yet.';
  if (fork?.workingDirectory) {
    folder = deleteFolder
      ? `Its folder on the machine is deleted, and its git branch is kept: ${fork.workingDirectory}`
      : `Its folder on the machine is left as it is: ${fork.workingDirectory}`;
  }
  return `The fork's agent is stopped, ${tasks} back to ${parent}, and the fork is removed. ${folder}`;
}

/** The toast after a merge. */
export function mergedMessage(movedTasks, parent) {
  const n = Number(movedTasks) || 0;
  return `Merged into ${parent}: ${n} ${n === 1 ? 'task' : 'tasks'} moved back`;
}

/**
 * Forking and merging, with the state their two dialogs need.
 *
 * Shared by every place that offers them — the sidebar's menu, the settings
 * page — so both say the same thing and land in the same place.
 *
 * @param {object} deps
 * @param {{ push: Function }} deps.router
 * @param {{ fetchWorkspaces: Function, workspaces: Array }} deps.store
 * @param {{ notifySuccess: Function, notifyInfo: Function, notifyError: Function }} deps.toasts
 */
export function useForkActions({
  router,
  store,
  toasts,
  forkWorkspace = api.forkWorkspace,
  mergeFork = api.mergeFork,
  fetchTaskCounts = api.fetchTaskCounts,
}) {
  const state = reactive({
    forking: null,
    forkName: '',
    merging: null,
    // The parent whose inactive forks are being merged, and those forks.
    mergingForks: null,
    busy: false,
  });

  function startFork(ws) {
    if (!canFork(ws)) return;
    state.forking = ws;
    state.forkName = defaultForkName(ws.name, store.workspaces);
  }

  function cancelFork() {
    state.forking = null;
  }

  /** Makes the fork, and goes to it. Resolves to the fork, or null. */
  async function confirmFork(name = state.forkName) {
    const parent = state.forking;
    if (!parent || state.busy) return null;
    state.busy = true;
    try {
      const res = await forkWorkspace(parent.id, { name: kebabName(name) });
      const fork = res?.workspace;
      state.forking = null;
      await store.fetchWorkspaces();
      toasts.notifySuccess(`Forked ${parent.name}`);
      if (fork?.id) router.push(`/workspaces/${fork.id}`);
      return fork ?? null;
    } catch (err) {
      toasts.notifyError(err.message);
      return null;
    } finally {
      state.busy = false;
    }
  }

  /**
   * Opens the confirmation, unless the fork is known to be blocked.
   *
   * The counts are read now rather than taken from the list, so the dialog
   * says how many tasks move as of the moment somebody is deciding. Without
   * them it still opens, saying "its tasks" instead of a number.
   */
  async function startMerge(fork) {
    if (!isFork(fork) || mergeBlockedReason(fork)) return;
    let taskCount;
    try {
      const c = await fetchTaskCounts(fork.id);
      taskCount = (c.ongoing || 0) + (c.notstarted || 0) + (c.scheduled || 0) + (c.completed || 0);
    } catch {
      taskCount = undefined;
    }
    state.merging = { ...fork, taskCount };
  }

  function cancelMerge() {
    state.merging = null;
  }

  /** Merges, then goes to the parent. A refusal is shown as the server wrote it. */
  async function confirmMerge(deleteFolder = false) {
    const fork = state.merging;
    if (!fork || state.busy) return null;
    state.busy = true;
    const parent = parentName(fork, store.workspaces);
    try {
      const res = await mergeFork(fork.id, { deleteFolder });
      state.merging = null;
      await store.fetchWorkspaces();
      toasts.notifySuccess(mergedMessage(res?.movedTasks, parent));
      router.push(`/workspaces/${res?.parentId || fork.forkOfId}`);
      return res;
    } catch (err) {
      state.merging = null;
      toasts.notifyError(err.message);
      return null;
    } finally {
      state.busy = false;
    }
  }

  /** Opens the confirmation of Merge forks, unless none of them is inactive. */
  function startMergeForks(parent) {
    const forks = inactiveForks(parent, store.workspaces);
    if (forks.length) state.mergingForks = { parent, forks };
  }

  function cancelMergeForks() {
    state.mergingForks = null;
  }

  /**
   * Merges one fork, its folder deleted only if it can be: a refusal is tried
   * again with the folder kept, and one for another reason is refused again.
   */
  async function mergeOne(fork, deleteFolder) {
    try {
      return { ...(await mergeFork(fork.id, { deleteFolder })), keptFolder: false };
    } catch (err) {
      if (!deleteFolder || err.status !== 409) throw err;
      return { ...(await mergeFork(fork.id, { deleteFolder: false })), keptFolder: true };
    }
  }

  /**
   * Merges the confirmed forks one after another, then goes to the parent. One
   * that fails stops no other and is named, as is one whose agent came online
   * or that was given a task while the dialog was open: it is not merged.
   */
  async function confirmMergeForks(deleteFolders = false) {
    if (!state.mergingForks || state.busy) return null;
    const { parent, forks } = state.mergingForks;
    state.busy = true;
    const done = { merged: 0, movedTasks: 0, keptFolders: 0 };
    const failed = [];
    try {
      for (const fork of forks) {
        try {
          if (!inactiveForks(parent, store.workspaces).some((f) => f.id === fork.id)) throw new Error('it is no longer inactive');
          const res = await mergeOne(fork, deleteFolders && !!fork.workingDirectory);
          done.merged += 1;
          done.movedTasks += Number(res.movedTasks) || 0;
          if (res.keptFolder) done.keptFolders += 1;
        } catch (err) {
          failed.push(`${fork.name}: ${err.message}`);
        }
      }
      state.mergingForks = null;
      if (done.merged) toasts.notifySuccess(mergedForksMessage(done, parent.name));
      if (done.keptFolders) toasts.notifyInfo(keptFoldersMessage(done.keptFolders));
      if (failed.length) toasts.notifyError(`${countOf(failed.length, 'fork')} not merged. ${failed.join('; ')}`);
      await store.fetchWorkspaces();
      if (done.merged) router.push(`/workspaces/${parent.id}`);
      return { ...done, failed };
    } finally {
      state.busy = false;
    }
  }

  return {
    state, startFork, cancelFork, confirmFork, startMerge, cancelMerge, confirmMerge,
    startMergeForks, cancelMergeForks, confirmMergeForks,
  };
}

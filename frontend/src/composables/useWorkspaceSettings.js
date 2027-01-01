// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { computed, ref } from 'vue';

/**
 * Workspace settings tabs and their editing policies.
 *
 * The settings screen is shared between tabs that edit workspace properties
 * (persisted through `updateWorkspace`), read-only screens (agent memories),
 * dedicated integration flows (slack), and destructive actions (danger zone).
 *
 * The bottom action bar carrying "Cancel" and "Update Workspace" belongs only
 * to the editable tabs of an active workspace.
 */

/**
 * Tabs on the workspace settings screen with form fields that save changes via
 * the bottom action bar.
 */
export const EDITABLE_SETTINGS_TABS = Object.freeze([
  'general',
  'input',
  'automations',
  'notifications',
]);

/**
 * Tabs on the workspace settings screen that are read-only views.
 */
export const READ_ONLY_SETTINGS_TABS = Object.freeze([
  'memories',
]);

/**
 * Reports whether a given settings tab is read-only.
 *
 * @param {string} tab
 * @returns {boolean}
 */
export function isReadOnlySettingsTab(tab) {
  return READ_ONLY_SETTINGS_TABS.includes(tab);
}

/**
 * Determines whether the bottom action bar (Cancel and Update Workspace buttons)
 * should be displayed.
 *
 * The action bar is shown only for editable tabs. Read-only tabs (memories),
 * tabs that act at once (storage, slack, danger), and archived workspaces omit
 * it.
 *
 * @param {string} tab The ID of the currently active tab.
 * @param {{ archivedAt?: string | null } | boolean | null} [workspaceOrArchived] Workspace object or boolean archive flag.
 * @returns {boolean}
 */
export function shouldShowSettingsActionBar(tab, workspaceOrArchived = null) {
  if (!EDITABLE_SETTINGS_TABS.includes(tab)) {
    return false;
  }
  if (typeof workspaceOrArchived === 'boolean') {
    return !workspaceOrArchived;
  }
  if (workspaceOrArchived && Boolean(workspaceOrArchived.archivedAt)) {
    return false;
  }
  // Everything on these two tabs is inherited by a fork, so there is nothing
  // on them a fork can save.
  if (workspaceOrArchived?.forkOfId && FORK_INHERITED_TABS.includes(tab)) {
    return false;
  }
  return true;
}

/** The tabs whose every field a fork takes from its parent. */
export const FORK_INHERITED_TABS = Object.freeze(['automations', 'notifications']);

/**
 * The fields a fork takes from its parent, as the server's
 * `Workspace.ForkSettings()` lists them. A fork's update carries them exactly
 * as the workspace came, since the server refuses any change to them there.
 */
export const FORK_INHERITED_FIELDS = Object.freeze([
  'notificationSettings',
  'autoAllowedTools',
  'allowAllCommands',
  'clearContextDefault',
  'selfLearningLoopNote',
  'inputSendDelaySeconds',
]);

/**
 * What the settings form sends on save.
 *
 * For a fork the inherited fields are the workspace's own, untouched: the form
 * fills in defaults the stored settings may not have (email as a channel, say),
 * and a default the parent never had reads as a change, which the server
 * refuses. Left out, a JSON setting is not touched at all.
 *
 * @param {object} form
 * @param {object | null} workspace as loaded
 */
export function workspaceUpdatePayload(form, workspace) {
  if (!workspace?.forkOfId) return form;
  const payload = { ...form };
  for (const field of FORK_INHERITED_FIELDS) {
    const value = workspace[field] ?? UNSET[field];
    if (value === undefined) delete payload[field];
    else payload[field] = value;
  }
  return payload;
}

/** What an absent scalar setting means; the JSON ones are simply left out. */
const UNSET = { allowAllCommands: false, clearContextDefault: false, selfLearningLoopNote: '', inputSendDelaySeconds: 0 };

/** The settings the form holds, freshly copied. Its keys are all Save can send. */
export function settingsForm(workspace) {
  const stored = workspace?.notificationSettings;
  // Email is offered where nothing is turned on yet. Where events are on and no
  // channel is stored, none is chosen: nothing is being sent.
  const channels = stored?.channels || (Object.values(stored || {}).includes(true) ? [] : ['email']);
  return {
    name: workspace?.name || '',
    description: workspace?.description || '',
    icon: workspace?.icon || '',
    notificationSettings: {
      taskCreated: stored?.taskCreated || false,
      taskStatusUpdated: stored?.taskStatusUpdated || false,
      taskReceivedMessage: stored?.taskReceivedMessage || false,
      workspaceArchived: stored?.workspaceArchived || false,
      workspaceUnarchived: stored?.workspaceUnarchived || false,
      agentNeedsInput: stored?.agentNeedsInput || false,
      channels: [...channels],
    },
    autoAllowedTools: [...(workspace?.autoAllowedTools || [])],
    allowAllCommands: workspace?.allowAllCommands || false,
    clearContextDefault: workspace?.clearContextDefault || false,
    selfLearningLoopNote: workspace?.selfLearningLoopNote || '',
    inputSendDelaySeconds: workspace?.inputSendDelaySeconds || 0,
    workingDirectory: workspace?.workingDirectory || '',
  };
}

const NOTIFICATION = 'notificationSettings';
const NOTIFICATION_KEYS = Object.keys(settingsForm()[NOTIFICATION]);
const PATHS = Object.keys(settingsForm()).flatMap((key) =>
  key === NOTIFICATION ? NOTIFICATION_KEYS.map((name) => `${NOTIFICATION}.${name}`) : [key],
);

const at = (form, path) => path.split('.').reduce((value, key) => value[key], form);

function put(form, path, value) {
  const keys = path.split('.');
  const last = keys.pop();
  keys.reduce((object, key) => object[key], form)[last] = value;
}

const without = (list, other) => list.filter((item) => !other.includes(item));
/** The entries turned on or off between two lists, each with where it went. */
const switched = (before, now) =>
  Object.fromEntries([...without(now, before).map((name) => [name, true]), ...without(before, now).map((name) => [name, false])]);
const copy = (value) => JSON.parse(JSON.stringify(value));

/** Whether two values of one setting are the same; a list's order says nothing. */
const same = (a, b) =>
  Array.isArray(a) ? without(a, b).length === 0 && without(b, a).length === 0 : a === b;

/**
 * Brings the form up to the server's. A setting changed on the page keeps its
 * value and its `was`; a list keeps what was added to it and removed from it.
 */
function takeLatest(form, was, latest) {
  for (const path of PATHS) {
    const mine = at(form, path);
    const before = at(was, path);
    const now = at(latest, path);
    if (Array.isArray(now)) {
      const kept = without(now, without(before, mine));
      put(form, path, [...kept, ...without(without(mine, before), now)]);
      put(was, path, [...now]);
    } else if (mine === before || mine === now) {
      // Also the same change made in both places: it is no longer this page's
      // own, or a later undo elsewhere would be undone here.
      put(form, path, now);
      put(was, path, now);
    }
  }
}

/**
 * The settings changed both on the page and elsewhere, to different values.
 * A list never is one, and a switch cannot be: it has no third value.
 */
function changedInBoth(form, was, latest) {
  return PATHS.filter((path) => {
    const mine = at(form, path);
    const before = at(was, path);
    const now = at(latest, path);
    return !Array.isArray(now) && mine !== before && now !== before && now !== mine;
  });
}

/**
 * What was changed on the page. Where no channels are stored, those shown go
 * with a change to any notification setting. A switch nothing is stored for is
 * off without being sent, and sent it could undo another save's.
 */
export function changesMade(form, was, workspace) {
  const changes = {};
  for (const key of Object.keys(form)) {
    if (key !== NOTIFICATION && !same(form[key], was[key])) changes[key] = copy(form[key]);
  }
  const mine = form[NOTIFICATION];
  const changed = NOTIFICATION_KEYS.filter((key) => !same(mine[key], was[NOTIFICATION][key]));
  if (changed.length) {
    const sent = NOTIFICATION_KEYS.filter((key) => changed.includes(key) || (key === 'channels' && workspace?.[NOTIFICATION]?.[key] == null));
    changes[NOTIFICATION] = copy(Object.fromEntries(sent.map((key) => [key, mine[key]])));
    // The server turns these alone, so a channel turned elsewhere at the same
    // moment stays. An older server reads the list, which is still sent.
    if (sent.includes('channels')) changes[NOTIFICATION].channelSwitches = switched(was[NOTIFICATION].channels, mine.channels);
  }
  return changes;
}

/**
 * `changesMade`'s form and starting point, from copies taken when Save was
 * pressed, brought up to a fresh read: for a save that outlives its page.
 */
export function broughtUp(form, was, workspace) {
  const latest = settingsForm(workspace);
  takeLatest(form, was, latest);
  return { form, was, workspace, clashes: changedInBoth(form, was, latest) };
}

/**
 * The form of a settings page that stays open while the workspace changes
 * elsewhere: what the person typed, what they started from, and what the server
 * last said.
 */
export function useSettingsForm() {
  const form = ref(settingsForm());
  const was = ref(settingsForm());
  const latest = ref(settingsForm());

  /** Starts on a workspace: nothing typed before is kept. */
  function show(workspace) {
    form.value = settingsForm(workspace);
    was.value = settingsForm(workspace);
    latest.value = settingsForm(workspace);
  }

  /** Takes a fresh read of the same workspace. */
  function take(workspace) {
    latest.value = settingsForm(workspace);
    takeLatest(form.value, was.value, latest.value);
  }

  const clashes = computed(() => changedInBoth(form.value, was.value, latest.value));
  const saved = (path) => at(latest.value, path);

  /** The page's value is to overwrite the saved one. */
  function keepMine(path) {
    put(was.value, path, saved(path));
  }

  function useSaved(path) {
    put(form.value, path, saved(path));
    keepMine(path);
  }

  /** The form as it is being sent. */
  const snapshot = () => copy(form.value);

  /** A copy of what the person started from. */
  const startedFrom = () => copy(was.value);

  /** Takes the server's answer to a save; what was typed since `sent` stays. */
  function accept(sent, workspace) {
    // A copy: `sent` may be the very body the caller sent.
    was.value = copy(sent);
    take(workspace);
  }

  return { form, was, clashes, saved, show, take, keepMine, useSaved, snapshot, startedFrom, accept };
}

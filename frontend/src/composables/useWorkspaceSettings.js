// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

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

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** A settings page's built-in tabs with the add-ons' among them: each after
 * the built-in tab its `after` names, or else after every built-in one. */
export function withAddOnTabs(builtIn, addOnTabs) {
  const entry = ({ id, label, icon }) => ({ id, label, icon });
  return [
    ...builtIn.flatMap((t) => [t, ...addOnTabs.filter((a) => a.after === t.id).map(entry)]),
    ...addOnTabs.filter((a) => !builtIn.some((t) => t.id === a.after)).map(entry),
  ];
}

/** The last tab of a settings page, for what cannot be undone: `SettingsTabs`
 * draws it red, below a rule. */
export const DANGER_TAB = {
  id: 'danger', label: 'Danger Zone', divider: true, danger: true,
  icon: 'M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z',
};

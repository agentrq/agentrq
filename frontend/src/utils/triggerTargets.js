// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Where an event's trigger creates its work, as the trigger form's one
 * choice: a workspace, `w:<id>`, or an add-on's target, `t:<kind>:<id>`
 * (src/addons.js `triggerTargets`). The server's trigger names one or the
 * other: `workspaceId`, or `targetKind` and `targetId`.
 */

/** The picker's value for a trigger, '' for none. */
export function targetValue(trigger) {
  if (trigger?.targetKind) return `t:${trigger.targetKind}:${trigger.targetId}`
  return trigger?.workspaceId ? `w:${trigger.workspaceId}` : ''
}

/** A picker's value read back: `{ kind, id }`, kind '' for a workspace. */
export function parseTarget(value) {
  if (value.startsWith('t:')) {
    const at = value.indexOf(':', 2)
    return { kind: value.slice(2, at), id: value.slice(at + 1) }
  }
  return { kind: '', id: value.slice(2) }
}

/** "a" or "an", before `word`. */
export const article = (word) => (/^[aeiou]/i.test(word) ? 'an' : 'a')

/** `word` with its first letter capital. */
export const capital = (word) => word.charAt(0).toUpperCase() + word.slice(1)

/**
 * The target a trigger names, found among what each kind loaded:
 * `{ source, target, group }`, `{ source }` when it cannot be seen any more,
 * or null for a workspace's trigger or a kind no add-on that is on offers.
 * `sources` are `triggerTargets` entries, each with its loaded `groups`.
 */
export function triggerTarget(trigger, sources) {
  if (!trigger?.targetKind) return null
  const source = sources.find((s) => s.kind === trigger.targetKind)
  if (!source) return null
  return { source, ...source.find(source.groups ?? [], trigger.targetId) }
}

/**
 * Each kind of target with its groups read, `[{ ...entry, groups }]`. A kind
 * whose read fails has none, so the form still offers the rest.
 */
export async function loadTriggerSources(entries) {
  return Promise.all(entries.map(async (entry) => ({ ...entry, groups: await entry.load().catch(() => []) })))
}

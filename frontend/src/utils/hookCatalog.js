// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The hooks one may pick from: the catalog's and the server's, as one list.
 */

export const BUILT_IN = 'Built in'
export const YOURS = 'Your hooks'

/**
 * One list of what can be registered. A catalog hook already on the server
 * is that hook, found by the catalog's mark or, while that lags an install,
 * by name; one not yet there is offered only when the account may add its
 * own, since adding it installs it. A hook on the server that the catalog
 * does not list keeps a group of its own.
 *
 * Each entry: { key, name, version, description, group, category, icon,
 * inputs, events, hook (the server's, or null), entry (the catalog's, or
 * null), upgrade (the catalog's newer version, or '') }.
 */
export function pickable(available, catalog) {
  const hooks = (available?.hooks ?? []).filter((h) => h.enabled)
  const mayAdd = !!available?.allowUserHooks
  const byId = new Map(hooks.map((h) => [h.id, h]))
  const byName = new Map(hooks.map((h) => [h.name, h]))
  const listed = new Set()
  const out = []
  for (const c of catalog?.hooks ?? []) {
    const installed = c.installed
    const hook = (installed ? byId.get(installed.hookId) : byName.get(c.name)) ?? null
    if (installed) listed.add(installed.hookId)
    if (hook) listed.add(hook.id)
    // Installed but off, or not there and not ours to add: nothing to pick.
    if (!hook && (installed || !mayAdd)) continue
    const upgrade = mayAdd && installed?.fromCatalog && !installed.builtIn && installed.version !== c.version ? c.version : ''
    out.push({
      key: `catalog:${c.name}`, name: c.name, version: hook?.version ?? c.version, description: c.description,
      group: c.group, category: c.category, icon: c.icon, inputs: c.inputs ?? [], events: c.events ?? [],
      hook, entry: c, upgrade,
    })
  }
  for (const h of hooks) {
    if (listed.has(h.id)) continue
    out.push({
      key: `hook:${h.id}`, name: h.name, version: h.version, description: h.description,
      group: h.builtIn ? BUILT_IN : YOURS, category: '', icon: h.icon, inputs: h.inputs ?? [], events: h.events ?? [],
      hook: h, entry: null, upgrade: '',
    })
  }
  return out.sort((a, b) => a.name.localeCompare(b.name))
}

// Whether an entry holds every word of a search, in its name, description,
// group, category or events.
export function matches(entry, search) {
  const text = [entry.name, entry.description, entry.group, entry.category, ...entry.events.map((e) => e.name)]
    .join(' ').toLowerCase()
  return search.toLowerCase().split(/\s+/).filter(Boolean).every((word) => text.includes(word))
}

// The groups in the order the list first names them.
export function groupsOf(entries) {
  return [...new Set(entries.map((e) => e.group).filter(Boolean))]
}

// Entries under their category's heading, or their group's when they have
// none, the headings in alphabetical order.
export function sections(entries) {
  const by = new Map()
  for (const e of entries) {
    const title = e.category || e.group
    if (!by.has(title)) by.set(title, [])
    by.get(title).push(e)
  }
  return [...by].sort(([a], [b]) => a.localeCompare(b)).map(([title, items]) => ({ title, items }))
}

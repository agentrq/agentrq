// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The add-ons the app knows: this repository's (addons/index.js), the
 * edition's (its `addOns` slot, where a commercial one is listed) and another
 * repository's (addons/external.js, untracked, and absent unless a build
 * writes it: the glob then finds nothing). The server says which are on, in
 * the signed-in user's `addons`, and only those show.
 *
 * An add-on is `{ name, workspaceSettingsTabs }`: `name` is the server
 * add-on's, and each tab is `{ id, label, icon, component }`, drawn in a
 * workspace's settings with `workspaceId` and `isFork`.
 */
import { computed, ref } from 'vue'

import inRepo from '../addons/index.js'
import { fetchUser } from './api'
import { editionAddOns } from './edition'

const external = import.meta.glob('../addons/external.js', { eager: true, import: 'default' })

/** Every add-on the bundle holds: this repository's, then the edition's, then the external ones. */
export function registeredAddOns(own = inRepo, more = external, edition = editionAddOns) {
  return [...own, ...edition, ...Object.values(more).flat()]
}

/** The add-ons the user's server has on, in the bundle's order. */
export function addOnsOn(user, all = registeredAddOns()) {
  const on = new Set(user?.addons ?? [])
  return all.filter((a) => on.has(a.name))
}

/** A workspace's settings tabs from the add-ons that are on, each id made the add-on's own. */
export function workspaceSettingsTabs(addOns) {
  return addOns.flatMap((a) => (a.workspaceSettingsTabs ?? []).map((t) => ({ ...t, id: `addon-${a.name}-${t.id}` })))
}

/** The add-ons that are on, once the user is read; none until then, or if it cannot be. */
export function useAddOns(all = registeredAddOns()) {
  const user = ref(null)
  fetchUser().then((u) => { user.value = u }, () => {})
  return computed(() => addOnsOn(user.value, all))
}

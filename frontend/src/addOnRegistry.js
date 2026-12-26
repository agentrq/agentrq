// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The add-ons the bundle holds, and which of them the server has on, apart
 * from the bundle itself: src/addons.js hands the bundle over as it loads.
 * An add-on's own modules read them here, never from src/addons.js, which
 * imports them: such as Teams, which keeps a registry of what the others
 * give it.
 */
import { computed, shallowRef } from 'vue'

import { fetchAdminSession, fetchUser } from './api'

let bundle = []

/** Hands over every add-on the bundle holds; src/addons.js does, as it loads. */
export function setRegisteredAddOns(list) {
  bundle = list
}

/** Every add-on the bundle holds, as src/addons.js handed them over. */
export const bundledAddOns = () => bundle

/** The add-ons the user's server has on, in the bundle's order. */
export function addOnsOn(user, all = bundle) {
  const on = new Set(user?.addons ?? [])
  return all.filter((a) => on.has(a.name))
}

/**
 * The add-ons that are on, once the user is read; none until then, or if it
 * cannot be. Each as the bundle holds it, never made reactive.
 */
export function useAddOns(all = bundle) {
  const on = shallowRef([])
  onAddOns(all).then((list) => { on.value = list })
  return computed(() => on.value)
}

/** The add-ons that are on, once the user is read; none if it cannot be. */
export async function onAddOns(all = bundle) {
  try {
    return addOnsOn(await fetchUser(), all)
  } catch {
    return []
  }
}

/** Whether the signed-in user's server has add-on `name` on; false if that cannot be read. */
export async function addOnIsOn(name) {
  return (await onAddOns()).some((a) => a.name === name)
}

// The names of the add-ons that are on, as the operator's pages are told of
// them, where no user is signed in; null until read. Kept from page to page,
// so the menu does not grow again on each.
const adminOn = shallowRef(null)

/**
 * Reads who is signed in to the operator's pages, and with it which add-ons
 * are on; null when nobody is.
 */
export async function readAdminSession() {
  const session = await fetchAdminSession()
  if (session) adminOn.value = session.addons ?? []
  return session
}

/** Whether add-on `name` is on, as last read; true while that is not known. */
export const adminAddOnIsOn = async (name) => adminOn.value?.includes(name) ?? true

/** Every add-on page of the operator's in the bundle: `[{ to, label, icon, component, addOn }]`. */
export function bundledAdminPages(all = bundle) {
  return all.flatMap((a) => (a.adminPages ?? []).map(({ id, ...page }) => ({ ...page, to: `/admin/${id}`, addOn: a.name })))
}

/** Those of the add-ons that are on, once read. */
export const adminPagesOn = () => bundledAdminPages().filter((p) => adminOn.value?.includes(p.addOn))

// What a page of an add-on that is off draws: nothing, as an unknown path.
const OFF_PAGE = { name: 'AddOnOff', render: () => null }

// A page's component, from `() => import(...)`, or the component itself.
async function pageComponent(c) {
  if (typeof c !== 'function') return c
  const m = await c()
  return m.default ?? m
}

/**
 * A page's component (`() => import(...)`, or the component), loaded once
 * the server is known to have add-on `name` on; while it is off, the page
 * draws what an unknown path does: nothing.
 */
export function whileOn(name, component, isOn = addOnIsOn) {
  return async () => ((await isOn(name)) ? pageComponent(component) : OFF_PAGE)
}

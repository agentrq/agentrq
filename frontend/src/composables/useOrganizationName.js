// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The name of the account being worked on, for somebody who can work on more
 * than one; '' for everybody else. Kept in this browser, so that a page being
 * loaded keeps room for it and nothing moves once it is read. Said once after
 * a switch, which is also how joining one ends.
 */
import { computed, watch } from 'vue'
import { ARRIVED_KEY, ORGANIZATION_KEY } from '../utils/organizationKeys'
import { useToasts } from './useToasts'

// A browser that refuses storage keeps no name and says nothing.
function attempt(run) {
  try {
    return run()
  } catch {
    return null
  }
}

/**
 * @param {import('vue').Ref<Array<{id: string, name: string, to?: string}>>} accounts
 * @param {import('vue').Ref<boolean>} known  whether `accounts` has been read
 * @param {import('vue').Ref<string>} current  the id of the one worked on, '' until known
 * @returns `name` to show, and `room`: whether there is, or is about to be, one
 */
export function useOrganizationName(accounts, known, current) {
  const { addToast } = useToasts()
  const read = computed(() => {
    // One with a page of its own (`to`) is an invitation, not one they are in.
    const mine = accounts.value.filter((a) => !a.to)
    return mine.length > 1 ? mine.find((a) => a.id === current.value)?.name ?? '' : ''
  })
  const kept = () => attempt(() => JSON.parse(globalThis.localStorage.getItem(ORGANIZATION_KEY)))
  const listed = () => known.value && !!current.value
  const name = computed(() => {
    if (listed()) return read.value
    const last = kept()
    return current.value && last?.account === current.value ? last.name : ''
  })
  // Kept for any account: somebody who was shown one is on one of several.
  const room = computed(() => (listed() ? !!read.value : !!kept()))

  watch([known, current, read], () => {
    if (!known.value || !current.value) return
    attempt(() => {
      if (read.value) globalThis.localStorage.setItem(ORGANIZATION_KEY, JSON.stringify({ account: current.value, name: read.value }))
      else globalThis.localStorage.removeItem(ORGANIZATION_KEY)
    })
    const arrived = attempt(() => globalThis.sessionStorage.getItem(ARRIVED_KEY))
    if (arrived === null) return
    attempt(() => globalThis.sessionStorage.removeItem(ARRIVED_KEY))
    if (read.value) addToast(`You are now in ${read.value}.`)
  }, { immediate: true })

  return { name, room }
}

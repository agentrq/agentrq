// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { nextTick, provide, ref, watch } from 'vue'
import { adminConfig } from '../addons'
import { isBlock } from '../utils/configEntries'
import { pathOf } from '../utils/configMistakes'
import { goToField } from '../utils/forms'
import { refusedSetting, settingPlace } from '../utils/settingName'

/** What an entry of each list is called, by the list's path. */
export const LISTS = { 'regions.list': { noun: 'region', label: 'Regions' }, ...adminConfig().lists }

/**
 * The setting the last save of a config block was refused for, marked at its
 * field by AdminConfigFields until it is changed or saved again: { path,
 * message, holder, field }. holder is the object the field is in, so the mark
 * stays with a list entry that moves. draftOf(key) is the block being edited.
 */
export function useConfigRefusal(draftOf) {
  const refusal = ref(null)
  provide('configRefusal', refusal)
  watch(() => refusal.value && JSON.stringify(refusal.value.holder[refusal.value.field]), (now, was) => {
    if (was !== null && now !== null) refusal.value = null
  })

  return {
    /** Where the setting marked is now, in the block key: its path, or '' for none. */
    path: (key) => {
      const at = refusal.value?.path.startsWith(`${key}.`) && pathOf(refusal.value.holder, draftOf(key), key)
      return at ? `${at}.${refusal.value.field}` : ''
    },

    /**
     * Marks the setting the server's error for the block key names, and says it
     * in the page's own words, as "Europe, Name: it must be set."; '' when it
     * names none. A group or a list it names is said and not marked.
     */
    mark(error, key) {
      const named = refusedSetting(error)
      const place = named?.path.startsWith(`${key}.`) && settingPlace(named.path, draftOf(key), LISTS)
      if (!place) return ''
      const steps = named.path.split('.').slice(1)
      const field = steps.pop()
      const holder = steps.reduce((v, k) => v[k], draftOf(key))
      const list = Array.isArray(holder[field]) && LISTS[named.path.replace(/\.\d+(?=\.|$)/g, '')]
      if (!isBlock(holder[field]) && !list) refusal.value = { ...named, field, holder }
      return `${place}: ${named.message}`
    },

    /** Goes to the field of the setting marked, if one is. */
    async goTo() {
      if (!refusal.value) return
      const { path } = refusal.value
      await nextTick()
      return goToField(`config-input-${path}`)
    },

    /** Takes the mark away, of any block or of the block key alone. */
    forget(key) {
      if (!key || refusal.value?.path.startsWith(`${key}.`)) refusal.value = null
    },
  }
}

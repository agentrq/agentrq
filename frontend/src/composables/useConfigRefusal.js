// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { nextTick, provide, ref, watch } from 'vue'
import { adminConfig } from '../addons'
import { pathOf } from '../utils/configEntries'
import { refusedSetting, settingPlace } from '../utils/settingName'

const LISTS = { 'regions.list': { noun: 'region' }, ...adminConfig().lists }

/** The objects and lists of the block at path, by the path of each. */
function holdersOf(block, path, into = new Map()) {
  into.set(path, block)
  for (const [key, value] of Object.entries(block)) if (value !== null && typeof value === 'object') holdersOf(value, `${path}.${key}`, into)
  return into
}

/**
 * The setting the last save of a config block was refused for, marked at its
 * field by AdminConfigFields until it is changed or saved again: { path,
 * message, holder, field }. holder is the object the field is in, so the mark
 * stays with a list entry that moves. draftOf(key) is the block being edited.
 */
export function useConfigRefusal(draftOf) {
  const refusal = ref(null)
  // The block as it was last sent, which the server's error is about: a copy of
  // it, and its groups and entries themselves by the path each had.
  let sent = {}
  provide('configRefusal', refusal)
  watch(() => refusal.value && JSON.stringify(refusal.value.holder[refusal.value.field]), (now, was) => {
    if (was !== null && now !== null) refusal.value = null
  })

  /** Takes the mark away, of any block or of the block key alone. */
  function forget(key) {
    if (!key || refusal.value?.path.startsWith(`${key}.`)) refusal.value = null
  }

  return {
    forget,

    /** Called as the block key is sent: an earlier mark goes, and its list may change before the answer. */
    sending(key) {
      forget(key)
      sent = { block: JSON.parse(JSON.stringify(draftOf(key))), holders: holdersOf(draftOf(key), key) }
    },

    /**
     * Marks the setting the server's error for the block key names, and says it
     * in the page's own words, as "Europe, Name: it must be set."; '' when it
     * names none. One whose entry is gone meanwhile is said and not marked.
     */
    mark(error, key) {
      const named = refusedSetting(error)
      const place = named?.path.startsWith(`${key}.`) && settingPlace(named.path, sent.block, LISTS)
      if (!place) return ''
      const steps = named.path.split('.')
      const field = steps.pop()
      const holder = sent.holders.get(steps.join('.'))
      const at = pathOf(holder, draftOf(key), key)
      if (at) refusal.value = { ...named, path: `${at}.${field}`, field, holder }
      return `${place}: ${named.message}`
    },

    /** Goes to the field of the setting marked, if one is. */
    async goTo() {
      if (!refusal.value) return
      const { path } = refusal.value
      await nextTick()
      const field = document.getElementById(`config-input-${path}`)
      field?.focus()
      field?.scrollIntoView?.({ block: 'center' })
    },
  }
}

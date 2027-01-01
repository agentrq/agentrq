// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { computed, provide, shallowRef, toRaw } from 'vue'
import { configMistakes } from '../utils/configMistakes'

/**
 * What is typed wrong in the config block being edited, said at a field once
 * it is left or a save is asked for, and no more while it is typed in again.
 * read() gives the block as { draft, stored, key }.
 */
export function useConfigMistakes(read) {
  // The fields left: { holder, key }.
  const left = shallowRef([])
  const same = (holder, key) => (l) => l.holder === toRaw(holder) && l.key === key
  const all = computed(() => {
    const { draft, stored, key } = read()
    return configMistakes(draft, stored, key)
  })
  const said = computed(() => all.value.filter((m) => left.value.some(same(m.holder, m.key))))

  provide('configMistakes', {
    of: (holder, key) => said.value.find((m) => same(holder, key)({ ...m, holder: toRaw(m.holder) }))?.message ?? '',
    leave: (holder, key) => { left.value = [...left.value, { holder: toRaw(holder), key }] },
    edit: (holder, key) => { left.value = left.value.filter((l) => !same(holder, key)(l)) },
  })

  return {
    said,
    /** Says every mistake there is; whether there is one. */
    check() {
      left.value = [...left.value, ...all.value.map((m) => ({ holder: toRaw(m.holder), key: m.key }))]
      return all.value.length > 0
    },
  }
}

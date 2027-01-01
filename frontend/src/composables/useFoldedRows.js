// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { ref } from 'vue'

/** Which groups have their rows folded away, by id, remembered in this browser under `key`: the sidebar's workspaces, unless a page names its own. */
export function useFoldedRows(key = 'agentrq:sidebarCollapsedForks') {
  const folded = ref(new Set((() => {
    try { return JSON.parse(localStorage.getItem(key) ?? '[]') } catch { return [] }
  })()))
  const isFolded = (id) => folded.value.has(String(id))
  function toggleFold(id) {
    const next = new Set(folded.value)
    next.has(String(id)) ? next.delete(String(id)) : next.add(String(id))
    folded.value = next
    try { localStorage.setItem(key, JSON.stringify([...next])) } catch { /* not remembered */ }
  }
  return { isFolded, toggleFold }
}

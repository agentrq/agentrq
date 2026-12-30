// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { ref } from 'vue'

/** Which of the sidebar's workspaces have their rows folded away, by id, remembered in this browser. */
const KEY = 'agentrq:sidebarCollapsedForks'

export function useFoldedRows() {
  const folded = ref(new Set((() => {
    try { return JSON.parse(localStorage.getItem(KEY) ?? '[]') } catch { return [] }
  })()))
  const isFolded = (id) => folded.value.has(String(id))
  function toggleFold(id) {
    const next = new Set(folded.value)
    next.has(String(id)) ? next.delete(String(id)) : next.add(String(id))
    folded.value = next
    try { localStorage.setItem(KEY, JSON.stringify([...next])) } catch { /* not remembered */ }
  }
  return { isFolded, toggleFold }
}

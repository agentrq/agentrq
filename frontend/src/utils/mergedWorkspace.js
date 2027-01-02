// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

let open = null
/** Has `to(id, into)` told of a workspace read under `id` that was merged into another. */
export function onMergedWorkspace(to) { open = to }
export const leadToMerged = (id, into) => open?.(id, into)

/**
 * What a workspace read under an old id does once it was merged into another:
 * the page is loaded again at the other's address, as its live stream and its
 * forms already name the old one. What asked waits for that and goes no further.
 */
export const openMerged = (router, location = window.location) => (id, into) => {
  const { path, query, hash } = router.currentRoute.value
  const now = path.split('/').map((part) => (part === id ? into : part)).join('/')
  if (now === path) return undefined
  location.replace(router.resolve({ path: now, query, hash }).href)
  return new Promise(() => {})
}

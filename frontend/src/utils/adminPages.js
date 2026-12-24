// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

const ADMIN_PATH = /^\/admin(?=[/?#]|$)/i

/**
 * Whether the operator's pages (/admin and under it) are on screen, or are
 * what the app is opening on: until its first page has loaded the router has
 * no route yet, only the address.
 */
export function onAdminPage(router) {
  const route = router.currentRoute.value
  return ADMIN_PATH.test(route.matched.length ? route.path : router.options.history.location)
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Whether the page in the address bar is public, even before the router has
 * resolved it: its view loads lazily, and a 401 meanwhile must not send a
 * signed-out visitor of a link (an invitation, a secret request) to /login.
 */
export function opensPublicPage(router) {
  return !!router.resolve(router.options.history.location).meta.public
}

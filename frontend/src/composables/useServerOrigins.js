// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Every origin a full link to one of this server's pages may start with. In a
 * region the app answers at its region's host and, in the home region, at the
 * host with no region too, so a link written at either is the server's own.
 */
import { ref } from 'vue'
import * as api from '../api'
import { ownOrigins } from '../utils/regions'

/** The origins, the one the app talks to first; that one alone when the user can't be read. */
export async function serverOrigins({ serverOrigin = api.serverOrigin, fetchUser = api.fetchUser } = {}) {
  const origin = await serverOrigin()
  const user = await fetchUser().catch(() => null)
  return ownOrigins(origin, user)
}

/** The origins as a ref: the page's own until they are read, and if they cannot be. */
export function useServerOrigins(deps) {
  const origins = ref([window.location.origin])
  serverOrigins(deps).then((o) => { origins.value = o }).catch(() => {})
  return origins
}

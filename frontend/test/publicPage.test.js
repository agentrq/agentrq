// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, expect, it } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import { routes } from '../src/app'
import { opensPublicPage } from '../src/utils/publicPage'

// A router whose history is at `path` and has not navigated yet, as on the
// first load before the page's lazy view arrives.
function opening(path) {
  const history = createMemoryHistory()
  history.replace(path)
  return createRouter({ history, routes })
}

describe('opensPublicPage', () => {
  it('reads the page being opened before the router has resolved it', () => {
    const router = opening('/secrets/request/TOKEN')
    expect(router.currentRoute.value.meta.public).toBeUndefined()
    expect(opensPublicPage(router)).toBe(true)
    expect(opensPublicPage(opening('/invite'))).toBe(true)
    expect(opensPublicPage(opening('/login?redirect_url=%2F'))).toBe(true)
  })

  it('reads any other page as not public', () => {
    expect(opensPublicPage(opening('/settings?tab=secrets'))).toBe(false)
    expect(opensPublicPage(opening('/no/such/page'))).toBe(false)
  })
})

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest'
import { onAdminPage } from '../src/utils/adminPages'

const at = (path, location = '/') => ({
  currentRoute: { value: { path, matched: [{}] } },
  options: { history: { location } },
})
// Before its first page has loaded, the router is at "/" with nothing matched.
const openingOn = (location) => ({
  currentRoute: { value: { path: '/', matched: [] } },
  options: { history: { location } },
})

describe('onAdminPage', () => {
  it.each(['/admin', '/admin/', '/admin/login', '/admin/config', '/Admin/hooks'])('is so at %s', (path) => {
    expect(onAdminPage(at(path))).toBe(true)
    expect(onAdminPage(openingOn(path))).toBe(true)
  })

  it.each(['/', '/login', '/administrators', '/tasks/admin', '/license-locked'])('is not at %s', (path) => {
    expect(onAdminPage(at(path))).toBe(false)
    expect(onAdminPage(openingOn(path))).toBe(false)
  })

  it('reads the address, query and all, only until a page is on screen', () => {
    expect(onAdminPage(openingOn('/admin?tab=license'))).toBe(true)
    expect(onAdminPage(openingOn('/admin#top'))).toBe(true)
    expect(onAdminPage(at('/tasks', '/admin/config'))).toBe(false)
  })
})

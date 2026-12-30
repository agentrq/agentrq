// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, expect, it } from 'vitest'

import { isShownAsset } from '../src/utils/shownAssets.js'

describe('isShownAsset', () => {
  it.each(['https://h/', 'https://h/agentrq/'])('takes the images and fonts the build wrote, served at %s', (scope) => {
    expect(isShownAsset(`${scope}assets/goose-drpDzh2U.png`, scope)).toBe(true)
    expect(isShownAsset(`${scope}assets/inter-greek-wght-normal-CkhJZR-_.woff2`, scope)).toBe(true)
  })

  it.each([
    'https://h/assets/pages-Cz5Gg8rp.js',
    'https://h/storage/w/assets/shot.png',
    'https://h/pwa-192x192.png',
    'https://other/assets/goose-drpDzh2U.png',
  ])('leaves %s alone', (href) => {
    expect(isShownAsset(href, 'https://h/')).toBe(false)
  })
})

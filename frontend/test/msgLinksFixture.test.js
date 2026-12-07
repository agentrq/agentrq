// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

import { describe, expect, it } from 'vitest'

import { linksInText } from '../src/composables/useTaskLinks.js'

// The contract between the Links panel and the server's reader
// (backend/internal/service/msglinks): the Go tests read the same files.
const TESTDATA = resolve(__dirname, '../../backend/internal/service/msglinks/testdata')
const load = (name) => JSON.parse(readFileSync(resolve(TESTDATA, name), 'utf8'))

const MAX_URLS = 50
const MAX_URL_BYTES = 2048

// The server's rules on top of the panel's reading: absolute http(s) URLs
// with a host, at most 2048 bytes, each once, at most 50.
function webURLs(markdown) {
  const urls = []
  for (const { href } of linksInText(markdown)) {
    if (!/^https?:\/\/[^/]/i.test(href) || new TextEncoder().encode(href).length > MAX_URL_BYTES) continue
    if (urls.includes(href)) continue
    urls.push(href)
    if (urls.length === MAX_URLS) break
  }
  return urls
}

describe('the shared message fixture', () => {
  it.each(load('messages.json').messages.map((m) => [m.name, m]))('%s', (_, m) => {
    expect(webURLs(m.markdown)).toEqual(m.urls)
  })
})

describe('marked on the reader\'s harder paths', () => {
  it.each(load('markdown.json').cases.map((c) => [c.name, c]))('%s', (_, c) => {
    expect(linksInText(c.markdown).map((l) => l.href)).toEqual(c.links)
  })
})

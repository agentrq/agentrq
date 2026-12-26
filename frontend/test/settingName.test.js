// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** A setting's name in words, and the setting a refused save names. */

import { describe, expect, it } from 'vitest'
import { refusedSetting, settingLabel, settingPlace, settingWords } from '../src/utils/settingName'

describe("a setting's name", () => {
  it.each([
    ['maxRequestsPerSecond', 'Max requests per second'], ['clientId', 'Client ID'], ['id', 'ID'], ['userInfoUrl', 'User info URL'],
    ['github', 'GitHub'], ['oauth2Providers', 'OAuth2 providers'], ['apiJwtSecret', 'API JWT secret'], ['maxPerIP', 'Max per IP'], ['constructor', 'Constructor'],
  ])('writes %s as %s', (key, label) => expect(settingLabel(key)).toBe(label))

  it('starts small within a sentence, but for a word written in capitals', () => {
    expect(settingWords('clientSecret')).toBe('client secret')
    expect(settingWords('mcpJwtSecret')).toBe('MCP JWT secret')
  })
})

describe('the setting a refused save names', () => {
  it('is its field and a sentence, without the value that is in the field', () => {
    expect(refusedSetting('authn.oauth2Providers[1].tokenUrl: "http://a \\"b\\"" is not valid: it must be an https URL (http only for localhost)'))
      .toEqual({ path: 'authn.oauth2Providers.1.tokenUrl', message: 'it must be an https URL (http only for localhost).' })
    expect(refusedSetting('memory.maxFileSize: -1 bytes is not between 0 and 131072.')).toEqual({ path: 'memory.maxFileSize', message: '-1 bytes is not between 0 and 131072.' })
  })

  it.each(['', 'smtp: port must be a number', 'Failed to save the config', 'Changed by someone else: reload'])('is none in %j', (text) => expect(refusedSetting(text)).toBeNull())
})

describe('where a setting is, in words', () => {
  const lists = { 'authn.oauth2Providers': { noun: 'provider' }, 'authn.named': { noun: 'one', title: 'label' } }
  const block = { limit: 1, github: { clientId: '' }, oauth2Providers: [{ name: 'Acme', tokenUrl: '' }, { name: '', id: '' }], named: [{ label: 'L', id: '' }], plain: [{ id: '' }], none: null }
  it.each([
    ['authn.limit', 'Limit'], ['authn.github.clientId', 'GitHub, Client ID'], ['authn.oauth2Providers.0.tokenUrl', 'Acme, Token URL'],
    ['authn.oauth2Providers.1.id', 'New provider, ID'], ['authn.named.0.id', 'L, ID'], ['authn.plain.0.id', 'New entry, ID'],
    ['authn.gone', ''], ['authn.oauth2Providers.7.id', ''], ['authn.none.id', ''], ['authn.limit.id', ''],
  ])('says %s as %j', (path, words) => expect(settingPlace(path, block, lists)).toBe(words))
})

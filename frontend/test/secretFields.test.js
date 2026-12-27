// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Which settings are secrets, decided for every setting the server has, and
 * kept the same as the server's own pattern, which masks them.
 */

import { describe, it, expect } from 'vitest'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { isSecretSetting, noAutofill, REQUIRED_SECRETS, SECRET_SETTING } from '../src/utils/secretFields'

const repo = (path) => readFileSync(resolve(__dirname, '../..', path), 'utf8')

/**
 * Every setting name in the server's config, and whether it holds a secret.
 * A setting the server gains fails the sweep below until it is decided here.
 */
const DECIDED = {
  // Credentials: masked, hidden until revealed, never remembered.
  apiJwtSecret: true,
  clientSecret: true, // each sign-in provider's, the GitHub and GitLab apps'
  key: true, // the license key
  mcpJwtSecret: true,
  password: true, // SMTP
  privateKey: true, // the GitHub App's
  rootAccessToken: true,
  secret: true, // cluster mode's
  secretAccessKey: true, // S3, and the certificates' S3
  secretPrevious: true,
  signingSecret: true, // Slack
  token: true, // Prometheus
  vapidPrivateKey: true,
  secretsEncryptionKey: true,
  secretsEncryptionOtherKey: true,
  // Not secrets. An S3 access key is the key's id, sent with every request;
  // a Sentry DSN is public by design, served to every browser; the Postgres
  // DSN, which has a password, is kept in env vars and never sent; the
  // OpenAI apps challenge is served to anyone at a well-known URL.
  accessKey: false,
  dsn: false,
  openaiAppsChallenge: false,
  vapidPublicKey: false,
  clientId: false,
  appId: false,
  username: false,
}

/** The setting names in base.yaml, blocks included. */
function settingNames() {
  const names = new Set()
  for (const line of repo('backend/cmd/server/_config/base.yaml').split('\n')) {
    const m = /^\s*(?:- )?([A-Za-z][A-Za-z0-9]*):/.exec(line)
    if (m) names.add(m[1])
  }
  return [...names]
}

describe('secret settings', () => {
  it("are the server's pattern, word for word", () => {
    const m = /secretField = regexp\.MustCompile\(`\(\?i\)([^`]+)`\)/.exec(repo('backend/addon/secret.go'))
    expect(m).not.toBeNull()
    expect(SECRET_SETTING.source).toBe(m[1])
    expect(SECRET_SETTING.flags).toBe('i')
  })

  it('are decided for every setting the server has', () => {
    const names = settingNames()
    expect(names.length).toBeGreaterThan(100)
    const undecided = names.filter((n) => isSecretSetting(n) && !(n in DECIDED))
    expect(undecided).toEqual([])
    for (const [name, secret] of Object.entries(DECIDED)) {
      expect([name, isSecretSetting(name)]).toEqual([name, secret])
    }
    // Every other setting is plainly not one: no name that reads as a
    // credential is left out of the table.
    const credentialLike = /key|secret|token|password|dsn|private|credential|challenge/i
    expect(names.filter((n) => credentialLike.test(n) && !(n in DECIDED))).toEqual([])
  })

  it("are named as an add-on's might be, and never a link", () => {
    for (const name of ['licenseKey', 'proLicenseKey', 'LICENSEKEY', 'apiKey', 'webhookSecret', 'accessToken', 'privateKeyPem']) {
      expect([name, isSecretSetting(name)]).toEqual([name, true])
    }
    for (const name of ['tokenUrl', 'licenseKeyUrl', 'keys', 'monkey', 'keyId', 'name']) {
      expect([name, isSecretSetting(name)]).toEqual([name, false])
    }
  })
})

describe('noAutofill', () => {
  it('turns off form history and password managers, new-password on a hidden secret', () => {
    const marks = { 'data-1p-ignore': '', 'data-lpignore': 'true', 'data-form-type': 'other' }
    expect(noAutofill()).toEqual({ autocomplete: 'off', ...marks })
    expect(noAutofill(false)).toEqual({ autocomplete: 'off', ...marks })
    expect(noAutofill(true)).toEqual({ autocomplete: 'new-password', ...marks })
  })
})

describe('the secrets the server refuses to be without', () => {
  it("are the server's own list", () => {
    const [, list] = /var ownSecrets = map\[string\]\[\]string\{(.*)\}\n/.exec(repo('backend/internal/controller/appconfig/own_secrets.go'))
    const own = [...list.matchAll(/"(\w+)": \{([^}]*)\}/g)].flatMap(([, block, names]) => [...names.matchAll(/"(\w+)"/g)].map(([, name]) => `${block}.${name}`))
    expect(own.length).toBeGreaterThan(0)
    expect([...REQUIRED_SECRETS].sort()).toEqual(own.sort())
  })
})

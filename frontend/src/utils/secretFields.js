// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Fields that hold a secret: which settings are secrets, and what keeps a
 * browser or a password manager from saving or offering what is typed there.
 */

/**
 * A setting whose name says it holds a secret: a password, a token, a
 * private, API or license key (the license block's is plain `key`), a client
 * or signing secret. The server's own pattern, which masks them; a test keeps
 * the two the same.
 */
export const SECRET_SETTING = /secret|password|token|privatekey|apikey|licensekey|^key$/i

/** A setting that holds a secret; a link never does, such as tokenUrl. */
export const isSecretSetting = (key) => SECRET_SETTING.test(key) && !key.endsWith('Url')

/** The secrets the server refuses a save without, its ownSecrets: replaced, never removed. */
export const REQUIRED_SECRETS = new Set(['auth.apiJwtSecret', 'auth.mcpJwtSecret'])

/**
 * What the server sends for a secret that is set, never the secret itself;
 * sent back, it keeps the secret.
 */
export const SECRET_MASK = '••••••••'

/**
 * The attributes of a field no browser or password manager may remember or
 * fill: off for the browser's form history, and the ignore marks 1Password,
 * LastPass and Dashlane read. A secret's field, while hidden, is
 * new-password instead, the one value Chrome honours on a password field.
 */
export function noAutofill(hiddenSecret = false) {
  return {
    autocomplete: hiddenSecret ? 'new-password' : 'off',
    'data-1p-ignore': '',
    'data-lpignore': 'true',
    'data-form-type': 'other',
  }
}

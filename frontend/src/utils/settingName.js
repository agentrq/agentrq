// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** Words of a setting's name that are not written as they are in its key. */
const SPELLED = {
  api: 'API', ddos: 'DDoS', dsn: 'DSN', github: 'GitHub', gitlab: 'GitLab', id: 'ID', ip: 'IP', jwt: 'JWT', mcp: 'MCP',
  oauth2: 'OAuth2', openai: 'OpenAI', s3: 'S3', smtp: 'SMTP', ssl: 'SSL', ttl: 'TTL', url: 'URL', vapid: 'VAPID',
}

/** A setting's key as words within a sentence: "clientSecret" as "client secret", "userInfoUrl" as "user info URL". */
export function settingWords(key) {
  return key.replace(/([a-z0-9])([A-Z])/g, '$1 $2').toLowerCase().split(' ')
    .map((word) => (Object.hasOwn(SPELLED, word) ? SPELLED[word] : word)).join(' ')
}

/** The same as a label: "Client secret", "User info URL". */
export function settingLabel(key) {
  const words = settingWords(key)
  return words.charAt(0).toUpperCase() + words.slice(1)
}

/**
 * The setting a refused save names, `{ path, message }`, from the server's
 * words, such as `authn.oauth2Providers[0].tokenUrl: "x" is not valid: it must
 * be set`; null when they start with none. `path` is as the form's fields are
 * named, `message` why, without the value the field shows.
 */
export function refusedSetting(text) {
  const [, at, why] = /^([A-Za-z]\w*(?:\.\w+|\[\d+\])+): (.+)$/s.exec(text) ?? []
  if (!at) return null
  const said = why.replace(/^"(?:\\.|[^"\\])*" is not valid: /, '')
  return { path: at.replace(/\[(\d+)\]/g, '.$1'), message: /[.!?]$/.test(said) ? said : `${said}.` }
}

/**
 * Where the setting at path is, in the words the page shows: "Acme, Token URL"
 * for authn.oauth2Providers.0.tokenUrl. `block` is the block's value and
 * `lists` the descriptions of its lists by path; '' for a setting that is not
 * in it.
 */
export function settingPlace(path, block, lists) {
  const [key, ...steps] = path.split('.')
  const names = []
  let [at, value] = [key, block]
  for (const step of steps) {
    if (value === null || typeof value !== 'object' || !Object.hasOwn(value, step)) return ''
    if (Array.isArray(value)) {
      // The entry's own name, or its id, stands for the list's.
      const { title = 'name', noun = 'entry' } = lists[at] ?? {}
      names.splice(-1, 1, value[step]?.[title] || value[step]?.id || `New ${noun}`)
    } else {
      names.push(settingLabel(step))
      at = `${at}.${step}`
    }
    value = value[step]
  }
  return names.join(', ')
}

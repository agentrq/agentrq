// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

import { createPublicKey, verify } from 'node:crypto'

/**
 * A release manifest, in agentrqd's format, checked the way the binary checks
 * its own updates: nothing is downloaded that this has not verified.
 */

/** DER prefix that turns a raw 32-byte ed25519 key into an SPKI one. */
const ED25519_SPKI_PREFIX = Buffer.from('302a300506032b6570032100', 'hex')

const VERSION_PATTERN = /^\d+\.\d+\.\d+(-[0-9A-Za-z.]+)?$/
const HEX_PATTERN = /^(?:[0-9a-fA-F]{2})*$/

/** `text` as Go's encoding/json writes a string. */
export function goString(text) {
  let out = '"'
  for (const char of text) {
    const code = char.codePointAt(0)
    if (char === '"') out += '\\"'
    else if (char === '\\') out += '\\\\'
    else if (char === '\n') out += '\\n'
    else if (char === '\r') out += '\\r'
    else if (char === '\t') out += '\\t'
    else if (char === '\b') out += '\\b'
    else if (char === '\f') out += '\\f'
    else if (code < 0x20 || '<>&\u2028\u2029'.includes(char)) out += `\\u${code.toString(16).padStart(4, '0')}`
    else out += char
  }
  return `${out}"`
}

/** Go's sort order for map keys: by UTF-8 bytes. */
const byBytes = (a, b) => Buffer.compare(Buffer.from(a), Buffer.from(b))

/**
 * Exactly the bytes the signature covers: what Go's json.Marshal makes of
 * {version, artifacts}, rebuilt from the parsed fields so nothing in the
 * response but them can change what is verified.
 */
export function signedBytes(manifest) {
  const artifacts = manifest.artifacts
  let body = 'null'
  if (artifacts && typeof artifacts === 'object') {
    const entries = Object.keys(artifacts)
      .sort(byBytes)
      .map((platform) => {
        const a = artifacts[platform] || {}
        const size = Number.isInteger(a.size) && a.size !== 0 ? `,"size":${a.size}` : ''
        return `${goString(platform)}:{"url":${goString(String(a.url ?? ''))},"sha256":${goString(String(a.sha256 ?? ''))}${size}}`
      })
    body = `{${entries.join(',')}}`
  }
  return Buffer.from(`{"version":${goString(String(manifest.version ?? ''))},"artifacts":${body}}`)
}

/** Check the manifest's signature against `key`, the release key in hex. */
export function verifyManifest(manifest, key) {
  if (!key) throw new Error('this package has no release key and cannot verify a release')
  if (!HEX_PATTERN.test(key) || key.length !== 64) throw new Error('the release key is not a usable ed25519 public key')
  const signature = String(manifest.signature ?? '')
  if (!signature) throw new Error('the release manifest is not signed')
  const publicKey = createPublicKey({
    key: Buffer.concat([ED25519_SPKI_PREFIX, Buffer.from(key, 'hex')]),
    format: 'der',
    type: 'spki',
  })
  const valid =
    HEX_PATTERN.test(signature) && verify(null, signedBytes(manifest), publicKey, Buffer.from(signature, 'hex'))
  if (!valid) throw new Error("the release manifest's signature does not verify")
}

/** The build for `platform`, once the manifest is verified. */
export function artifactFor(manifest, key, platform) {
  verifyManifest(manifest, key)
  if (!VERSION_PATTERN.test(String(manifest.version))) {
    throw new Error(`unusable version string: ${JSON.stringify(manifest.version)}`)
  }
  const artifact = manifest.artifacts?.[platform]
  if (!artifact) throw new Error(`the release has nothing for this platform: ${platform}`)
  if (!/^[0-9a-fA-F]{64}$/.test(String(artifact.sha256 ?? ''))) {
    throw new Error('the release names no checksum for this platform')
  }
  const url = String(artifact.url ?? '').trim()
  if (!/^https:\/\/[^/?#]+/.test(url)) {
    throw new Error(`a release must be fetched over https: ${JSON.stringify(artifact.url)}`)
  }
  return { url, sha256: artifact.sha256.toLowerCase(), size: artifact.size || 0 }
}

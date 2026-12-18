// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

import { artifactFor, goString, signedBytes, verifyManifest } from '../src/manifest.js'
import { keys, signed } from './release.js'

const SHA = 'ab'.repeat(32)

// Every escape Go's encoding/json makes, printed by go1.27 for this very value:
// the signature covers these bytes, so one character written differently
// refuses every release.
test('the signed bytes are what Go json.Marshal writes', () => {
  const tricky = 'q"b\\s\n\r\t\b\f\x01\x1f<>&\u2028\u2029é😀\x7f/'
  const manifest = {
    version: tricky,
    artifacts: {
      'z/b': { url: tricky, sha256: 'ab', size: 0 },
      'a/é': { url: 'https://x', sha256: 'cd', size: 7 },
      'a/b': { url: 'u', sha256: '', size: -3 },
      'A/Z': {},
      'B/null': null,
    },
    signature: 'not covered',
    extra: 'not covered either',
  }
  const go =
    '{"version":"q\\"b\\\\s\\n\\r\\t\\b\\f\\u0001\\u001f\\u003c\\u003e\\u0026\\u2028\\u2029é😀\x7f/",' +
    '"artifacts":{"A/Z":{"url":"","sha256":""},"B/null":{"url":"","sha256":""},"a/b":{"url":"u","sha256":"","size":-3},' +
    '"a/é":{"url":"https://x","sha256":"cd","size":7},' +
    '"z/b":{"url":"q\\"b\\\\s\\n\\r\\t\\b\\f\\u0001\\u001f\\u003c\\u003e\\u0026\\u2028\\u2029é😀\x7f/","sha256":"ab"}}}'
  assert.equal(signedBytes(manifest).toString(), go)
  assert.equal(signedBytes({ version: '1.0.0' }).toString(), '{"version":"1.0.0","artifacts":null}')
  assert.equal(signedBytes({ artifacts: 'x' }).toString(), '{"version":"","artifacts":null}')
  assert.equal(goString(''), '""')
})

// The real signer, run once on a throwaway key: what it signs verifies here.
test('a manifest signed by agentrqd-release verifies', () => {
  const { publicKey, manifest } = JSON.parse(readFileSync(new URL('./fixtures/go-signed.json', import.meta.url)))
  verifyManifest(manifest, publicKey)
  const linux = artifactFor(manifest, publicKey, 'linux/amd64')
  assert.equal(linux.url, 'https://github.com/agentrq/agentrq/releases/download/v1.2.3/agentrq-ws_linux_amd64')
  assert.match(linux.sha256, /^[0-9a-f]{64}$/)
  assert.ok(linux.size > 0)

  const changed = structuredClone(manifest)
  changed.artifacts['linux/amd64'].size += 1
  assert.throws(() => verifyManifest(changed, publicKey), /signature does not verify/)
})

test('a manifest is refused unless its signature is the key holder’s', () => {
  const { privateKey, hex } = keys()
  const manifest = signed({ version: '1.0.0', artifacts: {} }, privateKey)
  verifyManifest(manifest, hex)

  assert.throws(() => verifyManifest(manifest, ''), /no release key/)
  assert.throws(() => verifyManifest(manifest, undefined), /no release key/)
  assert.throws(() => verifyManifest(manifest, 'zz'.repeat(32)), /not a usable ed25519 public key/)
  assert.throws(() => verifyManifest(manifest, 'ab'), /not a usable ed25519 public key/)
  assert.throws(() => verifyManifest({ ...manifest, signature: '' }, hex), /not signed/)
  assert.throws(() => verifyManifest({ version: '1.0.0' }, hex), /not signed/)
  assert.throws(() => verifyManifest({ ...manifest, signature: 'xyz' }, hex), /does not verify/)
  assert.throws(() => verifyManifest({ ...manifest, signature: 'abcd' }, hex), /does not verify/)
  assert.throws(() => verifyManifest({ ...manifest, version: '1.0.1' }, hex), /does not verify/)
  assert.throws(() => verifyManifest(manifest, keys().hex), /does not verify/)
})

test('the build for a platform: https, a checksum and a usable version', () => {
  const { privateKey, hex } = keys()
  const make = (version, artifact) => signed({ version, artifacts: { 'linux/arm64': artifact } }, privateKey)

  assert.deepEqual(artifactFor(make('1.2.3', { url: ' https://h/b ', sha256: SHA.toUpperCase(), size: 9 }), hex, 'linux/arm64'), {
    url: 'https://h/b',
    sha256: SHA,
    size: 9,
  })
  assert.equal(artifactFor(make('1.2.3-rc.1', { url: 'https://h/b', sha256: SHA }), hex, 'linux/arm64').size, 0)

  assert.throws(() => artifactFor(make('1.2', { url: 'https://h/b', sha256: SHA }), hex, 'linux/arm64'), /unusable version string: "1.2"/)
  assert.throws(() => artifactFor(make('1.2.3', { url: 'https://h/b', sha256: SHA }), hex, 'darwin/arm64'), /nothing for this platform: darwin\/arm64/)
  assert.throws(() => artifactFor(make('1.2.3', { url: 'https://h/b', sha256: 'ab' }), hex, 'linux/arm64'), /names no checksum/)
  assert.throws(() => artifactFor(make('1.2.3', { url: 'https://h/b' }), hex, 'linux/arm64'), /names no checksum/)
  assert.throws(() => artifactFor(make('1.2.3', { url: 'http://h/b', sha256: SHA }), hex, 'linux/arm64'), /must be fetched over https: "http:\/\/h\/b"/)
  assert.throws(() => artifactFor(make('1.2.3', { sha256: SHA }), hex, 'linux/arm64'), /must be fetched over https/)
  assert.throws(() => artifactFor(signed({ version: '1.2.3' }, privateKey), hex, 'linux/arm64'), /nothing for this platform/)
  // Checked before anything it names is believed.
  assert.throws(() => artifactFor(make('1.2', {}), keys().hex, 'linux/arm64'), /does not verify/)
})

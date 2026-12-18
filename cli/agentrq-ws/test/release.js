// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

import { generateKeyPairSync, sign } from 'node:crypto'

import { signedBytes } from '../src/manifest.js'

/** A key pair: the private key, and the public one in hex as releases carry it. */
export function keys() {
  const { privateKey, publicKey } = generateKeyPairSync('ed25519')
  const hex = publicKey.export({ format: 'der', type: 'spki' }).subarray(-32).toString('hex')
  return { privateKey, hex }
}

/** `manifest` signed with `privateKey`, the way agentrqd-release signs one. */
export function signed(manifest, privateKey) {
  return { ...manifest, signature: sign(null, signedBytes(manifest), privateKey).toString('hex') }
}

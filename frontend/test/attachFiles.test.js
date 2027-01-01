// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { beforeEach, describe, expect, it, vi } from 'vitest'

const { fetchUser } = vi.hoisted(() => ({ fetchUser: vi.fn() }))
vi.mock('../src/api', () => ({ fetchUser }))

import { attachFiles } from '../src/utils/attachFiles'

const MB = 1024 * 1024
const file = (name, size, type) => new File([new Uint8Array(size)], name, { type })

let attachments
let said
const attach = (...files) => attachFiles(files, attachments, (why) => said.push(why))

beforeEach(() => {
  attachments = { value: [] }
  said = []
  fetchUser.mockReset().mockResolvedValue({ attachmentLimits: { fileBytes: 4 * MB, requestBytes: 6640984 } })
})

describe('the files of a message', () => {
  it('are read in their order, with a type when the browser has none', async () => {
    await attach(new File(['hello'], 'a.txt', { type: 'text/plain' }), new File(['yo'], 'b.bin'), file('empty', 0))
    expect(attachments.value).toEqual([
      { filename: 'a.txt', mimeType: 'text/plain', data: btoa('hello') },
      { filename: 'b.bin', mimeType: 'application/octet-stream', data: btoa('yo') },
      { filename: 'empty', mimeType: 'application/octet-stream', data: '' },
    ])
    expect(said).toEqual([])
  })

  it('may each be as large as the server takes, and no byte more', async () => {
    await attach(file('over.pdf', 4 * MB + 1), file('at.pdf', 4 * MB))
    expect(attachments.value.map((a) => a.filename)).toEqual(['at.pdf'])
    expect(said).toEqual(['"over.pdf" is 4.1 MB. A file may be at most 4 MB here.'])
  })

  it('are held to one request together, with those already there', async () => {
    await attach(file('a', 2 * MB), file('b', 2 * MB), file('c', 2 * MB), file('d', 1000))
    expect(attachments.value.map((a) => a.filename)).toEqual(['a', 'b', 'd'])
    expect(said).toEqual(['"c" does not fit: the files of one message may be about 4 MB together. Send it in another message.'])
  })

  it('follow a server that takes larger ones', async () => {
    fetchUser.mockResolvedValue({ attachmentLimits: { fileBytes: 16 * MB, requestBytes: 23418200 } })
    await attach(file('large', 10 * MB))
    expect([attachments.value.length, said]).toEqual([1, []])
  })

  it('fit an older server, which says no limits, and one that does not answer', async () => {
    for (const answer of [() => Promise.resolve({ id: 'u' }), () => Promise.reject(new Error('away'))]) {
      attachments.value = []
      said = []
      fetchUser.mockImplementation(answer)
      await attach(file('fits', 2.5 * MB), file('over', 3.5 * MB))
      expect(attachments.value.map((a) => a.filename)).toEqual(['fits'])
      expect(said).toEqual(['"over" is 3.5 MB. A file may be at most 3 MB here.'])
    }
  })

  it('are left out when they cannot be read, as a folder', async () => {
    const real = globalThis.FileReader
    globalThis.FileReader = class { readAsDataURL() { this.error = new Error('is a directory'); this.onerror() } }
    try {
      await attach(file('folder', 1))
    } finally {
      globalThis.FileReader = real
    }
    expect([attachments.value, said]).toEqual([[], ['"folder" could not be read.']])
  })

  it('are none for an empty choice, and nothing is asked', async () => {
    await attach()
    await attachFiles(null, attachments, () => {})
    expect(fetchUser).not.toHaveBeenCalled()
  })
})

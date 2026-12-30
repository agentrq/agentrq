// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { fetchUser } from '../api'

const MB = 1024 * 1024
// What the words of a message, and the rest of its request, may need.
const TEXT_BYTES = MB / 4
// A server that says no limits takes requests of 4 MB, whatever is in them.
const OLDER_SERVER = { fileBytes: 3 * MB, requestBytes: 4 * MB }

const base64Bytes = (bytes) => Math.ceil(bytes / 3) * 4
// Rounded up, or a file just over the limit would read as the limit itself.
const inMB = (bytes) => `${Math.ceil((bytes / MB) * 10) / 10} MB`

function read(file) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(reader.result.split(',')[1] ?? '')
    reader.onerror = () => reject(reader.error)
    reader.readAsDataURL(file)
  })
}

/**
 * Adds files to the attachments of a message being written, in their order,
 * and leaves out each that the server would refuse, saying why.
 *
 * @param {Iterable<File>} files
 * @param {{ value: object[] }} attachments a ref of the message's attachments
 * @param {(reason: string) => void} refuse
 */
export async function attachFiles(files, attachments, refuse) {
  // Copied first: an input's list empties once it is cleared to be used again.
  const picked = Array.from(files ?? [])
  if (!picked.length) return
  const { fileBytes, requestBytes } = (await fetchUser().catch(() => null))?.attachmentLimits ?? OLDER_SERVER
  const room = requestBytes - TEXT_BYTES
  for (const file of picked) {
    if (file.size > fileBytes) {
      refuse(`"${file.name}" is ${inMB(file.size)}. A file may be at most ${inMB(fileBytes)} here.`)
      continue
    }
    const taken = attachments.value.reduce((sum, a) => sum + (a.data?.length ?? 0), 0)
    if (taken + base64Bytes(file.size) > room) {
      refuse(`"${file.name}" does not fit: the files of one message may be about ${Math.floor((room * 3) / 4 / MB)} MB together. Send it in another message.`)
      continue
    }
    try {
      const data = await read(file)
      attachments.value.push({ filename: file.name, mimeType: file.type || 'application/octet-stream', data })
    } catch {
      refuse(`"${file.name}" could not be read.`)
    }
  }
}

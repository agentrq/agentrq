// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { fetchUser } from '../api'

const MB = 1024 * 1024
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
 * Reads the files the server takes, in their order, and leaves out each that it
 * would refuse, saying why.
 *
 * @param {Iterable<File>} files
 * @param {object} to
 * @param {(file: File, data: string) => void} to.add takes one, its content base64
 * @param {(file: File) => object[]} to.others what goes in the same request already
 * @param {(reason: string) => void} to.refuse
 * @param {number} [to.textBytes] what the words of the request may need
 * @param {number} [to.olderFileBytes] the most a file may be on a server that says no limits
 * @param {string} [to.together] what the files are sent as
 * @param {string} [to.instead] what to do with one that does not fit
 */
export async function readFiles(files, {
  add, others, refuse, textBytes = MB / 4, olderFileBytes = OLDER_SERVER.fileBytes, together = 'one message', instead = 'Send it in another message.',
}) {
  // Copied first: an input's list empties once it is cleared to be used again.
  const picked = Array.from(files ?? [])
  if (!picked.length) return
  const { fileBytes, requestBytes } = (await fetchUser().catch(() => null))?.attachmentLimits ?? { ...OLDER_SERVER, fileBytes: olderFileBytes }
  const room = requestBytes - textBytes
  for (const file of picked) {
    if (file.size > fileBytes) {
      refuse(`"${file.name}" is ${inMB(file.size)}. A file may be at most ${inMB(fileBytes)} here.`)
      continue
    }
    const taken = others(file).reduce((sum, a) => sum + (a.data?.length ?? 0), 0)
    if (taken + base64Bytes(file.size) > room) {
      refuse(`"${file.name}" does not fit: the files of ${together} may be about ${Math.floor((room * 3) / 4 / MB)} MB together. ${instead}`)
      continue
    }
    try {
      add(file, await read(file))
    } catch {
      refuse(`"${file.name}" could not be read.`)
    }
  }
}

/**
 * Adds files to the attachments of a message being written: see readFiles.
 *
 * @param {Iterable<File>} files
 * @param {{ value: object[] }} attachments a ref of the message's attachments
 * @param {(reason: string) => void} refuse
 */
export function attachFiles(files, attachments, refuse) {
  return readFiles(files, {
    refuse,
    others: () => attachments.value,
    add: (file, data) => attachments.value.push({ filename: file.name, mimeType: file.type || 'application/octet-stream', data }),
  })
}

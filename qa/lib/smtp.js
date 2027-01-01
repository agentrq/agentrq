// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { createServer } from 'node:net'

/**
 * A mail server of the test's own, which keeps what it is sent: `{ port,
 * messages, close }`, each message as it came, its long lines joined again.
 */
export async function startSmtp() {
  const messages = []
  const server = createServer((socket) => {
    let rest = ''
    let data = null
    const say = (line) => socket.write(`${line}\r\n`)
    say('220 localhost ESMTP')
    socket.on('error', () => {})
    socket.on('data', (chunk) => {
      const lines = (rest + chunk).split('\r\n')
      rest = lines.pop()
      for (const line of lines) {
        if (data) {
          if (line !== '.') {
            data.push(line)
            continue
          }
          messages.push(data.join('\n').replaceAll('=\n', ''))
          data = null
          say('250 taken')
        } else if (/^EHLO/i.test(line)) {
          say('250-localhost')
          say('250 AUTH PLAIN')
        } else if (/^AUTH/i.test(line)) {
          say('235 welcome')
        } else if (/^DATA/i.test(line)) {
          data = []
          say('354 go on')
        } else if (/^QUIT/i.test(line)) {
          say('221 bye')
          socket.end()
        } else {
          say('250 ok')
        }
      }
    })
  })
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))
  return { port: server.address().port, messages, close: () => new Promise((resolve) => server.close(resolve)) }
}

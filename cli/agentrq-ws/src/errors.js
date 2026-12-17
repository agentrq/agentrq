// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

/**
 * An error caused by how the command was invoked or configured, rather than a
 * fault in the CLI. These print as a plain message with no stack trace: a
 * missing .mcp.json is not a crash, and showing somebody a stack for one
 * teaches them to ignore stacks.
 */
export class UserError extends Error {
  constructor(message, { exitCode = 1 } = {}) {
    super(message)
    this.name = 'UserError'
    this.exitCode = exitCode
  }
}

/**
 * Hide the value of every `token` query parameter in a text, also where a page
 * quotes the URL escaped (`%3Ftoken%3D`, `&amp;token=`).
 */
export function redactToken(text) {
  return String(text).replace(/(token(?:=|%(?:25)*3D))[^&#\s]+/gi, '$1REDACTED')
}

/**
 * An error reported by the workspace server, either as HTTP or as a tool result.
 *
 * The server's URL carries its token, and `fetch` or a proxy's error page may
 * quote that URL, so the token is hidden here rather than where each is thrown.
 */
export class ServerError extends Error {
  constructor(message, { status } = {}) {
    super(redactToken(message))
    this.name = 'ServerError'
    this.status = status
    this.exitCode = 1
  }
}

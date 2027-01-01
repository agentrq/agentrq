// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { apiPort } from './settings.js'

// A workspace's MCP endpoint spoken to over plain HTTP, so a test sees the
// statuses and headers an agent's client would, and a restart of the run's
// backend that a session can be carried across.

/** Reads the workspace's MCP token, as the setup tab does. */
export async function workspaceToken(page, workspaceId) {
  const res = await page.request.get(`/api/v1/workspaces/${workspaceId}/token`)
  if (!res.ok()) throw new Error(`reading the workspace token answered ${res.status()}`)
  return (await res.json()).token
}

/**
 * Posts one JSON-RPC message to the MCP endpoint of the token's workspace, on
 * the backend at origin. Resolves to the status, the session id the response names, and the
 * JSON-RPC message the body carried (SSE or plain JSON), if any.
 */
export async function mcpPost(origin, token, body, { session, version = '2025-06-18', headers = {}, signal } = {}) {
  const res = await fetch(`${origin}/mcp/workspace`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Accept: 'application/json, text/event-stream',
      Authorization: `Bearer ${token}`,
      ...(version ? { 'MCP-Protocol-Version': version } : {}),
      ...(session ? { 'Mcp-Session-Id': session } : {}),
      ...headers,
    },
    body: JSON.stringify(body),
    signal,
  })
  const text = await res.text()
  let message = null
  const data = text.split('\n').find((line) => line.startsWith('data: '))
  try {
    message = JSON.parse(data ? data.slice(6) : text)
  } catch {
    // A plain-text refusal carries no JSON-RPC message.
  }
  return { status: res.status, session: res.headers.get('mcp-session-id'), message, text }
}

/** Initializes a session the way an agent's client does, and returns its id. */
export async function openSession(origin, token, version = '2025-06-18') {
  const init = await mcpPost(origin, token, {
    jsonrpc: '2.0', id: 1, method: 'initialize',
    params: { protocolVersion: version, capabilities: {}, clientInfo: { name: 'agentrq-qa', version: '0' } },
  }, { version })
  if (init.status !== 200 || !init.session) throw new Error(`initialize answered ${init.status}: ${init.text}`)
  await mcpPost(origin, token, { jsonrpc: '2.0', method: 'notifications/initialized' }, { session: init.session, version })
  return init.session
}

/**
 * Opens the session's push stream and resolves once its headers are in, to
 * the status and a function reading the next SSE data line within ms. With
 * `live` the server's pings are answered as they come, as an agent's client
 * does: the server drops the stream of one that leaves a ping for 3 s.
 */
export async function openStream(origin, token, session, { live = false } = {}) {
  const controller = new AbortController()
  const res = await fetch(`${origin}/mcp/workspace`, {
    headers: { Accept: 'text/event-stream', Authorization: `Bearer ${token}`, 'Mcp-Session-Id': session },
    signal: controller.signal,
  })
  const reader = res.body.getReader()
  const decoder = new TextDecoder()
  const lines = []
  let ended = false
  let wake = () => {}
  // Read all the time, or a ping waits for the next call to next.
  const read = async () => {
    let rest = ''
    for (;;) {
      const chunk = await reader.read().catch(() => ({ done: true }))
      if (chunk.done) break
      const whole = (rest + decoder.decode(chunk.value, { stream: true })).split('\n')
      rest = whole.pop()
      for (const line of whole) {
        if (!line.startsWith('data: ') && !line.startsWith(': ')) continue
        const message = live && line.startsWith('data: ') ? JSON.parse(line.slice(6)) : null
        if (message?.method !== 'ping') lines.push(line)
        else mcpPost(origin, token, { jsonrpc: '2.0', id: message.id, result: {} }, { session }).catch(() => {})
      }
      wake()
    }
    ended = true
    wake()
  }
  read()
  const next = async (ms) => {
    const deadline = Date.now() + ms
    while (!lines.length && !ended && Date.now() < deadline) {
      let timer
      await new Promise((resolve) => {
        wake = resolve
        timer = setTimeout(resolve, deadline - Date.now())
      })
      clearTimeout(timer)
    }
    return lines.shift() ?? null
  }
  return { status: res.status, next, close: () => controller.abort() }
}

const startedMarker = () => join(process.env.QA_DATA_DIR || '', 'backend.started')

/** Whether the run started its backend, and so can restart it. */
export function canRestartBackend() {
  return existsSync(startedMarker())
}

/**
 * Restarts the run's backend, as a deploy would: the server process is
 * stopped and a new one started on the same port, database and secrets.
 * Resolves once the new one answers. env changes the new one's environment,
 * until the next restart.
 */
export async function restartBackend(env = {}) {
  writeFileSync(join(process.env.QA_DATA_DIR, 'backend.env.json'), JSON.stringify(env))
  const marker = startedMarker()
  const before = readFileSync(marker, 'utf8')
  process.kill(Number(before.split(' ')[0]), 'SIGUSR2')
  const deadline = Date.now() + 60_000
  for (;;) {
    if (Date.now() > deadline) throw new Error('the backend did not come back after the restart')
    await new Promise((r) => setTimeout(r, 200))
    if (readFileSync(marker, 'utf8') === before) continue
    try {
      if ((await fetch(`http://localhost:${apiPort}/api/v1/auth/user`)).status === 401) return
    } catch {
      // Not listening yet.
    }
  }
}

// The next push a session's stream gets within ms, or null. It answers the
// server's pings, as a client does: one may come before any push.
export async function nextPush(origin, token, session, stream, ms) {
  const deadline = Date.now() + ms
  for (;;) {
    const line = await stream.next(deadline - Date.now())
    if (!line) return null
    if (!line.startsWith('data: ')) continue
    const m = JSON.parse(line.slice(6))
    if (m.method !== 'ping') return line
    await mcpPost(origin, token, { jsonrpc: '2.0', id: m.id, result: {} }, { session })
  }
}

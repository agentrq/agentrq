// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { clientAddress, watchTraffic } from '../lib/app.js'
import { apiPort, metricsToken, rootToken } from '../lib/settings.js'

const HOOKS = '/admin/v1/hooks'
const LOGIN = '/auth/admin/login'

// Holds an agent's MCP stream open on the workspace, as a connected agent
// does, until the returned function closes it. The body is read as it comes:
// a response nobody reads can be collected, and its stream closed with it.
async function openAgentStream(page, workspaceId) {
  const { token } = await (await page.request.get(`/api/v1/workspaces/${workspaceId}/token`)).json()
  const url = `http://localhost:${apiPort}/mcp/workspace?token=${encodeURIComponent(token)}`
  const headers = { 'Content-Type': 'application/json', Accept: 'application/json, text/event-stream' }
  const init = await fetch(url, {
    method: 'POST', headers,
    body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'initialize', params: { protocolVersion: '2025-06-18', capabilities: {}, clientInfo: { name: 'agentrq-qa', version: '0' } } }),
  })
  const session = init.headers.get('mcp-session-id')
  await init.text()
  await (await fetch(url, { method: 'POST', headers: { ...headers, 'mcp-session-id': session }, body: JSON.stringify({ jsonrpc: '2.0', method: 'notifications/initialized' }) })).text()
  const stop = new AbortController()
  const stream = await fetch(url, { headers: { Accept: 'text/event-stream', 'mcp-session-id': session }, signal: stop.signal })
  expect(stream.status, 'the agent stream opens').toBe(200)
  const reader = stream.body.getReader()
  const drained = (async () => { try { while (!(await reader.read()).done); } catch {} })()
  return async () => { stop.abort(); await drained }
}

test('Prometheus sees open agent streams without a login', async ({ page, workspace }) => {
  const count = async () => {
    const res = await fetch(`http://localhost:${apiPort}/metrics?prometheus_token=${metricsToken}`)
    expect(res.status).toBe(200)
    return Number((await res.text()).match(/^agentrq_mcp_connections\{[^}]+\} (\d+)$/m)?.[1])
  }
  const before = await count()
  const close = await openAgentStream(page, workspace.id)
  try {
    await expect.poll(count).toBe(before + 1)
  } finally {
    await close()
  }
  await expect.poll(count).toBe(before)
})

test('the operator signs in with the root token and sees Hooks and Config', async ({ page }) => {
  const traffic = watchTraffic(page)
  // One sign-in attempt per client every ten minutes: a client of its own, so
  // a rerun against a reused server is not refused for the last run's.
  await page.setExtraHTTPHeaders({ 'X-Real-IP': clientAddress() })

  // A signed-in user, even the root user, is not the operator.
  expect((await page.request.get(HOOKS)).status(), 'the admin API with only a user session').toBe(401)
  await page.goto('/admin')
  await expect(page, 'a signed-out operator is sent to sign in').toHaveURL(/\/admin\/login$/)
  await expect(page.getByRole('heading', { name: 'Admin sign in' })).toBeVisible()

  await page.getByPlaceholder('Paste access token...').fill(rootToken)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/admin\/hooks$/)
  await page.getByTestId('admin-collapse').click()
  await expect(page.getByTestId('admin-nav').getByRole('link')).toHaveText(['Hooks', 'Config', 'Maintenance', 'Admins'])
  await page.screenshot({ path: test.info().outputPath('admin-panel.png'), animations: 'disabled' })

  await page.getByTestId('admin-logout').click()
  await expect(page).toHaveURL(/\/admin\/login$/)
  expect((await page.request.get(HOOKS)).status(), 'the admin API after signing out').toBe(401)

  // That was this client's one try for ten minutes, right token or not.
  await page.getByPlaceholder('Paste access token...').fill(rootToken)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByText('Too many attempts. Try again in 10 minutes.')).toBeVisible()
  await expect(page).toHaveURL(/\/admin\/login$/)

  // Another client still gets its try, and a wrong token is refused.
  const wrong = await page.request.post(LOGIN, { headers: { 'X-Real-IP': clientAddress() }, data: { rootToken: 'not-the-token' } })
  expect(wrong.status(), 'a wrong root token').toBe(401)
  traffic.expectClean()
})

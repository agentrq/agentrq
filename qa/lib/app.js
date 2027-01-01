// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { expect } from '@playwright/test'
import { rootToken } from './settings.js'

const API = '/api/v1'

// Signs the page's browser context in as the root user. The cookie it sets is
// the same one the app itself uses, so everything after runs signed in.
export async function signIn(page) {
  const res = await page.request.post(`${API}/auth/root/login`, { data: { rootToken } })
  expect(res.status(), 'root login should succeed; is QA_ROOT_TOKEN the server\'s token?').toBe(200)
}

// The server allows one user a few workspaces and tasks a minute and answers
// 429 past that. Seeding waits its turn rather than failing the test.
async function send(page, method, path, data) {
  const deadline = Date.now() + 90_000
  for (;;) {
    const res = await page.request.fetch(`${API}${path}`, { method, data })
    if (res.status() !== 429 || Date.now() > deadline) return res
    await page.waitForTimeout(2_000)
  }
}

async function expectOk(res, what) {
  if (!res.ok()) throw new Error(`${what} answered ${res.status()}: ${await res.text()}`)
  return res.json()
}

// Opens the sidebar if it is folded to icons; a folded one hides its rows,
// such as a team's workspaces.
export async function openSidebar(page) {
  const expand = page.getByTitle('Expand sidebar')
  if (await expand.isVisible()) await expand.click()
}

export async function createWorkspace(page, name) {
  const res = await send(page, 'POST', '/workspaces', { workspace: { name, description: `Created by the QA suite: ${name}` } })
  return (await expectOk(res, `creating the workspace ${name}`)).workspace
}

// Forks and merges the way the supervisor's MCP does: outside the page, so
// only the live stream can tell the page about it.
export async function forkWorkspace(page, workspaceId, name) {
  const res = await send(page, 'POST', `/workspaces/${workspaceId}/forks`, { name })
  return (await expectOk(res, `forking workspace ${workspaceId}`)).workspace
}

export async function mergeFork(page, forkId) {
  const res = await send(page, 'POST', `/workspaces/${forkId}/merge`, { deleteFolder: false })
  return expectOk(res, `merging fork ${forkId}`)
}

export async function createTask(page, workspaceId, title, status = 'notstarted', extra = {}) {
  const task = { title, body: `Created by the QA suite: ${title}`, createdBy: 'human', assignee: 'agent', status, ...extra }
  const res = await send(page, 'POST', `/workspaces/${workspaceId}/tasks`, { task })
  return (await expectOk(res, `creating the task ${title}`)).task
}

export async function replyToTask(page, workspaceId, taskId, text) {
  const res = await send(page, 'POST', `/workspaces/${workspaceId}/tasks/${taskId}/reply`, { reply: { text, attachments: [] } })
  return expectOk(res, `replying to task ${taskId}`)
}

export async function setTaskStatus(page, workspaceId, taskId, value) {
  const res = await send(page, 'PATCH', `/workspaces/${workspaceId}/tasks/${taskId}/status`, { status: { value } })
  return (await expectOk(res, `moving task ${taskId} to ${value}`)).task
}

// Every not started task of the workspace. The list answers ten at a time, the
// oldest first, and the run's one workspace holds the other tests' tasks too.
export async function notStartedTasks(page, workspaceId) {
  const all = []
  for (;;) {
    const res = await page.request.get(`/api/v1/workspaces/${workspaceId}/tasks?status=notstarted&limit=50&offset=${all.length}`)
    expect(res.status(), await res.text()).toBe(200)
    const tasks = (await res.json()).tasks || []
    all.push(...tasks)
    if (tasks.length < 50) return all
  }
}

// The workspace is shared and allows one ongoing task: a test that moves a
// task to ongoing first completes whatever an earlier test left there.
export async function finishOngoingTasks(page, workspaceId) {
  const open = await (await page.request.get(`/api/v1/workspaces/${workspaceId}/tasks?status=ongoing`)).json()
  for (const t of open.tasks || []) await setTaskStatus(page, workspaceId, t.id, 'completed')
}

export async function deleteTask(page, workspaceId, taskId) {
  const res = await send(page, 'DELETE', `/workspaces/${workspaceId}/tasks/${taskId}`)
  if (!res.ok()) throw new Error(`deleting task ${taskId} answered ${res.status()}`)
}

export async function getTask(page, workspaceId, taskId) {
  return page.request.get(`${API}/workspaces/${workspaceId}/tasks/${taskId}`)
}

// Answers a card's button as a person does: a card takes no answer until it has
// stood where it is for half a second, the end of its slide in included.
export async function answerCard(button) {
  await button.waitFor()
  await button.page().waitForTimeout(900)
  await button.click()
}

// Records every API call the page makes that fails, and every console error,
// so a test can end by saying the page talked to the server cleanly. `allow`
// lists the failures a test causes on purpose, as "<status> <path fragment>".
export function watchTraffic(page) {
  const failures = []
  const consoleErrors = []
  page.on('response', (res) => {
    const url = new URL(res.url())
    if (url.pathname.startsWith(API) && res.status() >= 400) failures.push(`${res.status()} ${res.request().method()} ${url.pathname}`)
  })
  page.on('console', (msg) => {
    if (msg.type() === 'error') consoleErrors.push(msg.text())
  })
  return {
    failures,
    expectClean({ allow = [] } = {}) {
      const unexpected = failures.filter((f) => !allow.some((a) => f.startsWith(a.split(' ')[0]) && f.includes(a.split(' ').slice(1).join(' '))))
      expect(unexpected, 'API calls the page made that failed').toEqual([])
      // The browser logs every failed request as a console error of its own;
      // those are covered above, so only the rest count here.
      const real = consoleErrors.filter((e) => !e.startsWith('Failed to load resource'))
      expect(real, 'console errors the page logged').toEqual([])
    },
  }
}

// Waits for the next API response whose path ends with `path`, made with
// `method` and carrying every query parameter in `params`, so a test can
// assert on the call a click made rather than one still in flight from before.
export function nextResponse(page, method, path, params = {}) {
  return page.waitForResponse((res) => {
    const url = new URL(res.url())
    return res.request().method() === method && url.pathname.startsWith(API) && url.pathname.endsWith(path) &&
      Object.entries(params).every(([key, value]) => url.searchParams.get(key) === value)
  })
}

// An address no earlier test has used, to send as X-Real-IP: the admin
// sign-in allows each client one try every ten minutes.
export function clientAddress() {
  const n = Date.now() * 1000 + Math.floor(Math.random() * 1000)
  return `10.${(n >> 16) & 255}.${(n >> 8) & 255}.${n & 255}`
}

// A name no earlier run has used, since a reused server keeps its database.
export function unique(prefix) {
  return `${prefix}-${Date.now().toString(36)}`
}

// Opens an MCP session on the workspace's server the way an agent does: with
// the workspace token, and a session of its own, introducing itself as
// `client`. Returns a function calling one of its tools, which resolves to the
// response's text.
export async function agentSession(page, workspaceId, { client = 'agentrq-qa' } = {}) {
  const { token } = await expectOk(await page.request.get(`${API}/workspaces/${workspaceId}/token`), 'reading the workspace token')
  const url = `/mcp/workspace?token=${encodeURIComponent(token)}`
  const headers = { 'Content-Type': 'application/json', Accept: 'application/json, text/event-stream' }
  const rpc = async (body, session, timeout) => {
    const res = await page.request.post(url, { headers: session ? { ...headers, 'mcp-session-id': session } : headers, data: body, timeout })
    if (!res.ok()) throw new Error(`MCP ${body.method} answered ${res.status()}: ${await res.text()}`)
    return res
  }
  const init = await rpc({ jsonrpc: '2.0', id: 1, method: 'initialize', params: { protocolVersion: '2025-06-18', capabilities: {}, clientInfo: { name: client, version: '0' } } })
  const session = init.headers()['mcp-session-id']
  await rpc({ jsonrpc: '2.0', method: 'notifications/initialized' }, session)
  let id = 1
  // A tool that waits on the human (elicit) holds the request open until they
  // answer, so it gets the test's own deadline rather than the request's.
  return async (name, args) => (await rpc({ jsonrpc: '2.0', id: ++id, method: 'tools/call', params: { name, arguments: args } }, session, 0)).text()
}

// Creates a task the way an agent does, over the workspace's MCP server.
export async function createTaskAsAgent(page, workspaceId, title) {
  const call = await agentSession(page, workspaceId)
  const text = await call('createTask', { title, body: `Created by the QA suite: ${title}` })
  if (!text.includes('task created with id=')) throw new Error(`createTask over MCP answered: ${text}`)
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A native ACP agent's own tool calls carry how they ran — running, completed
 * or failed — rather than a permission verdict, and the trajectory names each.
 */

import { describe, it, expect, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'

import TrajectoryPanel from '../src/components/TrajectoryPanel.vue'

let app
let el

afterEach(() => {
  app?.unmount()
  el?.remove()
})

async function mountWith(status, toolCalls, extra = {}) {
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({
    render: () => h(TrajectoryPanel, {
      ...extra,
      toolCalls: toolCalls ?? [{ id: 't1', toolName: 'Read a.go', description: 'Read a.go', inputPreview: '{}', status, createdAt: new Date().toISOString() }],
    }),
  })
  app.mount(el)
  await nextTick()
  await nextTick()
}

describe('a tool call\'s run status in the trajectory', () => {
  it.each([
    ['running', 'Running', 'text-amber-700', 'bg-amber-400'],
    ['completed', 'Completed', 'text-gray-600', 'bg-emerald-500'],
    ['failed', 'Failed', 'text-red-700', 'bg-red-500'],
  ])('%s reads as %s', async (status, label, badge, dot) => {
    await mountWith(status)
    const badgeEl = [...el.querySelectorAll('span')].find((s) => s.textContent.trim() === label && s.className.includes('uppercase'))
    expect(badgeEl, `no ${label} badge`).toBeTruthy()
    expect(badgeEl.className).toContain(badge)
    expect(el.querySelector(`button.${dot}`), `no ${dot} dot`).toBeTruthy()
  })
})

describe('a failed tool call', () => {
  const at = (s) => new Date(Date.UTC(2026, 10, 21, 12, 0, s)).toISOString()
  const calls = [
    { id: 't1', toolName: 'Bash', inputPreview: '{}', status: 'failed', output: 'exit status 1', createdAt: at(0) },
    { id: 't2', toolName: 'Read', inputPreview: '{}', status: 'completed', createdAt: at(1) },
  ]
  const rows = () => [...el.querySelectorAll('[data-trajectory-id]')].map((r) => r.dataset.trajectoryId)

  it('shows what it said under its summary', async () => {
    await mountWith(null, calls)
    el.querySelector('[data-trajectory-id="t-t1"]').click()
    await nextTick()
    expect(el.querySelector('[data-testid="trajectory-tool-output"]').textContent).toBe('exit status 1')
    el.querySelector('[data-trajectory-id="t-t2"]').click()
    await nextTick()
    expect(el.querySelector('[data-testid="trajectory-tool-output"]')).toBeNull()
  })

  it('can be the only thing listed, and the filter toggles off', async () => {
    await mountWith(null, calls)
    const chip = el.querySelector('[data-testid="trajectory-failed-filter"]')
    expect(chip.textContent).toContain('1')
    expect(chip.className).toContain('text-red-600')
    chip.click()
    await nextTick()
    expect(rows()).toEqual(['t-t1'])
    expect(chip.className).toContain('bg-red-600')
    chip.click()
    await nextTick()
    expect(rows()).toEqual(['t-t1', 't-t2'])
  })

  it('offers no failed filter when nothing failed', async () => {
    await mountWith('completed')
    expect(el.querySelector('[data-testid="trajectory-failed-filter"]')).toBeNull()
  })
})

describe('a tool call\'s output and diff in the trajectory', () => {
  const at = (s) => new Date(Date.UTC(2026, 10, 21, 12, 0, s)).toISOString()
  const call = (id, status, extra = {}) => ({ id, toolName: 'Bash', inputPreview: '{"command":"npm test"}', status, createdAt: at(1), ...extra })
  const messages = [{ id: 'm1', sender: 'human', text: 'go', createdAt: at(0) }]
  const DIFF = '--- a/a.js\n+++ b/a.js\n@@ -1 +1 @@\n-a\n+b\n'
  const tabs = () => [...el.querySelectorAll('[data-testid="trajectory-tab-hint"]')].map((k) => k.parentElement.textContent.trim())
  const open = async (id, tab) => {
    el.querySelector(`[data-trajectory-id="${id}"]`).click()
    await nextTick()
    if (tab) {
      [...el.querySelectorAll('button')].find((b) => b.textContent.trim().startsWith(tab)).click()
      await nextTick()
    }
  }
  const text = (id) => el.querySelector(`[data-testid="${id}"], [data-test="${id}"]`)?.textContent

  it('shows what the stream said, as plain text, in its Output tab', async () => {
    await mountWith(null, [call('t1', 'completed')], { messages, live: { t1: { status: 'completed', output: '\u001b[32mok\u001b[0m 3 passed' } } })
    await open('t-t1')
    expect(tabs()).toEqual(['Summary S', 'Payload P', 'Output O'])
    await open('t-t1', 'Output')
    expect(text('trajectory-output')).toBe('ok 3 passed')
  })

  it('shows a diff the stream sent in a Diff tab after Output', async () => {
    await mountWith(null, [call('t1', 'completed', { toolName: 'Edit', inputPreview: '' })], { live: { t1: { kind: 'edit', status: 'completed', diff: DIFF, added: 1, removed: 1 } } })
    await open('t-t1')
    expect(tabs()).toEqual(['Summary S', 'Output O', 'Diff D'])
    await open('t-t1', 'Diff')
    expect(el.querySelector('[data-test="diff-view"]')).not.toBeNull()
    expect(text('diff-added')).toBe('+1')
  })

  it('counts a diff without counts as none', async () => {
    await mountWith(null, [call('t1', 'completed')], { live: { t1: { status: 'completed', diff: DIFF } } })
    await open('t-t1', 'Diff')
    expect(text('diff-added')).toBe('+0')
    expect(text('diff-removed')).toBe('−0')
  })

  it('says why there is no output', async () => {
    await mountWith(null, [call('t1', 'completed'), call('t2', 'allowed'), call('t3', 'completed'), call('t4', 'failed', { output: 'exit status 1' })], { live: { t3: { status: 'completed' } } })
    await open('t-t1', 'Output')
    expect(text('trajectory-output-note')).toBe('Output is shown only while the page is open, and is not kept.')
    await open('t-t2', 'Output')
    expect(text('trajectory-output-note')).toBe('No output reached this page.')
    await open('t-t3', 'Output')
    expect(text('trajectory-output-note')).toBe('No output.')
    await open('t-t4', 'Output')
    expect(text('trajectory-output')).toBe('exit status 1')
  })

  it('gives a request with no recorded call only its summary and payload', async () => {
    const asked = { id: 'p1', sender: 'agent', text: '', createdAt: at(0), metadata: { type: 'permission_request', toolName: 'Bash', inputPreview: '{"command":"ls"}', status: 'allow' } }
    await mountWith(null, [], { messages: [asked] })
    await open('m-p1')
    expect(tabs()).toEqual(['Summary S', 'Payload P'])
  })

  it('takes a key press on an empty trajectory in its stride', async () => {
    await mountWith(null, [])
    const list = el.querySelector('[data-testid="trajectory-list"]')
    const s = new KeyboardEvent('keydown', { key: 's', bubbles: true, cancelable: true })
    list.dispatchEvent(s)
    expect(s.defaultPrevented).toBe(false)
  })

  it('gives a message only its summary and content', async () => {
    await mountWith(null, [call('t1', 'completed')], { messages, live: { t1: { status: 'completed', output: 'ok' } } })
    await open('m-m1')
    expect(tabs()).toEqual(['Summary S', 'Content P'])
  })
})

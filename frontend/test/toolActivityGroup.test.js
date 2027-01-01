// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, afterEach } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'
import { createPinia } from 'pinia'
import ToolActivityGroup from '../src/components/ToolActivityGroup.vue'
import ToolCallInspector from '../src/components/ToolCallInspector.vue'
import DiffView from '../src/components/DiffView.vue'

const mounted = []
afterEach(() => {
  while (mounted.length) mounted.pop().unmount()
  document.body.innerHTML = ''
})

function mount(component, props) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const state = reactive({ ...props })
  const app = createApp({ render: () => h(component, state) })
  app.use(createPinia())
  app.mount(el)
  mounted.push(app)
  return { el, state }
}

const q = (el, test) => el.querySelector(`[data-test="${test}"]`)
const qa = (el, test) => [...el.querySelectorAll(`[data-test="${test}"]`)]
const click = async (node) => { node.click(); await nextTick() }

const DIFF = '--- a.go\n+++ a.go\n@@ -1,2 +1,2 @@\n a\n-b\n+c\n'
const calls = () => [
  { id: 'c1', toolName: 'Read', inputPreview: '{"file_path":"a.go"}', status: 'completed' },
  { id: 'c2', toolName: 'Bash', inputPreview: '{"command":"sh -c \'npm test\'"}', status: 'running' },
]

describe('ToolActivityGroup', () => {
  it('folds into one sentence, with the running call live under it', async () => {
    const { el } = mount(ToolActivityGroup, { group: { calls: calls(), startedAt: 0, endedAt: 0, running: true }, now: 12_000 })
    expect(q(el, 'tool-activity-title').textContent).toBe('Worked for 12s · Read 1 file, ran 1 command')
    expect(q(el, 'tool-activity-live').textContent.trim()).toBe('Running npm test')
    expect(qa(el, 'tool-activity-row')).toHaveLength(0)

    await click(q(el, 'tool-activity-toggle'))
    expect(q(el, 'tool-activity-live')).toBeNull()
    const rows = qa(el, 'tool-activity-row')
    expect(rows.map((r) => [...r.querySelectorAll('button > span')].map((s) => s.textContent.trim()))).toEqual([['Read a.go'], ['npm test', 'Running']])
  })

  it('opens by itself when a call failed, was refused or waits, and folds when asked', async () => {
    const group = { calls: [{ id: 'f', toolName: 'Bash', inputPreview: '{"command":"false"}', status: 'failed' }], startedAt: 0, endedAt: 1000 }
    const { el } = mount(ToolActivityGroup, { group })
    expect(q(el, 'tool-activity-status').textContent).toBe('Failed')
    await click(q(el, 'tool-activity-toggle'))
    expect(qa(el, 'tool-activity-row')).toHaveLength(0)
  })

  it('folds a failed turn when the agent\'s reply arrives, but keeps one that waits on a person open', async () => {
    const failed = { id: 'f', toolName: 'Bash', inputPreview: '{"command":"false"}', status: 'failed' }
    const { el, state } = mount(ToolActivityGroup, { group: { calls: [failed], startedAt: 0, endedAt: 1000, answered: false } })
    expect(qa(el, 'tool-activity-row')).toHaveLength(1)
    state.group = { calls: [failed], startedAt: 0, endedAt: 1000, answered: true }
    await nextTick()
    expect(qa(el, 'tool-activity-row')).toHaveLength(0)
    await click(q(el, 'tool-activity-toggle'))
    expect(qa(el, 'tool-activity-row')).toHaveLength(1)

    const waiting = mount(ToolActivityGroup, { group: { calls: [{ id: 'p', toolName: 'Bash', status: 'pending' }], startedAt: 0, endedAt: 0, answered: true } })
    expect(qa(waiting.el, 'tool-activity-row')).toHaveLength(1)
  })

  it('sets a command that ran as code, and one that has not as words', () => {
    const { el } = mount(ToolActivityGroup, { group: {
      calls: ['allowed', 'pending', 'denied'].map((status) => ({ id: status, toolName: 'Bash', inputPreview: '{"command":"npm test"}', status })), startedAt: 0, endedAt: 0,
    } })
    const labels = qa(el, 'tool-activity-row').map((r) => r.querySelector('button > span'))
    expect(labels.map((l) => l.textContent)).toEqual(['npm test', 'Wants to run npm test', 'Not allowed to run npm test'])
    expect(labels.map((l) => l.classList.contains('font-mono'))).toEqual([true, false, false])
  })

  it('sets a cancelled command as words, with its chip', () => {
    const { el } = mount(ToolActivityGroup, { group: {
      calls: ['cancelled', 'cancel'].map((status) => ({ id: status, toolName: 'Bash', inputPreview: '{"command":"npm test"}', status })), startedAt: 0, endedAt: 0,
    } })
    const labels = qa(el, 'tool-activity-row').map((r) => r.querySelector('button > span'))
    expect(labels.map((l) => l.textContent)).toEqual(Array(2).fill('Cancelled: run npm test'))
    expect(labels.map((l) => l.classList.contains('font-mono'))).toEqual([false, false])
    expect(qa(el, 'tool-activity-status').map((s) => s.textContent)).toEqual(['Stopped', 'Stopped'])
    expect(q(el, 'tool-activity-toggle').textContent).toContain('2 cancelled')
  })

  it('opens a call\'s inspector, says so once, and shows its diff counts', async () => {
    const inspected = []
    const group = { calls: [{ id: 'e', toolName: 'Edit', status: 'completed' }], startedAt: 0, endedAt: 0 }
    const { el } = mount(ToolActivityGroup, {
      group, live: { e: { kind: 'edit', diff: DIFF, added: 1, removed: 1 } }, onInspect: (call) => inspected.push(call.id),
    })
    await click(q(el, 'tool-activity-toggle'))
    expect(q(el, 'tool-activity-counts').textContent.replace(/\s+/g, '')).toBe('+1−1')
    const row = q(el, 'tool-activity-row').querySelector('button')
    await click(row)
    expect(q(el, 'tool-inspector')).not.toBeNull()
    await click(row)
    expect(q(el, 'tool-inspector')).toBeNull()
    expect(inspected).toEqual(['e'])
  })

  it('opens a call nothing was streamed for', async () => {
    const { el } = mount(ToolActivityGroup, { group: { calls: [{ id: 'x', toolName: 'Read', status: 'failed' }], startedAt: 0, endedAt: 0 } })
    await click(q(el, 'tool-activity-row').querySelector('button'))
    expect(q(el, 'tool-output-gone')).not.toBeNull()
  })

  it('counts nothing for a diff without counts', async () => {
    const group = { calls: [{ id: 'e', toolName: 'Edit', status: 'completed' }], startedAt: 0, endedAt: 0 }
    const { el } = mount(ToolActivityGroup, { group, live: { e: { diff: DIFF } } })
    await click(q(el, 'tool-activity-toggle'))
    expect(q(el, 'tool-activity-counts').textContent.replace(/\s+/g, '')).toBe('+0−0')
  })

  it('draws each kind\'s icon', async () => {
    const group = {
      calls: ['execute', 'search', 'read', 'edit', 'think'].map((kind) => ({ id: kind, toolName: kind, status: 'cancelled' })),
      startedAt: 0, endedAt: 0,
    }
    const live = Object.fromEntries(group.calls.map((c) => [c.id, { kind: c.id }]))
    const { el } = mount(ToolActivityGroup, { group, live })
    expect(qa(el, 'tool-activity-row').map((r) => r.querySelector('svg').innerHTML.length > 0)).toEqual([true, true, true, true, true])
    expect(qa(el, 'tool-activity-status')[0].textContent).toBe('Stopped')
  })

  it('shows a call asked about live while the stream says it runs, and its row as running', async () => {
    const group = { calls: [{ id: 'g', toolName: 'npm test', inputPreview: '{"CommandLine":"npm test"}', status: 'auto_allowed' }], startedAt: 0, endedAt: 0, running: true }
    const { el, state } = mount(ToolActivityGroup, { group, live: { g: { kind: 'execute', status: 'running' } }, now: 3000 })
    expect(q(el, 'tool-activity-live').textContent.trim()).toBe('Running npm test')
    await click(q(el, 'tool-activity-toggle'))
    expect(q(el, 'tool-activity-status').textContent).toBe('Running')
    await click(q(el, 'tool-activity-row').querySelector('button'))
    expect(q(el, 'tool-no-output')).toBeNull()
    state.live = { g: { kind: 'execute', status: 'completed' } }
    await nextTick()
    expect(q(el, 'tool-activity-status')).toBeNull()
    expect(q(el, 'tool-no-output')).not.toBeNull()
  })

  it('takes the time now when the page gives none', () => {
    const { el } = mount(ToolActivityGroup, { group: { calls: calls(), startedAt: Date.now(), endedAt: 0, running: true } })
    expect(q(el, 'tool-activity-title').textContent).toMatch(/^Worked for \ds · /)
  })
})

describe('ToolCallInspector', () => {
  it('shows the whole command of a call that waits', () => {
    const { el } = mount(ToolCallInspector, { call: { id: 'c', toolName: 'Bash', inputPreview: '{"command":"cd /etc && sudo make"}', status: 'pending' }, live: null })
    expect(q(el, 'tool-command').textContent).toBe('$ cd /etc && sudo make')
  })

  it('shows a command, its files, its output without colour codes, and its diff', () => {
    const { el } = mount(ToolCallInspector, {
      call: { id: 'c', toolName: 'Bash', inputPreview: '{"command":"sudo make"}', status: 'completed' },
      live: { kind: 'execute', locations: [{ path: 'a.go', line: 3 }, { path: 'b.go' }], output: '\u001b[32mok\u001b[0m', diff: DIFF, added: 1, removed: 1 },
    })
    expect(q(el, 'tool-command').textContent).toBe('$ make')
    expect(qa(el, 'tool-location').map((l) => l.textContent)).toEqual(['a.go:3', 'b.go'])
    const far = mount(ToolCallInspector, { call: { toolName: 'Read', status: 'completed' }, live: { locations: [{ path: '/w/shop/src/cart.js', line: 2 }] } })
    expect(q(far.el, 'tool-location').textContent).toBe('src/cart.js:2')
    expect(q(far.el, 'tool-location').title).toBe('/w/shop/src/cart.js:2')
    expect(q(el, 'tool-output').textContent).toBe('ok')
    expect(q(el, 'diff-view')).not.toBeNull()
  })

  it('shows any other call\'s input, pretty, or as it came', () => {
    const { el } = mount(ToolCallInspector, { call: { toolName: 'Read', inputPreview: '{"path":"a"}', status: 'running' } })
    expect(q(el, 'tool-input').textContent).toBe('{\n  "path": "a"\n}')
    expect(q(el, 'tool-output-gone')).toBeNull()
    const cut = mount(ToolCallInspector, { call: { toolName: 'Read', inputPreview: '{"path":', status: 'failed', output: 'no such file' } })
    expect(q(cut.el, 'tool-input').textContent).toBe('{"path":')
    expect(q(cut.el, 'tool-output').textContent).toBe('no such file')
  })

  it('says a diff and output that were never seen here are not kept', () => {
    const { el } = mount(ToolCallInspector, { call: { toolName: 'Edit', status: 'completed' } })
    expect(q(el, 'tool-input')).toBeNull()
    expect(q(el, 'tool-diff-gone')).not.toBeNull()
    expect(q(el, 'tool-output-gone')).not.toBeNull()
  })

  it('promises nothing of a call a person allowed, whose agent may stream nothing', () => {
    const run = mount(ToolCallInspector, { call: { toolName: 'Bash', inputPreview: '{"command":"npx vitest run"}', status: 'allowed' } })
    expect(q(run.el, 'tool-command').textContent).toBe('$ npx vitest run')
    expect(q(run.el, 'tool-output-gone')).toBeNull()
    expect(q(run.el, 'tool-no-output')).toBeNull()
    const edit = mount(ToolCallInspector, { call: { toolName: 'Edit', status: 'allowed' } })
    expect(q(edit.el, 'tool-diff-gone')).toBeNull()
    expect(q(edit.el, 'tool-output-gone')).toBeNull()
  })

  it.each(['Delete', 'move_file'])('promises no diff of a %s, which had none', (toolName) => {
    const { el } = mount(ToolCallInspector, { call: { toolName, inputPreview: '{"file_path":"a.go"}', status: 'completed' } })
    expect(q(el, 'tool-diff-gone')).toBeNull()
    expect(q(el, 'tool-output-gone')).not.toBeNull()
  })

  it('says a call seen here said nothing', () => {
    const { el } = mount(ToolCallInspector, { call: { toolName: 'mcp__x__y', inputPreview: '{}', status: 'completed' }, live: { kind: 'other' } })
    expect(q(el, 'tool-no-output')).not.toBeNull()
    expect(q(el, 'tool-diff-gone')).toBeNull()
  })

  it('shows an edit\'s diff in place of its input, which says less', () => {
    const { el } = mount(ToolCallInspector, { call: { toolName: 'Run edit_file?', inputPreview: '{"TargetFile":"a.go"}', status: 'auto_allowed' }, live: { kind: 'edit', status: 'completed', diff: DIFF } })
    expect(q(el, 'tool-input')).toBeNull()
    expect(q(el, 'diff-view')).not.toBeNull()
  })

  it('shows a diff without counts as none', () => {
    const { el } = mount(ToolCallInspector, { call: { toolName: 'Edit', status: 'completed' }, live: { diff: DIFF } })
    expect(q(el, 'diff-added').textContent).toBe('+0')
    expect(q(el, 'diff-removed').textContent).toBe('−0')
  })
})

describe('DiffView', () => {
  it('names a file by the end of its path, the whole of it on hover, and wraps each half side by side', async () => {
    const { el } = mount(DiffView, { diff: '--- /w/work/shop/src/cart.js\n+++ /w/work/shop/src/cart.js\n@@ -1 +1 @@\n-a\n+b\n' })
    expect(q(el, 'diff-file').textContent).toBe('src/cart.js')
    expect(q(el, 'diff-file').title).toBe('/w/work/shop/src/cart.js')
    expect(el.querySelector('table').classList.contains('table-fixed')).toBe(false)
    await click(q(el, 'diff-split'))
    expect(el.querySelector('table').classList.contains('table-fixed')).toBe(true)
    expect(el.querySelectorAll('colgroup col')).toHaveLength(4)
    expect(q(el, 'diff-split-row').querySelectorAll('td')[1].classList.contains('whitespace-pre-wrap')).toBe(true)
  })

  it('draws the diff unified, then side by side', async () => {
    const { el } = mount(DiffView, { diff: '--- /dev/null\n+++ n.go\n@@ -0,0 +1 @@\n+x\n' + DIFF, added: 2, removed: 1 })
    expect(q(el, 'diff-added').textContent).toBe('+2')
    expect(qa(el, 'diff-line').map((r) => [...r.querySelectorAll('td')].map((td) => td.textContent))).toEqual([
      ['', '1', '+', 'x'], ['1', '1', ' ', 'a'], ['2', '', '-', 'b'], ['', '2', '+', 'c'],
    ])
    await click(q(el, 'diff-split').querySelector('input') ?? q(el, 'diff-split'))
    const rows = qa(el, 'diff-split-row').map((r) => [...r.querySelectorAll('td')].map((td) => td.textContent))
    expect(rows).toEqual([['', '', '1', 'x'], ['1', 'a', '1', 'a'], ['2', 'b', '2', 'c']])
  })

  it('leaves the right side empty for a line only removed', async () => {
    const { el } = mount(DiffView, { diff: '--- a\n+++ a\n@@ -1 +0,0 @@\n-gone\n' })
    await click(q(el, 'diff-split').querySelector('input') ?? q(el, 'diff-split'))
    expect(qa(el, 'diff-split-row').map((r) => [...r.querySelectorAll('td')].map((td) => td.textContent))).toEqual([['1', 'gone', '', '']])
  })

  it('counts nothing by default', () => {
    const { el } = mount(DiffView, { diff: '' })
    expect(q(el, 'diff-added').textContent).toBe('+0')
    expect(q(el, 'diff-removed').textContent).toBe('−0')
  })
})

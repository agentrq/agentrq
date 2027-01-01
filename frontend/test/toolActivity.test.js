// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi } from 'vitest'
import { nextTick } from 'vue'
import {
  changeOf,
  ACTIVITY_SHOWN_KEY, useActivityShown, activityKind, unwrapCommand, commandOf, filesOf, liveLabel, rowLabel, shortPath,
  isUnsettled, isRunning, groupTurns, summarize, groupTitle, plainOutput,
} from '../src/composables/useToolActivity'
import { parseUnifiedDiff, splitRows } from '../src/utils/unifiedDiff'

const at = (min) => `2026-12-03T10:${String(min).padStart(2, '0')}:00Z`
const bash = (command, extra = {}) => ({ id: command, toolName: 'Bash', inputPreview: JSON.stringify({ command }), ...extra })

function memoryStorage(initial = {}) {
  const data = { ...initial }
  return { getItem: (k) => data[k] ?? null, setItem: (k, v) => { data[k] = v }, data }
}

describe('useActivityShown', () => {
  it('reads the setting kept in this browser, and keeps each change', async () => {
    const storage = memoryStorage({ [ACTIVITY_SHOWN_KEY]: 'off' })
    const shown = useActivityShown(storage)
    expect(shown.value).toBe(false)
    shown.value = true
    await nextTick()
    expect(storage.data[ACTIVITY_SHOWN_KEY]).toBe('on')
    shown.value = false
    await nextTick()
    expect(storage.data[ACTIVITY_SHOWN_KEY]).toBe('off')
  })

  it('shows them for a value it does not know, or no storage at all', () => {
    expect(useActivityShown(memoryStorage({ [ACTIVITY_SHOWN_KEY]: 'zen' }), false).value).toBe(true)
    expect(useActivityShown(null, false).value).toBe(true)
  })

  it('starts off on a phone or tablet, until turned on there', () => {
    expect(useActivityShown(memoryStorage(), true).value).toBe(false)
    expect(useActivityShown(null, true).value).toBe(false)
    expect(useActivityShown(memoryStorage({ [ACTIVITY_SHOWN_KEY]: 'on' }), true).value).toBe(true)
    expect(useActivityShown(memoryStorage({ [ACTIVITY_SHOWN_KEY]: 'off' }), false).value).toBe(false)
  })

  it('knows a phone by its browser', () => {
    vi.stubGlobal('navigator', { userAgent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)' })
    try {
      expect(useActivityShown(null).value).toBe(false)
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('takes the default from the browser', () => {
    globalThis.localStorage.setItem(ACTIVITY_SHOWN_KEY, 'off')
    expect(useActivityShown().value).toBe(false)
    globalThis.localStorage.removeItem(ACTIVITY_SHOWN_KEY)
  })

  it('works on for this page when storage refuses', async () => {
    const refusing = { getItem: () => { throw new Error('denied') }, setItem: vi.fn(() => { throw new Error('denied') }) }
    const shown = useActivityShown(refusing)
    expect(shown.value).toBe(true)
    shown.value = false
    await nextTick()
    expect(refusing.setItem).toHaveBeenCalled()
    expect(shown.value).toBe(false)
  })

  it('has no storage where the browser has none', async () => {
    vi.stubGlobal('localStorage', undefined)
    try {
      expect(useActivityShown().value).toBe(true)
    } finally {
      vi.unstubAllGlobals()
    }
  })
})

describe('activityKind', () => {
  it('takes the kind the agent said, as the icons the chat has', () => {
    expect(activityKind({}, { kind: 'execute' })).toBe('run')
    expect(activityKind({}, { kind: 'fetch' })).toBe('read')
    expect(activityKind({}, { kind: 'move' })).toBe('edit')
    expect(activityKind({}, { kind: 'search' })).toBe('search')
    expect(activityKind({}, { kind: 'think' })).toBe('tool')
  })

  it('guesses from the tool name without one', () => {
    expect(activityKind({ toolName: 'Read' }, null)).toBe('read')
    expect(activityKind({ toolName: 'Bash' }, {})).toBe('run')
  })

  // An ACP agent's stored name is its title, "Running view_file", and a page
  // opened after the call has no kind from the stream.
  it('guesses an ACP title by the tool it names, else by a command in its input', () => {
    expect(activityKind({ toolName: 'Running view_file' }, null)).toBe('read')
    expect(activityKind({ toolName: 'Run edit_file?' }, null)).toBe('edit')
    expect(activityKind({ toolName: 'npm test', inputPreview: '{"CommandLine":"npm test"}' }, null)).toBe('run')
    expect(activityKind({ toolName: 'x', inputPreview: '{"command":["ls"]}' }, null)).toBe('run')
    expect(activityKind({ toolName: 'agentrq_task', inputPreview: '{"action":"get"}' }, null)).toBe('tool')
    expect(activityKind(undefined, null)).toBe('tool')
  })
})

describe('unwrapCommand', () => {
  it.each([
    ["sh -c 'npm test'", 'npm test'],
    ['/bin/bash -lc "sudo -E make build"', 'make build'],
    ['zsh -c go test ./...', 'go test ./...'],
    ['env -i FOO=1 BAR=2 node app.js', 'node app.js'],
    ['timeout 30 nohup python run.py', 'python run.py'],
    ['cd backend && go vet ./...', 'go vet ./...'],
    ['ls -la', 'ls -la'],
  ])('%s → %s', (command, want) => {
    expect(unwrapCommand(command)).toBe(want)
  })

  it('reads nothing as nothing', () => {
    expect(unwrapCommand(undefined)).toBe('')
  })
})

describe('commandOf, filesOf', () => {
  it('reads the command from the input, a string or an argv', () => {
    expect(commandOf(bash("sh -c 'ls'"))).toBe('ls')
    expect(commandOf({ inputPreview: '{"cmd":["git","status"]}' })).toBe('git status')
    expect(commandOf({ inputPreview: '{"CommandLine":"npm test","Cwd":"/x"}' })).toBe('npm test')
    expect(commandOf({ inputPreview: '{"path":"a"}' })).toBe('')
    expect(commandOf({ inputPreview: 'not json' })).toBe('')
    expect(commandOf({ inputPreview: '"just a string"' })).toBe('')
    expect(commandOf(undefined)).toBe('')
  })

  it('takes the files the agent named, once each, else the input\'s path', () => {
    expect(filesOf({}, { locations: [{ path: 'a.go' }, { path: 'a.go', line: 3 }, { path: '' }] })).toEqual(['a.go'])
    expect(filesOf({ inputPreview: '{"file_path":"b.go"}' }, null)).toEqual(['b.go'])
    expect(filesOf({ inputPreview: '{"path":""}' }, { locations: [] })).toEqual([])
    expect(filesOf({ inputPreview: '{"TargetFile":"/r/src/cart.js"}' }, null)).toEqual(['/r/src/cart.js'])
  })

  it('names an absolute path by its last two parts', () => {
    expect(shortPath('/tmp/work/shop/src/cart.js')).toBe('src/cart.js')
    expect(shortPath('/etc/hosts')).toBe('/etc/hosts')
    expect(shortPath('lib/a/b.js')).toBe('lib/a/b.js')
  })
})

describe('liveLabel, rowLabel', () => {
  it('says what a running call is doing', () => {
    expect(liveLabel(bash("bash -c 'npm test'"), null)).toBe('Running npm test')
    expect(liveLabel({ toolName: 'Terminal', inputPreview: '{}' }, { kind: 'execute' })).toBe('Running Terminal')
    expect(liveLabel({ toolName: 'Execute', inputPreview: '{}', description: 'pwd && ls -la' }, { kind: 'execute' })).toBe('Running pwd && ls -la')
    expect(liveLabel({ toolName: 'Read a.go' }, { kind: 'read', locations: [{ path: 'a.go' }] })).toBe('Reading a.go')
    expect(liveLabel({ toolName: 'Edit' }, { kind: 'edit', locations: [{ path: 'b.go' }] })).toBe('Editing b.go')
    expect(liveLabel({ toolName: 'Running view_file', inputPreview: '{"file_path":"/w/x/src/a.js"}' }, null)).toBe('Reading src/a.js')
    expect(liveLabel({ toolName: 'Read' }, { kind: 'read' })).toBe('Read')
    expect(liveLabel({ toolName: 'Grep', inputPreview: '{"pattern":"x"}' }, null)).toBe('Searched for x')
  })

  it('names a row by its command, else as the trajectory does', () => {
    expect(rowLabel(bash('sudo ls'), null)).toBe('ls')
    expect(rowLabel({ toolName: 'Bash', inputPreview: '{}' }, null)).toBe('Ran')
    expect(rowLabel({ toolName: 'Read', inputPreview: '{"file_path":"a.go"}' }, null)).toBe('Read a.go')
  })

  it('says of a row that waits, or was refused, that it has not run', () => {
    const rows = (status) => [
      bash('cd /etc && sudo ls'), { toolName: 'Read', inputPreview: '{"file_path":"a.go"}' }, { toolName: 'Edit', inputPreview: '{"file_path":"a.go"}' },
      { toolName: 'WebFetch', inputPreview: '{"url":"https://a.example"}' },
    ].map((call) => rowLabel({ ...call, status }, null))
    expect(rows('pending')).toEqual(['Wants to run cd /etc && sudo ls', 'Wants to read a.go', 'Wants to edit a.go', 'Wants to fetch https://a.example'])
    expect(rows('denied')).toEqual(['Not allowed to run cd /etc && sudo ls', 'Not allowed to read a.go', 'Not allowed to edit a.go', 'Not allowed to fetch https://a.example'])
    expect(rows('allowed')).toEqual(['ls', 'Read a.go', 'Edit a.go', 'Fetched https://a.example'])
  })

  it('says delete and move as they are, not as an edit', () => {
    const inputPreview = '{"file_path":"a.go"}'
    expect(rowLabel({ toolName: 'delete_file', inputPreview, status: 'pending' }, null)).toBe('Wants to delete a.go')
    expect(rowLabel({ toolName: 'Clean up', inputPreview, status: 'denied' }, { kind: 'delete' })).toBe('Not allowed to delete a.go')
    expect(rowLabel({ toolName: 'move_file', inputPreview }, null)).toBe('Move a.go')
    expect(rowLabel({ inputPreview, status: 'pending' }, { kind: 'edit' })).toBe('Wants to edit a.go')
    // An ACP agent's own kinds, on a page opened later.
    expect(rowLabel({ toolName: 'Delete', inputPreview, status: 'pending' }, null)).toBe('Wants to delete a.go')
    expect(rowLabel({ toolName: 'Move', inputPreview, status: 'denied' }, null)).toBe('Not allowed to move a.go')
    expect(summarize([{ toolName: 'Delete', inputPreview }])).toBe('Changed 1 file')
  })

  it('says a cancelled call was cancelled, with its whole command, and never that it ran', () => {
    const calls = [bash('cd /etc && sudo ls'), { toolName: 'Edit', inputPreview: '{"file_path":"a.go"}' }]
    for (const status of ['cancelled', 'cancel']) {
      const stopped = calls.map((call) => ({ ...call, status }))
      expect(stopped.map((call) => rowLabel(call, null))).toEqual(['Cancelled: run cd /etc && sudo ls', 'Cancelled: edit a.go'])
      expect(summarize(stopped)).toBe('2 cancelled')
      expect(isUnsettled(stopped[0])).toBe(true)
      expect(isRunning(stopped[0], { status: 'running' })).toBe(false)
    }
    expect(summarize([{ ...calls[0], status: 'allowed' }, { ...calls[0], status: 'cancelled' }])).toBe('Ran 1 command, 1 cancelled')
  })

  it('takes delete and move from the start of a name, past an MCP prefix, never from a path', () => {
    const change = (toolName, live = null) => changeOf({ toolName }, live)
    expect(['Delete src/a.go', 'delete_file', 'DeleteFiles', 'mcp__files__delete_file'].map((n) => change(n))).toEqual(Array(4).fill('delete'))
    expect(['Move', 'move_files a.go'].map((n) => change(n))).toEqual(['move', 'move'])
    expect(['Edit src/delete.ts', 'Edit app/move/index.js', 'Deleted', 'mover', undefined].map((n) => change(n))).toEqual(Array(5).fill('edit'))
    // What the agent says the call is wins over its name.
    expect(change('Delete the old flag', { kind: 'edit' })).toBe('edit')
    const inputPreview = '{"file_path":"src/delete.ts"}'
    expect(rowLabel({ toolName: 'Edit src/delete.ts', inputPreview, status: 'pending' }, null)).toBe('Wants to edit src/delete.ts')
    // A title that is not known to change a file is named, never called an edit.
    expect(rowLabel({ toolName: 'Delete src/a.go', inputPreview: '{"file_path":"src/a.go"}', status: 'pending' }, null)).toBe('Wants to use Delete src/a.go: src/a.go')
  })

  it('says a running delete or move is one', () => {
    const inputPreview = '{"file_path":"a.go"}'
    expect(liveLabel({ toolName: 'delete_file', inputPreview }, { kind: 'delete' })).toBe('Deleting a.go')
    expect(liveLabel({ toolName: 'move_file', inputPreview }, null)).toBe('Moving a.go')
    expect(liveLabel({ toolName: 'Edit', inputPreview }, null)).toBe('Editing a.go')
  })

  it('names an ACP agent\'s rows by what they did, not by their titles', () => {
    expect(rowLabel({ toolName: 'npm test', inputPreview: '{"CommandLine":"npm test"}' }, { kind: 'execute' })).toBe('npm test')
    expect(rowLabel({ toolName: 'Running view_file', inputPreview: '{"file_path":"/w/x/src/a.js"}' }, { kind: 'read' })).toBe('Read src/a.js')
    expect(rowLabel({ toolName: 'Run edit_file?', inputPreview: '{"TargetFile":"/w/x/src/a.js"}' }, null)).toBe('Edit src/a.js')
    expect(rowLabel({ toolName: 'Run edit_file?' }, { kind: 'edit', locations: [{ path: 'b.go' }] })).toBe('Edit b.go')
  })
})

describe('statuses', () => {
  const calls = ['completed', 'failed', 'running', 'allowed', 'denied', 'pending', 'cancelled'].map((status) => ({ id: status, status }))

  it('knows which calls hold a group open, and which run', () => {
    expect(calls.filter(isUnsettled).map((c) => c.id)).toEqual(['failed', 'denied', 'pending', 'cancelled'])
    expect(isRunning(calls[2])).toBe(true)
    expect(isRunning(undefined)).toBe(false)
  })

  it('takes whether a call asked about runs from the stream, as its status keeps the verdict', () => {
    const asked = { status: 'auto_allowed' }
    expect(isRunning(asked, { status: 'running' })).toBe(true)
    expect(isRunning(asked, { status: 'completed' })).toBe(false)
    expect(isRunning(asked, null)).toBe(false)
    expect(isRunning({ status: 'pending' }, { status: 'running' })).toBe(false)
    expect(isRunning({ status: 'completed' }, { status: 'running' })).toBe(false)
    expect(isUnsettled(undefined)).toBe(false)
  })
})

describe('groupTurns', () => {
  const human = (id, min, extra = {}) => ({ id, sender: 'human', createdAt: at(min), ...extra })
  const agent = (id, min) => ({ id, sender: 'agent', createdAt: at(min) })
  const call = (id, min) => ({ id, createdAt: at(min) })

  it('puts each call under the message that started its turn, and ends a turn at its last word', () => {
    const messages = [human('h1', 1), agent('a1', 9), human('h2', 10), human('q', 11, { _queued: true }), agent('a2', 12)]
    const groups = groupTurns(messages, [call('c0', 0), call('c1', 2), call('c2', 3), call('c3', 11)])
    expect([...groups.keys()]).toEqual(['start', 'h1', 'h2'])
    expect(groups.get('start')).toMatchObject({ startedAt: Date.parse(at(0)), endedAt: Date.parse(at(0)), last: false })
    expect(groups.get('h1')).toMatchObject({ startedAt: Date.parse(at(1)), endedAt: Date.parse(at(9)), last: false })
    expect(groups.get('h1').calls.map((c) => c.id)).toEqual(['c1', 'c2'])
    expect(groups.get('h2')).toMatchObject({ endedAt: Date.parse(at(12)), last: true })
  })

  it('ends a turn before the next message, even one whose turn made no call yet', () => {
    const groups = groupTurns([human('h1', 1), agent('a1', 3), human('h2', 5), agent('a2', 8)], [call('c', 2)])
    expect(groups.get('h1')).toMatchObject({ endedAt: Date.parse(at(3)), last: true })
  })

  it('marks a group answered once the agent replies after its last call', () => {
    const groups = groupTurns([human('h1', 1), agent('a1', 5), human('h2', 6)], [call('c1', 2), call('c2', 7)])
    expect(groups.get('h1').answered).toBe(true)
    expect(groups.get('h2').answered).toBe(false)
    expect(groupTurns([human('h', 1)], [call('c', 2)]).get('h').answered).toBe(false)
  })

  it('groups calls with no thread under the start', () => {
    expect(groupTurns(undefined, [call('c', 2)]).get('start').calls).toHaveLength(1)
  })

  it('has nothing to group without calls', () => {
    expect(groupTurns([human('h', 1)], []).size).toBe(0)
    expect(groupTurns(undefined, undefined).size).toBe(0)
  })

  it('starts a new group at the agent\'s reply, and ends the one before at it', () => {
    const thread = [human('h', 1), agent('a1', 4), { id: 'perm', sender: 'agent', createdAt: at(6), metadata: { type: 'permission_request' } }]
    const groups = groupTurns(thread, [call('c1', 2), call('c2', 5), call('c3', 7)])
    expect([...groups.keys()]).toEqual(['h', 'a1'])
    expect(groups.get('h')).toMatchObject({ startedAt: Date.parse(at(1)), endedAt: Date.parse(at(4)), last: false })
    expect(groups.get('a1')).toMatchObject({ startedAt: Date.parse(at(4)), endedAt: Date.parse(at(7)), last: true })
    expect(groups.get('a1').calls.map((c) => c.id)).toEqual(['c2', 'c3'])
  })

  it('ends the last turn of a thread with no later message at the agent\'s word', () => {
    const groups = groupTurns([human('h', 1), agent('a', 5)], [call('c', 2)])
    expect(groups.get('h').endedAt).toBe(Date.parse(at(5)))
  })
})

describe('summarize, groupTitle', () => {
  it('counts files once, and commands, searches and other tools by call', () => {
    const calls = [
      { id: 'r1', toolName: 'Read', inputPreview: '{"file_path":"a.go"}' },
      { id: 'r2', toolName: 'Read', inputPreview: '{"file_path":"a.go"}' },
      { id: 'r3', toolName: 'Read' },
      { id: 'e1', toolName: 'Edit' },
      bash('npm test'),
      { id: 'g', toolName: 'Grep' },
      { id: 'g2', toolName: 'Glob' },
      { id: 't', toolName: 'mcp__x__y' },
    ]
    expect(summarize(calls, { e1: { kind: 'edit', locations: [{ path: 'b.go' }] } }))
      .toBe('Read 1 file, changed 1 file, ran 1 command, searched 2 times, used 1 tool')
    expect(summarize([{ id: 'r', toolName: 'Read' }, { id: 'e', toolName: 'Write' }, { id: 'e2', toolName: 'Edit' }]))
      .toBe('Read 1 file, changed 2 files')
    expect(summarize([bash('a'), bash('b')])).toBe('Ran 2 commands')
  })

  it('counts a call that waits, or was refused, as that and not as done', () => {
    const as = (status) => ({ ...bash('a'), status })
    expect(summarize([as('allowed'), as('pending'), as('denied'), as('deny')])).toBe('Ran 1 command, 1 waiting for you, 2 not allowed')
    expect(summarize([as('pending')])).toBe('1 waiting for you')
  })

  it('says how long it worked: to its end, or to now while it runs', () => {
    const group = { calls: [bash('ls')], startedAt: 0, endedAt: 72_000, running: false }
    expect(groupTitle(group, {}, 99_999)).toBe('Worked for 1m 12s · Ran 1 command')
    expect(groupTitle({ ...group, running: true }, {}, 5_000)).toBe('Worked for 5s · Ran 1 command')
  })
})

describe('plainOutput', () => {
  it('drops a terminal\'s colour codes', () => {
    expect(plainOutput('\u001b[31mred\u001b[0m ok')).toBe('red ok')
    expect(plainOutput(undefined)).toBe('')
  })
})

describe('parseUnifiedDiff, splitRows', () => {
  const diff = [
    '--- /dev/null', '+++ new.go', '@@ -0,0 +1,2 @@', '+package a', '+',
    '--- a.go', '+++ a.go', '@@ -3,3 +3,3 @@', ' x', '-old', '--- not a header', '+new', ' y', '\\ No newline at end of file',
    '', '[truncated]', '--- dangling',
  ].join('\n')

  it('reads files, hunks and each line\'s numbers', () => {
    const files = parseUnifiedDiff(diff)
    expect(files.map((f) => f.path)).toEqual(['new.go', 'a.go'])
    expect(files[0].hunks[0].lines).toEqual([
      { type: '+', text: 'package a', old: null, new: 1 },
      { type: '+', text: '', old: null, new: 2 },
    ])
    expect(files[1].hunks[0].header).toBe('@@ -3,3 +3,3 @@')
    expect(files[1].hunks[0].lines.map((l) => [l.type, l.old, l.new])).toEqual([
      [' ', 3, 3], ['-', 4, null], ['-', 5, null], ['+', null, 4], [' ', 6, 5], ['-', 7, null],
    ])
  })

  it('reads nothing from nothing, and no hunk outside a file', () => {
    expect(parseUnifiedDiff(undefined)).toEqual([])
    expect(parseUnifiedDiff('@@ -1 +1 @@\n+x')).toEqual([])
  })

  it('pairs removed lines with the added ones after them', () => {
    const lines = parseUnifiedDiff(diff)[1].hunks[0].lines
    const rows = splitRows(lines).map((r) => [r.left?.text ?? null, r.right?.text ?? null])
    expect(rows).toEqual([['x', 'x'], ['old', 'new'], ['-- not a header', null], ['y', 'y'], ['-- dangling', null]])
  })
})

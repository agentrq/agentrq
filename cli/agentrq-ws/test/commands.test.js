// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

import assert from 'node:assert/strict'
import { mkdtempSync, readFileSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'

import {
  COMMANDS,
  TASK_STATUSES,
  buildRequestedSchema,
  collectAttachments,
  findCommand,
  parseFaq,
  oneStdin,
  readStdin,
  resolveText,
} from '../src/commands.js'
import { UserError } from '../src/errors.js'
import { stdinOf } from './fake-server.js'

const scratch = () => mkdtempSync(join(tmpdir(), 'agentrq-ws-cmd-'))

/**
 * A client that records what the command layer asked the server to do. An
 * action call is recorded as its tool with the action beside the payload, and
 * the call it would make on an older server is kept in `legacy`.
 */
function stubClient(replies = {}) {
  const calls = []
  const legacy = []
  return {
    calls,
    legacy,
    async callAction(tool, action, payload, old) {
      legacy.push(old)
      const reply = replies[action] ?? replies[tool]
      calls.push({ name: tool, args: { action, ...payload } })
      const text = typeof reply === 'function' ? reply({ action, ...payload }) : (reply ?? 'ok')
      return { text, result: { content: [{ type: 'text', text }] } }
    },
    async callTool(name, args) {
      calls.push({ name, args })
      const reply = replies[name]
      const text = typeof reply === 'function' ? reply(args) : (reply ?? 'ok')
      return { text, result: { content: [{ type: 'text', text }] } }
    },
    async listTools() {
      calls.push({ name: 'tools/list' })
      return replies.tools || []
    },
  }
}

const commandNamed = (path) => {
  const found = COMMANDS.find((c) => c.path.join(' ') === path)
  assert.ok(found, `no command ${path}`)
  return found
}

/** Run a command the way the CLI would. */
function invoke(path, { positionals = [], values = {}, client = stubClient(), stdin, cwd, fetch } = {}) {
  return commandNamed(path).run({ client, positionals, values, stdin, cwd, fetch, env: {} })
}

test('readStdin reads the whole stream', async () => {
  assert.equal(await readStdin(stdinOf('piped text')), 'piped text')
})

test('resolveText passes an inline value through', async () => {
  assert.equal(await resolveText('inline', { what: 'x' }), 'inline')
  assert.equal(await resolveText(undefined, { what: 'x' }), undefined)
})

test('resolveText reads - from stdin', async () => {
  // Prose does not belong in a shell argument.
  assert.equal(await resolveText('-', { stdin: stdinOf('from stdin'), what: 'x' }), 'from stdin')
})

test('oneStdin lets one input read stdin, and refuses two', () => {
  oneStdin({ a: '-', b: 'inline', c: undefined })
  assert.throws(() => oneStdin({ 'the text': '-', '--ui': '-' }), /only one input can come from stdin \(-\): the text and --ui both ask for it/)
})

test('a command never reads stdin for two inputs', async () => {
  for (const [path, positionals, values] of [
    ['reply', ['t1', '-'], { ui: '-' }],
    ['ask', ['t1', 'Pick one'], { schema: '-', ui: '-' }],
    ['pano edit', ['d1'], { version: '1', ops: '-', append: '-' }],
  ]) {
    await assert.rejects(() => invoke(path, { positionals, values, stdin: stdinOf('[]') }), /only one input can come from stdin/, path)
  }
})

test('resolveText refuses - with no stdin', async () => {
  await assert.rejects(() => resolveText('-', { what: 'the body' }), /no stdin to read the body from/)
})

test('resolveText reads @file', async () => {
  const dir = scratch()
  const path = join(dir, 'body.md')
  writeFileSync(path, '# from a file')
  assert.equal(await resolveText(`@${path}`, { what: 'x' }), '# from a file')
})

test('resolveText explains an unreadable @file', async () => {
  await assert.rejects(() => resolveText('@/nope/missing.md', { what: 'the body' }), /cannot read the body from/)
})

test('collectAttachments turns paths into attachments', () => {
  const dir = scratch()
  const one = join(dir, 'a.txt')
  const two = join(dir, 'b.png')
  writeFileSync(one, 'a')
  writeFileSync(two, 'b')

  assert.equal(collectAttachments({}), undefined)
  assert.deepEqual(collectAttachments({ attach: one }).map((a) => a.filename), ['a.txt'])
  assert.deepEqual(collectAttachments({ attach: [one, two] }).map((a) => a.mimeType), ['text/plain', 'image/png'])
})

test('parseFaq reads question=answer pairs', () => {
  assert.equal(parseFaq({}), undefined)
  assert.deepEqual(parseFaq({ faq: 'why=because' }), [{ question: 'why', answer: 'because' }])
  assert.deepEqual(parseFaq({ faq: ['a=b=c'] }), [{ question: 'a', answer: 'b=c' }])
})

test('parseFaq refuses a pair with no answer', () => {
  assert.throws(() => parseFaq({ faq: 'nope' }), /expects question=answer/)
  assert.throws(() => parseFaq({ faq: '=orphan' }), /expects question=answer/)
})

test('buildRequestedSchema builds a flat schema from --field', () => {
  assert.equal(buildRequestedSchema({}), undefined)
  assert.deepEqual(buildRequestedSchema({ field: ['branch', 'count:integer:How many'] }), {
    type: 'object',
    properties: {
      branch: { type: 'string' },
      count: { type: 'integer', description: 'How many' },
    },
    required: ['branch', 'count'],
  })
})

test('buildRequestedSchema keeps a colon inside a description', () => {
  const schema = buildRequestedSchema({ field: ['url:string:Where: exactly'] })
  assert.equal(schema.properties.url.description, 'Where: exactly')
})

test('buildRequestedSchema refuses what the protocol will not carry', () => {
  // Elicitation schemas are flat primitives; anything else fails at the server.
  assert.throws(() => buildRequestedSchema({ field: ['thing:object'] }), /unsupported type "object"/)
  assert.throws(() => buildRequestedSchema({ field: [':string'] }), /expects a name/)
})

test('workspace asks for the mission', async () => {
  const client = stubClient({ get: 'Workspace: agentrq-code' })
  const result = await invoke('workspace', { client })
  assert.equal(result.text, 'Workspace: agentrq-code')
  assert.deepEqual(client.calls[0], { name: 'workspace', args: { action: 'get' } })
  assert.deepEqual(client.legacy[0], ['getWorkspace', {}])
})

test('task get passes the id and the conversation options', async () => {
  const client = stubClient()
  await invoke('task get', {
    positionals: ['0isnjTCkpW5'],
    values: { conversation: true, cursor: '10', limit: '25' },
    client,
  })
  assert.deepEqual(client.calls[0], {
    name: 'task',
    args: { action: 'get', taskId: '0isnjTCkpW5', includeConversation: true, cursor: 10, limit: 25 },
  })
  // An older server is asked with the tool this action used to be.
  assert.deepEqual(client.legacy[0], ['getTask', { taskId: '0isnjTCkpW5', includeConversation: true, cursor: 10, limit: 25 }])
})

test('task get leaves the options out when unasked', async () => {
  const client = stubClient()
  await invoke('task get', { positionals: ['0isnjTCkpW5'], client })
  assert.deepEqual(client.calls[0].args, {
    action: 'get',
    taskId: '0isnjTCkpW5',
    includeConversation: undefined,
    cursor: undefined,
    limit: undefined,
  })
})

test('task get requires a task id', async () => {
  await assert.rejects(() => invoke('task get'), /missing required argument <taskId>/)
})

test('task next sends no id, which is what dequeues the queue', async () => {
  const client = stubClient()
  await invoke('task next', { values: { conversation: true }, client })
  assert.equal(client.calls[0].name, 'task')
  assert.equal(client.calls[0].args.action, 'get')
  assert.equal(client.legacy[0][0], 'getTask')
  assert.equal(client.calls[0].args.taskId, undefined)
  assert.equal(client.calls[0].args.includeConversation, true)
})

test('task create sends every optional field it was given', async () => {
  const dir = scratch()
  const attachment = join(dir, 'diagram.png')
  writeFileSync(attachment, 'png')
  const client = stubClient()

  await invoke('task create', {
    positionals: ['Ship the CLI'],
    values: {
      body: 'the details',
      assignee: 'human',
      cron: '30 * * * *',
      event: '0evt123',
      attach: [attachment],
    },
    client,
  })

  const { args } = client.calls[0]
  assert.equal(args.action, 'create')
  assert.equal(client.legacy[0][0], 'createTask')
  assert.equal(args.title, 'Ship the CLI')
  assert.equal(args.body, 'the details')
  assert.equal(args.assignee, 'human')
  assert.equal(args.cronSchedule, '30 * * * *')
  assert.equal(args.eventId, '0evt123')
  assert.equal(args.attachments[0].filename, 'diagram.png')
})

test('task create defaults the body to empty rather than omitting it', async () => {
  const client = stubClient()
  await invoke('task create', { positionals: ['Just a title'], client })
  assert.equal(client.calls[0].args.body, '')
})

test('task create reads a body from stdin', async () => {
  const client = stubClient()
  await invoke('task create', {
    positionals: ['Title'],
    values: { body: '-' },
    client,
    stdin: stdinOf('piped body'),
  })
  assert.equal(client.calls[0].args.body, 'piped body')
})

test('task create requires a title', async () => {
  await assert.rejects(() => invoke('task create'), /missing required argument <title>/)
})

test('task status accepts the statuses the backend accepts', async () => {
  for (const status of TASK_STATUSES) {
    const client = stubClient()
    await invoke('task status', { positionals: ['0isnjTCkpW5', status], client })
    assert.deepEqual(client.calls[0].args, { action: 'updateStatus', taskId: '0isnjTCkpW5', status })
    assert.deepEqual(client.legacy[0], ['updateTaskStatus', { taskId: '0isnjTCkpW5', status }])
  }
})

test('task body replaces a task\'s body, from an argument or stdin', async () => {
  const client = stubClient()
  await invoke('task body', { positionals: ['0isnjTCkpW5', 'New brief'], client })
  assert.deepEqual(client.calls[0], { name: 'task', args: { action: 'updateBody', taskId: '0isnjTCkpW5', body: 'New brief' } })
  assert.deepEqual(client.legacy[0], ['task', { action: 'updateBody', taskId: '0isnjTCkpW5', body: 'New brief' }])

  const piped = stubClient()
  await invoke('task body', { positionals: ['0isnjTCkpW5', '-'], client: piped, stdin: stdinOf('piped brief') })
  assert.equal(piped.calls[0].args.body, 'piped brief')
})

test('task body requires the task and its body', async () => {
  await assert.rejects(() => invoke('task body'), /<taskId>/)
  await assert.rejects(() => invoke('task body', { positionals: ['0isnjTCkpW5'] }), /<body>/)
})

test('task status rejects a status the backend would reject, listing the real ones', async () => {
  // Catching this locally saves a round trip and tells the user the options.
  await assert.rejects(
    () => invoke('task status', { positionals: ['0isnjTCkpW5', 'done'] }),
    /unknown status "done".*notstarted, ongoing/s,
  )
})

test('task status requires both arguments', async () => {
  await assert.rejects(() => invoke('task status', { positionals: ['0isnjTCkpW5'] }), /<status>/)
})

test('reply sends text and attachments by path', async () => {
  const dir = scratch()
  const log = join(dir, 'run.log')
  writeFileSync(log, 'log line')
  const client = stubClient()

  await invoke('reply', { positionals: ['0isnjTCkpW5', 'done'], values: { attach: [log] }, client })

  const { args } = client.calls[0]
  assert.equal(args.action, 'reply')
  assert.equal(args.taskId, '0isnjTCkpW5')
  assert.equal(args.text, 'done')
  // The reply tool called the task its chat.
  assert.equal(client.legacy[0][0], 'reply')
  assert.equal(client.legacy[0][1].chatId, '0isnjTCkpW5')
  assert.equal(args.attachments.length, 1)
  assert.equal(Buffer.from(args.attachments[0].data, 'base64').toString(), 'log line')
})

test('reply sends files too large to go together one reply each', async () => {
  const dir = scratch()
  const paths = ['a.wasm', 'b.wasm', 'c.wasm'].map((name) => {
    const path = join(dir, name)
    writeFileSync(path, Buffer.alloc(2 << 20))
    return path
  })
  const client = stubClient({ reply: (args) => `sent ${args.attachments.length}` })

  const result = await invoke('reply', { positionals: ['0isnjTCkpW5', 'built'], values: { attach: paths }, client })

  assert.deepEqual(
    client.calls.map(({ args }) => [args.text, args.attachments.map((a) => a.filename)]),
    [
      ['built', ['a.wasm']],
      ['Attachments 2/3: b.wasm', ['b.wasm']],
      ['Attachments 3/3: c.wasm', ['c.wasm']],
    ],
  )
  assert.deepEqual(client.legacy[1], ['reply', { chatId: '0isnjTCkpW5', text: 'Attachments 2/3: b.wasm', attachments: client.calls[1].args.attachments }])
  assert.equal(result.text, 'sent 1\nsent 1\nsent 1')
})

test('reply refuses a file too large for any request before sending', async () => {
  const dir = scratch()
  const path = join(dir, 'jira.wasm')
  writeFileSync(path, Buffer.alloc(5 << 20))
  const client = stubClient()
  await assert.rejects(
    () => invoke('reply', { positionals: ['0isnjTCkpW5', 'built'], values: { attach: [path] }, client }),
    (err) =>
      err instanceof UserError &&
      /cannot attach jira\.wasm: 5\.0 MiB is 6\.7 MiB once base64-encoded, over the workspace server's 4\.0 MiB request limit; compress it \(gzip\)/.test(err.message),
  )
  assert.deepEqual(client.calls, [])
})

test('task create refuses attachments that do not fit one request', async () => {
  const dir = scratch()
  const paths = ['a.bin', 'b.bin'].map((name) => {
    const path = join(dir, name)
    writeFileSync(path, Buffer.alloc(2 << 20))
    return path
  })
  const client = stubClient()
  await assert.rejects(
    () => invoke('task create', { positionals: ['Big'], values: { attach: paths }, client }),
    /attach fewer here and send the rest with reply/,
  )
  assert.deepEqual(client.calls, [])
})

test('reply sends an A2UI card from a file, beside its text and files', async () => {
  const dir = scratch()
  const card = join(dir, 'card.json')
  const ui = [{ version: '1.0', createSurface: { surfaceId: 'pr-1', catalogId: 'basic' } }]
  writeFileSync(card, JSON.stringify(ui))
  const chart = join(dir, 'chart.png')
  writeFileSync(chart, 'png')
  const client = stubClient()

  await invoke('reply', { positionals: ['0isnjTCkpW5', 'PR opened'], values: { ui: `@${card}`, attach: [chart] }, client })

  const { args } = client.calls[0]
  assert.equal(args.text, 'PR opened')
  assert.deepEqual(args.ui, ui)
  assert.equal(args.attachments[0].filename, 'chart.png')
  assert.deepEqual(client.legacy[0][1].ui, ui)
})

test('reply sends an inline A2UI card without files', async () => {
  const client = stubClient()
  await invoke('reply', { positionals: ['0isnjTCkpW5', 'Done'], values: { ui: '[]' }, client })
  assert.deepEqual(client.calls[0].args.ui, [])
  assert.deepEqual(client.legacy[0], ['reply', { chatId: '0isnjTCkpW5', text: 'Done', ui: [] }])
})

test('reply refuses a --ui that is not JSON', async () => {
  await assert.rejects(
    () => invoke('reply', { positionals: ['0isnjTCkpW5', 'Done'], values: { ui: '{nope' }, client: stubClient() }),
    /--ui is not valid JSON/,
  )
})

test('reply refuses a card whose files do not fit one request', async () => {
  const dir = scratch()
  const paths = ['a.wasm', 'b.wasm'].map((name) => {
    const path = join(dir, name)
    writeFileSync(path, Buffer.alloc(2 << 20))
    return path
  })
  const client = stubClient()
  await assert.rejects(
    () => invoke('reply', { positionals: ['0isnjTCkpW5', 'built'], values: { ui: '[]', attach: paths }, client }),
    /a card needs its files in its own reply/,
  )
  assert.equal(client.calls.length, 0)
})

test('reply reads its text from a file', async () => {
  const dir = scratch()
  const path = join(dir, 'msg.md')
  writeFileSync(path, 'from a file')
  const client = stubClient()
  await invoke('reply', { positionals: ['0isnjTCkpW5', `@${path}`], client })
  assert.equal(client.calls[0].args.text, 'from a file')
})

test('reply requires a task and text', async () => {
  await assert.rejects(() => invoke('reply', { positionals: [] }), /<taskId>/)
  await assert.rejects(() => invoke('reply', { positionals: ['0isnjTCkpW5'] }), /<text>/)
})

test('attachment get fetches the link it is given and names the file', async () => {
  // getAttachment answers with the link by default, and the file's own name.
  const dir = scratch()
  const client = stubClient({
    getAttachment: JSON.stringify({ filename: 'report.pdf', mimeType: 'application/pdf', url: 'https://agentrq.example/storage/artifacts/x' }),
  })
  const fetched = []
  const fetch = async (url) => {
    fetched.push(url)
    return { ok: true, status: 200, arrayBuffer: async () => new TextEncoder().encode('%PDF-1.4').buffer }
  }

  const result = await invoke('attachment get', {
    positionals: ['att-1'],
    values: { task: '0isnjTCkpW5', out: dir },
    client,
    fetch,
  })

  assert.equal(result.text, join(dir, 'report.pdf'))
  assert.equal(result.data.bytes, 8)
  assert.equal(readFileSync(result.text, 'utf8'), '%PDF-1.4')
  // One call, with the default format: nothing else is needed for the name.
  assert.deepEqual(client.calls, [{ name: 'task', args: { action: 'getAttachment', attachmentId: 'att-1', taskId: '0isnjTCkpW5' } }])
  assert.deepEqual(client.legacy, [['getAttachment', { attachmentId: 'att-1', taskId: '0isnjTCkpW5' }]])
  assert.deepEqual(fetched, ['https://agentrq.example/storage/artifacts/x'])
})

test('attachment get decodes the content of one with no link', async () => {
  const dir = scratch()
  const client = stubClient({
    getAttachment: JSON.stringify({ filename: '', mimeType: '', data: Buffer.from('bytes').toString('base64') }),
  })
  const result = await invoke('attachment get', {
    positionals: ['att-unknown'],
    values: { task: '0isnjTCkpW5', out: dir },
    client,
  })
  // With no name, the file is named after its id.
  assert.equal(result.text, join(dir, 'att-unknown'))
  assert.equal(readFileSync(result.text, 'utf8'), 'bytes')
})

test('attachment get explains a link it cannot fetch', async () => {
  const client = stubClient({ getAttachment: JSON.stringify({ filename: 'a', url: 'https://x/a' }) })
  const values = { task: '0isnjTCkpW5', out: scratch() }
  await assert.rejects(
    () => invoke('attachment get', { positionals: ['a'], values, client, fetch: async () => ({ ok: false, status: 404 }) }),
    /cannot download https:\/\/x\/a: HTTP 404/,
  )
  await assert.rejects(
    () =>
      invoke('attachment get', {
        positionals: ['a'],
        values,
        client,
        fetch: async () => {
          throw new Error('offline')
        },
      }),
    /cannot download https:\/\/x\/a: offline/,
  )
})

test('attachment get refuses an answer that is not an attachment', async () => {
  const client = stubClient({ getAttachment: 'not json' })
  await assert.rejects(
    () => invoke('attachment get', { positionals: ['a'], values: { task: '0isnjTCkpW5' }, client }),
    /unexpected answer for attachment a: not json/,
  )
})

test('attachment get needs the task holding the attachment', async () => {
  await assert.rejects(
    () => invoke('attachment get', { positionals: ['att-1'] }),
    /--task <taskId> is required/,
  )
  await assert.rejects(() => invoke('attachment get', { values: { task: 'x' } }), /<attachmentId>/)
})

test('attachment get reports an attachment that is not there', async () => {
  const client = stubClient({ getAttachment: JSON.stringify({ filename: 'gone', data: '' }) })
  await assert.rejects(
    () => invoke('attachment get', { positionals: ['gone'], values: { task: '0isnjTCkpW5' }, client }),
    /is empty or was not found/,
  )
})

test('memory load defaults to the index', async () => {
  const client = stubClient()
  await invoke('memory load', { client })
  assert.deepEqual(client.calls[0], { name: 'memory', args: { action: 'load', name: undefined } })

  await invoke('memory load', { positionals: ['toolchain.md'], client })
  assert.deepEqual(client.calls[1].args, { action: 'load', name: 'toolchain.md' })
  assert.deepEqual(client.legacy[1], ['loadMemory', { name: 'toolchain.md' }])
})

test('memory save needs content and takes it from anywhere', async () => {
  const client = stubClient()
  await assert.rejects(() => invoke('memory save', { positionals: ['notes.md'] }), /--content is required/)

  await invoke('memory save', {
    positionals: ['notes.md'],
    values: { content: '-' },
    stdin: stdinOf('the whole note'),
    client,
  })
  assert.deepEqual(client.calls[0].args, { action: 'save', name: 'notes.md', content: 'the whole note', version: undefined })
  assert.equal(client.legacy[0][0], 'saveMemory')
})

test('memory save sends the version it read, and checks it', async () => {
  const client = stubClient()
  await invoke('memory save', { values: { content: 'x', version: '3' }, client })
  assert.deepEqual(client.calls[0].args, { action: 'save', name: undefined, content: 'x', version: 3 })
  for (const version of ['0', '-1', '2.5', 'three']) {
    await assert.rejects(() => invoke('memory save', { values: { content: 'x', version }, client }), /--version must be a whole number/)
  }
})

test('memory load from a server that sends no version prints what it sent', async () => {
  const client = stubClient({ load: 'No memory saved under "memory.md" yet.' })
  const outcome = await invoke('memory load', { client })
  assert.equal(outcome.text, 'No memory saved under "memory.md" yet.')
  assert.equal(outcome.note, undefined)

  const bare = { async callAction() { return { text: 'just text' } } }
  assert.deepEqual(await invoke('memory load', { client: bare }), { text: 'just text' })
  const odd = { async callAction() { return { text: 'm', result: { content: [null, { type: 'text', text: 'm' }, { type: 'image' }] } } } }
  assert.equal((await invoke('memory load', { client: odd })).note, undefined)
})

test('memory delete defaults to the index', async () => {
  const client = stubClient()
  await invoke('memory delete', { client })
  assert.deepEqual(client.calls[0].args, { action: 'delete', name: undefined })
  assert.equal(client.legacy[0][0], 'deleteMemory')
})

test('skill search passes the query and paging on', async () => {
  const client = stubClient()
  await invoke('skill search', { client })
  await invoke('skill search', { positionals: ['pull', 'request'], values: { limit: '20', offset: '40' }, client })
  assert.deepEqual(
    client.calls.map((c) => c.args),
    [{ action: 'search' }, { action: 'search', q: 'pull request', limit: 20, offset: 40 }],
  )
  assert.equal(client.legacy[0][0], 'searchSkills')
  await assert.rejects(() => invoke('skill search', { values: { limit: '-1' } }), /--limit must be a whole number/)
  await assert.rejects(() => invoke('skill search', { values: { offset: 'x' } }), /--offset must be a whole number/)
})

test('skill load and delete name the skill by URI', async () => {
  const client = stubClient()
  await invoke('skill load', { positionals: ['skill://tdd'], client })
  await invoke('skill delete', { positionals: ['skill://tdd/notes.md'], client })
  assert.deepEqual(
    client.calls.map((c) => [c.name, c.args]),
    [
      ['skills', { action: 'load', uri: 'skill://tdd' }],
      ['skills', { action: 'delete', uri: 'skill://tdd/notes.md' }],
    ],
  )
  assert.deepEqual(client.legacy.map((l) => l[0]), ['loadSkill', 'deleteSkill'])
  await assert.rejects(() => invoke('skill load', {}), /<uri>/)
  await assert.rejects(() => invoke('skill delete', {}), /<uri>/)
})

test('skill save needs a URI and content, and takes the content from anywhere', async () => {
  const client = stubClient()
  await assert.rejects(() => invoke('skill save', { values: { content: 'x' } }), /<uri>/)
  await assert.rejects(() => invoke('skill save', { positionals: ['skill://tdd'] }), /--content is required/)

  await invoke('skill save', {
    positionals: ['skill://tdd/SKILL.md'],
    values: { content: '-' },
    stdin: stdinOf('---\ndescription: d\n---\n'),
    client,
  })
  assert.deepEqual(client.calls[0].args, { action: 'save', uri: 'skill://tdd/SKILL.md', content: '---\ndescription: d\n---\n', version: undefined })
  assert.equal(client.legacy[0][0], 'saveSkill')
})

test('skill save sends the version it read, and checks it', async () => {
  const client = stubClient()
  await invoke('skill save', { positionals: ['skill://tdd'], values: { content: 'x', version: '2' }, client })
  assert.deepEqual(client.calls[0].args, { action: 'save', uri: 'skill://tdd', content: 'x', version: 2 })
  for (const version of ['0', 'two']) {
    await assert.rejects(() => invoke('skill save', { positionals: ['skill://tdd'], values: { content: 'x', version }, client }), /--version must be a whole number/)
  }
})

test('skill save says where a new skill goes', async () => {
  const client = stubClient()
  await invoke('skill save', { positionals: ['skill://tdd'], values: { content: 'x', 'no-team': true }, client })
  assert.deepEqual(client.calls[0].args, { action: 'save', uri: 'skill://tdd', content: 'x', version: undefined, team: false })
  await invoke('skill save', { positionals: ['skill://tdd'], values: { content: 'x', team: true }, client })
  assert.deepEqual(client.calls[1].args, { action: 'save', uri: 'skill://tdd', content: 'x', version: undefined, team: true })
  await invoke('skill save', { positionals: ['skill://tdd'], values: { content: 'x', 'team-workspace': 'backend' }, client })
  assert.deepEqual(client.calls[2].args, { action: 'save', uri: 'skill://tdd', content: 'x', version: undefined, teamWorkspace: 'backend' })
  await assert.rejects(() => invoke('skill save', { positionals: ['skill://tdd'], values: { content: 'x', team: true, 'no-team': true }, client }), /--team and --no-team/)
  await assert.rejects(() => invoke('skill save', { positionals: ['skill://tdd'], values: { content: 'x', 'no-team': true, 'team-workspace': 'backend' }, client }), /--no-team and --team-workspace/)
})

test('event publish sends the payload, task and faq', async () => {
  const client = stubClient()
  await invoke('event publish', {
    positionals: ['build.finished'],
    values: { payload: 'green', task: '0isnjTCkpW5', faq: ['why=it passed'] },
    client,
  })
  assert.equal(client.calls[0].name, 'workspace')
  assert.equal(client.legacy[0][0], 'publishEvent')
  assert.deepEqual(client.calls[0].args, {
    action: 'publishEvent',
    name: 'build.finished',
    payload: 'green',
    taskId: '0isnjTCkpW5',
    faq: [{ question: 'why', answer: 'it passed' }],
  })
})

test('event publish requires a name', async () => {
  await assert.rejects(() => invoke('event publish'), /<name>/)
})

test('ask infers form mode from --field', async () => {
  const client = stubClient()
  await invoke('ask', {
    positionals: ['0isnjTCkpW5', 'Which branch?'],
    values: { field: ['branch'], timeout: '60' },
    client,
  })
  const { args } = client.calls[0]
  assert.equal(args.mode, 'form')
  assert.equal(args.timeoutSeconds, 60)
  assert.deepEqual(args.requestedSchema.required, ['branch'])
})

test('ask infers url mode from --url', async () => {
  const client = stubClient()
  await invoke('ask', {
    positionals: ['0isnjTCkpW5', 'Approve please'],
    values: { url: 'https://example.com' },
    client,
  })
  assert.equal(client.calls[0].args.mode, 'url')
})

test('ask infers secret mode from --secret-name and sends only the name', async () => {
  const client = stubClient()
  await invoke('ask', {
    positionals: ['0isnjTCkpW5', 'The PagerDuty hook needs its webhook secret'],
    values: { 'secret-name': 'PD_SECRET' },
    client,
  })
  const { args } = client.calls[0]
  assert.equal(args.mode, 'secret')
  assert.equal(args.secretName, 'PD_SECRET')
  assert.equal(args.requestedSchema, undefined)
})

test('ask takes a full schema as JSON', async () => {
  const client = stubClient()
  const schema = { type: 'object', properties: { ok: { type: 'boolean' } } }
  await invoke('ask', {
    positionals: ['0isnjTCkpW5', 'Question'],
    values: { schema: JSON.stringify(schema) },
    client,
  })
  assert.deepEqual(client.calls[0].args.requestedSchema, schema)
})

test('ask infers a2ui mode from --ui and sends the card', async () => {
  const client = stubClient()
  const card = [{ version: '1.0', createSurface: { surfaceId: 'q' } }]
  await invoke('ask', {
    positionals: ['0isnjTCkpW5', 'Release?'],
    values: { ui: JSON.stringify(card) },
    client,
  })
  const { args } = client.calls[0]
  assert.equal(args.mode, 'a2ui')
  assert.deepEqual(args.ui, card)
  assert.equal(args.requestedSchema, undefined)
})

test('ask refuses an unusable question', async () => {
  await assert.rejects(
    () => invoke('ask', { positionals: ['0isnjTCkpW5', 'Q'], values: { mode: 'a2ui' } }),
    /mode=a2ui needs --ui/,
  )
  await assert.rejects(
    () => invoke('ask', { positionals: ['0isnjTCkpW5', 'Q'], values: { ui: '{nope' } }),
    /--ui is not valid JSON/,
  )
  await assert.rejects(
    () => invoke('ask', { positionals: ['0isnjTCkpW5', 'Q'], values: { mode: 'url' } }),
    /mode=url needs --url/,
  )
  await assert.rejects(
    () => invoke('ask', { positionals: ['0isnjTCkpW5', 'Q'], values: { mode: 'secret' } }),
    /mode=secret needs --secret-name/,
  )
  await assert.rejects(
    () => invoke('ask', { positionals: ['0isnjTCkpW5', 'Q'] }),
    /mode=form needs at least one --field/,
  )
  await assert.rejects(
    () => invoke('ask', { positionals: ['0isnjTCkpW5', 'Q'], values: { schema: '{oops' } }),
    /--schema is not valid JSON/,
  )
  await assert.rejects(() => invoke('ask', { positionals: ['0isnjTCkpW5'] }), /<message>/)
})

test('tools lists what the server offers, one line each', async () => {
  const client = stubClient({
    tools: [
      { name: 'getWorkspace', description: 'Returns the workspace title.\nSecond line ignored.' },
      { name: 'bare' },
    ],
  })
  const result = await invoke('tools', { client })
  assert.equal(result.text, 'getWorkspace\n  Returns the workspace title.\nbare\n  ')
  assert.equal(result.data.length, 2)
})

test('call reaches a tool this CLI has no verb for', async () => {
  // The escape hatch: a tool added to the server tomorrow works today.
  const client = stubClient({ futureTool: 'done' })
  const result = await invoke('call', {
    positionals: ['futureTool'],
    values: { args: '{"k":"v"}' },
    client,
  })
  assert.equal(result.text, 'done')
  assert.deepEqual(client.calls[0], { name: 'futureTool', args: { k: 'v' } })
})

test('call defaults to no arguments', async () => {
  const client = stubClient()
  await invoke('call', { positionals: ['getWorkspace'], client })
  assert.deepEqual(client.calls[0].args, {})

  await invoke('call', { positionals: ['getWorkspace'], values: { args: '  ' }, client })
  assert.deepEqual(client.calls[1].args, {})
})

test('call refuses arguments that are not JSON, and needs a tool name', async () => {
  await assert.rejects(
    () => invoke('call', { positionals: ['t'], values: { args: '{oops' } }),
    /--args is not valid JSON/,
  )
  await assert.rejects(() => invoke('call', { positionals: [] }), /<tool>/)
})

test('findCommand prefers the longer path', () => {
  // `task get` must win over anything matching just `task`.
  assert.deepEqual(findCommand(['task', 'get', '0isnjTCkpW5']).command.path, ['task', 'get'])
  assert.deepEqual(findCommand(['task', 'get', '0isnjTCkpW5']).rest, ['0isnjTCkpW5'])
  assert.deepEqual(findCommand(['workspace']).command.path, ['workspace'])
  assert.equal(findCommand(['nonsense']).command, null)
  assert.deepEqual(findCommand(['nonsense']).rest, ['nonsense'])
})

test('every command is documented and reachable', () => {
  for (const command of COMMANDS) {
    assert.ok(command.summary, `${command.path.join(' ')} needs a summary`)
    assert.ok(command.usage.startsWith('agentrq-ws'), `${command.path.join(' ')} needs a usage line`)
    assert.equal(findCommand(command.path).command, command)
  }
})

test('site-tools passes the query, pattern and paging on', async () => {
  const client = stubClient()
  await invoke('site-tools', { client })
  await invoke('site-tools', {
    positionals: ['search', 'issues'],
    values: { pattern: '^search', limit: '20', offset: '40' },
    client,
  })
  assert.deepEqual(client.calls, [
    { name: 'siteTools', args: { action: 'search' } },
    { name: 'siteTools', args: { action: 'search', q: 'search issues', pattern: '^search', limit: 20, offset: 40 } },
  ])
  assert.equal(client.legacy[0][0], 'listSiteTools')
  await assert.rejects(() => invoke('site-tools', { values: { limit: '2.5' } }), /--limit must be a whole number/)
})

test('site-tool asks for one tool of one site', async () => {
  const client = stubClient()
  await invoke('site-tool', { positionals: ['https://github.com', 'search'], client })
  assert.deepEqual(client.calls, [{ name: 'siteTools', args: { action: 'getDefinition', site: 'https://github.com', tool: 'search' } }])
  assert.deepEqual(client.legacy, [['getSiteToolDefinition', { site: 'https://github.com', tool: 'search' }]])
  await assert.rejects(() => invoke('site-tool', {}), /<site>/)
  await assert.rejects(() => invoke('site-tool', { positionals: ['https://github.com'] }), /<tool>/)
})

test('call-site-tool sends the site, tool, task and parsed arguments', async () => {
  const client = stubClient()
  await invoke('call-site-tool', {
    positionals: ['https://github.com', 'search'],
    values: { task: '0isnjTCkpW5', args: '{"q":"agentrq"}' },
    client,
  })
  assert.deepEqual(client.calls, [{
    name: 'siteTools',
    args: { action: 'call', taskId: '0isnjTCkpW5', site: 'https://github.com', tool: 'search', arguments: { q: 'agentrq' } },
  }])
  assert.equal(client.legacy[0][0], 'callSiteTool')
})

test('call-site-tool reads arguments from stdin, and defaults them to {}', async () => {
  const client = stubClient()
  await invoke('call-site-tool', {
    positionals: ['https://github.com', 'star'],
    values: { task: '0isnjTCkpW5', args: '-' },
    stdin: stdinOf('{"repo":"agentrq"}'),
    client,
  })
  await invoke('call-site-tool', { positionals: ['https://github.com', 'star'], values: { task: '0isnjTCkpW5' }, client })
  assert.deepEqual(client.calls.map((c) => c.args.arguments), [{ repo: 'agentrq' }, {}])
})

test('call-site-tool refuses invalid JSON, a missing task, site or tool', async () => {
  const task = { task: '0isnjTCkpW5' }
  await assert.rejects(
    () => invoke('call-site-tool', { positionals: ['https://github.com', 'star'], values: { ...task, args: '{oops' } }),
    (err) => err instanceof UserError && /--args is not valid JSON/.test(err.message),
  )
  await assert.rejects(() => invoke('call-site-tool', { positionals: ['https://github.com', 'star'] }), /--task <taskId> is required/)
  await assert.rejects(() => invoke('call-site-tool', { values: task }), /<site>/)
  await assert.rejects(() => invoke('call-site-tool', { positionals: ['https://github.com'], values: task }), /<tool>/)
})

test('the CLI covers every tool the workspace server offers', () => {
  // The point of the package: anything an agent can do here, a person can do
  // from a shell. `call` is the catch-all, so a tool may be reached that way.
  const covered = new Set(['task', 'memory', 'skills', 'workspace', 'siteTools', 'pano', 'project', 'issue', 'help'])
  const source = readFileSync(new URL('../src/commands.js', import.meta.url), 'utf8')
  for (const tool of covered) {
    const called = [`callTool('${tool}'`, `callAction('${tool}'`, `act(ctx, '${tool}'`, `actionHelp(ctx, '${tool}'`]
    assert.ok(called.some((c) => source.includes(c)), `no command calls ${tool}`)
  }
})

const PANO_DOC = {
  id: '0kGVgW2hMzR',
  title: 'Plan',
  markdown: '# Plan\n\n![chart](chart.png)',
  files: [{ id: 'f1', filename: 'chart.png', url: 'https://agentrq.test/storage/pano/u-1/pano-0kGVgW2hMzR/f1' }],
  attachments: [{ id: 'a1', filename: 'notes.txt', url: 'https://agentrq.test/storage/pano/u-1/pano-0kGVgW2hMzR/a1' }],
  comments: [{ id: 'c1', author: 'human', body: 'Looks good.' }],
  version: 3,
}

test('pano save sends the doc with its linked files, and prints only the id', async () => {
  const dir = scratch()
  const chart = join(dir, 'chart.png')
  writeFileSync(chart, 'png-bytes')
  writeFileSync(join(dir, 'plan.md'), '# Plan\n\n![chart](chart.png)')
  const client = stubClient({ pano: JSON.stringify(PANO_DOC) })
  const result = await invoke('pano save', {
    positionals: ['0kGVgW2hMzR'],
    values: { title: 'Plan', markdown: `@${join(dir, 'plan.md')}`, file: [chart], 'ttl-days': '14', color: 'blue', version: '3' },
    client,
  })
  assert.equal(result.text, '0kGVgW2hMzR 3')
  assert.deepEqual(result.data, PANO_DOC)
  assert.deepEqual(client.calls[0], {
    name: 'pano',
    args: {
      action: 'save',
      id: '0kGVgW2hMzR',
      version: 3,
      title: 'Plan',
      markdown: '# Plan\n\n![chart](chart.png)',
      ttlDays: 14,
      color: 'blue',
      files: [{ filename: 'chart.png', mimeType: 'image/png', data: Buffer.from('png-bytes').toString('base64') }],
    },
  })
})

test('pano save creates a doc from stdin, and passes a refusal on as it is', async () => {
  const client = stubClient({ pano: 'chart.png is not linked from the markdown' })
  const result = await invoke('pano save', { values: { title: 'New', markdown: '-' }, stdin: stdinOf('piped'), client })
  assert.equal(result.text, 'chart.png is not linked from the markdown')
  assert.deepEqual(client.calls[0].args, { action: 'save', id: undefined, version: undefined, title: 'New', markdown: 'piped', ttlDays: undefined, color: undefined, files: undefined })
})

test('pano save refuses a missing title or markdown, an unknown color and a bad ttl', async () => {
  await assert.rejects(() => invoke('pano save', { values: { markdown: 'x' } }), /--title is required/)
  await assert.rejects(() => invoke('pano save', { values: { title: 'x' } }), /--markdown is required/)
  await assert.rejects(() => invoke('pano save', { values: { title: 'x', markdown: 'x', color: 'red' } }), /unknown color "red"/)
  for (const ttl of ['0', '1.5', 'soon']) {
    await assert.rejects(() => invoke('pano save', { values: { title: 'x', markdown: 'x', 'ttl-days': ttl } }), /--ttl-days must be a whole number/)
  }
})

test('pano save of a doc that exists needs the version it read', async () => {
  const values = { title: 'x', markdown: 'x' }
  await assert.rejects(() => invoke('pano save', { positionals: ['d1'], values }), /--version is required/)
  for (const version of ['0', '1.5', 'abc']) {
    await assert.rejects(() => invoke('pano save', { positionals: ['d1'], values: { ...values, version } }), /--version must be a whole number/)
  }
})

test('pano edit sends the ops, and prints the id and new version', async () => {
  const dir = scratch()
  writeFileSync(join(dir, 'ops.json'), JSON.stringify([{ op: 'append', text: '\n- [ ] a' }]))
  writeFileSync(join(dir, 'more.md'), '\nmore')
  const client = stubClient({ pano: JSON.stringify({ ...PANO_DOC, version: 4 }) })
  const result = await invoke('pano edit', {
    positionals: ['0kGVgW2hMzR'],
    values: { version: '3', ops: `@${join(dir, 'ops.json')}`, replace: '- [ ] x', with: '- [x] x', append: `@${join(dir, 'more.md')}` },
    client,
  })
  assert.equal(result.text, '0kGVgW2hMzR 4')
  assert.deepEqual(client.calls[0], {
    name: 'pano',
    args: {
      action: 'edit',
      id: '0kGVgW2hMzR',
      version: 3,
      ops: [
        { op: 'append', text: '\n- [ ] a' },
        { op: 'replace', oldString: '- [ ] x', newString: '- [x] x' },
        { op: 'append', text: '\nmore' },
      ],
    },
  })
  const piped = await invoke('pano edit', { positionals: ['d1'], values: { version: '1', ops: '-' }, stdin: stdinOf('[{"op":"append","text":"z"}]'), client })
  assert.equal(piped.text, '0kGVgW2hMzR 4')
  assert.deepEqual(client.calls[1].args.ops, [{ op: 'append', text: 'z' }])
})

test('pano edit refuses what cannot be sent', async () => {
  const v = { version: '1' }
  await assert.rejects(() => invoke('pano edit', { values: { ...v, append: 'x' } }), /<id>/)
  await assert.rejects(() => invoke('pano edit', { positionals: ['d1'], values: { append: 'x' } }), /--version is required/)
  await assert.rejects(() => invoke('pano edit', { positionals: ['d1'], values: v }), /nothing to do/)
  await assert.rejects(() => invoke('pano edit', { positionals: ['d1'], values: { ...v, replace: 'a' } }), /--replace needs --with/)
  await assert.rejects(() => invoke('pano edit', { positionals: ['d1'], values: { ...v, with: 'a' } }), /--with needs --replace/)
  await assert.rejects(() => invoke('pano edit', { positionals: ['d1'], values: { ...v, ops: '{nope' } }), /--ops is not JSON/)
  await assert.rejects(() => invoke('pano edit', { positionals: ['d1'], values: { ...v, ops: '{"op":"append"}' } }), /--ops must be a JSON array/)
  await assert.rejects(() => invoke('pano edit', { positionals: ['d1'], values: { ...v, ops: '@/no/such/ops.json' } }), /cannot read the ops/)
})

test('pano read prints the doc, with comments and attachments when asked', async () => {
  const client = stubClient({ pano: JSON.stringify(PANO_DOC) })
  const result = await invoke('pano read', { positionals: ['0kGVgW2hMzR'], values: { comments: true, attachments: true }, client })
  assert.equal(result.text, JSON.stringify(PANO_DOC))
  await invoke('pano read', { positionals: ['0kGVgW2hMzR'], client })
  assert.deepEqual(client.calls.map((c) => c.args), [
    { action: 'read', id: '0kGVgW2hMzR', includeComments: true, includeAttachments: true },
    { action: 'read', id: '0kGVgW2hMzR', includeComments: undefined, includeAttachments: undefined },
  ])
  await assert.rejects(() => invoke('pano read', {}), /<id>/)
})

test('pano read --out writes the markdown and downloads every file beside it', async () => {
  const dir = scratch()
  const fetched = []
  const fetch = async (url) => {
    fetched.push(url)
    return { ok: true, arrayBuffer: async () => Buffer.from(`bytes of ${url.slice(-2)}`) }
  }
  const client = stubClient({ pano: JSON.stringify(PANO_DOC) })
  const result = await invoke('pano read', { positionals: ['0kGVgW2hMzR'], values: { out: dir, comments: true, attachments: true }, client, fetch })
  const docDir = join(dir, '0kGVgW2hMzR')
  const paths = [join(docDir, '0kGVgW2hMzR.md'), join(docDir, 'chart.png'), join(docDir, 'attachments', 'notes.txt'), join(docDir, 'comments.json')]
  assert.equal(result.text, ['version 3', ...paths].join('\n'))
  assert.equal(readFileSync(paths[0], 'utf8'), PANO_DOC.markdown)
  assert.equal(readFileSync(paths[1], 'utf8'), 'bytes of f1')
  assert.equal(readFileSync(paths[2], 'utf8'), 'bytes of a1')
  assert.deepEqual(JSON.parse(readFileSync(paths[3], 'utf8')), PANO_DOC.comments)
  assert.equal(fetched.length, 2)
})

test('pano read --out skips a file without a link, and refuses an answer that is no doc', async () => {
  const dir = scratch()
  const doc = { id: 'd1', title: 't', files: [{ filename: 'gone.png' }] }
  const result = await invoke('pano read', { positionals: ['d1'], values: { out: `${dir}/` }, client: stubClient({ pano: JSON.stringify(doc) }) })
  assert.equal(result.text, join(dir, 'd1', 'd1.md'))
  assert.equal(readFileSync(join(dir, 'd1', 'd1.md'), 'utf8'), '')
  await assert.rejects(
    () => invoke('pano read', { positionals: ['d1'], values: { out: dir }, client: stubClient({ pano: 'Pano doc not found' }) }),
    /unexpected answer from the pano tool/,
  )
})

test('pano comment, attach and delete', async () => {
  const dir = scratch()
  const notes = join(dir, 'notes.txt')
  writeFileSync(notes, 'release notes')
  const client = stubClient({ pano: (args) => (args.action === 'attach' ? JSON.stringify(PANO_DOC) : 'ok') })
  await invoke('pano comment', { positionals: ['d1', 'Ship it.'], client })
  const attached = await invoke('pano attach', { positionals: ['d1'], values: { file: notes }, client })
  assert.equal(attached.text, '0kGVgW2hMzR 3')
  await invoke('pano delete', { positionals: ['d1'], client })
  assert.deepEqual(client.calls.map((c) => c.args), [
    { action: 'comment', id: 'd1', comment: 'Ship it.' },
    { action: 'attach', id: 'd1', files: [{ filename: 'notes.txt', mimeType: 'text/plain', data: Buffer.from('release notes').toString('base64') }] },
    { action: 'delete', id: 'd1' },
  ])
  await assert.rejects(() => invoke('pano comment', { positionals: ['d1'] }), /<text>/)
  await assert.rejects(() => invoke('pano attach', { positionals: ['d1'] }), /--file is required/)
  await assert.rejects(() => invoke('pano attach', {}), /<id>/)
  await assert.rejects(() => invoke('pano delete', {}), /<id>/)
})

test('task help and pano help ask the server, for one action when named', async () => {
  const client = stubClient()
  await invoke('task help', { client })
  await invoke('task help', { positionals: ['create'], client })
  await invoke('pano help', { positionals: ['save'], client })
  assert.deepEqual(client.calls, [
    { name: 'task', args: { action: 'help', payload: undefined } },
    { name: 'task', args: { action: 'help', payload: { topic: 'create' } } },
    { name: 'pano', args: { action: 'help', payload: { topic: 'save' } } },
  ])
})

test('every pano call keeps its flat form for an older server', async () => {
  const client = stubClient()
  await invoke('pano delete', { positionals: ['d1'], client })
  assert.deepEqual(client.legacy, [['pano', { action: 'delete', id: 'd1' }]])
})

test("ask is the task tool's elicit action", async () => {
  const client = stubClient()
  await invoke('ask', { positionals: ['0isnjTCkpW5', 'Ship it?'], values: { url: 'https://x.test' }, client })
  assert.equal(client.calls[0].name, 'task')
  assert.equal(client.calls[0].args.action, 'elicit')
  assert.equal(client.legacy[0][0], 'elicit')
})

test('tools help asks the help tool, about one tool or action when named', async () => {
  const client = stubClient()
  await invoke('tools help', { client })
  await invoke('tools help', { positionals: ['memory.save'], client })
  assert.deepEqual(client.calls, [
    { name: 'help', args: { action: undefined } },
    { name: 'help', args: { action: 'memory.save' } },
  ])
})

test('project get, create and update send the fields given, and only those', async () => {
  const client = stubClient()
  await invoke('project get', { positionals: ['p1'], client })
  await invoke('project create', {
    positionals: ['Launch'],
    values: { team: 't1', summary: 'Ship', description: '# Plan', status: 'notstarted', lead: 'u1', start: '2027-01-04', target: '2027-02-01', icon: '🚀', color: 'blue', priority: 'high', 'issue-key': 'ENG', 'team-version': '2' },
    client,
  })
  await invoke('project create', { positionals: ['Bare'], client })
  await invoke('project update', { positionals: ['p1'], values: { version: '3', name: 'Launch 2', status: 'ongoing' }, client })
  assert.deepEqual(client.calls, [
    { name: 'project', args: { action: 'get', projectId: 'p1' } },
    { name: 'project', args: { action: 'create', teamId: 't1', name: 'Launch', summary: 'Ship', description: '# Plan', icon: '🚀', color: 'blue',
      status: 'notstarted', priority: 'high', leadUserId: 'u1', startDate: '2027-01-04', targetDate: '2027-02-01', issueKey: 'ENG', teamVersion: 2 } },
    { name: 'project', args: { action: 'create', teamId: undefined, name: 'Bare' } },
    { name: 'project', args: { action: 'update', projectId: 'p1', version: 3, name: 'Launch 2', status: 'ongoing' } },
  ])
  // A server without payloads would get the fields beside the action.
  assert.deepEqual(client.legacy[0], ['project', { action: 'get', projectId: 'p1' }])
})

test('project and issue changes need the version they read', async () => {
  await assert.rejects(() => invoke('project update', { positionals: ['p1'] }), /--version is required/)
  await assert.rejects(() => invoke('project milestone update', { positionals: ['p1', 'm1'] }), /--version is required/)
  await assert.rejects(() => invoke('issue update', { positionals: ['ENG-1'], values: { version: '0' } }), /--version must be a whole number/)
  await assert.rejects(() => invoke('project create', { positionals: ['x'], values: { 'team-version': 'two' } }), /--team-version must be a whole number/)
  await assert.rejects(() => invoke('project get'), /missing required argument <projectId>/)
})

test('project milestones are added and changed', async () => {
  const client = stubClient()
  await invoke('project milestone add', { positionals: ['p1', 'Beta'], values: { target: '2027-01-20', description: '-' }, stdin: stdinOf('From stdin'), client })
  await invoke('project milestone update', { positionals: ['p1', 'm1'], values: { version: '1', name: 'Beta 1', 'sort-order': '2.5' }, client })
  await invoke('project milestone update', { positionals: ['p1', 'm1'], values: { version: '1' }, client })
  await assert.rejects(() => invoke('project milestone update', { positionals: ['p1', 'm1'], values: { version: '1', 'sort-order': 'last' } }), /--sort-order must be a number/)
  assert.deepEqual(client.calls, [
    { name: 'project', args: { action: 'addMilestone', projectId: 'p1', name: 'Beta', description: 'From stdin', targetDate: '2027-01-20' } },
    { name: 'project', args: { action: 'updateMilestone', projectId: 'p1', milestoneId: 'm1', version: 1, name: 'Beta 1', sortOrder: 2.5 } },
    { name: 'project', args: { action: 'updateMilestone', projectId: 'p1', milestoneId: 'm1', version: 1 } },
  ])
})

test('issue search, get, create and update reach the issue tool', async () => {
  const client = stubClient()
  await invoke('issue search', {
    positionals: ['login'],
    values: { project: 'p1', milestone: 'm1', status: 'backlog', priority: 'high', assignee: 'me', 'worked-by': 'me', parent: 'none', limit: '5', cursor: 'c1' },
    client,
  })
  await invoke('issue search', { client })
  await invoke('issue get', { positionals: ['ENG-42'], client })
  await invoke('issue create', { positionals: ['Fix it'], values: { project: 'p1', parent: 'i1', priority: 'high', assignee: 'u1', due: '2027-01-15', milestone: 'm1', status: 'backlog' }, client })
  await invoke('issue update', { positionals: ['ENG-42'], values: { version: '3', title: 'Fixed', description: '@' + writeTemp('body.md', 'From a file') }, client })
  await assert.rejects(() => invoke('issue search', { values: { limit: '0' } }), /--limit must be a whole number/)
  assert.deepEqual(client.calls, [
    { name: 'issue', args: { action: 'search', q: 'login', projectId: 'p1', milestoneId: 'm1', status: 'backlog', priority: 'high', assignee: 'me', workedBy: 'me', parentId: 'none', cursor: 'c1', limit: 5 } },
    { name: 'issue', args: { action: 'search', q: undefined, projectId: undefined, milestoneId: undefined, status: undefined, priority: undefined, assignee: undefined, workedBy: undefined, parentId: undefined, cursor: undefined } },
    { name: 'issue', args: { action: 'get', issueId: 'ENG-42' } },
    { name: 'issue', args: { action: 'create', projectId: 'p1', title: 'Fix it', status: 'backlog', priority: 'high', milestoneId: 'm1', parentId: 'i1', assigneeUserId: 'u1', dueDate: '2027-01-15' } },
    { name: 'issue', args: { action: 'update', issueId: 'ENG-42', version: 3, title: 'Fixed', description: 'From a file' } },
  ])
})

test('project help and issue help ask the server', async () => {
  const client = stubClient()
  await invoke('project help', { positionals: ['create'], client })
  await invoke('issue help', { client })
  assert.deepEqual(client.calls, [
    { name: 'project', args: { action: 'help', payload: { topic: 'create' } } },
    { name: 'issue', args: { action: 'help', payload: undefined } },
  ])
})

function writeTemp(name, text) {
  const path = join(scratch(), name)
  writeFileSync(path, text)
  return path
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

import { readFileSync } from 'node:fs'
import { basename, join } from 'node:path'

import { batchAttachments, readAttachment, resolveOutputPath, writeAttachment } from './attachments.js'
import { UserError } from './errors.js'

/** A project's fields, by the option that sets each. */
const PROJECT_FIELDS = { summary: 'summary', description: 'description', icon: 'icon', color: 'color', status: 'status',
  priority: 'priority', lead: 'leadUserId', start: 'startDate', target: 'targetDate' }
const PROJECT_OPTIONS = {
  summary: { type: 'string', description: 'One line saying what it is for' },
  description: { type: 'string', description: 'Markdown (@file or - for stdin)' },
  icon: { type: 'string', description: 'One emoji' },
  color: { type: 'string', description: 'gray, blue, purple, pink, red or sky' },
  status: { type: 'string', description: 'backlog, notstarted, ongoing, blocked, completed or rejected' },
  priority: { type: 'string', description: 'none, urgent, high, medium or low' },
  lead: { type: 'string', description: "A team member's user id; empty clears it" },
  start: { type: 'string', description: 'A day: 2027-01-15' },
  target: { type: 'string', description: 'A day: 2027-02-01' },
}
/** A milestone's fields, by the option that sets each. */
const MILESTONE_FIELDS = { description: 'description', target: 'targetDate' }
const MILESTONE_OPTIONS = {
  description: { type: 'string', description: 'What it delivers (@file or - for stdin)' },
  target: { type: 'string', description: 'A day: 2027-01-20' },
}
/** An issue's fields, by the option that sets each. */
const ISSUE_FIELDS = { description: 'description', status: 'status', priority: 'priority', milestone: 'milestoneId',
  parent: 'parentId', assignee: 'assigneeUserId', due: 'dueDate' }
const ISSUE_OPTIONS = {
  description: { type: 'string', description: 'Markdown (@file or - for stdin)' },
  status: { type: 'string', description: 'backlog, notstarted, ongoing, blocked, completed or rejected' },
  priority: { type: 'string', description: 'none, urgent, high, medium or low' },
  milestone: { type: 'string', description: "One of the project's milestones; empty clears it" },
  parent: { type: 'string', description: 'A top-level issue of the same project; empty makes it top level' },
  assignee: { type: 'string', description: "A team member's user id; empty clears it" },
  due: { type: 'string', description: 'A day: 2027-01-15' },
}

/** Statuses the workspace accepts, mirrored from isValidTaskStatus on the backend. */
export const TASK_STATUSES = ['notstarted', 'ongoing', 'completed', 'rejected', 'cron', 'blocked']

const asArray = (value) => (value === undefined ? [] : Array.isArray(value) ? value : [value])

/** Read the whole of stdin, so `--body -` and piped text work. */
export async function readStdin(stream) {
  const chunks = []
  for await (const chunk of stream) chunks.push(chunk)
  return Buffer.concat(chunks.map((c) => Buffer.from(c))).toString('utf8')
}

/**
 * Resolve text that may be given inline, read from a file, or piped in.
 *
 * Task bodies and memory contents are routinely longer than a shell argument
 * wants to be, so every place that takes prose takes `@path` or `-` as well.
 */
export async function resolveText(value, { stdin, what }) {
  if (value === undefined) return undefined
  if (value === '-') {
    if (!stdin) throw new UserError(`no stdin to read ${what} from`)
    return await readStdin(stdin)
  }
  if (typeof value === 'string' && value.startsWith('@')) {
    const path = value.slice(1)
    try {
      return readFileSync(path, 'utf8')
    } catch (err) {
      throw new UserError(`cannot read ${what} from ${path}: ${err.message}`)
    }
  }
  return value
}

/**
 * Refuses a command that reads more than one of its inputs, named by the
 * keys of inputs, from stdin: the first read takes all of it.
 */
export function oneStdin(inputs) {
  const piped = Object.keys(inputs).filter((name) => inputs[name] === '-')
  if (piped.length > 1) throw new UserError(`only one input can come from stdin (-): ${piped.join(' and ')} both ask for it`)
}

/** Build the attachment array for a tool call from repeated --attach flags. */
export function collectAttachments(values) {
  const paths = asArray(values.attach)
  if (paths.length === 0) return undefined
  return paths.map((path) => readAttachment(path))
}

/** Parse `question=answer` pairs for publishEvent's faq. */
export function parseFaq(values) {
  const pairs = asArray(values.faq)
  if (pairs.length === 0) return undefined
  return pairs.map((pair) => {
    const at = String(pair).indexOf('=')
    if (at <= 0) {
      throw new UserError(`--faq expects question=answer, got "${pair}"`)
    }
    return { question: pair.slice(0, at), answer: pair.slice(at + 1) }
  })
}

/**
 * Build an elicitation schema from repeated `--field name[:type[:description]]`.
 *
 * The protocol restricts these to a flat object of primitives, which is what
 * makes describing one on a command line reasonable at all. `--schema @file`
 * stays available for anything this shorthand cannot say.
 */
export function buildRequestedSchema(values) {
  const fields = asArray(values.field)
  if (fields.length === 0) return undefined
  const properties = {}
  const required = []
  for (const field of fields) {
    const [name, type = 'string', ...rest] = String(field).split(':')
    if (!name) throw new UserError(`--field expects a name, got "${field}"`)
    if (!['string', 'number', 'integer', 'boolean'].includes(type)) {
      throw new UserError(`--field "${name}" has unsupported type "${type}" (string, number, integer, boolean)`)
    }
    properties[name] = { type }
    if (rest.length > 0) properties[name].description = rest.join(':')
    required.push(name)
  }
  return { type: 'object', properties, required }
}

function requirePositional(positionals, index, name) {
  const value = positionals[index]
  if (value === undefined || value === '') throw new UserError(`missing required argument <${name}>`)
  return value
}

/** Adds --limit and --offset to a search's arguments, as whole numbers. */
function withPaging(ctx, args) {
  for (const key of ['limit', 'offset']) {
    if (ctx.values[key] === undefined) continue
    const n = Number(ctx.values[key])
    if (!Number.isInteger(n) || n < 0) throw new UserError(`--${key} must be a whole number, 0 or more`)
    args[key] = n
  }
  return args
}

/**
 * `getAttachment` answers with the attachment's name and type, and its public
 * link — the default — or, for one saved before attachments had links, its
 * content as base64. A link is fetched, so the file arrives either way.
 */
async function downloadAttachment(ctx, attachmentId, taskId, out) {
  const { text } = await ctx.client.callAction('task', 'getAttachment', { attachmentId, taskId }, ['getAttachment', { attachmentId, taskId }])
  let attachment
  try {
    attachment = JSON.parse(text)
  } catch {
    throw new UserError(`unexpected answer for attachment ${attachmentId}: ${text}`)
  }
  const content = attachment.url ? await fetchAttachment(ctx, attachment.url) : attachment.data
  if (!content || !content.length) {
    throw new UserError(`attachment ${attachmentId} is empty or was not found on task ${taskId}`)
  }
  const path = resolveOutputPath(attachment.filename || attachmentId, out, { cwd: ctx.cwd })
  return writeAttachment(path, content)
}

async function fetchAttachment(ctx, url) {
  const fetchImpl = ctx.fetch || globalThis.fetch
  let response
  try {
    response = await fetchImpl(url)
  } catch (err) {
    throw new UserError(`cannot download ${url}: ${err.message}`)
  }
  if (!response.ok) throw new UserError(`cannot download ${url}: HTTP ${response.status}`)
  return Buffer.from(await response.arrayBuffer())
}

/** The Pano's post-it colors, mirrored from the backend. */
export const PANO_COLORS = ['yellow', 'pink', 'green', 'blue', 'orange', 'purple', 'amber']

/** Files for the pano tool from repeated --file flags: an attachment without its id. */
function panoFiles(paths) {
  const list = asArray(paths)
  if (list.length === 0) return undefined
  return list.map((path) => {
    const { filename, mimeType, data } = readAttachment(path)
    return { filename, mimeType, data }
  })
}

/**
 * The pano tool answers with the doc as JSON, or with a refusal's text. With
 * idOnly a doc prints as its id and version, which is all a write needs to
 * hand on: the next update must send that version.
 */
function printPanoDoc(result, { idOnly = false } = {}) {
  let doc
  try {
    doc = JSON.parse(result.text)
  } catch {
    return result
  }
  return { text: idOnly ? [doc.id, doc.version].filter((x) => x !== undefined).join(' ') : result.text, data: doc }
}

/** The ops of pano edit: --ops (a JSON array, as the tool takes it), then --replace/--with, then --append. */
async function panoEditOps(ctx) {
  const { ops, replace, with: newString, append } = ctx.values
  oneStdin({ '--ops': ops, '--append': append })
  const out = []
  if (ops !== undefined) {
    let parsed
    try {
      parsed = JSON.parse(await resolveText(ops, { stdin: ctx.stdin, what: 'the ops' }))
    } catch (err) {
      if (err instanceof UserError) throw err
      throw new UserError(`--ops is not JSON: ${err.message}`)
    }
    if (!Array.isArray(parsed)) throw new UserError('--ops must be a JSON array of {op, ...}')
    out.push(...parsed)
  }
  if (replace !== undefined) {
    if (newString === undefined) throw new UserError('--replace needs --with, the text it becomes')
    out.push({ op: 'replace', oldString: replace, newString })
  } else if (newString !== undefined) {
    throw new UserError('--with needs --replace, the text to replace')
  }
  if (append !== undefined) out.push({ op: 'append', text: await resolveText(append, { stdin: ctx.stdin, what: 'the text to append' }) })
  if (out.length === 0) throw new UserError('nothing to do: give --ops, --replace and --with, or --append')
  return out
}

/** The doc's version, as a flag: required to change a doc that exists. */
function panoVersion(value) {
  if (value === undefined) throw new UserError('--version is required to change a doc: the version you read (pano read prints it)')
  return wholeVersion(value)
}

/** A --version flag's value: a whole number, 1 or more. */
function wholeVersion(value, option = '--version') {
  const version = Number(value)
  if (!Number.isInteger(version) || version < 1) throw new UserError(`${option} must be a whole number, 1 or more`)
  return version
}

/**
 * Writes a doc's markdown to <out>/<id>/<id>.md and downloads its linked files
 * beside it, so the markdown's links resolve on disk, and its attachments to
 * <out>/<id>/attachments/. Comments go to comments.json. Prints the paths only.
 */
async function downloadPanoDoc(ctx, doc, out) {
  if (!doc?.id) throw new UserError('unexpected answer from the pano tool')
  const dir = resolveOutputPath(doc.id, out.endsWith('/') ? out : `${out}/`, { cwd: ctx.cwd })
  const paths = [writeAttachment(join(dir, `${doc.id}.md`), Buffer.from(doc.markdown || '')).path]
  const downloads = [
    ...(doc.files || []).map((f) => [f, dir]),
    ...(doc.attachments || []).map((f) => [f, join(dir, 'attachments')]),
  ]
  for (const [file, into] of downloads) {
    if (!file.url) continue
    paths.push(writeAttachment(join(into, basename(file.filename)), await fetchAttachment(ctx, file.url)).path)
  }
  if (doc.comments) {
    paths.push(writeAttachment(join(dir, 'comments.json'), Buffer.from(JSON.stringify(doc.comments, null, 2))).path)
  }
  const version = doc.version === undefined ? [] : [`version ${doc.version}`]
  return { text: [...version, ...paths].join('\n'), data: { ...doc, paths } }
}

export const COMMANDS = [
  {
    path: ['workspace'],
    summary: 'Show the workspace title and mission',
    usage: 'agentrq-ws workspace',
    async run(ctx) {
      return act(ctx, 'workspace', 'get', {}, 'getWorkspace')
    },
  },
  {
    path: ['task', 'get'],
    summary: "Fetch a task by id, optionally with its conversation",
    usage: 'agentrq-ws task get <taskId> [--conversation] [--cursor N] [--limit N]',
    options: {
      conversation: { type: 'boolean', short: 'c', description: "Include the task's chat history" },
      cursor: { type: 'string', description: 'Message pagination offset (default 0)' },
      limit: { type: 'string', description: 'Maximum messages to return (default 5)' },
    },
    async run(ctx) {
      const payload = {
        taskId: requirePositional(ctx.positionals, 0, 'taskId'),
        includeConversation: ctx.values.conversation || undefined,
        cursor: ctx.values.cursor ? Number(ctx.values.cursor) : undefined,
        limit: ctx.values.limit ? Number(ctx.values.limit) : undefined,
      }
      return ctx.client.callAction('task', 'get', payload, ['getTask', payload])
    },
  },
  {
    path: ['task', 'next'],
    summary: 'Take the next not-started task (dequeues the work queue)',
    usage: 'agentrq-ws task next [--conversation]',
    options: {
      conversation: { type: 'boolean', short: 'c', description: "Include the task's chat history" },
    },
    async run(ctx) {
      // Kept as its own verb rather than a bare `task get`: this call mutates
      // the queue, and a command that silently claims work is a bad surprise.
      const payload = { includeConversation: ctx.values.conversation || undefined }
      return ctx.client.callAction('task', 'get', payload, ['getTask', payload])
    },
  },
  {
    path: ['task', 'create'],
    summary: 'Create a task',
    usage: 'agentrq-ws task create <title> [--body TEXT|@file|-] [--clear-context] [--attach PATH]...',
    options: {
      body: { type: 'string', short: 'b', description: 'Task details (@file or - for stdin)' },
      assignee: { type: 'string', description: "'human' or 'agent' (default agent)" },
      cron: { type: 'string', description: "5-field cron schedule, e.g. '30 * * * *'" },
      event: { type: 'string', description: 'Event id to publish when the task completes' },
      'clear-context': {
        type: 'boolean',
        description: 'Send /clear to the agent before it picks this task up',
      },
      attach: { type: 'string', multiple: true, description: 'File to attach (repeatable)' },
    },
    async run(ctx) {
      const title = requirePositional(ctx.positionals, 0, 'title')
      const body = await resolveText(ctx.values.body, { stdin: ctx.stdin, what: 'the task body' })
      const payload = {
        title,
        body: body ?? '',
        assignee: ctx.values.assignee,
        cronSchedule: ctx.values.cron,
        eventId: ctx.values.event,
        // Only sent when asked for. Absent means "use the workspace default",
        // and a literal false would override that with an opinion the caller
        // never expressed.
        clearContext: ctx.values['clear-context'] || undefined,
        attachments: collectAttachments(ctx.values),
      }
      const others = Buffer.byteLength(JSON.stringify({ ...payload, attachments: undefined }))
      if (payload.attachments && batchAttachments(payload.attachments, others).length > 1) {
        throw new UserError('the attachments do not fit one request together: attach fewer here and send the rest with reply')
      }
      return ctx.client.callAction('task', 'create', payload, ['createTask', payload])
    },
  },
  {
    path: ['task', 'status'],
    summary: 'Update a task status',
    usage: `agentrq-ws task status <taskId> <${TASK_STATUSES.join('|')}>`,
    async run(ctx) {
      const taskId = requirePositional(ctx.positionals, 0, 'taskId')
      const status = requirePositional(ctx.positionals, 1, 'status')
      if (!TASK_STATUSES.includes(status)) {
        throw new UserError(`unknown status "${status}" (expected one of: ${TASK_STATUSES.join(', ')})`)
      }
      return ctx.client.callAction('task', 'updateStatus', { taskId, status }, ['updateTaskStatus', { taskId, status }])
    },
  },
  {
    path: ['task', 'body'],
    summary: "Replace a not started task's body, its description",
    usage: 'agentrq-ws task body <taskId> <text|@file|->',
    async run(ctx) {
      const taskId = requirePositional(ctx.positionals, 0, 'taskId')
      const raw = requirePositional(ctx.positionals, 1, 'body')
      const body = await resolveText(raw, { stdin: ctx.stdin, what: 'the task body' })
      const payload = { taskId, body }
      return ctx.client.callAction('task', 'updateBody', payload, ['task', { action: 'updateBody', ...payload }])
    },
  },
  {
    path: ['reply'],
    summary: 'Send a message to a task, optionally with files attached and an A2UI card',
    usage: 'agentrq-ws reply <taskId> <text|@file|-> [--attach PATH]... [--ui JSON|@file|-]',
    options: {
      attach: { type: 'string', multiple: true, description: 'File to attach (repeatable)' },
      ui: {
        type: 'string',
        description: "A2UI v1.0 messages as a JSON array (@file supported): a card shown with the text as its fallback; its media name attached files as attachment:<filename>",
      },
    },
    async run(ctx) {
      const taskId = requirePositional(ctx.positionals, 0, 'taskId')
      const raw = requirePositional(ctx.positionals, 1, 'text')
      oneStdin({ 'the text': raw, '--ui': ctx.values.ui })
      const text = await resolveText(raw, { stdin: ctx.stdin, what: 'the reply text' })
      const ui = await readUI(ctx)
      const card = ui === undefined ? {} : { ui }
      const attachments = collectAttachments(ctx.values)
      if (!attachments) {
        return ctx.client.callAction('task', 'reply', { taskId, text, ...card }, ['reply', { chatId: taskId, text, ...card }])
      }
      // Files too large to share one request go one reply per group, the text
      // with the first and the rest labelled by their position.
      const batches = batchAttachments(attachments, Buffer.byteLength(JSON.stringify({ text, ui })))
      // A card names its files, so they must arrive in the same reply.
      if (ui !== undefined && batches.length > 1) {
        throw new UserError('the attachments do not fit one request together, and a card needs its files in its own reply: attach fewer')
      }
      const outcomes = []
      for (const [i, group] of batches.entries()) {
        const body = i === 0 ? text : `Attachments ${i + 1}/${batches.length}: ${group.map((a) => a.filename).join(', ')}`
        const payload = { taskId, text: body, attachments: group, ...card }
        outcomes.push(await ctx.client.callAction('task', 'reply', payload, ['reply', { chatId: taskId, text: body, attachments: group, ...card }]))
      }
      if (outcomes.length === 1) return outcomes[0]
      return { text: outcomes.map((o) => o.text).join('\n'), result: outcomes.at(-1).result }
    },
  },
  {
    path: ['task', 'help'],
    summary: "Show the task tool's actions, or one action's payload",
    usage: 'agentrq-ws task help [action]',
    async run(ctx) {
      return actionHelp(ctx, 'task')
    },
  },
  {
    path: ['attachment', 'get'],
    summary: 'Download an attachment to a file (no base64, ever)',
    usage: 'agentrq-ws attachment get <attachmentId> --task <taskId> [--out DIR|FILE]',
    options: {
      task: { type: 'string', short: 't', description: 'The task holding the attachment (required)' },
      out: { type: 'string', short: 'o', description: 'Destination directory or file (default: OS temp dir)' },
    },
    async run(ctx) {
      const attachmentId = requirePositional(ctx.positionals, 0, 'attachmentId')
      if (!ctx.values.task) throw new UserError('--task <taskId> is required to locate the attachment')
      const { path, bytes } = await downloadAttachment(ctx, attachmentId, ctx.values.task, ctx.values.out)
      return { text: path, data: { path, bytes } }
    },
  },
  {
    path: ['memory', 'load'],
    summary: 'Read a workspace memory (defaults to the index); its version goes to stderr',
    usage: 'agentrq-ws memory load [name]',
    async run(ctx) {
      const outcome = await act(ctx, 'memory', 'load', { name: ctx.positionals[0] }, 'loadMemory')
      // The server sends the memory, then its version in a block of its own:
      // the version goes to stderr, so `memory load > notes.md` is the memory.
      const blocks = (outcome.result?.content || []).filter((block) => typeof block?.text === 'string')
      if (blocks.length < 2) return outcome
      return { ...outcome, text: blocks[0].text, note: blocks.slice(1).map((block) => block.text).join('\n') }
    },
  },
  {
    path: ['memory', 'save'],
    summary: 'Replace a workspace memory',
    usage: 'agentrq-ws memory save [name] --content TEXT|@file|- [--version N]',
    options: {
      content: { type: 'string', short: 'C', description: 'The full new content (@file or - for stdin)' },
      version: { type: 'string', short: 'v', description: 'The version memory load printed; required to change a memory that exists, refused if it changed since' },
    },
    async run(ctx) {
      if (ctx.values.content === undefined) throw new UserError('--content is required (use @file or - to read from stdin)')
      const content = await resolveText(ctx.values.content, { stdin: ctx.stdin, what: 'the memory content' })
      const version = ctx.values.version === undefined ? undefined : wholeVersion(ctx.values.version)
      return act(ctx, 'memory', 'save', { name: ctx.positionals[0], content, version }, 'saveMemory')
    },
  },
  {
    path: ['memory', 'delete'],
    summary: 'Delete a workspace memory',
    usage: 'agentrq-ws memory delete [name]',
    async run(ctx) {
      return act(ctx, 'memory', 'delete', { name: ctx.positionals[0] }, 'deleteMemory')
    },
  },
  {
    path: ['skill', 'search'],
    summary: 'Find the skills this workspace can use, by name or description',
    usage: 'agentrq-ws skill search [q] [--limit N] [--offset N]',
    options: {
      limit: { type: 'string', description: 'How many to return (at most 100; default all)' },
      offset: { type: 'string', description: 'How many matches to skip' },
    },
    async run(ctx) {
      const args = {}
      if (ctx.positionals.length) args.q = ctx.positionals.join(' ')
      return act(ctx, 'skills', 'search', withPaging(ctx, args), 'searchSkills')
    },
  },
  {
    path: ['skill', 'load'],
    summary: 'Read a skill file (skill://<name> reads its SKILL.md)',
    usage: 'agentrq-ws skill load <uri>',
    async run(ctx) {
      return act(ctx, 'skills', 'load', { uri: requirePositional(ctx.positionals, 0, 'uri') }, 'loadSkill')
    },
  },
  {
    path: ['skill', 'save'],
    summary: 'Replace a file of one of this workspace\'s skills',
    usage: 'agentrq-ws skill save <uri> --content TEXT|@file|- [--version N] [--team | --no-team] [--team-workspace NAME]',
    options: {
      content: { type: 'string', short: 'C', description: 'The full new content (@file or - for stdin)' },
      version: { type: 'string', short: 'v', description: 'The version skill load printed; required to replace a file of a skill shared with your team, refused if it changed since' },
      team: { type: 'boolean', description: 'Put a new skill in the team workspace this workspace is shared into (the default there)' },
      'no-team': { type: 'boolean', description: 'Keep a new skill in your own account rather than the team workspace this workspace is shared into' },
      'team-workspace': { type: 'string', description: 'The team workspace a new skill goes to, when this workspace is shared into more than one' },
    },
    async run(ctx) {
      const uri = requirePositional(ctx.positionals, 0, 'uri')
      if (ctx.values.content === undefined) throw new UserError('--content is required (use @file or - to read from stdin)')
      const content = await resolveText(ctx.values.content, { stdin: ctx.stdin, what: 'the skill file' })
      const version = ctx.values.version === undefined ? undefined : wholeVersion(ctx.values.version)
      const args = { uri, content, version }
      if (ctx.values.team && ctx.values['no-team']) throw new UserError('--team and --no-team cannot be used together')
      if (ctx.values['no-team'] && ctx.values['team-workspace'] !== undefined) throw new UserError('--no-team and --team-workspace cannot be used together')
      if (ctx.values.team) args.team = true
      if (ctx.values['no-team']) args.team = false
      if (ctx.values['team-workspace'] !== undefined) args.teamWorkspace = ctx.values['team-workspace']
      return act(ctx, 'skills', 'save', args, 'saveSkill')
    },
  },
  {
    path: ['skill', 'delete'],
    summary: 'Delete a skill (skill://<name>) or one of its files',
    usage: 'agentrq-ws skill delete <uri>',
    async run(ctx) {
      return act(ctx, 'skills', 'delete', { uri: requirePositional(ctx.positionals, 0, 'uri') }, 'deleteSkill')
    },
  },
  {
    path: ['pano', 'save'],
    summary: 'Create a Pano doc, or replace one; prints its id and version',
    usage: 'agentrq-ws pano save [id --version N] --title TEXT --markdown TEXT|@file|- [--file PATH]... [--ttl-days N] [--color NAME]',
    options: {
      version: { type: 'string', short: 'v', description: 'The version you read; required with an id, refused if the doc changed since' },
      title: { type: 'string', short: 'T', description: "The doc's title (required)" },
      markdown: { type: 'string', short: 'M', description: "The doc's full markdown (@file or - for stdin; required)" },
      file: { type: 'string', multiple: true, description: 'A linked file, linked from the markdown by its file name (repeatable)' },
      'ttl-days': { type: 'string', description: 'Days the doc lives after this save (default: the server default, or its own)' },
      color: { type: 'string', description: `Its post-it's color: ${PANO_COLORS.join(', ')}` },
    },
    async run(ctx) {
      if (ctx.values.title === undefined) throw new UserError('--title is required')
      if (ctx.values.markdown === undefined) throw new UserError('--markdown is required (use @file or - to read from stdin)')
      const markdown = await resolveText(ctx.values.markdown, { stdin: ctx.stdin, what: 'the markdown' })
      const color = ctx.values.color
      if (color !== undefined && !PANO_COLORS.includes(color)) {
        throw new UserError(`unknown color "${color}" (expected one of: ${PANO_COLORS.join(', ')})`)
      }
      let ttlDays
      if (ctx.values['ttl-days'] !== undefined) {
        ttlDays = Number(ctx.values['ttl-days'])
        if (!Number.isInteger(ttlDays) || ttlDays < 1) throw new UserError('--ttl-days must be a whole number, 1 or more')
      }
      const id = ctx.positionals[0]
      return printPanoDoc(await pano(ctx, 'save', {
        id,
        version: id === undefined ? undefined : panoVersion(ctx.values.version),
        title: ctx.values.title,
        markdown,
        ttlDays,
        color,
        files: panoFiles(ctx.values.file),
      }), { idOnly: true })
    },
  },
  {
    path: ['pano', 'edit'],
    summary: 'Change part of a Pano doc without sending it whole; prints its id and new version',
    usage: 'agentrq-ws pano edit <id> --version N [--ops JSON|@file|-] [--replace TEXT --with TEXT] [--append TEXT|@file|-]',
    options: {
      version: { type: 'string', short: 'v', description: 'The version you read (required); refused if the doc changed since' },
      ops: { type: 'string', description: 'A JSON array of {op: "append", text} and {op: "replace", oldString, newString}' },
      replace: { type: 'string', description: 'Text to replace; it must occur exactly once in the markdown' },
      with: { type: 'string', description: 'What --replace becomes' },
      append: { type: 'string', description: 'Text added at the end, as is (@file or - for stdin)' },
    },
    async run(ctx) {
      const id = requirePositional(ctx.positionals, 0, 'id')
      const version = panoVersion(ctx.values.version)
      return printPanoDoc(await pano(ctx, 'edit', { id, version, ops: await panoEditOps(ctx) }), { idOnly: true })
    },
  },
  {
    path: ['pano', 'read'],
    summary: 'Read a Pano doc, or download it with its files to a directory',
    usage: 'agentrq-ws pano read <id> [--comments] [--attachments] [--out DIR]',
    options: {
      comments: { type: 'boolean', short: 'c', description: "Include the doc's comments" },
      attachments: { type: 'boolean', short: 'a', description: "Include the doc's attachments" },
      out: { type: 'string', short: 'o', description: 'Write the markdown and download every file here; prints only their paths' },
    },
    async run(ctx) {
      const id = requirePositional(ctx.positionals, 0, 'id')
      const result = await pano(ctx, 'read', {
        id,
        includeComments: ctx.values.comments || undefined,
        includeAttachments: ctx.values.attachments || undefined,
      })
      if (!ctx.values.out) return result
      return downloadPanoDoc(ctx, printPanoDoc(result).data, ctx.values.out)
    },
  },
  {
    path: ['pano', 'comment'],
    summary: 'Comment on a Pano doc',
    usage: 'agentrq-ws pano comment <id> <text|@file|->',
    async run(ctx) {
      const id = requirePositional(ctx.positionals, 0, 'id')
      const raw = requirePositional(ctx.positionals, 1, 'text')
      const comment = await resolveText(raw, { stdin: ctx.stdin, what: 'the comment' })
      return pano(ctx, 'comment', { id, comment })
    },
  },
  {
    path: ['pano', 'attach'],
    summary: 'Attach files to a Pano doc; they need no link',
    usage: 'agentrq-ws pano attach <id> --file PATH...',
    options: {
      file: { type: 'string', multiple: true, description: 'A file to attach (repeatable)' },
    },
    async run(ctx) {
      const id = requirePositional(ctx.positionals, 0, 'id')
      const files = panoFiles(ctx.values.file)
      if (!files) throw new UserError('--file is required')
      return printPanoDoc(await pano(ctx, 'attach', { id, files }), { idOnly: true })
    },
  },
  {
    path: ['pano', 'delete'],
    summary: 'Delete a Pano doc',
    usage: 'agentrq-ws pano delete <id>',
    async run(ctx) {
      return pano(ctx, 'delete', { id: requirePositional(ctx.positionals, 0, 'id') })
    },
  },
  {
    path: ['pano', 'help'],
    summary: "Show the pano tool's actions, or one action's payload",
    usage: 'agentrq-ws pano help [action]',
    async run(ctx) {
      return actionHelp(ctx, 'pano')
    },
  },
  {
    path: ['project', 'get'],
    summary: 'Read one of the team projects this workspace works on, with its milestones and version',
    usage: 'agentrq-ws project get <projectId>',
    async run(ctx) {
      return teamPart(ctx, 'project', 'get', { projectId: requirePositional(ctx.positionals, 0, 'projectId') })
    },
  },
  {
    path: ['project', 'create'],
    summary: 'Create a project in the team this workspace is shared with, with this workspace on it',
    usage: 'agentrq-ws project create <name> [--team ID] [--summary …] [--status S] [--target DAY] …',
    options: {
      team: { type: 'string', description: 'The team, when this workspace is shared with more than one' },
      ...PROJECT_OPTIONS,
      'issue-key': { type: 'string', description: "Only for a team's first project while it has no key: 3 capital letters" },
      'team-version': { type: 'string', description: 'With --issue-key: the team version the refusal names' },
    },
    async run(ctx) {
      const payload = { teamId: ctx.values.team, name: requirePositional(ctx.positionals, 0, 'name'), ...(await fieldsOf(ctx, PROJECT_FIELDS)) }
      if (ctx.values['issue-key'] !== undefined) payload.issueKey = ctx.values['issue-key']
      if (ctx.values['team-version'] !== undefined) payload.teamVersion = wholeVersion(ctx.values['team-version'], '--team-version')
      return teamPart(ctx, 'project', 'create', payload)
    },
  },
  {
    path: ['project', 'update'],
    summary: 'Change the fields of a project given; --version is the one you read',
    usage: 'agentrq-ws project update <projectId> --version N [--name …] [--status S] …',
    options: {
      version: { type: 'string', short: 'v', description: 'The version you read; refused if the project changed since' },
      name: { type: 'string', description: "The project's name" },
      ...PROJECT_OPTIONS,
    },
    async run(ctx) {
      const projectId = requirePositional(ctx.positionals, 0, 'projectId')
      const fields = await fieldsOf(ctx, { name: 'name', ...PROJECT_FIELDS })
      return teamPart(ctx, 'project', 'update', { projectId, version: requiredVersion(ctx), ...fields })
    },
  },
  {
    path: ['project', 'milestone', 'add'],
    summary: 'Add a milestone to a project',
    usage: 'agentrq-ws project milestone add <projectId> <name> [--description …] [--target DAY]',
    options: MILESTONE_OPTIONS,
    async run(ctx) {
      const projectId = requirePositional(ctx.positionals, 0, 'projectId')
      const name = requirePositional(ctx.positionals, 1, 'name')
      return teamPart(ctx, 'project', 'addMilestone', { projectId, name, ...(await fieldsOf(ctx, MILESTONE_FIELDS)) })
    },
  },
  {
    path: ['project', 'milestone', 'update'],
    summary: "Change the fields of a project's milestone given; --version is the milestone's you read",
    usage: 'agentrq-ws project milestone update <projectId> <milestoneId> --version N [--name …] [--target DAY] [--sort-order N]',
    options: {
      version: { type: 'string', short: 'v', description: "The milestone's version you read" },
      name: { type: 'string', description: "The milestone's name" },
      'sort-order': { type: 'string', description: "Its place among the project's milestones" },
      ...MILESTONE_OPTIONS,
    },
    async run(ctx) {
      const projectId = requirePositional(ctx.positionals, 0, 'projectId')
      const milestoneId = requirePositional(ctx.positionals, 1, 'milestoneId')
      const payload = { projectId, milestoneId, version: requiredVersion(ctx), ...(await fieldsOf(ctx, { name: 'name', ...MILESTONE_FIELDS })) }
      if (ctx.values['sort-order'] !== undefined) {
        payload.sortOrder = Number(ctx.values['sort-order'])
        if (!Number.isFinite(payload.sortOrder)) throw new UserError('--sort-order must be a number')
      }
      return teamPart(ctx, 'project', 'updateMilestone', payload)
    },
  },
  {
    path: ['project', 'help'],
    summary: "Show the project tool's actions, or one action's payload",
    usage: 'agentrq-ws project help [action]',
    async run(ctx) {
      return actionHelp(ctx, 'project')
    },
  },
  {
    path: ['issue', 'search'],
    summary: "Find issues of this workspace's projects by title words or identifier, and filters",
    usage: 'agentrq-ws issue search [q] [--project ID] [--status S,…] [--assignee me|unassigned|ID] …',
    options: {
      project: { type: 'string', description: "Only this project's issues" },
      milestone: { type: 'string', description: "Only this milestone's issues" },
      status: { type: 'string', description: 'Comma-separated statuses' },
      priority: { type: 'string', description: 'Comma-separated priorities' },
      assignee: { type: 'string', description: 'me, unassigned, or a user id' },
      'worked-by': { type: 'string', description: 'me, or a user id: one of their tasks worked on it' },
      parent: { type: 'string', description: "An issue's id for its sub-issues, or none for top-level issues" },
      limit: { type: 'string', description: 'At most this many, 20 by default and 50 at most' },
      cursor: { type: 'string', description: 'nextCursor of the page before' },
    },
    async run(ctx) {
      const v = ctx.values
      const payload = { q: ctx.positionals[0], projectId: v.project, milestoneId: v.milestone, status: v.status, priority: v.priority,
        assignee: v.assignee, workedBy: v['worked-by'], parentId: v.parent, cursor: v.cursor }
      if (v.limit !== undefined) {
        payload.limit = Number(v.limit)
        if (!Number.isInteger(payload.limit) || payload.limit < 1) throw new UserError('--limit must be a whole number, 1 or more')
      }
      return teamPart(ctx, 'issue', 'search', payload)
    },
  },
  {
    path: ['issue', 'get'],
    summary: 'Read an issue by its id or identifier (ENG-42), with its sub-issues, tasks, links and version',
    usage: 'agentrq-ws issue get <issueId>',
    async run(ctx) {
      return teamPart(ctx, 'issue', 'get', { issueId: requirePositional(ctx.positionals, 0, 'issueId') })
    },
  },
  {
    path: ['issue', 'create'],
    summary: "File an issue in one of this workspace's projects; --parent makes a sub-issue",
    usage: 'agentrq-ws issue create <title> [--project ID] [--description …] [--priority P] [--parent ID] …',
    options: {
      project: { type: 'string', description: "The project; left out, the project of your task's issue, else the workspace's only one" },
      ...ISSUE_OPTIONS,
    },
    async run(ctx) {
      const title = requirePositional(ctx.positionals, 0, 'title')
      return teamPart(ctx, 'issue', 'create', { projectId: ctx.values.project, title, ...(await fieldsOf(ctx, ISSUE_FIELDS)) })
    },
  },
  {
    path: ['issue', 'update'],
    summary: 'Change the fields of an issue given; --version is the one you read',
    usage: 'agentrq-ws issue update <issueId> --version N [--title …] [--status S] [--assignee ID] …',
    options: {
      version: { type: 'string', short: 'v', description: 'The version you read; refused if the issue changed since' },
      title: { type: 'string', description: "The issue's title" },
      ...ISSUE_OPTIONS,
    },
    async run(ctx) {
      const issueId = requirePositional(ctx.positionals, 0, 'issueId')
      const fields = await fieldsOf(ctx, { title: 'title', ...ISSUE_FIELDS })
      return teamPart(ctx, 'issue', 'update', { issueId, version: requiredVersion(ctx), ...fields })
    },
  },
  {
    path: ['issue', 'help'],
    summary: "Show the issue tool's actions, or one action's payload",
    usage: 'agentrq-ws issue help [action]',
    async run(ctx) {
      return actionHelp(ctx, 'issue')
    },
  },
  {
    path: ['event', 'publish'],
    summary: 'Publish a named event',
    usage: 'agentrq-ws event publish <name> [--payload TEXT|@file|-] [--task ID] [--faq Q=A]...',
    options: {
      payload: { type: 'string', short: 'p', description: 'What happened (@file or - for stdin)' },
      task: { type: 'string', short: 't', description: 'The task this publish completes' },
      faq: { type: 'string', multiple: true, description: 'question=answer pair (repeatable)' },
    },
    async run(ctx) {
      const name = requirePositional(ctx.positionals, 0, 'name')
      const payload = await resolveText(ctx.values.payload, { stdin: ctx.stdin, what: 'the payload' })
      return act(ctx, 'workspace', 'publishEvent', { name, payload, taskId: ctx.values.task, faq: parseFaq(ctx.values) }, 'publishEvent')
    },
  },
  {
    path: ['ask'],
    summary: 'Ask the human a question and wait for the answer',
    usage: 'agentrq-ws ask <taskId> <message> [--field name[:type[:description]]]... [--url URL] [--ui JSON|@file|-] [--secret-name NAME]',
    options: {
      mode: { type: 'string', short: 'm', description: "'form', 'url', 'a2ui' or 'secret' (inferred when omitted)" },
      field: { type: 'string', multiple: true, description: 'Form field, e.g. branch:string:Which branch' },
      schema: { type: 'string', description: 'Full requestedSchema as JSON (@file supported)' },
      url: { type: 'string', short: 'u', description: 'Link to show the human (mode=url)' },
      ui: {
        type: 'string',
        description: "The question as an A2UI v1.0 card, a JSON array of messages (@file supported; mode=a2ui): a Button's click answers, the message its fallback",
      },
      'secret-name': {
        type: 'string',
        description: 'Have the human save a secret under this name on a single-use AgentRQ page (mode=secret); the answer is its name, never the value',
      },
      timeout: { type: 'string', description: 'Seconds to wait, max 3600 (default 3600, or 900 for mode=secret)' },
    },
    async run(ctx) {
      const taskId = requirePositional(ctx.positionals, 0, 'taskId')
      const message = requirePositional(ctx.positionals, 1, 'message')
      oneStdin({ '--schema': ctx.values.schema, '--ui': ctx.values.ui })
      let requestedSchema = buildRequestedSchema(ctx.values)
      if (ctx.values.schema !== undefined) {
        const raw = await resolveText(ctx.values.schema, { stdin: ctx.stdin, what: 'the schema' })
        try {
          requestedSchema = JSON.parse(raw)
        } catch (err) {
          throw new UserError(`--schema is not valid JSON: ${err.message}`)
        }
      }
      // The mode is almost always implied by which of the two was given, and
      // making somebody state it as well is ceremony.
      const ui = await readUI(ctx)
      const secretName = ctx.values['secret-name']
      const mode = ctx.values.mode || (ui !== undefined ? 'a2ui' : ctx.values.url ? 'url' : secretName ? 'secret' : 'form')
      if (mode === 'url' && !ctx.values.url) throw new UserError('mode=url needs --url')
      if (mode === 'secret' && !secretName) throw new UserError('mode=secret needs --secret-name')
      if (mode === 'form' && !requestedSchema) {
        throw new UserError('mode=form needs at least one --field (or --schema)')
      }
      if (mode === 'a2ui' && ui === undefined) throw new UserError('mode=a2ui needs --ui')
      const payload = {
        taskId,
        message,
        mode,
        requestedSchema,
        url: ctx.values.url,
        secretName,
        ui,
        timeoutSeconds: ctx.values.timeout ? Number(ctx.values.timeout) : undefined,
      }
      return ctx.client.callAction('task', 'elicit', payload, ['elicit', payload])
    },
  },
  {
    path: ['site-tools'],
    summary: 'List the websites shared with this workspace and their tools, ranked by q or filtered by a pattern',
    usage: 'agentrq-ws site-tools [q] [--pattern REGEX] [--limit N] [--offset N]',
    options: {
      pattern: { type: 'string', description: "A regular expression a tool's name or description must match" },
      limit: { type: 'string', description: 'How many tools to return (at most 100; default all)' },
      offset: { type: 'string', description: 'How many matches to skip' },
    },
    async run(ctx) {
      const args = {}
      if (ctx.positionals.length) args.q = ctx.positionals.join(' ')
      if (ctx.values.pattern !== undefined) args.pattern = ctx.values.pattern
      return act(ctx, 'siteTools', 'search', withPaging(ctx, args), 'listSiteTools')
    },
  },
  {
    path: ['site-tool'],
    summary: "Show a shared website's tool, with its input schema",
    usage: 'agentrq-ws site-tool <site> <tool>',
    async run(ctx) {
      const site = requirePositional(ctx.positionals, 0, 'site')
      const tool = requirePositional(ctx.positionals, 1, 'tool')
      return act(ctx, 'siteTools', 'getDefinition', { site, tool }, 'getSiteToolDefinition')
    },
  },
  {
    path: ['call-site-tool'],
    summary: "Run a shared website's tool in the human's Chrome",
    usage: "agentrq-ws call-site-tool <site> <tool> --task <taskId> [--args '{\"k\":\"v\"}'|@file|-]",
    options: {
      task: { type: 'string', short: 't', description: 'The task you are working on; approvals are asked there' },
      args: { type: 'string', short: 'a', description: 'Tool arguments as JSON (@file or - for stdin)' },
    },
    async run(ctx) {
      const site = requirePositional(ctx.positionals, 0, 'site')
      const tool = requirePositional(ctx.positionals, 1, 'tool')
      if (!ctx.values.task) throw new UserError('--task <taskId> is required')
      const payload = { taskId: ctx.values.task, site, tool, arguments: await readArgs(ctx) }
      return act(ctx, 'siteTools', 'call', payload, 'callSiteTool')
    },
  },
  {
    path: ['tools', 'help'],
    summary: "The server's help: every tool, one tool's actions, or one action's payload with an example",
    usage: 'agentrq-ws tools help [tool|tool.action]',
    async run(ctx) {
      return ctx.client.callTool('help', { action: ctx.positionals[0] })
    },
  },
  {
    path: ['tools'],
    summary: 'List the tools this workspace server offers',
    usage: 'agentrq-ws tools',
    async run(ctx) {
      const tools = await ctx.client.listTools()
      return {
        text: tools.map((tool) => `${tool.name}\n  ${(tool.description || '').split('\n')[0]}`).join('\n'),
        data: tools,
      }
    },
  },
  {
    path: ['call'],
    summary: 'Call any workspace tool directly with JSON arguments',
    usage: "agentrq-ws call <tool> [--args '{\"k\":\"v\"}'|@file|-]",
    options: {
      args: { type: 'string', short: 'a', description: 'Tool arguments as JSON (@file or - for stdin)' },
    },
    async run(ctx) {
      // An escape hatch, so a tool added to the server tomorrow is reachable
      // today without waiting for this CLI to grow a verb for it.
      const name = requirePositional(ctx.positionals, 0, 'tool')
      return ctx.client.callTool(name, await readArgs(ctx))
    },
  },
]

/** One project or issue call: these tools never took their fields beside action. */
function teamPart(ctx, tool, action, payload) {
  return ctx.client.callAction(tool, action, payload, [tool, { action, ...payload }])
}

/**
 * The payload fields a command's options set, by option name: a description
 * may come from @file or stdin, and an option left out is not sent.
 */
async function fieldsOf(ctx, fields) {
  const out = {}
  for (const [option, field] of Object.entries(fields)) {
    const value = ctx.values[option]
    if (value === undefined) continue
    out[field] = option === 'description' ? await resolveText(value, { stdin: ctx.stdin, what: 'the description' }) : value
  }
  return out
}

/** --version, which a change needs. */
function requiredVersion(ctx) {
  if (ctx.values.version === undefined) throw new UserError('--version is required: the version you read')
  return wholeVersion(ctx.values.version)
}

/** One action of a tool; an older server gets the tool it had for it, `legacy`. */
function act(ctx, tool, action, payload, legacy) {
  return ctx.client.callAction(tool, action, payload, [legacy, payload])
}

/** The server's own help for an action tool, for one action when named. */
function actionHelp(ctx, tool) {
  const topic = ctx.positionals[0]
  return ctx.client.callTool(tool, { action: 'help', payload: topic ? { topic } : undefined })
}

/** One pano call; a server from before payloads takes its fields beside action. */
function pano(ctx, action, payload) {
  return ctx.client.callAction('pano', action, payload, ['pano', { action, ...payload }])
}

/** --ui as JSON, from inline, @file or stdin; not given is undefined. */
async function readUI(ctx) {
  if (ctx.values.ui === undefined) return undefined
  const raw = await resolveText(ctx.values.ui, { stdin: ctx.stdin, what: 'the ui' })
  try {
    return JSON.parse(raw)
  } catch (err) {
    throw new UserError(`--ui is not valid JSON: ${err.message}`)
  }
}

/** --args as JSON, from inline, @file or stdin; nothing given is {}. */
async function readArgs(ctx) {
  const raw = await resolveText(ctx.values.args, { stdin: ctx.stdin, what: 'the arguments' })
  if (raw === undefined || String(raw).trim() === '') return {}
  try {
    return JSON.parse(raw)
  } catch (err) {
    throw new UserError(`--args is not valid JSON: ${err.message}`)
  }
}

/**
 * Match a leading path that names a family rather than a command — `task`,
 * `memory` — so it can be answered with that family's commands instead of
 * "unknown command", which is a dead end for somebody exploring.
 */
export function findGroup(argv) {
  const segments = []
  for (const arg of argv) {
    if (String(arg).startsWith('-')) break
    segments.push(arg)
  }
  if (segments.length === 0) return null

  const members = COMMANDS.filter(
    (command) =>
      command.path.length > segments.length &&
      segments.every((segment, i) => command.path[i] === segment),
  )
  return members.length > 0 ? { segments, members } : null
}

/**
 * Match argv against the command table, longest path first so `task get` wins
 * over a hypothetical `task`.
 */
export function findCommand(argv) {
  const sorted = [...COMMANDS].sort((a, b) => b.path.length - a.path.length)
  for (const command of sorted) {
    if (command.path.every((segment, i) => argv[i] === segment)) {
      return { command, rest: argv.slice(command.path.length) }
    }
  }
  return { command: null, rest: argv }
}

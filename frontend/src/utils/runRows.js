// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What a Runs tab (RunRows) lists, and the statuses it groups them by: in
 * the order work moves through them, each with its name and the run status
 * mark it is drawn with. Done and turned-down groups start folded.
 */
import { STATUS_LABELS } from '../composables/useStreamToasts'
import { withClock } from '../composables/useTimeFormat'

/** A row's whole moment, for the tooltip on how long ago it was. */
export function fullTime(iso) {
  return new Date(iso).toLocaleString(undefined, withClock({ weekday: 'short', year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }))
}

// A task's statuses, in the order work moves through them, each with the
// run mark it is drawn with.
const TASK_GLYPHS = { notstarted: 'waiting', ongoing: 'running', blocked: 'stuck', completed: 'done', rejected: 'refused', cron: 'scheduled', paused: 'waiting' }
export const TASK_RUN_STATUSES = Object.entries(TASK_GLYPHS).map(([value, glyph]) => ({
  value,
  label: STATUS_LABELS[value],
  glyph,
  folded: value === 'completed' || value === 'rejected',
}))

/** A task a run made, as a row: a link to it, in its workspace. */
export function taskRunRow(task, workspace) {
  return { key: task.id, to: `/workspaces/${task.workspaceId}/tasks/${task.id}`, status: task.status, title: task.title, place: workspace, at: task.createdAt }
}

// An add-on's item statuses, in the issue list's order; one it has of its own
// comes after them.
const ITEM_ORDER = ['backlog', 'notstarted', 'ongoing', 'blocked', 'completed', 'rejected']

/** The statuses of what an add-on's target got, worded and drawn by the add-on. */
export function madeStatuses(source, items) {
  const present = new Set(items.map((i) => i.status))
  return [...new Set([...ITEM_ORDER, ...present])].filter((s) => present.has(s)).map((value) => ({
    value,
    label: source.statusLabel(value),
    glyph: value,
    folded: value === 'completed' || value === 'rejected',
  }))
}

// A hook request's statuses, drawn as a task's: waiting, under way, stuck,
// done, turned down, and the two the hook let pass.
export const REQUEST_STATUSES = [
  { value: 'queued', label: 'Queued', glyph: 'waiting' },
  { value: 'processing', label: 'Processing', glyph: 'running' },
  { value: 'routed', label: 'Routed', glyph: 'running' },
  { value: 'failed', label: 'Failed', glyph: 'stuck' },
  { value: 'published', label: 'Published', glyph: 'done', folded: true },
  { value: 'rejected', label: 'Rejected', glyph: 'refused', folded: true },
  { value: 'ignored', label: 'Ignored', glyph: 'skipped', folded: true },
  { value: 'duplicate', label: 'Duplicate', glyph: 'skipped', folded: true },
]

// What a request with no event and no error is doing, by its status.
const REQUEST_QUIET = {
  queued: 'Waiting for its turn',
  processing: 'Running the hook',
  routed: 'Firing its events',
  ignored: 'Nothing to fire',
  duplicate: 'Seen before, so not run again',
}

/**
 * A hook request, as a row: the events it fired, else why it failed, else
 * what it is doing, quietly.
 */
export function requestRow(d) {
  const names = d.eventNames ?? []
  const attempts = d.attempts > 1 ? `${d.attempts} attempts` : ''
  const row = { key: d.id, status: d.status, at: d.receivedAt, durationMs: d.durationMs, replayable: d.replayable, delivery: d }
  if (names.length) return { ...row, title: names.join(', '), mono: true, detail: [d.error, attempts].filter(Boolean).join(' · ') }
  if (d.error) return { ...row, title: d.error, detail: attempts }
  return { ...row, title: REQUEST_QUIET[d.status] ?? 'Fired nothing', quiet: true, detail: attempts }
}

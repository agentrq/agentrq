// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An event's triggers as its Triggers tab lists them: a group per place they
 * make their work, the workspaces by name and then the add-ons' targets, each
 * trigger newest first in its group.
 */
import { article, capital, triggerTarget } from './triggerTargets'

const firstLine = (text) => (text ?? '').trim().split('\n')[0]

/**
 * Where a trigger makes its work, as its group: `{ key, label, hint, kind,
 * source?, target? }`. `kind` is `workspace`, `target`, `pending` (its
 * kind's targets not read yet, so it can't be named) or `unseen` (a
 * workspace or a target the person can no longer see, all in one group).
 */
export function triggerPlace(t, { workspacesById, sources, kinds }) {
  if (!t.targetKind) {
    const ws = workspacesById[t.workspaceId]
    if (!ws) return { key: 'u:', label: 'A workspace you can no longer see', hint: '', kind: 'unseen' }
    return { key: `w:${t.workspaceId}`, label: ws.name, hint: '', kind: 'workspace' }
  }
  const found = triggerTarget(t, sources)
  if (!found) {
    const source = kinds.find((k) => k.kind === t.targetKind)
    return { key: `p:${t.targetKind}`, label: `${capital(source.label)}s`, hint: 'Loading…', kind: 'pending', source }
  }
  const { source, target, group } = found
  if (!target) return { key: `u:${t.targetKind}`, label: `${capital(article(source.label))} ${source.label} you can no longer see`, hint: '', kind: 'unseen', source }
  const hint = target.archived ? `${group.name} · archived, so its triggers are paused` : group.name
  return { key: `t:${t.targetKind}:${t.targetId}`, label: target.name, hint, kind: 'target', source, target }
}

/**
 * One trigger's row: `{ key, trigger, who, yolo, title, detail, paused,
 * pausedSinceLeft, fires, at }`. `who` is `agent`, `human` or `target` (an add-on's work,
 * which has no assignee); `fires` is the event it fires once its task is
 * done, `{ name }`, `{ deleted: true }`, or `{ loading: true }` while
 * `eventsById` (every event, this one too) is null, not read yet; null for
 * none. A trigger's `cronSchedule` is not shown: the server ignores it when
 * the event fires.
 */
export function triggerRow(t, place, eventsById) {
  const target = !!t.targetKind
  let fires = null
  if (t.emitEventId && !eventsById) fires = { loading: true }
  else if (t.emitEventId) fires = eventsById[t.emitEventId] ? { name: eventsById[t.emitEventId].name } : { deleted: true }
  return {
    key: t.id,
    trigger: t,
    who: target ? 'target' : t.assignee === 'human' ? 'human' : 'agent',
    yolo: !target && t.assignee !== 'human' && !!t.allowAllCommands,
    title: t.title,
    detail: firstLine(t.body),
    paused: !!place.target?.archived || t.status === 'paused',
    pausedSinceLeft: t.status === 'paused',
    fires,
    at: t.createdAt,
  }
}

const ORDER = { workspace: 0, target: 1, pending: 2, unseen: 3 }

/** The groups, in order, each `{ ...place, rows }`. */
export function triggerGroups(triggers, { workspacesById, sources, kinds, eventsById }) {
  const groups = new Map()
  for (const t of triggers) {
    const place = triggerPlace(t, { workspacesById, sources, kinds })
    if (!groups.has(place.key)) groups.set(place.key, { ...place, rows: [] })
    groups.get(place.key).rows.push(triggerRow(t, place, eventsById))
  }
  const newest = (a, b) => (b.at ?? '').localeCompare(a.at ?? '')
  return [...groups.values()]
    .map((g) => ({ ...g, rows: g.rows.sort(newest) }))
    .sort((a, b) => ORDER[a.kind] - ORDER[b.kind] || a.label.localeCompare(b.label))
}

/** What a delete stops: "Firing ci_failed no longer makes a task in agentrq-code." */
export function triggerDeleteMessage(row, place, eventName) {
  const what = place.source ? place.source.makes : 'task'
  const where = place.kind === 'workspace' || place.kind === 'target' ? ` in ${place.label}` : ''
  return `Delete the trigger “${row.title}”? Firing ${eventName} no longer makes ${article(what)} ${what}${where}.`
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The look every form shares, checked in a component's source: this app's
 * own tests and an add-on's hold their .vue files to it with these. Each
 * takes sources (vueSources) and returns what breaks its rule, by file.
 */
import { readdirSync, readFileSync } from 'node:fs'
import { relative, resolve } from 'node:path'

function vueFiles(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((d) =>
    d.isDirectory() ? vueFiles(resolve(dir, d.name)) : d.name.endsWith('.vue') ? [resolve(dir, d.name)] : [])
}

/** Every .vue file under dir, as { name, source }, named by its path from root. */
export const vueSources = (dir, root = dir) =>
  vueFiles(dir).map((f) => ({ name: relative(root, f), source: readFileSync(f, 'utf8') }))

// The ways out of a form, and the tokens they are drawn with: the form's,
// the chat's and the compact panel's.
const CANCEL_LABEL = /^(Cancel|Close|Decline|Dismiss|Not now)$/
const CANCEL_TOKEN = /\b(CANCEL_BUTTON|CHAT_SECONDARY_BUTTON|COMPACT_SECONDARY_BUTTON)\b/
const LABELLED = /<(button|router-link|RouterLink|a)\b([^>]*)>\s*([^<{]+?)\s*<\/\1>/gs

/** A way out of a form that is not the Cancel token: bordered or hand-styled. */
export const oddCancels = (sources) => sources.flatMap(({ name, source }) =>
  [...source.matchAll(LABELLED)]
    .filter((m) => CANCEL_LABEL.test(m[3]) && !CANCEL_TOKEN.test(m[2]))
    .map((m) => `${name}:${source.slice(0, m.index).split('\n').length} ${m[3]}`))

/**
 * A dialog whose primary is not last. Several primaries in a row are one
 * button's v-if alternatives, as a sign-in's Sign in, Try again and Done.
 */
export function primariesNotLast(sources) {
  const PRIMARY = /\b(PRIMARY_BUTTON|DANGER_BUTTON)\b/
  return sources.flatMap(({ name, source }) => [...source.matchAll(/<template #footer>(.*?)<\/template>/gs)].filter((footer) => {
    const buttons = [...footer[1].matchAll(/<(button|router-link|RouterLink|a)\b([^>]*)>/gs)].map((m) => m[2])
    const primary = buttons.findIndex((attrs) => PRIMARY.test(attrs))
    return primary !== -1 && !buttons.slice(primary).every((attrs) => PRIMARY.test(attrs))
  }).map(() => name))
}

// A picked segment: white, raised, in a ternary on what is picked.
const RAISED = /\? '[^']*bg-white dark:bg-zinc-(?:600|700|800)[^']*shadow-sm/

/** A row of raised buttons: an either/or switch is a <SegmentedControl>. */
export const raisedRows = (sources) => sources.filter(({ source }) => RAISED.test(source)).map(({ name }) => name)

const SETTINGS_TAB = 'px-4 py-2.5 rounded-sm text-[10px] font-bold uppercase tracking-widest transition-all text-left'

/** A copy of SettingsTabs' tab. */
export const settingsTabCopies = (sources) => sources.filter(({ source }) => source.includes(SETTINGS_TAB)).map(({ name }) => name)

const OLD_SETTINGS = {
  'the old grey field': /bg-gray-50 dark:bg-zinc-800\/50 border border-gray-200 dark:border-zinc-800 rounded-sm/,
  'a grey letter-spaced label': /<(label|legend)[^>]*class="block text-\[10px\] font-bold text-gray-400/,
  'a 9px capitals help line': /text-\[9px\] text-gray-500 dark:text-zinc-500 font-bold uppercase tracking-wider/,
  // A text button; an icon-only one is a later sweep.
  'a hand-rolled primary button': /<(button|router-link)[^>]*class="(?=[^"]*uppercase)[^"]*(bg-gray-900|bg-black) dark:bg-white text-white/,
  'a hand-rolled segmented row': /dark:bg-white text-white dark:text-(black|zinc-900)'\s*:\s*'bg-(gray-100|white)/,
  'three dots for an ellipsis': /'Saving\.\.\.'/,
}

/** A settings page's fields, labels, help lines and buttons that are not the shared ones. */
export const oldSettingsLooks = (sources) => sources.flatMap(({ name, source }) =>
  Object.entries(OLD_SETTINGS).filter(([, re]) => re.test(source)).map(([what]) => `${name}: ${what}`))

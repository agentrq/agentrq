// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The config page's settings as a search finds them: by name, by the name they
 * have in the config, and by the words of their help. Never by their values.
 */
import { adminConfig } from '../addons'
import { LISTS } from '../composables/useConfigRefusal'
import { configWords } from './adminConfigHelp'
import { isBlock } from './configEntries'
import { settingLabel } from './settingName'

const said = (path) => {
  const { help, more, unit, empty } = configWords(path.replace(/\.\d+(?=\.|$)/g, ''))
  return [help, more, unit, empty]
}

// about is the help of the groups and sections a setting is in.
const item = (block, path, label, places, about = []) => ({
  block, path, label, where: places.join(', '),
  name: `${label} ${path}`.toLowerCase(),
  text: [label, path, ...places, ...said(path), ...about].join(' ').toLowerCase(),
})

/** The settings of fields, at path in block; places is where they are, in the page's words, and about what is said there. */
function settings(block, fields, path, places, about = []) {
  const sections = adminConfig().sections[path]?.sections ?? []
  return Object.entries(fields).flatMap(([key, value]) => {
    const at = `${path}.${key}`
    const label = settingLabel(key)
    if (isBlock(value)) return settings(block, value, at, [...places, label], [...about, ...said(at)])
    const list = Array.isArray(value) && LISTS[at.replace(/\.\d+(?=\.|$)/g, '')]
    if (isBlock(list)) {
      const { title = 'name', noun } = list
      return [
        item(block, at, list.label || label, places, about),
        ...value.flatMap((entry, i) => (isBlock(entry) ? settings(block, entry, `${at}.${i}`, [...places, entry[title] || entry.id || `New ${noun}`]) : [])),
      ]
    }
    const section = sections.find((s) => s.keys.includes(key))
    return [section ? item(block, at, label, [...places, section.title], [...about, section.help, section.more]) : item(block, at, label, places, about)]
  })
}

/**
 * Each tab, and under it each of its settings: { block, path, label, where }.
 * tabs is the menu, `{ id, label, group }`; fieldsOf(id) the settings a tab
 * shows, {} for one that has none of its own.
 */
export function configIndex(tabs, fieldsOf) {
  return tabs.flatMap(({ id, label, group }) => [item(id, id, label, [group]), ...settings(id, fieldsOf(id), id, [label])])
}

/** Those of index that have every word of query: the ones with exactly that name, then those named so, then those only described so. */
export function searchConfig(index, query) {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)
  const exact = (i) => [i.label, i.path].some((name) => name.toLowerCase() === words.join(' '))
  const has = (text) => words.every((w) => text.includes(w))
  const found = index.filter((i) => has(i.text))
  const rank = (i) => (exact(i) ? 0 : has(i.name) ? 1 : 2)
  return found.sort((a, b) => rank(a) - rank(b))
}

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A form left open while what it edits changes somewhere else. A save reads it
 * again and writes only what was changed in the form.
 */
import { reactive } from 'vue'

export function useChangedElsewhere(form) {
  // What each field was last read as.
  const opened = { ...form }
  // The saved value of each field changed both here and there.
  const clashes = reactive({})

  // Takes what was just read into the fields left as they were, and answers
  // the fields changed here: null while one was changed on both sides. A field
  // in `held` is asked about even when it was left alone.
  function changes(saved, held = []) {
    const changed = []
    for (const [key, value] of Object.entries(saved)) {
      delete clashes[key]
      if (form[key] === value || (form[key] === opened[key] && !held.includes(key))) form[key] = opened[key] = value
      else if (value !== opened[key]) clashes[key] = value
      if (form[key] !== opened[key]) changed.push(key)
    }
    return Object.keys(clashes).length ? null : changed
  }

  function keepMine(key) {
    opened[key] = clashes[key]
    delete clashes[key]
  }

  function useSaved(key) {
    form[key] = opened[key] = clashes[key]
    delete clashes[key]
  }

  // `opened` is what a field is compared with now, which is not what the form
  // opened with once a save has taken in what changed elsewhere.
  return { clashes, opened, changes, keepMine, useSaved }
}

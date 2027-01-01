<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The texts an import brings in that agents read by themselves, by what they
     are, each opening to the whole of it. As in ImportedWork, none is rendered,
     and characters nobody would see are written out. -->
<template>
  <div class="space-y-0.5">
    <details v-for="g in groups" :key="g.kind" :data-test="LABELS[g.kind] ? `import-texts-${g.kind}` : 'import-texts'" @toggle="shown[g.kind] ||= PAGE">
      <summary class="cursor-pointer">{{ g.label }} ({{ g.items.length.toLocaleString('en-US') }})</summary>
      <ul v-if="shown[g.kind]" class="pl-4 my-1 space-y-0.5 max-h-72 overflow-y-auto">
        <li v-for="{ at, title, text } in g.items.slice(0, shown[g.kind])" :key="at">
          <details @toggle="$event.target.open && show(at, text)">
            <summary class="cursor-pointer">{{ showUnseen(title) }}</summary>
            <pre v-if="at in read" data-test="import-text" class="my-1 p-2 rounded-md bg-gray-100 dark:bg-zinc-800 font-mono whitespace-pre-wrap break-words">{{ showUnseen(read[at]) || 'It has no text.' }}</pre>
            <p v-else-if="failed[at]" role="alert" class="my-1 text-red-600 dark:text-red-400">{{ failed[at] }}. Close it and open it again to try once more.</p>
            <p v-else class="my-1">Reading it from your file…</p>
          </details>
        </li>
        <li v-if="g.items.length > shown[g.kind]">
          <button type="button" class="underline" data-test="import-texts-more" @click="shown[g.kind] += PAGE">Show more</button>
        </li>
      </ul>
    </details>
  </div>
</template>

<script setup>
import { computed, reactive } from 'vue'
import { showUnseen } from '../utils/plainText'

const props = defineProps({
  // { kind, title, text }, text null for one too long to come with the rest.
  texts: { type: Array, required: true },
  // Reads one of those, by its place in texts.
  load: { type: Function, required: true },
})

// A file may name tens of thousands.
const PAGE = 100
const LABELS = {
  workspace: 'Workspaces and their missions',
  note: 'What a workspace has its agent do after each task',
  memory: 'Memories',
  skill: 'Files of skills',
  preset: 'Presets',
  panoDoc: 'Pano docs',
  event: 'What events ask of who publishes them',
  workflow: 'Descriptions of workflows',
}

const groups = computed(() => {
  const by = new Map()
  props.texts.forEach((t, at) => {
    if (!by.has(t.kind)) by.set(t.kind, { kind: t.kind, label: LABELS[t.kind] ?? t.kind, items: [] })
    by.get(t.kind).items.push({ ...t, at })
  })
  return [...by.values()]
})

const shown = reactive({})
const read = reactive({})
const failed = reactive({})
const loading = new Set()

async function show(at, text) {
  if (at in read || loading.has(at)) return
  if (text !== null) {
    read[at] = text
    return
  }
  loading.add(at)
  delete failed[at]
  try {
    read[at] = await props.load(at)
  } catch (e) {
    failed[at] = e.message
  } finally {
    loading.delete(at)
  }
}
</script>

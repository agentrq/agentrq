<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * A text file, drawn as a page to read: markdown by the renderer messages use,
 * CSV as a table, code with its lines numbered and JSON indented too, each with
 * a switch to the file as it was written, which is all plain text has.
 */
import { computed, ref } from 'vue'
import { apiFetch } from '../api'
import { MAX_PREVIEW_BYTES } from '../composables/useAttachmentDownload'
import { parseCsv } from '../utils/csv'
import { prettyJson } from '../utils/prettyJson'
import MarkdownBody from './MarkdownBody.vue'
import SegmentedControl from './SegmentedControl.vue'

const SOURCE_LABELS = { markdown: 'Markdown', csv: 'CSV', json: 'Raw', code: 'Raw' }

const PAGE = 'mx-auto max-w-3xl px-5 @min-[40rem]:px-10 py-8 @min-[40rem]:py-12'

const props = defineProps({
  // The signed-in route to the file's bytes.
  src: { type: String, required: true },
  // What textFileKind says of it: markdown, csv, json, code or text.
  kind: { type: String, required: true },
  workspaceId: { type: String, default: '' },
})
const emit = defineEmits(['too-large'])

const views = [
  { value: 'preview', label: 'Preview', test: 'text-view-preview' },
  { value: 'source', label: SOURCE_LABELS[props.kind], test: 'text-view-source' },
]
const switches = props.kind in SOURCE_LABELS

const view = ref(switches ? 'preview' : 'source')
const text = ref(null)
const error = ref('')
const table = computed(() => parseCsv(text.value))
const code = computed(() => {
  const written = text.value.replace(/\r\n?/g, '\n')
  return (props.kind === 'json' ? prettyJson(written) : written).replace(/\n$/, '')
})
const gutter = computed(() => code.value.split('\n').map((_, i) => i + 1).join('\n'))

async function load() {
  try {
    const res = await apiFetch(props.src)
    if (!res.ok) throw new Error(`text file fetch failed: ${res.status}`)
    const bytes = await res.blob()
    if (props.kind !== 'markdown' && bytes.size >= MAX_PREVIEW_BYTES) emit('too-large')
    else text.value = await bytes.text()
  } catch {
    error.value = 'Could not load this file.'
  }
}
load()
</script>

<template>
  <p v-if="error" role="alert" class="flex items-center justify-center p-8 text-sm font-bold text-white">{{ error }}</p>
  <div v-else class="flex flex-col bg-white dark:bg-zinc-900 text-gray-800 dark:text-zinc-200">
    <div v-if="switches" class="shrink-0 flex justify-center px-5 py-2 border-b border-gray-200 dark:border-zinc-800">
      <SegmentedControl v-model="view" block :options="views" aria-label="Show the file as" />
    </div>
    <!-- Focusable, so the arrow keys scroll it; keyed, so each view starts at its top. -->
    <div :key="view" tabindex="0" role="document" :aria-busy="text === null" data-test="text-file"
         class="flex-1 min-h-0 overflow-y-auto custom-scrollbar outline-none">
      <template v-if="text !== null">
        <pre v-if="view === 'source'" data-test="text-source" :class="PAGE" class="font-mono text-[13px] leading-relaxed whitespace-pre-wrap break-words">{{ text }}</pre>
        <!-- A file's lines are often wrapped by hand: a single newline is a space in it. -->
        <MarkdownBody v-else-if="kind === 'markdown'" :text="text" :workspace-id="workspaceId" :breaks="false" :class="PAGE" class="text-[15px]" />
        <!-- Lines stay whole, as their indentation means something: a long one scrolls the page
             sideways, whose scrollbar is in view and not below the last line. -->
        <pre v-else-if="kind !== 'csv'" data-test="text-code" class="rich-code w-max min-w-full !overflow-visible [tab-size:4]"><span class="rich-gutter" aria-hidden="true">{{ gutter }}</span><code>{{ code }}</code></pre>
        <!-- The classes a markdown table is drawn with. Words stay whole: a wide table scrolls in its frame. -->
        <div v-else class="md-body mx-auto max-w-6xl px-5 @min-[40rem]:px-10 py-4 @min-[40rem]:py-8 text-[14px]">
          <div v-if="table.length" class="rich-block md-table">
            <table class="[overflow-wrap:normal] [word-break:normal]">
              <thead><tr><th v-for="(cell, c) in table[0]" :key="c" scope="col">{{ cell }}</th></tr></thead>
              <tbody>
                <tr v-for="(row, r) in table.slice(1)" :key="r"><td v-for="(cell, c) in row" :key="c" class="whitespace-pre-wrap">{{ cell }}</td></tr>
              </tbody>
            </table>
          </div>
        </div>
      </template>
    </div>
  </div>
</template>

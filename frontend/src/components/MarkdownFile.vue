<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * A markdown file, drawn as a page to read, by the renderer messages use, or
 * shown as it was written.
 */
import { ref } from 'vue'
import { apiFetch } from '../api'
import MarkdownBody from './MarkdownBody.vue'
import SegmentedControl from './SegmentedControl.vue'

const VIEWS = [
  { value: 'preview', label: 'Preview', test: 'markdown-view-preview' },
  { value: 'markdown', label: 'Markdown', test: 'markdown-view-markdown' },
]

const PAGE = 'mx-auto max-w-3xl px-5 @min-[40rem]:px-10 py-8 @min-[40rem]:py-12'

const props = defineProps({
  // The signed-in route to the file's bytes.
  src: { type: String, required: true },
  workspaceId: { type: String, default: '' },
})

const view = ref('preview')
const text = ref(null)
const error = ref('')

async function load() {
  try {
    const res = await apiFetch(props.src)
    if (!res.ok) throw new Error(`markdown file fetch failed: ${res.status}`)
    text.value = await res.text()
  } catch {
    error.value = 'Could not load this file.'
  }
}
load()
</script>

<template>
  <p v-if="error" role="alert" class="flex items-center justify-center p-8 text-sm font-bold text-white">{{ error }}</p>
  <div v-else class="flex flex-col bg-white dark:bg-zinc-900 text-gray-800 dark:text-zinc-200">
    <div class="shrink-0 flex justify-center px-5 py-2 border-b border-gray-200 dark:border-zinc-800">
      <SegmentedControl v-model="view" block :options="VIEWS" aria-label="Show the file as" />
    </div>
    <!-- Focusable, so the arrow keys scroll it; keyed, so each view starts at its top. -->
    <div :key="view" tabindex="0" role="document" :aria-busy="text === null" data-test="markdown-file"
         class="flex-1 min-h-0 overflow-y-auto custom-scrollbar outline-none">
      <template v-if="text !== null">
        <!-- A file's lines are often wrapped by hand: a single newline is a space in it. -->
        <MarkdownBody v-if="view === 'preview'" :text="text" :workspace-id="workspaceId" :breaks="false" :class="PAGE" class="text-[15px]" />
        <pre v-else data-test="markdown-source" :class="PAGE" class="font-mono text-[13px] leading-relaxed whitespace-pre-wrap break-words">{{ text }}</pre>
      </template>
    </div>
  </div>
</template>

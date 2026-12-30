<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/** A markdown file, drawn as a page to read, by the renderer messages use. */
import { ref } from 'vue'
import { apiFetch } from '../api'
import MarkdownBody from './MarkdownBody.vue'

const props = defineProps({
  // The signed-in route to the file's bytes.
  src: { type: String, required: true },
  workspaceId: { type: String, default: '' },
})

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
  <!-- Focusable, so the arrow keys scroll it. -->
  <div v-else tabindex="0" role="document" :aria-busy="text === null" data-test="markdown-file"
       class="overflow-y-auto custom-scrollbar outline-none bg-white dark:bg-zinc-900">
    <!-- A file's lines are often wrapped by hand: a single newline is a space in it. -->
    <MarkdownBody v-if="text !== null" :text="text" :workspace-id="workspaceId" :breaks="false"
                  class="mx-auto max-w-3xl px-5 @min-[40rem]:px-10 py-8 @min-[40rem]:py-12 text-[15px] text-gray-800 dark:text-zinc-200" />
  </div>
</template>

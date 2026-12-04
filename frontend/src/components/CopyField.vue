<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- One line to copy: a read-only box with its copy button inside the right
     edge, which turns into a check once the line is on the clipboard. -->
<template>
  <div class="relative">
    <!-- wrap: the whole line shown on as many rows as it takes, for a command
         somebody has to read and edit before running, which a one-line box
         cut off at the edge. -->
    <code v-if="wrap" :data-test="inputTest" :aria-label="label" role="textbox" aria-readonly="true"
          class="block w-full bg-gray-50 dark:bg-zinc-800/50 border border-gray-200 dark:border-zinc-700 rounded-sm pl-3 pr-10 py-2.5 text-xs leading-5 font-mono text-gray-800 dark:text-zinc-200 whitespace-pre-wrap break-words select-all">{{ value }}</code>
    <input v-else :value="value" readonly :data-test="inputTest" :aria-label="label" @focus="$event.target.select()"
           class="w-full bg-gray-50 dark:bg-zinc-800/50 border border-gray-200 dark:border-zinc-700 rounded-sm pl-3 pr-10 py-2.5 text-xs font-mono text-gray-800 dark:text-zinc-200 outline-none focus:border-gray-400 dark:focus:border-zinc-500" />
    <button type="button" :data-test="buttonTest" @click="copy" :title="copied ? 'Copied' : copyLabel" :aria-label="copied ? 'Copied' : copyLabel" :data-copied="copied"
            :class="['absolute right-0 flex items-center px-3', wrap ? 'top-px h-10' : 'inset-y-0']"
            class="text-gray-400 dark:text-zinc-500 hover:text-gray-900 dark:hover:text-white transition-colors">
      <svg v-if="!copied" class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 01-2-2V4a2 2 0 012-2h9a2 2 0 012 2v1"/></svg>
      <svg v-else class="w-4 h-4 text-green-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7"/></svg>
    </button>
  </div>
</template>

<script setup>
import { ref, watch } from 'vue';
import { writeClipboard } from '../composables/useMarkdownLinks';

const props = defineProps({
  value: { type: String, default: '' },
  label: { type: String, default: '' },
  copyLabel: { type: String, default: 'Copy' },
  inputTest: { type: String, default: undefined },
  buttonTest: { type: String, default: undefined },
  wrap: { type: Boolean, default: false },
});
const emit = defineEmits(['copied']);

const copied = ref(false);
watch(() => props.value, () => { copied.value = false; });

// The desktop shell first: the browser's Clipboard API refuses to write from a
// document that is not focused, which the desktop window often is not. A
// refused copy leaves the line in its box, selected on focus, to copy by hand.
async function copy() {
  try {
    await writeClipboard(props.value, { bridge: window.agentrq?.clipboard, clipboard: navigator.clipboard });
    copied.value = true;
    emit('copied');
  } catch {
    copied.value = false;
  }
}
</script>

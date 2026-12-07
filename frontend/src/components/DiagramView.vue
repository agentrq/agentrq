<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <!-- The source, as written, its lines (more than one) numbered in a gutter outside the code.
       Interpolated, never `v-html`: it is the thing the diagram was built from
       and is no safer for having been drawn. -->
  <pre v-if="view === 'code'" class="rich-code custom-scrollbar" data-test="diagram-code"><span v-if="gutter" class="rich-gutter" aria-hidden="true">{{ gutter }}</span><code>{{ source }}</code></pre>

  <div v-else-if="error" class="px-3 py-2.5">
    <p class="text-[11px] text-amber-700 dark:text-amber-400">{{ error }}</p>
    <!-- Shown anyway when it will not draw: the text is what somebody needs
         in order to fix it, and hiding it leaves them with only a complaint. -->
    <pre class="mt-2 m-0 text-[12px] leading-relaxed overflow-x-auto custom-scrollbar text-gray-600 dark:text-zinc-400"><code>{{ source }}</code></pre>
  </div>

  <!-- The drawing, and only the drawing. Everything around it is the block's,
       which is what keeps a diagram looking like every other block on the page. -->
  <div v-else-if="frame" class="px-4 py-3 overflow-x-auto custom-scrollbar">
    <DrawerFrame :key="frame" :src="frame" :url="url" :source="source" :wide="wide" :light="light" @failed="$emit('failed', $event)" />
  </div>

  <p v-else class="px-3 py-2.5 text-[11px] text-gray-400 dark:text-zinc-500">Drawing…</p>
</template>

<script setup>
/**
 * The body of a diagram block: the drawing, or the text it was drawn from.
 * Its own component because the block draws it twice: in the page, and in
 * the dialog that opens it wide.
 */
import { computed } from 'vue';

import DrawerFrame from './DrawerFrame.vue';

const props = defineProps({
  view: { type: String, required: true },
  source: { type: String, required: true },
  error: { type: String, default: '' },
  frame: { type: String, default: '' },
  url: { type: String, default: '' },
  wide: Boolean,
  light: Boolean,
});
defineEmits(['failed']);

// Numbered only when there is more than one line, as a code block is.
const gutter = computed(() => {
  const lines = props.source.split('\n').length;
  return lines > 1 ? Array.from({ length: lines }, (_, i) => i + 1).join('\n') : '';
});
</script>

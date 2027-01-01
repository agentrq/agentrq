<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div class="md-body">
    <template v-for="(segment, i) in segments" :key="i">
      <DiagramBlock v-if="segment.diagram" :format="segment.diagram.format" :source="segment.diagram.source" />
      <!-- marked, then DOMPurify, then the DOM. -->
      <div v-else v-html="renderMarkdown(segment.text, null, { breaks })"></div>
    </template>
  </div>
</template>

<script setup>
/**
 * A message body, with its mermaid and math fences drawn. A fence that cannot
 * be drawn (empty, too long) stays the code block it was.
 */
import { computed } from 'vue';

import DiagramBlock from './DiagramBlock.vue';
import { renderMarkdown } from '../utils/markdown';
import { splitFences } from '../utils/markdownBlocks';
import { BUILT_IN_DRAWERS, builtInBlock } from '../drawers/builtIn';

const props = defineProps({
  text: { type: String, default: '' },
  /** Whether a single newline breaks the line, as in chat. */
  breaks: { type: Boolean, default: true },
});

const segments = computed(() => splitFences(props.text, BUILT_IN_DRAWERS).map((segment) => (
  segment.type === 'block'
    ? { text: segment.fence, diagram: builtInBlock(segment.language, segment.source) }
    : segment
)));
</script>

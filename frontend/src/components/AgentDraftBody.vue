<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <!-- One element per block: a block's margins collapse through it, so the
       draft is spaced as the stored message will be. -->
  <div class="md-body">
    <DraftBlock v-for="(block, i) in blocks" :key="i" :text="block" />
  </div>
</template>

<script setup>
/**
 * An answer the agent is still writing, with the markdown pipeline every
 * message uses. Cut into blocks at blank lines, so as text arrives only the
 * last block is parsed again: a block whose text is unchanged keeps its props,
 * and Vue does not render it again.
 */
import { computed, defineComponent, h } from 'vue';

import { renderMarkdown } from '../utils/markdown';
import { draftBlocks } from '../composables/useAgentDraft';

const props = defineProps({
  text: { type: String, required: true },
});

const DraftBlock = defineComponent({
  props: { text: { type: String, required: true } },
  setup(blockProps) {
    return () => h('div', { innerHTML: renderMarkdown(blockProps.text) });
  },
});

const blocks = computed(() => draftBlocks(props.text));
</script>

<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * Text: markdown without images; caption or body. In a Pano doc, in the note's ink.
 * A ```math fence is drawn as a message's is; no extension is asked about a card.
 */
import { computed } from 'vue'

import DiagramBlock from '../DiagramBlock.vue'
import { displayText, textHtml } from '../../a2ui/render.js'
import { resolveValue } from '../../a2ui/resolve.js'
import { BUILT_IN_DRAWERS, builtInBlock } from '../../drawers/builtIn.js'
import { splitFences } from '../../utils/markdownBlocks.js'

const props = defineProps({ c: { type: Object, required: true }, ctx: { type: Object, required: true } })

const parts = computed(() => splitFences(displayText(resolveValue(props.c.text, props.ctx)), BUILT_IN_DRAWERS)
  .map((s) => (s.type === 'block' && builtInBlock(s.language, s.source)) || { html: textHtml(s.text ?? s.fence) }))
</script>

<template>
  <div data-test="a2ui-text" class="md-body min-w-0 break-words"
       :class="ctx.pano ? (c.variant === 'caption' ? `text-[11px] ${ctx.pano.muted}` : 'text-[14px]')
         : c.variant === 'caption' ? 'text-[11px] text-gray-500 dark:text-zinc-400' : 'text-[13px] text-gray-800 dark:text-zinc-200'">
    <template v-for="(p, i) in parts" :key="i">
      <DiagramBlock v-if="p.type === 'diagram'" :format="p.format" :source="p.source" />
      <div v-else v-html="p.html"></div>
    </template>
  </div>
</template>

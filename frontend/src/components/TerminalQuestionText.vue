<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<script setup>
/**
 * The question waiting in an agent's terminal, scrolled to its end: the
 * question and its choices come after the command it asks about. Plain text,
 * never Markdown or HTML.
 */
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'

const props = defineProps({ text: { type: String, required: true } })

const box = ref(null)
let atEnd = true
let observer
const toEnd = () => {
  box.value.scrollTop = box.value.scrollHeight
  atEnd = true
}
const onScroll = ({ target }) => { atEnd = target.scrollHeight - target.scrollTop - target.clientHeight < 4 }

onMounted(() => {
  toEnd()
  if (typeof ResizeObserver !== 'function') return
  // Opening it can bring in the chat's minimap, which narrows it: the text
  // wraps again and its end leaves the view.
  observer = new ResizeObserver(() => { if (atEnd) toEnd() })
  observer.observe(box.value)
})
onBeforeUnmount(() => observer?.disconnect())
// The same question drawn again leaves the reader's place: moving to another
// choice moves its mark, and how far above it the text starts.
const bare = (text) => text.replace(/[❯\s]/g, '')
const same = (a, b) => a.endsWith(b) || b.endsWith(a)
watch(() => props.text, (now, was) => {
  if (atEnd || !same(bare(now), bare(was))) toEnd()
}, { flush: 'post' })
</script>

<template>
  <pre ref="box" @scroll="onScroll" class="shrink-0 max-h-64 overflow-auto custom-scrollbar rounded-sm bg-white dark:bg-zinc-950 border border-yellow-200 dark:border-yellow-900 p-2 text-[11px] leading-snug font-mono whitespace-pre-wrap break-words text-gray-800 dark:text-zinc-200 text-left">{{ text }}</pre>
</template>

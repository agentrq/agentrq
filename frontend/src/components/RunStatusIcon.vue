<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A run's or a request's status, on the diamond of events, workflows and
     hooks (utils/runGlyphs.js), in the colours a task's status has: grey
     waiting or let pass, green running and done, red stuck or turned down.
     The shape tells them apart too, and the name is its label and tooltip,
     so it never reads by colour alone. -->
<template>
  <svg :class="[box, tone]" class="shrink-0" :viewBox="`0 0 ${px} ${px}`" fill="none" role="img" :aria-label="label" :data-glyph="glyph" data-test="status-icon">
    <title>{{ label }}</title>
    <GlyphParts :parts="parts" />
  </svg>
</template>

<script setup>
import { computed, useId } from 'vue'
import { GlyphParts, SIZES, maskId, runGlyph } from '../utils/runGlyphs'

const props = defineProps({
  // The mark: waiting, running, stuck, done, refused, scheduled or skipped;
  // any other draws waiting, in grey.
  glyph: { type: String, required: true },
  // Its name, for the tooltip and a screen reader: "Done".
  label: { type: String, required: true },
  // The master to draw: 12, 14 or 16px.
  size: { type: Number, default: 14 },
})

const GRAY = 'text-gray-400 dark:text-zinc-500'
const TONES = {
  running: 'text-green-500',
  done: 'text-green-500',
  stuck: 'text-red-500',
  refused: 'text-red-400 dark:text-red-500/80',
}
const BOXES = { 12: 'w-3 h-3', 14: 'w-3.5 h-3.5', 16: 'w-4 h-4' }
const uid = maskId(useId(), 'run-status')
const px = computed(() => (SIZES.includes(props.size) ? props.size : 14))
const box = computed(() => BOXES[px.value])
const tone = computed(() => TONES[props.glyph] || GRAY)
const parts = computed(() => runGlyph(props.glyph, px.value, uid))
</script>

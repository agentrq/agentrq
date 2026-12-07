<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A priority as a pile: one plate for low, two for medium, three for high,
     a thin ground line for none, and at urgent the pile turns into a solid
     red warning triangle with "!", the only one meant to pull the eye.
     "Priority: High" is its label and tooltip. -->
<template>
  <svg :class="[box, tone]" class="shrink-0" :viewBox="`0 0 ${px} ${px}`" fill="none" role="img" :aria-label="label" :data-priority="value" :data-size="px" data-test="priority-icon">
    <title>{{ label }}</title>
    <GlyphParts :parts="parts" />
  </svg>
</template>

<script setup>
import { computed, useId } from 'vue';
import { priorityLabel } from '../../utils/projects';
import { GlyphParts, SIZES, maskId, priorityGlyph } from '../../utils/projectGlyphs';

const props = defineProps({
  // urgent, high, medium, low or none.
  priority: { type: String, default: 'none' },
  // The master to draw: 12, 14 or 16px.
  size: { type: Number, default: 14 },
});

const BOXES = { 12: 'w-3 h-3', 14: 'w-3.5 h-3.5', 16: 'w-4 h-4' };
const TONES = { urgent: 'text-red-500', none: 'text-gray-400 dark:text-zinc-500' };
const PLATES = 'text-gray-600 dark:text-zinc-300';
const uid = maskId(useId(), 'priority');
const value = computed(() => props.priority || 'none');
const px = computed(() => (SIZES.includes(props.size) ? props.size : 14));
const box = computed(() => BOXES[px.value]);
const parts = computed(() => priorityGlyph(value.value, px.value, uid));
// A priority this build does not know draws, and is coloured, as none.
const tone = computed(() => TONES[value.value] || (['low', 'medium', 'high'].includes(value.value) ? PLATES : TONES.none));
const label = computed(() => `Priority: ${priorityLabel(value.value)}`);
</script>

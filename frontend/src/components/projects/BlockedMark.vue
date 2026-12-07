<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- An issue waiting on another that is still open: the hexagon holding a
     pause, in orange, a colour no status uses, so it never reads as the
     blocked status beside it (a solid red frame). `label` names what it
     waits on ("Blocked by PLT-3, PLT-7"): its accessible name, and the tip
     shown when it is pointed at; `decorative` where words beside it say so. It settles in when it arrives, unless less
     motion was asked for. -->
<template>
  <svg :class="BOXES[px]" class="shrink-0 text-orange-500 dark:text-orange-400 motion-safe:animate-[hex-arrive_200ms_ease-out]"
       :viewBox="`0 0 ${px} ${px}`" fill="none" :role="decorative ? null : 'img'" :aria-label="decorative ? null : label"
       :aria-hidden="decorative ? 'true' : null" :data-size="px" data-test="blocked-mark"
       @mouseenter="decorative || tooltip.show($event, label, 'top')" @mouseleave="decorative || tooltip.hide()">
    <GlyphParts :parts="parts" />
  </svg>
</template>

<script setup>
import { computed } from 'vue';
import { GlyphParts, SIZES, blockedGlyph } from '../../utils/projectGlyphs';
import { useTooltipStore } from '../../stores/tooltipStore';

const props = defineProps({
  // What it waits on, in words: "Blocked by PLT-3, PLT-7".
  label: { type: String, required: true },
  // The master to draw: 12, 14 or 16px.
  size: { type: Number, default: 14 },
  // Beside words that already say it: hidden from screen readers, no tip.
  decorative: Boolean,
});

const BOXES = { 12: 'w-3 h-3', 14: 'w-3.5 h-3.5', 16: 'w-4 h-4' };
const tooltip = useTooltipStore();
const px = computed(() => (SIZES.includes(props.size) ? props.size : 14));
const parts = computed(() => blockedGlyph(px.value));
</script>

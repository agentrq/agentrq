<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- One of the set's small marks, in the colour of the text around it: a
     sub-issue, a milestone's pennant, the lock on a card, an empty seat, an
     unknown agent, the Projects entry, or an empty page's 48px picture. It
     draws the master made for `size`, else the mark's smallest, scaled by
     the box the caller gives it. It is decoration: what it says is in words
     beside it. -->
<template>
  <svg class="shrink-0" :width="glyph.size" :height="glyph.size" :viewBox="`0 0 ${glyph.size} ${glyph.size}`" fill="none" aria-hidden="true" :data-mark="name">
    <GlyphParts :parts="glyph.parts" />
  </svg>
</template>

<script setup>
import { computed } from 'vue';
import { GlyphParts, markGlyph } from '../../utils/projectGlyphs';

const props = defineProps({
  // subissue, milestone, lock, unassigned, agent, projects, no-issues or no-projects.
  name: { type: String, required: true },
  size: { type: Number, default: 14 },
  // A milestone reached: its pennant filled.
  full: { type: Boolean, default: false },
});
const glyph = computed(() => markGlyph(props.name, props.size, { full: props.full }));
</script>

<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A project's or an issue's status, by the name the API sends, drawn on
     the AgentRQ hexagon: open at the top in the backlog, empty not started,
     a breathing ▶ ongoing, solid with a bar blocked, solid with a check
     completed, an outline with a × rejected, a lid archived. It keeps the
     colours a task's status has: grey waiting, green under way and done, red
     blocked or turned down. The shape tells them apart too, and the name is
     its label and tooltip, so it never reads by colour alone. -->
<template>
  <svg :class="[box, tone]" class="shrink-0" :viewBox="`0 0 ${px} ${px}`" fill="none" role="img" :aria-label="label" :data-status="status" :data-size="px" data-test="status-icon">
    <title>{{ label }}</title>
    <GlyphParts :parts="parts" />
  </svg>
</template>

<script setup>
import { computed, useId } from 'vue';
import { projectStatusLabel } from '../../utils/projects';
import { GlyphParts, SIZES, maskId, statusGlyph } from '../../utils/projectGlyphs';

const props = defineProps({
  // An issue's or a project's status by name: backlog, notstarted, ongoing,
  // blocked, completed, rejected, and archived for a project.
  status: { type: String, required: true },
  // The master to draw: 12, 14 or 16px.
  size: { type: Number, default: 14 },
});

const GREY = 'text-gray-400 dark:text-zinc-500';
const TONES = {
  ongoing: 'text-green-500',
  completed: 'text-green-500',
  blocked: 'text-red-500',
  rejected: 'text-red-400 dark:text-red-500/80',
};
const BOXES = { 12: 'w-3 h-3', 14: 'w-3.5 h-3.5', 16: 'w-4 h-4' };
const uid = maskId(useId(), 'status');
const px = computed(() => (SIZES.includes(props.size) ? props.size : 14));
const box = computed(() => BOXES[px.value]);
const tone = computed(() => TONES[props.status] || GREY);
const label = computed(() => projectStatusLabel(props.status));
const parts = computed(() => statusGlyph(props.status, px.value, uid));
</script>

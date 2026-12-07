<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A project's icon in its colour: an outline glyph, no tile, so a list of
     them stays as quiet as the rows around it. Drawn on a 14px grid with a
     1px line, padded to 16, and scaled up beside a page's title. Beside the
     project's name it says nothing more and is hidden from screen readers;
     alone, give it `label`. -->
<template>
  <svg :class="[sizeClass, colorClass]" class="shrink-0" fill="none" :viewBox="viewBox" stroke="currentColor" stroke-width="1"
       :role="label ? 'img' : null" :aria-label="label || null" :aria-hidden="label ? null : 'true'" :data-icon="glyph.value" data-test="project-icon">
    <title v-if="label">{{ label }}</title>
    <path stroke-linecap="round" stroke-linejoin="round" :d="glyph.path" />
  </svg>
</template>

<script setup>
import { computed } from 'vue';
import { PROJECT_COLORS, projectIconOf } from '../../utils/projects';

const props = defineProps({
  // One of PROJECT_ICONS, or a key stored before (cube); an unknown one
  // draws the stack.
  icon: { type: String, default: 'stack' },
  // One of PROJECT_COLORS; an unknown one draws grey.
  color: { type: String, default: 'gray' },
  // sm 14px in a row, md 16px, lg 24px beside a page's title.
  size: { type: String, default: 'sm' },
  label: { type: String, default: '' },
});

const glyph = computed(() => projectIconOf(props.icon));
const colorClass = computed(() => (PROJECT_COLORS.find((c) => c.value === props.color) || PROJECT_COLORS.at(-1)).text);
const SIZES = { sm: 'w-3.5 h-3.5', md: 'w-4 h-4', lg: 'w-6 h-6' };
const sizeClass = computed(() => SIZES[props.size] || SIZES.sm);
// 14px on its own grid; at 16 and up, padded by 1 on each side.
const viewBox = computed(() => (props.size === 'md' || props.size === 'lg' ? '-1 -1 16 16' : '0 0 14 14'));
</script>

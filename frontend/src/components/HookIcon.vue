<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * A hook's icon from its manifest, or its name's first two letters when it
 * has none. The icon is a data: URI the server checked; it goes in an <img>,
 * never v-html, so an SVG's scripts never run. The tile is white in both
 * themes, as most service marks are drawn for a light background.
 */
defineProps({
  name: { type: String, default: '' },
  icon: { type: String, default: '' },
  // 16px, for a list's row: the name's first letter when it has no icon.
  small: Boolean,
})
</script>

<template>
  <span aria-hidden="true"
    class="shrink-0 flex items-center justify-center border border-gray-100 dark:border-zinc-700 overflow-hidden"
    :class="[small ? 'w-4 h-4 rounded' : 'w-8 h-8 rounded-lg', icon
      ? (small ? 'bg-white p-px' : 'bg-white p-1.5')
      : ['bg-gray-50 dark:bg-zinc-800 font-black uppercase text-gray-500 dark:text-zinc-400', small ? 'text-[8px]' : 'text-[10px]']]">
    <img v-if="icon" data-test="hook-icon" :src="icon" alt="" class="w-full h-full object-contain" />
    <span v-else>{{ name.slice(0, small ? 1 : 2) }}</span>
  </span>
</template>

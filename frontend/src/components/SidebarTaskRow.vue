<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A row under a workspace in the sidebar, hung on its rail: who works
     there (the `icon` slot) and on what, a click opening it. In your own
     sidebar a workspace or a fork, in a team's a member. -->
<script setup>
import { COUNT_BADGE } from '../utils/formStyles'
import SidebarTaskMark from './SidebarTaskMark.vue'

defineProps({
  to: { type: [String, Object], required: true },
  /** The title of the task it names, '' for none. */
  task: { type: String, default: '' },
  /** What the row reads without one. */
  label: { type: String, default: '' },
  /** Whose row it is, on hovering the icon. */
  name: { type: String, default: '' },
  tone: { type: String, default: 'idle' },
  open: { type: Boolean, default: false },
  first: { type: Boolean, default: false },
  last: { type: Boolean, default: false },
  queued: { type: Number, default: 0 },
})
</script>

<template>
  <div class="relative group/row pl-[30px] py-px">
    <!-- The space between rows is padding, so the rail runs through it.
         The rail: an elbow into each row, carried on past every row but the last. -->
    <span class="absolute left-4 w-2.5 border-l border-b rounded-bl-md border-gray-300 dark:border-zinc-700" :class="first ? '-top-1 h-[calc(50%+4px)]' : 'top-0 h-1/2'" aria-hidden="true"></span>
    <span v-if="!last" class="absolute left-4 inset-y-0 border-l border-gray-300 dark:border-zinc-700" aria-hidden="true"></span>
    <div class="flex items-center h-7 rounded-md text-xs transition-all duration-150"
         :class="[$slots.menu ? 'pr-12 md:pr-7' : 'pr-7', open ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white font-medium' : 'hover:bg-gray-200 dark:hover:bg-zinc-800 text-gray-500 dark:text-zinc-400']">
      <router-link :to="to" :data-test="task ? 'sidebar-task' : undefined"
          class="flex items-center gap-1.5 h-full pl-1 flex-1 min-w-0" :class="task && 'hover:text-gray-900 dark:hover:text-zinc-50'">
        <span :title="name" class="size-[18px] shrink-0 rounded-full flex items-center justify-center bg-white dark:bg-zinc-800 border border-gray-200 dark:border-zinc-700"><slot name="icon" /></span>
        <span class="truncate" :title="task || name" :class="(!task || (tone === 'completed' && !open)) && 'text-gray-400 dark:text-zinc-500'">{{ task || label }}</span>
      </router-link>
      <span v-if="queued" data-test="sidebar-queued" :title="`${queued} queued for the agent`" :class="[COUNT_BADGE, 'shrink-0 ml-1']">{{ queued }}</span>
    </div>
    <span class="absolute top-1/2 -translate-y-1/2 size-3.5 pointer-events-none transition-opacity"
          :class="$slots.menu ? 'right-[26px] md:right-2 md:group-hover/row:opacity-0' : 'right-2'">
      <SidebarTaskMark :tone="tone" />
    </span>
    <slot name="menu" />
  </div>
</template>

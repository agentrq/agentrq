<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The open workspace and its forks as tabs, for the macOS title bar: each
     with the sidebar's status dot, a click opening that workspace. Each tab is
     left out of the drag region, so the gaps between them still move the window. -->
<template>
  <!-- The open tab is the page's own surface, its border open at the bottom and
       laid one pixel over the page's top border, so tab and page read as one
       sheet; the others are flat until hovered. -->
  <nav ref="navRef" aria-label="Workspace and its forks" data-workspace-tabs
       class="flex min-w-0 items-end gap-1 overflow-x-auto overflow-y-hidden no-scrollbar pt-2 -mb-px">
    <button v-for="tab in tabs" :key="tab.workspace.id" type="button" data-tauri-drag-region="false"
            :data-test="tab.workspace.forkOfId ? 'title-bar-fork' : 'title-bar-workspace'"
            :aria-current="tab.active ? 'page' : undefined"
            :title="`${tab.workspace.name} · ${dotOf(tab.workspace).label}`"
            @click="tab.active || emit('open', tab.workspace.id)"
            class="flex max-w-48 shrink-0 items-center gap-1.5 px-3 text-xs transition-colors outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-gray-300 dark:focus-visible:ring-zinc-600"
            :class="tab.active
              ? 'h-8 page-surface rounded-t-md border border-b-0 border-gray-200 dark:border-zinc-800 text-gray-900 dark:text-white font-semibold'
              : 'h-7 mb-0.5 rounded-md text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-800/60 hover:text-gray-900 dark:hover:text-zinc-50'">
      <span class="w-1.5 h-1.5 rounded-full shrink-0" :class="dotOf(tab.workspace).dot" data-tab-dot></span>
      <ForkIcon v-if="tab.workspace.forkOfId" class="w-3 h-3 shrink-0 -ml-0.5 opacity-70" />
      <span class="truncate">{{ tab.label }}</span>
    </button>
    <!-- A new tab is a new fork of the parent, named in the sidebar's dialog. -->
    <button v-if="forkable && canFork(parent)" type="button" data-tauri-drag-region="false" data-test="title-bar-new-fork"
            @click="emit('fork', parent)" :title="`Fork ${parent.name}`" :aria-label="`Fork ${parent.name}`"
            class="mb-0.5 ml-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-gray-400 dark:text-zinc-500 hover:bg-gray-200 dark:hover:bg-zinc-800/60 hover:text-gray-900 dark:hover:text-zinc-50 transition-colors outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-gray-300 dark:focus-visible:ring-zinc-600">
      <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true">
        <path stroke-linecap="round" stroke-linejoin="round" d="M12 5v14M5 12h14" />
      </svg>
    </button>
  </nav>
</template>

<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import ForkIcon from './ForkIcon.vue'
import { canFork } from '../composables/useWorkspaceForks'
import { workspaceDot } from '../composables/useWorkspaceOverview'

const props = defineProps({
  /** From `workspaceTabs`: `{ workspace, label, active }`. */
  tabs: { type: Array, default: () => [] },
  /** Each workspace's task counts by id, from the task overview. */
  overview: { type: Map, default: () => new Map() },
  /** Whether to offer the + that forks the parent; not on a team's read-only pages. */
  forkable: { type: Boolean, default: true },
})
const emit = defineEmits(['open', 'fork'])

const navRef = ref(null)
// The first tab is the family's parent, the workspace a + forks.
const parent = computed(() => props.tabs[0]?.workspace)
const dotOf = (ws) => workspaceDot(props.overview.get(ws.id)?.counts, ws.agentConnected, ws.agentAsking === true)

// A strip too narrow for every fork scrolls; the open one is kept in sight.
function showOpenTab() {
  navRef.value.querySelector('[aria-current="page"]')?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
}
onMounted(showOpenTab)
watch(() => props.tabs.find((t) => t.active)?.workspace.id, showOpenTab, { flush: 'post' })
</script>

<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The archived workspaces, folded at the end of the sidebar's list, which
     draws this only where there are some. The store holds none of them, so they
     are asked for once it is opened. -->
<script setup>
import { ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import * as api from '../api'
import { WORKSPACE_ICON } from '../utils/icons'
import { SIDEBAR_ROW_BUTTON } from '../utils/formStyles'
import { useFormat } from '../composables/useFormat'
import { useToasts } from '../composables/useToasts'
import { useWorkspaceStore } from '../stores/workspaceStore'
import SidebarWorkspaceRow from './SidebarWorkspaceRow.vue'

const route = useRoute()
const store = useWorkspaceStore()
const { toKebabCase } = useFormat()
const { notifySuccess, notifyError } = useToasts()

const open = ref(false)
// null until read.
const archived = ref(null)
const failed = ref(false)

async function load() {
  try {
    const list = (await api.fetchWorkspaces(true)).workspaces ?? []
    archived.value = list.filter((w) => w.archivedAt)
    failed.value = false
  } catch {
    failed.value = true
  }
}
function toggle() {
  open.value = !open.value
  if (open.value) load()
}
// One archived or restored elsewhere leaves or joins the list above.
watch(() => store.workspaces.map((w) => w.id).join(), () => { if (open.value) load() })

async function restore(ws) {
  try {
    await api.unarchiveWorkspace(ws.id)
    notifySuccess(`Restored ${ws.name}`)
    await Promise.all([store.fetchWorkspaces(), load()])
  } catch (err) {
    notifyError(err.message)
  }
}
</script>

<template>
  <div data-test="sidebar-archived">
    <button type="button" data-test="sidebar-archived-toggle" :aria-expanded="open" @click="toggle"
            class="w-full flex items-center gap-2 h-7 px-1.5 rounded-md text-xs text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-800 hover:text-gray-900 dark:hover:text-zinc-50 transition-all duration-150">
      <span class="size-5 shrink-0 flex items-center justify-center">
        <svg class="w-3 h-3 transition-transform" :class="open ? '' : '-rotate-90'" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
      </span>
      Archived
    </button>
    <template v-if="open">
      <p v-if="failed || !archived?.length" data-test="sidebar-archived-note" class="pl-[34px] py-1 text-[11px] text-gray-400 dark:text-zinc-500">{{ failed ? 'Could not load them.' : archived ? 'None.' : 'Loading…' }}</p>
      <SidebarWorkspaceRow v-for="ws in failed ? [] : archived ?? []" :key="ws.id" data-test="sidebar-archived-workspace" class="opacity-70 hover:opacity-100"
                           :to="`/workspaces/${ws.id}`" :name="toKebabCase(ws.name)" :open="route.path.startsWith(`/workspaces/${ws.id}`)">
        <template #icon>
          <svg class="size-3 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="WORKSPACE_ICON" /></svg>
        </template>
        <template #menu>
          <button type="button" data-test="sidebar-restore" :aria-label="`Restore ${ws.name}`" title="Restore" @click.stop="restore(ws)" :class="[SIDEBAR_ROW_BUTTON, 'right-1']">
            <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M3 10h10a5 5 0 015 5v2M3 10l5-5M3 10l5 5" /></svg>
          </button>
        </template>
      </SidebarWorkspaceRow>
    </template>
  </div>
</template>

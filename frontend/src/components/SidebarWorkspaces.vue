<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  The sidebar's workspaces: each one with its current task and its forks', and
  the row menu that forks a workspace or merges a fork back. Its own component
  so the shell stays about the shell, and so this can be mounted by itself.
-->
<script setup>
import { computed, ref } from 'vue'
import { COUNT_BADGE } from '../utils/formStyles'
import { WORKSPACE_ICON } from '../utils/icons'
import { useRoute, useRouter } from 'vue-router'
import AgentLogo from './AgentLogo.vue'
import ContextMenu from './ContextMenu.vue'
import ForkIcon from './ForkIcon.vue'
import ForkNameModal from './ForkNameModal.vue'
import MergeForkModal from './MergeForkModal.vue'
import SidebarTaskMark from './SidebarTaskMark.vue'
import { forkShortName, parentName, useForkActions, workspaceTree } from '../composables/useWorkspaceForks'
import { useWorkspaceContextMenu, workspaceMenuItems } from '../composables/useWorkspaceContextMenu'
import { useWorkspaceStore } from '../stores/workspaceStore'
import { useToasts } from '../composables/useToasts'
import { useFormat } from '../composables/useFormat'
import { currentTask, sidebarActivity, workspaceDot } from '../composables/useWorkspaceOverview'
import { useTasksPage } from '../composables/useTaskView'

const props = defineProps({
  workspaces: { type: Array, default: () => [] },
  // Each workspace's task counts by id, from the task overview.
  overview: { type: Map, default: () => new Map() },
  showTooltip: { type: Function, default: () => {} },
  hideTooltip: { type: Function, default: () => {} },
})

const route = useRoute()
const router = useRouter()
const workspaceStore = useWorkspaceStore()
const { toKebabCase } = useFormat()
const workspaces = computed(() => props.workspaces)
// A workspace opens on its board when that was the last pick, on a screen large enough for it.
const { opensBoard } = useTasksPage()
const workspacePath = (ws) => `/workspaces/${ws.id}${opensBoard.value ? '/board' : ''}`
const currentOf = (ws) => currentTask(props.overview.get(ws.id)?.tasks)
const taskPath = (ws) => `/workspaces/${ws.id}/tasks/${currentOf(ws).id}`
const isOpen = (ws) => route.path.startsWith(`/workspaces/${ws.id}`)
const isTaskOpen = (ws) => !!currentOf(ws) && route.path === taskPath(ws)
const activityOf = (ws) => sidebarActivity(props.overview.get(ws.id)?.counts, ws.agentConnected)
const dotOf = (ws) => workspaceDot(props.overview.get(ws.id)?.counts, ws.agentConnected, ws.agentAsking === true)

// A row's mark: what waits on the person first, then how the task it names
// stands, an ongoing one whose agent is away apart from a running one.
function markOf(ws) {
  if (ws.agentAsking === true || activityOf(ws).tone === 'pending') return 'pending'
  const status = currentOf(ws)?.status
  return status === 'ongoing' && !ws.agentConnected ? 'stalled' : status ?? 'idle'
}

// The rows under a workspace: its own task when it has one, then its forks.
const rowsOf = (group) => [
  ...(currentOf(group.workspace) ? [{ ws: group.workspace, fork: false }] : []),
  ...(isGroupCollapsed(group.workspace.id) ? [] : group.forks.map((ws) => ({ ws, fork: true }))),
]
// As many as have a turning arc: one waiting on the person is not at work.
const workingIn = (group) => [group.workspace, ...group.forks].filter((ws) => markOf(ws) === 'ongoing').length

const ROW = 'hover:bg-gray-200 dark:hover:bg-zinc-800'
const ROW_OPEN = 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white font-medium'
// The menu's button, for touch and for the keyboard. Always there on a touch
// screen; on a pointer, on hover or focus.
const MENU_BUTTON = 'absolute top-1/2 -translate-y-1/2 p-0.5 rounded text-gray-400 dark:text-zinc-500 hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-300/60 dark:hover:bg-zinc-600 opacity-100 md:opacity-0 md:group-hover/row:opacity-100 focus:opacity-100'

// Forks nested under their parent, and which parents have them folded away.
// The fold is a per-browser convenience, remembered like the sidebar's width.
const workspaceGroups = computed(() => workspaceTree(workspaces.value))
const COLLAPSED_FORKS_KEY = 'agentrq:sidebarCollapsedForks'
const collapsedGroups = ref(new Set((() => {
  try { return JSON.parse(localStorage.getItem(COLLAPSED_FORKS_KEY) ?? '[]') } catch { return [] }
})()))
const isGroupCollapsed = (id) => collapsedGroups.value.has(String(id))
function toggleGroup(id) {
  const next = new Set(collapsedGroups.value)
  next.has(String(id)) ? next.delete(String(id)) : next.add(String(id))
  collapsedGroups.value = next
  try { localStorage.setItem(COLLAPSED_FORKS_KEY, JSON.stringify([...next])) } catch { /* not remembered */ }
}

// The row menu. Opening it re-reads the list, so a fork's Merge is enabled by
// the task that finished a moment ago rather than by the last page load.
const workspaceMenu = useWorkspaceContextMenu({
  workspaces: () => workspaces.value,
  onOpen: () => workspaceStore.fetchWorkspaces(),
})
const forkActions = useForkActions({ router, store: workspaceStore, toasts: useToasts() })

function openWorkspaceMenu(event, ws) {
  props.hideTooltip()
  workspaceMenu.open(event, ws)
}
function openWorkspaceMenuAt(el, ws) {
  props.hideTooltip()
  workspaceMenu.openAt(el, ws)
}
function onWorkspaceRowKeydown(event, ws) {
  if ((event.shiftKey && event.key === 'F10') || event.key === 'ContextMenu') {
    event.preventDefault()
    openWorkspaceMenuAt(event.currentTarget, ws)
  }
}
function onWorkspaceMenuSelect(key) {
  const chosen = workspaceMenu.select(key)
  if (chosen?.key === 'fork') forkActions.startFork(chosen.workspace)
  if (chosen?.key === 'merge') forkActions.startMerge(chosen.workspace)
}
</script>

<template>
  <div class="space-y-0.5">
    <!-- Each workspace heads a tree: its own current task, then each fork with
         its own, hung on a rail. A task opens the task. The row's menu (right-click, its ⋯ button, or Shift+F10) forks a
         workspace, or merges a fork back. -->
    <div v-for="group in workspaceGroups" :key="group.workspace.id" class="pb-1" data-test="sidebar-group">
      <div v-for="ws in [group.workspace]" :key="ws.id" class="relative group/row" data-test="sidebar-workspace">
        <router-link :to="workspacePath(ws)"
            @mouseenter="showTooltip($event, ws.name)" @mouseleave="hideTooltip"
            @contextmenu.prevent.stop="openWorkspaceMenu($event, ws)"
            @keydown="onWorkspaceRowKeydown($event, ws)"
            class="flex items-center gap-2 min-h-7 py-1 px-1.5 text-xs transition-all duration-150 rounded-md"
            :class="isOpen(ws) && !isTaskOpen(ws) ? ROW_OPEN : [ROW, 'font-medium text-gray-800 dark:text-zinc-200']">
          <span class="relative size-5 shrink-0 rounded-full flex items-center justify-center bg-white dark:bg-zinc-800 border border-gray-200 dark:border-zinc-700">
            <AgentLogo v-if="ws.agentClient?.name" :name="ws.agentClient.name" :size="12" :class="ws.agentConnected ? '' : 'grayscale opacity-60'" />
            <svg v-else class="size-3 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="WORKSPACE_ICON" /></svg>
            <span class="absolute -right-0.5 -bottom-0.5 size-1.5 rounded-full ring-2 ring-white md:ring-zinc-100 dark:ring-zinc-950"
                  :class="dotOf(ws).dot" :title="dotOf(ws).label"
                  :data-test="activityOf(ws).tone ? 'sidebar-activity' : undefined"></span>
          </span>
          <span class="flex-1 min-w-0">
            <span class="block truncate leading-4">{{ toKebabCase(ws.name) }}</span>
            <span v-if="group.forks.length" data-test="sidebar-working" class="block truncate text-[10.5px] leading-[14px] font-normal"
                  :class="workingIn(group) ? 'text-green-700 dark:text-green-400' : 'text-gray-500 dark:text-zinc-500'">{{ workingIn(group) }} of {{ group.forks.length + 1 }} working</span>
          </span>
          <span v-if="activityOf(ws).queued" data-test="sidebar-queued"
                :title="`${activityOf(ws).queued} queued for the agent`"
                :class="[COUNT_BADGE, 'shrink-0 max-md:mr-5 md:group-hover/row:opacity-0']">{{ activityOf(ws).queued }}</span>
          <button v-if="group.forks.length > 0" type="button"
                  @click.prevent.stop="toggleGroup(ws.id)"
                  :aria-expanded="!isGroupCollapsed(ws.id)"
                  :aria-label="isGroupCollapsed(ws.id) ? `Show ${group.forks.length} forks` : 'Hide forks'"
                  :title="isGroupCollapsed(ws.id) ? `Show ${group.forks.length} forks` : 'Hide forks'"
                  class="shrink-0 -my-1 p-[3px] rounded text-gray-400 dark:text-zinc-500 hover:text-gray-900 dark:hover:text-zinc-50">
            <svg class="w-3 h-3 transition-transform" :class="isGroupCollapsed(ws.id) ? '-rotate-90' : ''" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
          </button>
        </router-link>
        <button v-if="workspaceMenuItems(ws, workspaces).length > 0" type="button"
                @click.stop="openWorkspaceMenuAt($event.currentTarget, ws)"
                :aria-label="`${ws.name} actions`" title="Actions" :class="[MENU_BUTTON, group.forks.length ? 'right-[26px]' : 'right-1']">
          <svg class="w-3.5 h-3.5" fill="currentColor" viewBox="0 0 24 24"><circle cx="5" cy="12" r="1.75" /><circle cx="12" cy="12" r="1.75" /><circle cx="19" cy="12" r="1.75" /></svg>
        </button>
      </div>

      <div v-for="(row, i) in rowsOf(group)" :key="row.ws.id" class="relative group/row pl-[30px]"
           :data-test="row.fork ? 'sidebar-fork' : 'sidebar-own-task'">
        <!-- The rail: an elbow into each row, carried on past every row but the last. -->
        <span class="absolute left-4 w-2.5 border-l border-b rounded-bl-md border-gray-300 dark:border-zinc-700" :class="i === 0 ? '-top-1 h-[calc(50%+4px)]' : 'top-0 h-1/2'" aria-hidden="true"></span>
        <span v-if="i < rowsOf(group).length - 1" class="absolute left-4 inset-y-0 border-l border-gray-300 dark:border-zinc-700" aria-hidden="true"></span>
        <div class="flex items-center h-7 pr-12 md:pr-7 rounded-md text-xs transition-all duration-150"
             :class="(row.fork ? isOpen(row.ws) : isTaskOpen(row.ws)) ? ROW_OPEN : [ROW, 'text-gray-500 dark:text-zinc-400']"
             @contextmenu.prevent.stop="openWorkspaceMenu($event, row.ws)">
          <!-- The agent's icon opens the workspace; its name is there to read
               only where there is no task to name. -->
          <router-link :to="workspacePath(row.ws)" :title="row.ws.name" :aria-label="`Open ${row.ws.name}`"
              @keydown="onWorkspaceRowKeydown($event, row.ws)"
              class="flex items-center gap-1.5 h-full pl-1" :class="currentOf(row.ws) ? 'shrink-0' : 'flex-1 min-w-0'">
            <span class="size-[18px] shrink-0 rounded-full flex items-center justify-center bg-white dark:bg-zinc-800 border border-gray-200 dark:border-zinc-700">
              <AgentLogo v-if="row.ws.agentClient?.name" :name="row.ws.agentClient.name" :size="10" :class="row.ws.agentConnected ? '' : 'grayscale opacity-60'" />
              <svg v-else-if="!row.fork" class="size-2.5 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="WORKSPACE_ICON" /></svg>
              <ForkIcon v-else class="size-2.5 text-gray-400 dark:text-zinc-500" />
            </span>
            <span v-if="!currentOf(row.ws)" class="truncate text-gray-400 dark:text-zinc-500">{{ forkShortName(row.ws, group.workspace) }}</span>
          </router-link>
          <router-link v-if="currentOf(row.ws)" :to="taskPath(row.ws)" :title="currentOf(row.ws).title" data-test="sidebar-task"
              class="flex-1 min-w-0 h-full flex items-center pl-1.5 hover:text-gray-900 dark:hover:text-zinc-50">
            <span class="truncate">{{ currentOf(row.ws).title }}</span>
          </router-link>
          <span v-if="row.fork && activityOf(row.ws).queued" data-test="sidebar-queued"
                :title="`${activityOf(row.ws).queued} queued for the agent`"
                :class="[COUNT_BADGE, 'shrink-0 ml-1']">{{ activityOf(row.ws).queued }}</span>
        </div>
        <span class="absolute right-[26px] md:right-2 top-1/2 -translate-y-1/2 size-3.5 pointer-events-none transition-opacity"
              :class="workspaceMenuItems(row.ws, workspaces).length > 0 && 'md:group-hover/row:opacity-0'">
          <SidebarTaskMark :tone="markOf(row.ws)" />
        </span>
        <button v-if="row.fork && workspaceMenuItems(row.ws, workspaces).length > 0" type="button"
                @click.stop="openWorkspaceMenuAt($event.currentTarget, row.ws)"
                :aria-label="`${row.ws.name} actions`" title="Actions" :class="[MENU_BUTTON, 'right-1']">
          <svg class="w-3.5 h-3.5" fill="currentColor" viewBox="0 0 24 24"><circle cx="5" cy="12" r="1.75" /><circle cx="12" cy="12" r="1.75" /><circle cx="19" cy="12" r="1.75" /></svg>
        </button>
      </div>
    </div>
    <!-- A sidebar workspace's menu, and what its items open. -->
    <ContextMenu :show="workspaceMenu.menu.value.show" :x="workspaceMenu.menu.value.x" :y="workspaceMenu.menu.value.y"
                 :items="workspaceMenu.items.value" :autofocus="workspaceMenu.menu.value.keyboard"
                 @close="workspaceMenu.close()" @select="onWorkspaceMenuSelect" />
    <!-- To the body: the sidebar is transformed, and a fixed overlay inside
         it would be laid out in the sidebar instead of the window. -->
    <Teleport to="body">
    <ForkNameModal :show="!!forkActions.state.forking" :parent-name="forkActions.state.forking?.name ?? ''"
                   v-model="forkActions.state.forkName" :busy="forkActions.state.busy"
                   @close="forkActions.cancelFork()" @confirm="forkActions.confirmFork($event)" />
    <MergeForkModal :fork="forkActions.state.merging" :parent-name="parentName(forkActions.state.merging, workspaces)"
                    :busy="forkActions.state.busy"
                    @close="forkActions.cancelMerge()" @confirm="forkActions.confirmMerge($event)" />
    </Teleport>
  </div>
</template>

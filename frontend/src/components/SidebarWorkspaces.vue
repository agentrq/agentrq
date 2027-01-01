<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  The sidebar's workspaces: each one with its current task and its forks', and
  the row menu that forks a workspace or merges its forks back. Its own component
  so the shell stays about the shell, and so this can be mounted by itself.
-->
<script setup>
import { computed, ref } from 'vue'
import { recordTelemetry, TELEMETRY_UI_OVERVIEW_TASK_OPEN } from '../api'
import { WORKSPACE_ICON } from '../utils/icons'
import { useRoute, useRouter } from 'vue-router'
import AgentLogo from './AgentLogo.vue'
import ContextMenu from './ContextMenu.vue'
import ForkIcon from './ForkIcon.vue'
import ForkNameModal from './ForkNameModal.vue'
import MergeForkModal from './MergeForkModal.vue'
import MergeForksModal from './MergeForksModal.vue'
import SidebarArchived from './SidebarArchived.vue'
import SidebarTaskRow from './SidebarTaskRow.vue'
import SidebarWorkspaceRow from './SidebarWorkspaceRow.vue'
import { forkShortName, isFork, listWorkspaceId, onlineFirst, parentName, useForkActions, workspaceTree } from '../composables/useWorkspaceForks'
import { useWorkspaceContextMenu, workspaceMenuItems } from '../composables/useWorkspaceContextMenu'
import { useWorkspaceTerminal } from '../composables/useWorkspaceTerminal'
import { useWorkspaceStore } from '../stores/workspaceStore'
import { SIDEBAR_ROW_BUTTON } from '../utils/formStyles'
import { useFoldedRows } from '../composables/useFoldedRows'
import { useToasts } from '../composables/useToasts'
import { useFormat } from '../composables/useFormat'
import { currentTask, nextOrLastTask, sidebarActivity, workspaceDot } from '../composables/useWorkspaceOverview'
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
// A fork's tasks are on its parent's list; its own page starts its agent.
const workspacePath = (ws) => (isFork(ws) && !ws.agentConnected
  ? `/workspaces/${ws.id}`
  : `/workspaces/${listWorkspaceId(ws)}${opensBoard.value ? '/board' : ''}`)
const currentOf = (ws) => currentTask(props.overview.get(ws.id)?.tasks)
// The task a row names: the current one, else a fork's next, else its last.
const shownOf = (ws) => currentOf(ws) ?? (isFork(ws) ? nextOrLastTask(props.overview.get(ws.id)?.tasks) : null)
const taskPath = (ws) => `/workspaces/${ws.id}/tasks/${shownOf(ws).id}`
const isOpen = (ws) => route.path.startsWith(`/workspaces/${ws.id}`)
const isTaskOpen = (ws) => !!currentOf(ws) && route.path === taskPath(ws)
const activityOf = (ws) => sidebarActivity(props.overview.get(ws.id)?.counts, ws.agentConnected)
const dotOf = (ws) => workspaceDot(props.overview.get(ws.id)?.counts, ws.agentConnected, ws.agentAsking === true)

// A row's mark: what waits on the person first, then how the task it names
// stands, an ongoing one whose agent is away apart from a running one.
function markOf(ws) {
  if (ws.agentAsking === true || activityOf(ws).tone === 'pending') return 'pending'
  const status = shownOf(ws)?.status
  return status === 'ongoing' && !ws.agentConnected ? 'stalled' : status ?? 'idle'
}

// The rows under a workspace: its own task when it has one, then its forks.
const rowsOf = (group) => [
  ...(currentOf(group.workspace) ? [{ ws: group.workspace, fork: false }] : []),
  ...(isFolded(group.workspace.id) ? [] : group.forks.map((ws) => ({ ws, fork: true }))),
]
function noteOpened(ws) {
  if (shownOf(ws)) recordTelemetry(TELEMETRY_UI_OVERVIEW_TASK_OPEN, ws.id)
}
// As many as have a turning arc: one waiting on the person is not at work.
const workingIn = (group) => [group.workspace, ...group.forks].filter((ws) => markOf(ws) === 'ongoing').length

// Forks nested under their parent, the online ones first, and which parents have them folded away.
const workspaceGroups = computed(() => onlineFirst(workspaceTree(workspaces.value)))
const { isFolded, toggleFold } = useFoldedRows()

// The row menu. Opening it re-reads the list, so a fork's Merge is enabled by
// the task that finished a moment ago rather than by the last page load.
const workspaceMenu = useWorkspaceContextMenu({
  workspaces: () => workspaces.value,
  terminal: () => ({ to: forkTerminal.to.value, loading: forkTerminal.loading.value }),
  onOpen: () => workspaceStore.fetchWorkspaces(),
})
// The terminal of the fork whose menu is open. A fork has no page with a header
// to offer it in, unless one of its tasks is open.
const forkTerminal = useWorkspaceTerminal({
  workspaceId: computed(() => {
    const { show, workspace } = workspaceMenu.menu.value
    return show && isFork(workspace) ? workspace.id : null
  }),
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
  if (chosen?.key === 'terminal') router.push(forkTerminal.to.value)
  // A fork's own page starts its agent; its row opens its task instead.
  if (chosen?.key === 'startAgent') router.push(`/workspaces/${chosen.workspace.id}`)
  if (chosen?.key === 'merge') forkActions.startMerge(chosen.workspace)
  if (chosen?.key === 'mergeForks') forkActions.startMergeForks(chosen.workspace)
  // A fork's tasks are its parent's list's, so the parent's form, on that fork.
  if (chosen?.key === 'newTask') router.push({ path: `/workspaces/${listWorkspaceId(chosen.workspace)}/tasks/new`, query: { fork: chosen.workspace.id } })
}
</script>

<template>
  <div class="space-y-0.5">
    <!-- Each workspace heads a tree: its own current task, then each fork with
         its own, its next or its last, hung on a rail. A task opens the task. The row's menu (right-click, its ⋯ button, or Shift+F10) forks a
         workspace, or gives a fork a new task, opens its terminal, starts its agent or merges it back. -->
    <div v-for="group in workspaceGroups" :key="group.workspace.id" class="pb-1" data-test="sidebar-group">
      <SidebarWorkspaceRow v-for="ws in [group.workspace]" :key="ws.id" data-test="sidebar-workspace" :to="workspacePath(ws)" :name="toKebabCase(ws.name)"
          :open="isOpen(ws) && !isTaskOpen(ws)" :working="workingIn(group)" :of="group.forks.length + 1" :queued="activityOf(ws).queued"
          :rows="group.forks.length ? 'forks' : ''" :folded="isFolded(ws.id)" @fold="toggleFold(ws.id)"
          @mouseenter="showTooltip($event, ws.name)" @mouseleave="hideTooltip"
          @contextmenu.prevent.stop="openWorkspaceMenu($event, ws)" @keydown="onWorkspaceRowKeydown($event, ws)">
        <template #icon>
          <AgentLogo v-if="ws.agentClient?.name" :name="ws.agentClient.name" :size="12" :class="ws.agentConnected ? '' : 'grayscale opacity-60'" />
          <svg v-else class="size-3 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="WORKSPACE_ICON" /></svg>
          <span class="absolute -right-0.5 -bottom-0.5 size-1.5 rounded-full ring-2 ring-white md:ring-zinc-100 dark:ring-zinc-950"
                :class="dotOf(ws).dot" :title="dotOf(ws).label"
                :data-test="activityOf(ws).tone ? 'sidebar-activity' : undefined"></span>
        </template>
        <template v-if="workspaceMenuItems(ws, workspaces).length > 0" #menu>
          <button type="button" @click.stop="openWorkspaceMenuAt($event.currentTarget, ws)"
                  :aria-label="`${ws.name} actions`" title="Actions" :class="[SIDEBAR_ROW_BUTTON, group.forks.length ? 'right-[26px]' : 'right-1']">
            <svg class="w-3.5 h-3.5" fill="currentColor" viewBox="0 0 24 24"><circle cx="5" cy="12" r="1.75" /><circle cx="12" cy="12" r="1.75" /><circle cx="19" cy="12" r="1.75" /></svg>
          </button>
        </template>
      </SidebarWorkspaceRow>

      <SidebarTaskRow v-for="(row, i) in rowsOf(group)" :key="row.ws.id" :data-test="row.fork ? 'sidebar-fork' : 'sidebar-own-task'"
          :to="shownOf(row.ws) ? taskPath(row.ws) : workspacePath(row.ws)" :task="shownOf(row.ws)?.title" :label="forkShortName(row.ws, group.workspace)" :name="row.ws.name"
          :tone="markOf(row.ws)" :open="row.fork ? isOpen(row.ws) : isTaskOpen(row.ws)" :first="i === 0" :last="i === rowsOf(group).length - 1"
          :queued="row.fork ? activityOf(row.ws).queued : 0" @click="noteOpened(row.ws)"
          @contextmenu.prevent.stop="openWorkspaceMenu($event, row.ws)" @keydown="onWorkspaceRowKeydown($event, row.ws)">
        <template #icon>
          <AgentLogo v-if="row.ws.agentClient?.name" :name="row.ws.agentClient.name" :size="10" :class="row.ws.agentConnected ? '' : 'grayscale opacity-60'" />
          <svg v-else-if="!row.fork" class="size-2.5 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="WORKSPACE_ICON" /></svg>
          <ForkIcon v-else class="size-2.5 text-gray-400 dark:text-zinc-500" />
        </template>
        <template v-if="row.fork && workspaceMenuItems(row.ws, workspaces).length > 0" #menu>
          <button type="button" @click.stop="openWorkspaceMenuAt($event.currentTarget, row.ws)"
                  :aria-label="`${row.ws.name} actions`" title="Actions" :class="[SIDEBAR_ROW_BUTTON, 'right-1']">
            <svg class="w-3.5 h-3.5" fill="currentColor" viewBox="0 0 24 24"><circle cx="5" cy="12" r="1.75" /><circle cx="12" cy="12" r="1.75" /><circle cx="19" cy="12" r="1.75" /></svg>
          </button>
        </template>
      </SidebarTaskRow>
    </div>
    <SidebarArchived v-if="workspaceStore.hasArchived" />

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
    <MergeForksModal :merging="forkActions.state.mergingForks" :busy="forkActions.state.busy"
                     @close="forkActions.cancelMergeForks()" @confirm="forkActions.confirmMergeForks($event)" />
    </Teleport>
  </div>
</template>

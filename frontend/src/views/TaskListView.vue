<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <!-- Laid out by its own width, not the window's (useNarrowLayout): beside
       the desktop side panel it is a phone's width, and shows what a phone
       does. `@min-[40rem]:`, `@min-[48rem]:` and `@min-[64rem]:` are `sm:`,
       `md:` and `lg:` measured against this element. -->
  <div ref="layoutRef" class="@container flex flex-col h-full w-full bg-transparent">
    <DeleteModal
      :show="!!taskToDelete"
      :taskTitle="taskToDelete?.title || ''"
      title="Delete Task"
      @close="taskToDelete = null"
      @confirm="onDeleteConfirm"
    />

    <MoveTaskModal
      :show="!!taskToMove"
      :taskTitle="taskToMove?.title || ''"
      :currentWorkspaceId="taskToMove?.workspaceId"
      @close="taskToMove = null"
      @confirm="onMoveConfirm"
    />

    <ContextMenu
      :show="contextMenu.show"
      :x="contextMenu.x"
      :y="contextMenu.y"
      :items="contextMenuItems"
      @close="closeContextMenu"
      @select="onContextMenuSelect"
    />

    <ExtensionViewPanel v-if="extensions.panel.value" :view="extensions.panel.value" :values="extensions.values"
                       @action="onExtensionAction" @input="extensions.setValue"
                       @submit="extensions.submit" @close="extensions.dismiss" />

    <!-- Global Header, not over an open task, as on a workspace's page. -->
    <!-- A page mode's title stands above its controls on a phone, as a
         workspace's does: they are too many to share its line. -->
    <div class="w-full px-4 py-2 mb-6 shrink-0 flex justify-between"
         :class="[inMode ? 'flex-col @min-[40rem]:flex-row @min-[40rem]:items-start gap-3 @min-[40rem]:gap-4' : 'flex-row items-start gap-4', { hidden: selectedTaskId }]">
      <div class="flex flex-col min-w-0 flex-1">
        <!-- A page mode's list may be titled by its own, as a team
             workspace's is by its name, as a workspace's own page is, with no
             agent dot: its members' agents are many. -->
        <h1 class="text-lg @min-[48rem]:text-2xl font-black text-gray-800 dark:text-zinc-200 truncate leading-tight" :class="{ 'tracking-tight': modeTitle }">{{ modeTitle || title }}</h1>
      </div>

      <!-- A page mode's controls stand where the list's own do. -->
      <component :is="mode.parts.actions" v-if="mode" />

      <!-- Filters Segment Control (Top Right) -->
      <div v-else class="flex items-center gap-2">
        <!-- Mobile Search Button -->
        <ToolbarIconButton icon="search" label="Search Tasks" @click="openSearch" class="@min-[48rem]:hidden" />

        <!-- Filters Toggle (Mobile) -->
        <ToolbarIconButton icon="filters" label="Filters" :pressed="showMobileFilters" @click="showMobileFilters = !showMobileFilters" class="@min-[48rem]:hidden" />

        <TaskViewSwitcher v-if="showMobileFilters || !isMobile"
             @navigate="isMobile && (showMobileFilters = false)"
             :class="[showMobileFilters ? 'fixed top-[70px] right-4 z-50 flex shadow-xl border-gray-900 dark:border-white animate-in fade-in slide-in-from-top-2' : 'hidden @min-[48rem]:flex']" />
        <ToolbarDivider />
        <NewTaskButton />
      </div>
    </div>


    <!-- The list or the open task, never both, as on a workspace's page. -->
    <div class="flex flex-col flex-1 min-h-0 w-full bg-transparent">
      <div v-show="!selectedTaskId" data-test="task-list" class="w-full flex-1 flex flex-col min-h-0 bg-transparent">
        
        <!-- Task List -->
        <div v-if="loading" class="flex-1 overflow-y-auto custom-scrollbar min-h-0 px-2 pb-20 relative flex items-center justify-center">
          <LoadingState :label="waiting ? SERVER_AWAY : 'Loading tasks…'" />
        </div>
        
        <!-- A page mode with nothing to show yet, such as a team with
             nothing shared: its own words on how it fills up. -->
        <component :is="mode.parts.empty" v-else-if="modeIsEmpty" :mode-key="modeKey" />

        <div v-else class="space-y-4 pb-20 @min-[48rem]:pb-0 overflow-y-auto custom-scrollbar px-4">
          <ListGroup v-for="grp in shownGroups" :key="grp.id" :label="grp.title" :count="grp.tasks.length" :hint="grp.hint" sticky quiet-fold caps :bare="titledByPage(grp)" class="-mx-2"
                     :folded="isFolded(grp.id)" @update:folded="toggleFold(grp.id)">
            <template v-if="grp.tone" #icon><span class="size-5 shrink-0 flex items-center"><SidebarTaskMark :tone="grp.tone" /></span></template>
            <template v-for="(part, n) in partsOf(grp)" :key="part.id">
              <!-- In a section of several workspaces: whose the tasks under it are. -->
              <div v-if="!ofOneWorkspace" class="group/ws flex items-center gap-2 h-7 min-w-0 px-2 text-xs font-medium text-gray-600 dark:text-zinc-300" :class="n > 0 && 'mt-1'" data-test="section-workspace">
                <span class="size-5 shrink-0 flex items-center">
                  <!-- Not an agent's: each of its forks may run another. -->
                  <svg class="size-4 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="WORKSPACE_ICON" /></svg>
                </span>
                <span class="min-w-0 truncate [text-box:trim-both_cap_alphabetic] py-1 -my-1">{{ part.workspace?.name || getWorkspaceName(part.id) }}</span>
                <button v-if="part.workspace && !inMode && !part.workspace.archivedAt" type="button" :title="`New task in ${part.workspace.name}`" :aria-label="`New task in ${part.workspace.name}`" @click="router.push(`/workspaces/${part.id}/tasks/new`)" data-test="group-new-task"
                        class="ml-auto -mr-1.5 shrink-0 p-1.5 rounded-md pointer-fine:opacity-0 group-hover/ws:opacity-100 focus-visible:opacity-100 text-gray-400 dark:text-zinc-500 hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-100 dark:hover:bg-zinc-800">
                  <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M12 5v14M5 12h14" /></svg>
                </button>
              </div>
              <WorkspaceTaskRow v-for="task in part.tasks" :key="task.id" :task="task" :narrow="isMobile" :fork="forkName(task.workspaceId)" :forks="!inMode && !!part.forks?.length"
                                :owner="inMode ? task.owner : null"
                                :actions="readOnly ? [] : swipeActions(task, isArchived(task), { reorder: canReorder(grp, part, task) })"
                                @open="openTask(task)" @menu="openContextMenu($event, task)" @action="(key) => onSwipeAction(key, part.tasks, task)">
                <template v-if="filterType === 'pending' && !readOnly && isAgentConnected(task.workspaceId) && asksToRun(task)" #answer>
                  <PermissionAnswer :task="task" name="list" named @allow="handleAction(task, 'allow')" @deny="handleAction(task, 'deny')" @open="openTask(task)" />
                </template>
                <template v-else-if="filterType === 'pending' && !readOnly && isAgentConnected(task.workspaceId)" #quick>
                  <AnswerIcons :card="String(task.id)" name="list" :allow="requiresAllowDeny(task) ? 'Assign to agent' : ''" :deny="requiresAllowDeny(task)" @allow="handleAction(task, 'allow')" @deny="handleAction(task, 'deny')" @open="openTask(task)" />
                </template>
              </WorkspaceTaskRow>
            </template>
          </ListGroup>

          <p v-if="!shownGroups.length" class="py-16 text-center text-xs text-gray-500 dark:text-zinc-400" data-test="task-list-empty">{{ emptyStateLabel }}</p>

          <LoadMoreButton v-if="hasMore && tasks.length > 0" :loading="loadingMore" @click="loadMore" />
        </div>
        </div>
      

      <div v-if="selectedTaskId" class="flex-1 min-h-0 min-w-0 flex flex-col bg-transparent">
        <router-view />
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, watch, onMounted, onUnmounted } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { fetchGlobalTasks, updateTaskAssignee, updateTaskStatus, updateTaskOrder, deleteTask, moveTask, respondToTask } from '../api';
import { moveNotice } from '../utils/moveNotice';
import AnswerIcons from '../components/AnswerIcons.vue';
import PermissionAnswer from '../components/PermissionAnswer.vue';
import { answerPendingPermission, pendingCard } from '../composables/usePendingPermission';
import { useToasts } from '../composables/useToasts';
import { useCron } from '../composables/useCron';
import { forkShortName, isFork } from '../composables/useWorkspaceForks';
import { buildTaskGroups, groupByDay, groupByNeed, groupByWorkspace } from '../composables/useTaskGroups';
import { orderForStep } from '../composables/useKanbanOrder';
import { listedAs } from '../composables/useTaskStatusStyle';
import { useEventBus } from '../useEventBus';
import { useStreamReconnect } from '../composables/useStreamReconnect';
import { useWorkspaceStore } from '../stores/workspaceStore';
import { useViewport } from '../composables/useViewport';
import { useNarrowLayout } from '../composables/useNarrowLayout';
import LoadingState from '../components/LoadingState.vue';
import { SERVER_AWAY, useServerWait } from '../composables/useServerWait';
import ListGroup from '../components/ListGroup.vue';
import LoadMoreButton from '../components/LoadMoreButton.vue';
import DeleteModal from '../components/DeleteModal.vue';
import MoveTaskModal from '../components/MoveTaskModal.vue';
import ContextMenu from '../components/ContextMenu.vue';
import ExtensionViewPanel from '../components/ExtensionViewPanel.vue';
import NewTaskButton from '../components/NewTaskButton.vue';
import { canEditTask, canDeleteTask, canMoveTask, swipeActions, taskEditPath, withoutTask } from '../composables/useTaskRowActions';
import SidebarTaskMark from '../components/SidebarTaskMark.vue';
import WorkspaceTaskRow from '../components/WorkspaceTaskRow.vue';
import { useFoldedRows } from '../composables/useFoldedRows';
import { WORKSPACE_ICON } from '../utils/icons';
import { menuItemsFor, parseSelection } from '../composables/useTaskContextMenu';
import { useExtensionSurfaces } from '../composables/useExtensionSurfaces';
import { cacheTasks, sharedCache } from '../composables/useCachedTasks';
import { readAllCachedTasks, shouldPaintCache } from '../composables/useCachedReads';
import TaskViewSwitcher from '../components/TaskViewSwitcher.vue';
import ToolbarDivider from '../components/ToolbarDivider.vue';
import ToolbarIconButton from '../components/ToolbarIconButton.vue';
import { usePageMode } from '../composables/usePageMode';

const { getNextRunDate } = useCron();
const route = useRoute();
const router = useRouter();
const { notifySuccess, notifyError } = useToasts();
// A phone's layout on a phone, and beside the desktop side panel.
const { isMobile: isMobileWindow } = useViewport();
const layoutRef = ref(null);
const isNarrow = useNarrowLayout(layoutRef);
const isMobile = computed(() => isMobileWindow.value || isNarrow.value);

const tasks = ref([]);

// A page mode (pageModes.js): its tasks, read through it, such as a team's
// shared tasks, read-only, filtered by member and by team workspace.
const pageMode = usePageMode();
const { mode, modeKey, inMode, readOnly, filters: modeFilters, title: modeTitle, link } = pageMode;
const modeWorkspaces = computed(() => pageMode.workspaces());
const modeIsEmpty = computed(() => !!mode.value?.parts?.empty && pageMode.loadedWorkspaces() && modeWorkspaces.value.length === 0);
// Read, never written: the shell keeps the store's agentConnected current from
// the event stream, so the per-row dots below follow an agent coming and going
// instead of freezing at whatever was true when this list was fetched.
const workspaceStore = useWorkspaceStore();
const loading = ref(false);
const loadingMore = ref(false);
const offset = ref(0);
// The most the server answers at once: a group counts only what is loaded.
const limit = 50;
const hasMore = ref(true);
const showMobileFilters = ref(false);

function openSearch() {
  window.dispatchEvent(new CustomEvent('open-command-palette'));
}


// Setup Global Event Bus
const { connect, disconnect, events, isConnected } = useEventBus();
useStreamReconnect(isConnected, () => readAgain());

watch(events, (newEvents) => {
  if (newEvents.length === 0) return;
  // In a page mode, its events and nothing else: yours are not on its list.
  const last = newEvents[newEvents.length - 1];
  const event = pageMode.event(last);
  if (!event) return;

  // Refresh list on relevant task events
  if (['task.created', 'task.updated', 'status.updated', 'task.deleted', 'reply.received', 'respond.ack'].includes(event.type)) {
     // For global list, we refresh to keep it simple
     refresh();
  }
}, { deep: true });

const filterType = computed(() => route.params.filter);

const title = computed(() => {
  const map = {
    active: 'Active Tasks',
    scheduled: 'Scheduled',
    pending: 'Pending on Me',
    notstarted: 'Not Started',
    ongoing: 'Ongoing Tasks',
    completed: 'Completed Tasks'
  };
  return map[filterType.value] || 'Active';
});

const emptyStateLabel = computed(() => {
  switch (filterType.value) {
    case 'active':
      return 'No active tasks found (includes not started and ongoing).';
    case 'notstarted':
      return 'No tasks waiting to start.';
    case 'pending':
      return 'No tasks pending your attention.';
    case 'ongoing':
      return 'No tasks currently in progress.';
    case 'completed':
      return 'No completed tasks found.';
    case 'scheduled':
      return 'No scheduled tasks configured.';
    default:
      return 'No tasks match this category across your workspaces.';
  }
});

const displayGroups = computed(() =>
  buildTaskGroups(tasks.value, filterType.value, { nextRunAt: getNextRunDate })
);

const { isFolded, toggleFold } = useFoldedRows('agentrq:tasksFoldedSections');
const shownGroups = computed(() => (filterType.value === 'completed'
  ? groupByDay(displayGroups.value)
  : groupByNeed(displayGroups.value, (t) => inMode.value || isAgentConnected(t.workspaceId))));

const listedWorkspaces = computed(() => (inMode.value ? modeWorkspaces.value : workspaceStore.workspaces));
const partsOf = (grp) => groupByWorkspace([grp], listedWorkspaces.value);

// The one section of a page that is about nothing else needs no name of its own.
const ONLY_SECTION = { pending: 'needs', notstarted: 'notstarted', scheduled: 'cron' };
const titledByPage = (grp) => shownGroups.value.length === 1 && ONLY_SECTION[filterType.value] === grp.id;

const isArchived = (task) => !!workspaceStore.getWorkspace(task.workspaceId)?.archivedAt;

// The same edit, delete and right-click a workspace's own list offers, so a task
// reached from the sidebar can be handled without first opening its workspace.
const taskToDelete = ref(null);
const taskToMove = ref(null);

// A phone's swipe tray runs the hover row's buttons.
function onSwipeAction(key, groupTasks, task) {
  if (key === 'up' || key === 'down') reorderTask(groupTasks, task, key === 'up' ? -1 : 1);
  else if (key === 'move') taskToMove.value = task;
  else if (key === 'edit') router.push(taskEditPath(task));
  else taskToDelete.value = task;
}

// After a delete or a move the row goes at once, and the selected task's pane
// with it; the event that follows refreshes the list anyway.
const dropTask = (taskId) => {
  tasks.value = withoutTask(tasks.value, taskId);
  if (String(selectedTaskId.value) === String(taskId)) router.push(link(`/tasks/${filterType.value}`));
};

const onDeleteConfirm = async () => {
  const task = taskToDelete.value;
  if (!task) return;
  try {
    await deleteTask(task.workspaceId, task.id);
    dropTask(task.id);
    notifySuccess('Task deleted');
  } catch (err) {
    notifyError('Delete Error: ' + err.message);
  } finally {
    taskToDelete.value = null;
  }
};

const onMoveConfirm = async (destinationWorkspaceId) => {
  const task = taskToMove.value;
  if (!task) return;
  try {
    const moved = await moveTask(task.workspaceId, task.id, destinationWorkspaceId);
    dropTask(task.id);
    notifySuccess(moveNotice(moved));
  } catch (err) {
    notifyError('Move Error: ' + err.message);
  } finally {
    taskToMove.value = null;
  }
};

const contextMenu = ref({ show: false, x: 0, y: 0, task: null });
const extensionItems = ref([]);
const contextMenuItems = computed(() => menuItemsFor(contextMenu.value.task, extensionItems.value));
const extensions = useExtensionSurfaces();

watch(() => extensions.error.value, (reason) => {
  if (reason) notifyError(reason);
});

// Mirrors TaskFeed's: see there for why the extension rows are cleared first
// and why a late answer for an earlier right-click is dropped.
let contextMenuRequest = 0;
const openContextMenu = async (event, task) => {
  if (readOnly.value || isArchived(task)) return;
  contextMenu.value = { show: true, x: event.clientX, y: event.clientY, task };
  extensionItems.value = [];
  const request = (contextMenuRequest += 1);
  const entries = await extensions.entriesFor('task-menu', task);
  if (request === contextMenuRequest) extensionItems.value = entries;
};

const closeContextMenu = () => {
  contextMenu.value = { ...contextMenu.value, show: false };
};

const onContextMenuSelect = (key) => {
  const task = contextMenu.value.task;
  if (!task) return;
  const parsed = parseSelection(key);
  if (parsed.kind === 'extension') {
    extensions.invoke({ owner: parsed.owner, id: parsed.id, surface: 'task-menu' }, task);
    return;
  }
  if (key === 'move') taskToMove.value = task;
};

const onExtensionAction = (action) => {
  const panel = extensions.panel.value;
  const task = contextMenu.value.task;
  if (!panel || !task) return;
  extensions.invoke({ owner: panel.owner, id: panel.id, surface: 'task-menu' }, { ...task, action });
};

const getWorkspaceName = (workspaceId) => (inMode.value
  ? modeWorkspaces.value.find((w) => String(w.id) === String(workspaceId))?.name
  : workspaceStore.getWorkspace(workspaceId)?.name) || '...';
// A mode's page titled by one of its workspaces is that one's: its rows need not say it.
const ofOneWorkspace = computed(() => inMode.value && modeWorkspaces.value.some((w) => w.name === modeTitle.value));
// A fork's task is named by its fork, with the fork mark.
const forkName = (workspaceId) => {
  const ws = inMode.value ? null : workspaceStore.getWorkspace(workspaceId);
  return isFork(ws) ? forkShortName(ws, workspaceStore.getWorkspace(ws.forkOfId)) : '';
};

const isAgentConnected = (workspaceId) => workspaceStore.isAgentConnected(workspaceId);

// A task waiting on the human to hand it over: its Allow assigns it to the agent.
const isHumanNotStarted = (t) => t?.status === 'notstarted' && t?.assignee === 'human';

// Asked by the agent to run something: what, is shown with its Allow.
const asksToRun = (t) => !isHumanNotStarted(t) && !!pendingCard(t);

function requiresAllowDeny(t) {
  if (!t || typeof t !== 'object') return false;
  if (t.messages && t.messages.some(m => m.metadata?.type === 'permission_request' && m.metadata?.status === 'pending')) return true;
  if (t.status === 'notstarted' && t.assignee === 'human' && t.createdBy === 'agent') return true;
  return false;
}

const handleAction = async (task, action) => {
  try {
    if (isHumanNotStarted(task)) {
      if (action === 'allow') {
        // Left not started: the agent gets it from its queue, body and all,
        // as soon as it is free. Set ongoing, it would never be sent.
        await updateTaskAssignee(task.workspaceId, task.id, 'agent');
        notifySuccess('Task assigned to agent');
      } else {
        // Not a status change: the server refuses this one for a task closed
        // since the page last heard of it.
        await respondToTask(task.workspaceId, task.id, 'reject');
        notifySuccess('Task rejected');
      }
      await fetchInitial();
      return;
    }

    await answerPendingPermission(task, action === 'allow' ? 'allow' : 'deny');
    notifySuccess(`Permission ${action === 'allow' ? 'allowed' : 'denied'}`);
    // Refresh the list to remove the acted task
    await fetchInitial();
  } catch (err) {
    notifyError(`Failed to ${action} task: ` + err.message);
  }
};

// Each workspace, a fork too, has a queue of its own.
const queueOf = (list, task) => list.filter((t) => String(t.workspaceId) === String(task.workspaceId));

// A lone task has nowhere to move, so it gets no up/down buttons.
const canReorder = (grp, part, task) => filterType.value === 'notstarted' && grp.id === 'notstarted' && !isArchived(task) && queueOf(part.tasks, task).length > 1;

const reorderTask = async (groupTasks, task, direction) => {
  const newOrder = orderForStep(queueOf(groupTasks, task), task, direction);
  if (newOrder === null) return;

  try {
    await updateTaskOrder(task.workspaceId, task.id, newOrder);
    await fetchInitial();
  } catch (err) {
    notifyError('Reorder Error: ' + err.message);
  }
};

// Every task event starts a refresh, and one piece of activity is a burst of
// them, so refreshes overlap. Only the latest may write the list: an older one
// answering late appended its first page to the newer one's, once per event.
let generation = 0;
let firstPageDue = false;
const { read, abandon, waiting } = useServerWait();

const fetchInitial = async () => {
  abandon();
  const gen = (generation += 1);
  firstPageDue = true;
  // One that waited for the server was dropped above, and never ends itself.
  loadingMore.value = false;
  loading.value = true;
  tasks.value = [];
  offset.value = 0;
  hasMore.value = true;
  
  // Stale first, then true — and before any request, including the one for the
  // workspace list. Reading the cache needs no server round trip, so putting one
  // in front of it would defeat the point.
  // Never in a page mode: the local cache holds your own tasks, not a team's.
  const cached = inMode.value ? [] : await readAllCachedTasks(sharedCache(), { limit });
  if (gen !== generation) return;
  if (shouldPaintCache(tasks.value, cached)) {
    tasks.value = cached;
    loading.value = false;
  }

  try {
    // Only when the shell has not already filled it. This runs again on every
    // task event, and re-fetching a list the store keeps live from the event
    // stream would be a request per event plus a re-render everywhere it is
    // rendered.
    if (inMode.value) {
      if (!pageMode.loadedWorkspaces()) {
        await read(() => pageMode.loadWorkspaces()).catch((err) => { if (pageMode.lost(err)) throw err; });
      }
    } else if (workspaceStore.workspaces.length === 0) await read(() => workspaceStore.fetchWorkspaces({ rethrow: true })).catch(() => {});

    await fetchNext();
  } catch (err) {
    // Removed from the team while looking at it: back to Me (§9).
    if (pageMode.lost(err)) return pageMode.leave();
    console.error('Failed to fetch tasks:', err);
  } finally {
    if (gen === generation) firstPageDue = false;
    loading.value = false;
  }
};

// The list read again under the rows on screen, all the pages that were open:
// every task event asks for it, and a list that empties each time cannot be read.
// One under way is finished first, then run once more: started over each time,
// it would never end while agents are busy. Not `coalesce`: an abandoned read
// never settles, and would hold every later one.
let refreshing = 0;
let refreshDue = false;
const refresh = () => {
  if (refreshing && refreshing === generation) refreshDue = true;
  else readAgain();
};

const readAgain = async () => {
  if (firstPageDue || tasks.value.length === 0) return fetchInitial();
  abandon();
  const gen = refreshing = (generation += 1);
  refreshDue = false;
  loadingMore.value = false;
  const open = tasks.value.length;
  const rows = [];
  let more = true;
  try {
    while (more && rows.length < Math.max(open, 1)) {
      const params = { ...getBackendParams(filterType.value), limit, offset: rows.length };
      const list = () => (inMode.value ? pageMode.listTasks(params) : fetchGlobalTasks(params));
      const page = (await read(list)).tasks || [];
      if (gen !== generation) return;
      rows.push(...page);
      more = page.length === limit;
    }
    tasks.value = rows;
    offset.value = rows.length;
    hasMore.value = more;
    if (!inMode.value) cacheTasks(sharedCache(), rows);
  } catch (err) {
    if (pageMode.lost(err)) return pageMode.leave();
    console.error('Failed to refresh tasks:', err);
  }
  if (gen !== generation) return;
  refreshing = 0;
  if (refreshDue) readAgain();
};

const fetchNext = async () => {
  const params = getBackendParams(filterType.value);
  params.limit = limit;
  params.offset = offset.value;
  
  const gen = generation;
  try {
    const list = () => (inMode.value ? pageMode.listTasks(params) : fetchGlobalTasks(params));
    // A later page has its button to try again with.
    const res = await (params.offset === 0 ? read(list) : list());
    if (gen !== generation) return;
    const newTasks = res.tasks || [];
    
    if (newTasks.length < limit) {
      hasMore.value = false;
    }
    
    // The first page replaces whatever is on screen — which may be the cached
    // rows painted a moment ago — and later pages append to it. Appending the
    // first page would show every cached task twice.
    tasks.value = params.offset === 0 ? newTasks : [...tasks.value, ...newTasks];
    offset.value += newTasks.length;
    // Write-through: the server just told us about these, so the local copy is
    // brought up to date with the same answer the view is rendering.
    if (!inMode.value) cacheTasks(sharedCache(), newTasks);
  } catch (err) {
    if (pageMode.lost(err)) return pageMode.leave();
    console.error('Failed to load more tasks:', err);
  }
};

// Its own flag, not `loading`: that one swaps the whole list for a spinner, so
// a load more used to blank every row already on screen until the page landed.
const loadMore = async () => {
  if (loading.value || loadingMore.value || firstPageDue) return;
  loadingMore.value = true;
  const gen = generation;
  try {
    await fetchNext();
  } finally {
    // The list was read again meanwhile: the flag is a newer load's.
    if (gen === generation) loadingMore.value = false;
  }
};

const getBackendParams = (filter) => {
  if (filter === 'active') return { status: 'ongoing,blocked,notstarted,cron' };
  if (filter === 'scheduled') return { status: 'cron' };
  if (filter === 'pending') return { filter: 'pending_approval' };
  if (filter === 'notstarted') return { status: 'notstarted' };
  if (filter === 'ongoing') return { status: 'ongoing,blocked' };
  if (filter === 'completed') return { status: 'completed,rejected' };
  return { status: 'ongoing,blocked,notstarted' };
};

const selectedTaskId = computed(() => route.params.taskId);

const openTask = (task) => {
  const query = inMode.value ? { ...route.query } : {};
  if (listedAs(task) === 'cron' && !inMode.value) {
    router.push(`/tasks/${filterType.value}/${task.workspaceId}/${task.id}/instances`);
  } else {
    router.push(link({ path: `/tasks/${filterType.value}/${task.workspaceId}/${task.id}`, query }));
  }
};

watch(() => [route.params.filter, modeKey.value, JSON.stringify(modeFilters.value)], (now, before) => {
  if (now.some((v, i) => v !== before[i])) fetchInitial();
});

onMounted(() => {
  fetchInitial();
  connect();
});

onUnmounted(() => {
  disconnect();
});
</script>

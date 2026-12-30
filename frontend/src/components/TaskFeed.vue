<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div class="flex-1 flex flex-col min-h-0 w-full bg-transparent relative">

    <div v-if="isArchived" class="p-3 bg-amber-50 dark:bg-amber-500/10 border-b border-amber-100 dark:border-amber-500/20 flex items-center justify-center gap-2">
      <svg class="w-3.5 h-3.5 text-amber-600 dark:text-amber-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path d="M12 15v2m-6 4h12a2 2 0 002-2v-6a2 2 0 00-2-2H6a2 2 0 00-2 2v6a2 2 0 002 2zm10-10V7a4 4 0 00-8 0v4h8z" /></svg>
      <span class="text-[10px] font-semibold text-amber-900 dark:text-amber-500">Archived Workspace • Read Only</span>
    </div>
    
    <!-- Delete Confirmation Modal -->
    <DeleteModal
      :show="showDeleteModal"
      :taskTitle="taskToDeleteTitle"
      title="Delete Task"
      @close="closeDeleteModal"
      @confirm="onDeleteConfirm"
    />

    <!-- Move Task Modal -->
    <MoveTaskModal
      :show="showMoveModal"
      :taskTitle="taskToMoveTitle"
      :currentWorkspaceId="workspaceId"
      @close="closeMoveModal"
      @confirm="onMoveConfirm"
    />

    <!-- Task Context Menu -->
    <ContextMenu
      :show="contextMenu.show"
      :x="contextMenu.x"
      :y="contextMenu.y"
      :items="contextMenuItems"
      @close="closeContextMenu"
      @select="onContextMenuSelect"
    />

    <SpinUpPopover :spin="spinUp" @done="onSpinUpDone" />

    <ExtensionViewPanel v-if="extensions.panel.value" :view="extensions.panel.value" :values="extensions.values"
                       @action="onExtensionAction" @input="extensions.setValue"
                       @submit="extensions.submit" @close="extensions.dismiss" />

    <!-- Action Bar moved to parent for better layout consistency -->

    <!-- Single List Area -->
    <div class="flex-1 overflow-y-auto pb-20 md:pb-0 custom-scrollbar relative px-4">
      <div class="space-y-6">
        <div v-for="grp in displayGroups" :key="grp.title" class="mb-4 md:last:mb-0">
          <div class="mb-3 flex items-center gap-3">
            <h3 class="text-[10px] font-semibold text-gray-500 dark:text-zinc-400 uppercase tracking-widest">{{ grp.title }}</h3>
            <span :class="COUNT_BADGE">{{ grp.totalCount !== undefined ? grp.totalCount : grp.tasks.length }}</span>
          </div>
          
          <div v-if="grp.tasks.length === 0" class="py-4 px-4 border border-dashed border-gray-200 dark:border-zinc-800 rounded-xl text-[11px] text-gray-500 dark:text-zinc-500 font-medium">
            {{ waiting ? SERVER_AWAY : `No ${grp.title.toLowerCase()} tasks found.` }}
          </div>

          <div v-else :class="wide ? '' : 'space-y-2'">
            <!-- On a phone the hover buttons sit behind the row, a swipe left away. -->
            <TaskSwipeRow v-for="(t, idx) in grp.tasks" :key="t.id" :row-key="t.id" :enabled="narrow"
                          :actions="swipeActions(t, isArchived, { reorder: canReorder(grp, t), spinUp: canSpinUp(t, currentWorkspace) })"
                          @action="(key, e) => onSwipeAction(key, e, t)"
                          :class="wide ? '-mx-3 rounded-md' : '-mx-4 @min-[48rem]:mx-0 mb-1 rounded-xl'">
            <div @click="openTask(t)"
                 @contextmenu.prevent.stop="openContextMenu($event, t)"
                 :class="[ wide ? 'flex flex-wrap items-center gap-x-3 min-h-10 px-3 py-1.5 rounded-md' : 'p-4 border-b border-gray-50 dark:border-zinc-800/50 rounded-xl', 'cursor-pointer group relative', String(selectedTaskId) === String(t.id) ? 'bg-white dark:bg-zinc-800 border-gray-100 dark:border-zinc-800 z-10' : 'bg-transparent hover:bg-gray-50 dark:hover:bg-zinc-800/50 ' ]">
              
              <div v-if="String(selectedTaskId) === String(t.id)" class="absolute left-0 top-4 bottom-4 w-1 bg-black dark:bg-white rounded-full"></div>
              
              <div :class="wide ? 'contents' : 'flex items-center justify-between mb-2'">
                <div class="flex items-center gap-2">
                  <div class="w-1.5 h-1.5 rounded-full" :class="taskDotClass(t)"></div>
                  <span :class="wide && 'w-12 text-center'" class="text-[10px] font-medium text-gray-500 dark:text-zinc-400 bg-gray-50 dark:bg-zinc-800/50 px-1.5 py-0.5 rounded uppercase tracking-tight group-hover:bg-gray-100 dark:group-hover:bg-zinc-700 group-hover:text-black dark:group-hover:text-white transition-colors">{{ t.assignee === 'agent' ? 'Agent' : 'Human' }}</span>
                </div>
                <div class="flex items-center gap-2" :class="wide && 'order-3'">
                   <!-- Action Menu: hover on desktop, a swipe away on a phone -->
                   <div v-if="!narrow" :class="wide ? 'hidden group-hover:flex' : 'flex opacity-0 group-hover:opacity-100'" class="items-center gap-1 mr-2 transition-opacity duration-150">
                      <!-- Task Reordering -->
                      <template v-if="canReorder(grp, t)">
                        <button @click.stop="reorderTask(t, -1)" class="text-gray-500 hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-100 dark:hover:bg-zinc-700 p-1 rounded-sm transition-all" title="Move Up">
                          <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="3"><path stroke-linecap="round" stroke-linejoin="round" d="M5 15l7-7 7 7" /></svg>
                        </button>
                        <button @click.stop="reorderTask(t, 1)" class="text-gray-500 hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-100 dark:hover:bg-zinc-700 p-1 rounded-sm transition-all" title="Move Down">
                          <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="3"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
                        </button>
                      </template>

                      <button v-if="canSpinUp(t, currentWorkspace)" @click.stop="openSpinUp($event, t)" class="text-gray-500 hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-100 dark:hover:bg-zinc-700 p-1 rounded-sm transition-all" title="Spin up in a fork">
                        <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M13 10V3L4 14h7v7l9-11h-7z" /></svg>
                      </button>
                      <button v-if="canMoveTask(t, isArchived)" @click.stop="triggerMove(t)" class="text-gray-500 hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-100 dark:hover:bg-zinc-700 p-1 rounded-sm transition-all" title="Move Task">
                        <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M7.5 21L3 16.5m0 0L7.5 12M3 16.5h13.5m0-13.5L21 7.5m0 0L16.5 12M21 7.5H7.5" /></svg>
                      </button>
                      <button v-if="canEditTask(t, isArchived)" @click.stop="triggerEdit(t)" class="text-gray-500 hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-100 dark:hover:bg-zinc-700 p-1 rounded-sm transition-all" title="Edit Task">
                        <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M11 5H6a2 2 0 00-2 2v11a2 2 0 002 2h11a2 2 0 002-2v-5m-1.414-9.414a2 2 0 112.828 2.828L11.828 15H9v-2.828l8.586-8.586z" /></svg>
                      </button>
                      <button v-if="canDeleteTask(t, isArchived)" @click.stop="triggerDelete(t)" class="text-gray-500 hover:text-red-500 hover:bg-red-50 dark:hover:bg-red-500/10 p-1 rounded-sm transition-all" title="Delete Task">
                        <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" /></svg>
                      </button>
                   </div>
                   <span :class="wide && 'w-14 text-right'" class="text-[10px] text-gray-500 dark:text-zinc-400 font-medium uppercase tracking-wider tabular-nums shrink-0">
                     {{ t.status === 'cron' ? formatDate(t.createdAt) : formatTime(t.createdAt) }}
                   </span>
                </div>
              </div>

              <h3 :class="[ wide && 'order-1 flex-1 min-w-0', 'text-[13px] leading-relaxed truncate transition-colors font-medium', 
                             String(selectedTaskId) === String(t.id) ? 'text-gray-800 dark:text-zinc-200' : 
                             t.status === 'completed' ? 'text-gray-500 dark:text-zinc-500' : 
                             'text-gray-700 dark:text-zinc-200 group-hover:text-black dark:group-hover:text-white' ]">
                {{ t.title }}
              </h3>

              <!-- Quick actions for Pending -->
              <div v-if="grp.title === 'Action Required' && requiresAllowDeny(t)" :class="wide ? 'order-2' : 'mt-3'" @click.stop>
                <PermissionAnswer v-if="isAgentConnected && asksToRun(t)" :task="t" name="feed" @allow="handleAction(t, 'allow')" @deny="handleAction(t, 'deny')" @open="openTask(t)" />
                <div v-settled="t.id" class="flex flex-wrap gap-2" v-else-if="isAgentConnected">
                  <button @click="handleAction(t, 'allow')" data-test="feed-allow" :class="CHAT_PRIMARY_BUTTON">
                    Assign to agent
                  </button>
                  <button @click="handleAction(t, 'deny')" :class="CHAT_DANGER_BUTTON">
                    Deny
                  </button>
                </div>
              </div>

              <WaitingOnLabel :task="t" :class="wide ? 'order-2' : 'mt-2'" />

              <div v-if="t.status === 'cron' && t.cronSchedule" :class="wide ? 'order-2' : 'mt-2'" class="flex items-center gap-1.5 text-[9px] text-gray-500 dark:text-zinc-500 font-medium uppercase tracking-tight">
                <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M12 8v4l3 3m6-3a9 9 0 11-18 0 9 9 0 0118 0z" /></svg>
                <span>{{ getNextRunLabel(t.cronSchedule, t.missedAt) }}</span>
              </div>
              <div v-else-if="t.status === 'paused'" data-test="task-paused" :class="wide ? 'order-2' : 'mt-2'" class="text-[9px] text-orange-600 dark:text-orange-400 font-medium uppercase tracking-tight">{{ PAUSED_LABEL }}</div>
            </div>
            </TaskSwipeRow>
          </div>

          <LoadMoreButton v-if="grp.hasMore" class="mt-2"
                          :loading="loadingMore === grp.category"
                          @click="loadMoreGroup(grp.category)" />
        </div>
      </div>
    </div>
    

  </div>
</template>

<script setup>
import { ref, computed, watch, onMounted, onUnmounted } from 'vue';
import { CHAT_DANGER_BUTTON, CHAT_PRIMARY_BUTTON, COUNT_BADGE } from '../utils/formStyles';
import { useRouter } from 'vue-router';
import cronParser from 'cron-parser';
import { deleteTask, respondToTask, updateTaskOrder, updateTaskStatus, updateTaskAssignee, moveTask, fetchTasks, fetchTaskCounts } from '../api';
import { moveNotice } from '../utils/moveNotice';
import PermissionAnswer from './PermissionAnswer.vue';
import WaitingOnLabel from './WaitingOnLabel.vue';
import { answerPendingPermission, pendingCard } from '../composables/usePendingPermission';
import { vSettled } from '../composables/useSettledAnswer';
import { expiries, waitsOnPerson } from '../composables/useWaiting';
import { useCron } from '../composables/useCron';
import { PAUSED_LABEL, listedAs, taskDotClass } from '../composables/useTaskStatusStyle';
import { menuItemsFor, parseSelection } from '../composables/useTaskContextMenu';
import { useExtensionSurfaces } from '../composables/useExtensionSurfaces';
import ExtensionViewPanel from './ExtensionViewPanel.vue';
import DeleteModal from './DeleteModal.vue';
import MoveTaskModal from './MoveTaskModal.vue';
import { orderForStep } from '../composables/useKanbanOrder';
import ContextMenu from './ContextMenu.vue';
import LoadMoreButton from './LoadMoreButton.vue';
import { canEditTask, canDeleteTask, canMoveTask, swipeActions, taskEditPath } from '../composables/useTaskRowActions';
import TaskSwipeRow from './TaskSwipeRow.vue';
import { useToasts } from '../composables/useToasts';
import { canSpinUp, useSpinUp } from '../composables/useSpinUp';
import { useWorkspaceStore } from '../stores/workspaceStore';
import SpinUpPopover from './SpinUpPopover.vue';
import { withClock } from '../composables/useTimeFormat';
import { SERVER_AWAY, useServerWait } from '../composables/useServerWait';
import { coalesce } from '../composables/useWorkspaceOverview';

const { formatCron, getNextRunLabel, getNextRunDate } = useCron();

const counts = ref({
  ongoing: 0,
  notstarted: 0,
  scheduled: 0,
  pending: 0,
  completed: 0
});

const { read, abandon, waiting } = useServerWait();
const { read: readCounts } = useServerWait();

// Once for a burst of events and once more after it: a read dropped for the
// next would leave the counts as they were for as long as the burst lasts.
const loadCounts = coalesce(async () => {
  let of;
  try {
    const data = await readCounts(() => {
      of = props.workspaceId;
      return fetchTaskCounts(of);
    });
    if (of !== props.workspaceId) return;
    counts.value = {
      ongoing: data.ongoing || 0,
      notstarted: data.notstarted || 0,
      scheduled: data.scheduled || 0,
      pending: data.pending || 0,
      completed: data.completed || 0
    };
  } catch (err) {
    console.error('Failed to load task counts', err);
  }
});

const props = defineProps({
  workspaceId: { type: [String, Number], required: true },
  initialTasks: { type: Array, default: () => [] },
  liveEvents: { type: Array, default: () => [] },
  isArchived: { type: Boolean, default: false },
  isAgentConnected: { type: Boolean, default: false },
  filter: { type: String, default: 'active' },
  selectedTaskId: { type: [String, Number], default: null },
  // The page's phone layout. The list's own width cannot tell: on a desktop it
  // is a column narrower than a phone's breakpoint beside the open task.
  narrow: { type: Boolean, default: false },
  // The page to itself: each task on one line.
  wide: { type: Boolean, default: false }
});

const emit = defineEmits(['filter-change', 'tasks-updated']);

const router = useRouter();
const { notifyError, notifySuccess } = useToasts();
const activeStatusMenuId = ref(null);

const showDeleteModal = ref(false);
const taskToDeleteId = ref(null);
const taskToDeleteTitle = ref('');

// Spin up forks this workspace, so it is offered only where one can be made:
// the store's copy of the workspace is the one that says whether it is a fork.
const workspaceStore = useWorkspaceStore();
const currentWorkspace = computed(() => workspaceStore.getWorkspace(props.workspaceId));
const spinUp = useSpinUp();


function onSwipeAction(key, event, task) {
  if (key === 'up' || key === 'down') reorderTask(task, key === 'up' ? -1 : 1);
  else if (key === 'spinUp') openSpinUp(event, task);
  else if (key === 'move') triggerMove(task);
  else if (key === 'edit') triggerEdit(task);
  else triggerDelete(task);
}

function openSpinUp(event, task) {
  const rect = event.currentTarget.getBoundingClientRect();
  spinUp.open(task, currentWorkspace.value, { x: rect.right, y: rect.bottom, top: rect.top });
}

// The task left this workspace unless the move itself is what failed.
function onSpinUpDone({ task, fork, failedStep }) {
  if (!fork || failedStep === 'move') return;
  const id = String(task.id);
  for (const list of [ongoingTasks, notStartedTasks, scheduledTasks, pendingTasks, completedTasks]) {
    list.value = list.value.filter(x => String(x.id) !== id);
  }
  emitUpdatedTasks();
  loadCounts();
}

const showMoveModal = ref(false);
const taskToMoveId = ref(null);
const taskToMoveTitle = ref('');

const contextMenu = ref({ show: false, x: 0, y: 0, task: null });

// One list, shared with the board. It used to be written inline here and again
// in KanbanBoardView, which meant an item added to one and not the other made
// right-click do different things on two views of the same task.
// Fetched when the menu opens rather than held: one bridge call on a gesture
// somebody just made, and an extension enabled a moment ago is on the next
// right-click instead of after a reload.
const extensionItems = ref([]);
const contextMenuItems = computed(() => menuItemsFor(contextMenu.value.task, extensionItems.value));

const extensions = useExtensionSurfaces();

// Said out loud. `invoke` records a refusal and draws no panel, so without this
// a menu item that failed — a grant the user narrowed, an extension that threw
// — is indistinguishable from a click that did nothing at all.
watch(
  () => extensions.error.value,
  (reason) => {
    if (reason) notifyError(reason);
  },
);

const ongoingTasks = ref([]);
const notStartedTasks = ref([]);
const scheduledTasks = ref([]);
const pendingTasks = ref([]);
const completedTasks = ref([]);

const ongoingOffset = ref(0);
const notStartedOffset = ref(0);
const scheduledOffset = ref(0);
const pendingOffset = ref(0);
const completedOffset = ref(0);

const ongoingHasMore = ref(false);
const notStartedHasMore = ref(false);
const scheduledHasMore = ref(false);
const pendingHasMore = ref(false);
const completedHasMore = ref(false);

const loadingTasks = ref(false);
// The category whose next page is on its way, so only its button spins.
const loadingMore = ref(null);
const PAGE_SIZE = 10;

// Which list this is: an answer to a page of the one before is not for it.
let shownList = 0;

async function fetchGroup(category, isLoadMore = false) {
  const mine = shownList;
  if (!isLoadMore) {
    if (category === 'ongoing') { ongoingTasks.value = []; ongoingOffset.value = 0; ongoingHasMore.value = false; }
    if (category === 'notstarted') { notStartedTasks.value = []; notStartedOffset.value = 0; notStartedHasMore.value = false; }
    if (category === 'scheduled') { scheduledTasks.value = []; scheduledOffset.value = 0; scheduledHasMore.value = false; }
    if (category === 'pending') { pendingTasks.value = []; pendingOffset.value = 0; pendingHasMore.value = false; }
    if (category === 'completed') { completedTasks.value = []; completedOffset.value = 0; completedHasMore.value = false; }
  }

  let offset = 0;
  if (category === 'ongoing') offset = ongoingOffset.value;
  if (category === 'notstarted') offset = notStartedOffset.value;
  if (category === 'scheduled') offset = scheduledOffset.value;
  if (category === 'pending') offset = pendingOffset.value;
  if (category === 'completed') offset = completedOffset.value;

  // A first page is waited for; a later one has its button to try again with.
  const list = (query) => {
    const fetch = () => fetchTasks(props.workspaceId, { ...query, limit: PAGE_SIZE, offset });
    return isLoadMore ? fetch() : read(fetch);
  };
  const stale = () => isLoadMore && mine !== shownList;
  try {
    let res;
    if (category === 'ongoing') {
      res = await list({ status: 'ongoing,blocked' });
      if (stale()) return;
      ongoingTasks.value = isLoadMore ? [...ongoingTasks.value, ...res.tasks] : res.tasks;
      ongoingHasMore.value = res.tasks.length === PAGE_SIZE;
      ongoingOffset.value += res.tasks.length;
    } else if (category === 'notstarted') {
      res = await list({ status: 'notstarted' });
      if (stale()) return;
      notStartedTasks.value = isLoadMore ? [...notStartedTasks.value, ...res.tasks] : res.tasks;
      notStartedHasMore.value = res.tasks.length === PAGE_SIZE;
      notStartedOffset.value += res.tasks.length;
    } else if (category === 'scheduled') {
      res = await list({ status: 'cron' });
      if (stale()) return;
      scheduledTasks.value = isLoadMore ? [...scheduledTasks.value, ...res.tasks] : res.tasks;
      scheduledHasMore.value = res.tasks.length === PAGE_SIZE;
      scheduledOffset.value += res.tasks.length;
    } else if (category === 'pending') {
      res = await list({ filter: 'pending_approval' });
      if (stale()) return;
      pendingTasks.value = isLoadMore ? [...pendingTasks.value, ...res.tasks] : res.tasks;
      pendingHasMore.value = res.tasks.length === PAGE_SIZE;
      pendingOffset.value += res.tasks.length;
    } else if (category === 'completed') {
      res = await list({ status: 'completed,rejected' });
      if (stale()) return;
      completedTasks.value = isLoadMore ? [...completedTasks.value, ...res.tasks] : res.tasks;
      completedHasMore.value = res.tasks.length === PAGE_SIZE;
      completedOffset.value += res.tasks.length;
    }
    emitUpdatedTasks();
  } catch (err) {
    if (stale()) return;
    notifyError(`Failed to fetch ${category} tasks: ` + err.message);
  }
}

async function loadMoreGroup(category) {
  if (loadingMore.value) return;
  loadingMore.value = category;
  try {
    await fetchGroup(category, true);
  } finally {
    loadingMore.value = null;
  }
}

async function loadAllForFilter() {
  abandon();
  shownList += 1;
  loadingTasks.value = true;
  const f = props.filter;
  if (f === 'active') {
    await Promise.all([
      fetchGroup('ongoing'),
      fetchGroup('notstarted'),
      fetchGroup('scheduled'),
      fetchGroup('completed')
    ]);
  } else if (f === 'notstarted') {
    await fetchGroup('notstarted');
  } else if (f === 'pending') {
    await fetchGroup('pending');
  } else if (f === 'ongoing') {
    await fetchGroup('ongoing');
  } else if (f === 'completed') {
    await fetchGroup('completed');
  } else if (f === 'scheduled') {
    await fetchGroup('scheduled');
  }
  loadingTasks.value = false;
}

function emitUpdatedTasks() {
  const allTasks = [
    ...ongoingTasks.value,
    ...notStartedTasks.value,
    ...scheduledTasks.value,
    ...pendingTasks.value,
    ...completedTasks.value
  ];
  emit('tasks-updated', allTasks);
}

onMounted(() => {
  loadAllForFilter();
  loadCounts();
});

watch(() => props.filter, () => {
  loadAllForFilter();
});

watch(() => props.workspaceId, () => {
  ongoingTasks.value = [];
  notStartedTasks.value = [];
  scheduledTasks.value = [];
  pendingTasks.value = [];
  completedTasks.value = [];
  loadAllForFilter();
  loadCounts();
});

// A question's deadline passed: the list drops it by itself, the count is the
// server's.
watch(expiries, () => loadCounts());

watch(() => props.liveEvents.length, (newLen, oldLen) => {
  if (newLen > oldLen) {
    const fresh = props.liveEvents.slice(oldLen);
    fresh.forEach(ev => {
      if (ev.type === 'task.deleted') {
        const id = ev.payload.id;
        ongoingTasks.value = ongoingTasks.value.filter(x => String(x.id) !== String(id));
        notStartedTasks.value = notStartedTasks.value.filter(x => String(x.id) !== String(id));
        scheduledTasks.value = scheduledTasks.value.filter(x => String(x.id) !== String(id));
        pendingTasks.value = pendingTasks.value.filter(x => String(x.id) !== String(id));
        completedTasks.value = completedTasks.value.filter(x => String(x.id) !== String(id));
        loadCounts();
        emitUpdatedTasks();
        return;
      }

      if (ev.type === 'task.updated' || ev.type === 'task.created' || ev.type === 'status.updated' || ev.type === 'respond.ack') {
        let t = ev.payload;
        if (t && t.workspaceId && String(t.workspaceId) !== String(props.workspaceId)) {
          return;
        }

        const getListForStatus = (status) => {
          if (status === 'cron') return scheduledTasks.value;
          if (['completed', 'rejected'].includes(status)) return completedTasks.value;
          if (status === 'notstarted') return notStartedTasks.value;
          if (['ongoing', 'blocked'].includes(status)) return ongoingTasks.value;
          return [];
        };

        const targetList = getListForStatus(listedAs(t));
        const existing = targetList.find(x => String(x.id) === String(t.id));
        if (existing && new Date(existing.updatedAt).getTime() > new Date(t.updatedAt).getTime()) {
          return;
        }

        // Left out where it was not looked up, which is not 0.
        const shown = [...ongoingTasks.value, ...notStartedTasks.value, ...scheduledTasks.value].find(x => String(x.id) === String(t.id));
        if (t.waitingOn === undefined && shown?.waitingOn !== undefined) t = { ...t, waitingOn: shown.waitingOn };

        ongoingTasks.value = ongoingTasks.value.filter(x => String(x.id) !== String(t.id));
        notStartedTasks.value = notStartedTasks.value.filter(x => String(x.id) !== String(t.id));
        scheduledTasks.value = scheduledTasks.value.filter(x => String(x.id) !== String(t.id));
        pendingTasks.value = pendingTasks.value.filter(x => String(x.id) !== String(t.id));
        completedTasks.value = completedTasks.value.filter(x => String(x.id) !== String(t.id));

        if (listedAs(t) === 'cron') {
          scheduledTasks.value.push(t);
        } else if (['completed', 'rejected'].includes(t.status)) {
          completedTasks.value.push(t);
        } else if (listedAs(t) === 'notstarted') {
          notStartedTasks.value.push(t);
        } else if (['ongoing', 'blocked'].includes(t.status)) {
          ongoingTasks.value.push(t);
        }

        if (waitsOnPerson(t)) {
          pendingTasks.value.push(t);
        }

        loadCounts();
        emitUpdatedTasks();
      }
    });
  }
});

function formatDate(dateStr) {
  if (!dateStr) return '';
  const d = new Date(dateStr);
  if (isNaN(d.getTime())) return '';
  return d.toLocaleDateString([], { month: 'short', day: 'numeric' });
}

function formatTime(dateStr) {
  if (!dateStr) return 'Just now';
  const d = new Date(dateStr);
  if (isNaN(d.getTime())) return 'Just now';
  return d.toLocaleTimeString([], withClock({ hour: '2-digit', minute: '2-digit' }));
}

function getTaskOrder(t) {
  if (t.sortOrder) return t.sortOrder;
  if (!t.createdAt) return Date.now() / 1000.0;
  return new Date(t.createdAt).getTime() / 1000.0;
}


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
      return;
    }

    await answerPendingPermission(task, action === 'allow' ? 'allow' : 'deny');
    notifySuccess(`Permission ${action === 'allow' ? 'allowed' : 'denied'}`);
  } catch (err) {
    notifyError(`Failed to ${action} task: ` + err.message);
  }
};

const displayGroups = computed(() => {
  const f = props.filter;

  if (f === 'scheduled') {
    const cronTasks = [...scheduledTasks.value].sort((a,b) => getTaskOrder(a) - getTaskOrder(b));
    if (cronTasks.length === 0) return [{ title: 'Scheduled', tasks: [], hasMore: scheduledHasMore.value, category: 'scheduled' }];
    
    const categories = [
      { label: 'Every 15 mins', values: ['*/15 * * * *'] },
      { label: 'Every 30 mins', values: ['*/30 * * * *'] },
      { label: 'Hourly', values: ['0 * * * *'] },
      { label: 'Daily', values: ['0 0 * * *'] },
      { label: 'Weekly', values: ['0 0 * * 0'] },
      { label: 'Monthly', values: ['0 0 1 * *'] },
    ];

    const grps = [];
    const handledIds = new Set();

    categories.forEach(cat => {
      const matched = cronTasks.filter(t => cat.values.includes(t.cronSchedule));
      if (matched.length > 0) {
        grps.push({ title: cat.label, tasks: matched, hasMore: false });
        matched.forEach(t => handledIds.add(t.id));
      }
    });

    const other = cronTasks.filter(t => !handledIds.has(t.id));
    if (other.length > 0) grps.push({ title: 'Other', tasks: other, hasMore: false });

    if (grps.length > 0) {
      grps[grps.length - 1].hasMore = scheduledHasMore.value;
      grps[grps.length - 1].category = 'scheduled';
    }

    return grps;
  }

  const groups = [];
  if (f === 'active' || f === 'ongoing') {
    groups.push({ 
      title: 'Ongoing', 
      tasks: [...ongoingTasks.value].sort((a,b) => getTaskOrder(b) - getTaskOrder(a)),
      hasMore: ongoingHasMore.value,
      category: 'ongoing',
      totalCount: counts.value.ongoing
    });
  }
  if (f === 'active' || f === 'notstarted') {
    groups.push({
      title: 'Not Started',
      tasks: [...notStartedTasks.value].sort((a,b) => getTaskOrder(a) - getTaskOrder(b)),
      hasMore: notStartedHasMore.value,
      category: 'notstarted',
      totalCount: counts.value.notstarted
    });
  }

  if (f === 'active') {
    const sortedCron = [...scheduledTasks.value].sort((a, b) => {
      const aTime = getNextRunDate(a.cronSchedule, a.missedAt).getTime();
      const bTime = getNextRunDate(b.cronSchedule, b.missedAt).getTime();
      return aTime - bTime;
    });
    groups.push({ 
      title: 'Scheduled', 
      tasks: sortedCron,
      hasMore: scheduledHasMore.value,
      category: 'scheduled',
      totalCount: counts.value.scheduled
    });

    const sortedCompleted = [...completedTasks.value]
      .sort((a, b) => new Date(b.updatedAt) - new Date(a.updatedAt))
      .slice(0, 3);
    if (sortedCompleted.length > 0) {
      groups.push({
        title: 'Recently Completed',
        tasks: sortedCompleted,
        hasMore: false,
        category: 'completed',
        totalCount: counts.value.completed
      });
    }
  }

  if (f === 'pending') {
    groups.push({ 
      title: 'Action Required', 
      tasks: pendingTasks.value.filter(waitsOnPerson).sort((a,b) => getTaskOrder(b) - getTaskOrder(a)),
      hasMore: pendingHasMore.value,
      category: 'pending',
      totalCount: counts.value.pending
    });
  }

  if (f === 'completed') {
    groups.push({
      title: 'Completed',
      tasks: [...completedTasks.value].sort((a,b) => getTaskOrder(b) - getTaskOrder(a)),
      hasMore: completedHasMore.value,
      category: 'completed',
      totalCount: counts.value.completed
    });
  }

  return groups;
});

function startCreate() {
  router.push(`/workspaces/${props.workspaceId}/tasks/new`);
}

function openTask(task) {
  const query = router.currentRoute.value.query;
  if (listedAs(task) === 'cron') {
    router.push({
      path: `/workspaces/${props.workspaceId}/tasks/${task.id}/instances`,
      query
    });
    return;
  }
  router.push({
    path: `/workspaces/${props.workspaceId}/tasks/${task.id}`,
    query
  });
}

function triggerEdit(task) {
  router.push(taskEditPath({ ...task, workspaceId: props.workspaceId }));
}

async function triggerDelete(task) {
  taskToDeleteId.value = task.id;
  taskToDeleteTitle.value = task.title;
  showDeleteModal.value = true;
}

function closeDeleteModal() {
  showDeleteModal.value = false;
  taskToDeleteId.value = null;
  taskToDeleteTitle.value = '';
}

async function onDeleteConfirm() {
  const taskId = taskToDeleteId.value;
  if (!taskId) return;
  try {
    await deleteTask(props.workspaceId, taskId);
    ongoingTasks.value = ongoingTasks.value.filter(x => x.id !== taskId);
    notStartedTasks.value = notStartedTasks.value.filter(x => x.id !== taskId);
    scheduledTasks.value = scheduledTasks.value.filter(x => x.id !== taskId);
    pendingTasks.value = pendingTasks.value.filter(x => x.id !== taskId);
    completedTasks.value = completedTasks.value.filter(x => x.id !== taskId);
    emitUpdatedTasks();
    notifySuccess('Task deleted');
    if (String(props.selectedTaskId) === String(taskId)) {
      router.push(`/workspaces/${props.workspaceId}`);
    }
  } catch(err) {
    notifyError('Delete Error: ' + err.message);
  } finally {
    closeDeleteModal();
  }
}

/** Which right-click the rows on screen belong to. */
let contextMenuRequest = 0;

async function openContextMenu(event, task) {
  contextMenu.value = { show: true, x: event.clientX, y: event.clientY, task };
  // Cleared first. The rows still held were decided for the *previous* task, so
  // leaving them up means a row whose `when(task)` said no about this one is on
  // screen and clickable until the bridge answers.
  extensionItems.value = [];

  const request = (contextMenuRequest += 1);
  // The built-in items are already on screen; the extension rows arrive when
  // the main process has run each one's `when(task)`. A bridge that is slow or
  // broken costs nothing here, because `entriesFor` answers with an empty list
  // rather than throwing — right-click must keep working regardless.
  const entries = await extensions.entriesFor('task-menu', task);
  // A second right-click while this was in flight owns the menu now, and a slow
  // answer for the task before it must not land on top of the new one.
  if (request === contextMenuRequest) extensionItems.value = entries;
}

/**
 * A button inside an extension's panel, handed back to whoever drew it.
 *
 * The action is never interpreted here — the entry that produced the view is
 * asked again with the action alongside the task, which is what makes a button
 * in the vocabulary mean anything at all.
 */
function onExtensionAction(action) {
  const panel = extensions.panel.value;
  const task = contextMenu.value.task;
  if (!panel || !task) return;
  extensions.invoke({ owner: panel.owner, id: panel.id, surface: 'task-menu' }, { ...task, action });
}

function closeContextMenu() {
  contextMenu.value = { ...contextMenu.value, show: false };
}

function onContextMenuSelect(key) {
  const task = contextMenu.value.task;
  if (!task) return;

  // Namespaced on the way in, so a built-in and an extension entry can never be
  // confused however an author names theirs.
  const parsed = parseSelection(key);
  if (parsed.kind === 'extension') {
    extensions.invoke({ owner: parsed.owner, id: parsed.id, surface: 'task-menu' }, task);
    return;
  }

  if (key === 'move') {
    triggerMove(task);
  }
}

function triggerMove(task) {
  taskToMoveId.value = task.id;
  taskToMoveTitle.value = task.title;
  showMoveModal.value = true;
}

function closeMoveModal() {
  showMoveModal.value = false;
  taskToMoveId.value = null;
  taskToMoveTitle.value = '';
}

async function onMoveConfirm(destinationWorkspaceId) {
  const taskId = taskToMoveId.value;
  if (!taskId) return;
  try {
    const moved = await moveTask(props.workspaceId, taskId, destinationWorkspaceId);
    ongoingTasks.value = ongoingTasks.value.filter(x => x.id !== taskId);
    notStartedTasks.value = notStartedTasks.value.filter(x => x.id !== taskId);
    scheduledTasks.value = scheduledTasks.value.filter(x => x.id !== taskId);
    pendingTasks.value = pendingTasks.value.filter(x => x.id !== taskId);
    completedTasks.value = completedTasks.value.filter(x => x.id !== taskId);
    emitUpdatedTasks();
    loadCounts();
    notifySuccess(moveNotice(moved));
    if (String(props.selectedTaskId) === String(taskId)) {
      router.push(`/workspaces/${props.workspaceId}`);
    }
  } catch (err) {
    notifyError('Move Error: ' + err.message);
  } finally {
    closeMoveModal();
  }
}

// A lone task has nowhere to move, so it gets no up/down buttons.
function canReorder(grp, task) {
  const count = grp.totalCount ?? grp.tasks.length;
  return !props.isArchived && task.status === 'notstarted' && grp.title === 'Not Started' && count > 1;
}

async function reorderTask(task, direction) {
  const group = displayGroups.value.find(g => g.title === 'Not Started');
  if (!group) return;
  const newOrder = orderForStep(group.tasks, task, direction);
  if (newOrder === null) return;

  try {
    await updateTaskOrder(props.workspaceId, task.id, newOrder);
    await fetchGroup('notstarted');
  } catch (err) {
    notifyError('Reorder Error: ' + err.message);
  }
}

defineExpose({ startCreate });
</script>

<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div class="flex flex-col h-full w-full bg-transparent min-h-0">
    <div v-if="loading" class="flex-1 flex items-center justify-center py-20">
      <LoadingState :label="waiting ? SERVER_AWAY : 'Loading board…'" />
    </div>

    <div v-else class="flex-1 flex gap-2 md:gap-3 p-3 md:px-2 md:py-4 min-h-0">
      <!-- Columns are frameless: the header and the cards are enough to read one
           as a column, and four nested borders inside the page's own container
           read as a table. While a card is in flight the column still has to
           say which one would receive it, so the drop target is a tinted
           background rather than a border that only exists mid-drag. -->
      <div v-for="col in columns" :key="col.id"
           class="flex-1 min-w-0 flex flex-col min-h-0 rounded-xl transition-colors"
           :class="dragOverColId === col.id ? 'bg-gray-100/80 dark:bg-zinc-800/40' : 'bg-transparent'"
           @dragover="onColumnDragOver($event, col.id)"
           @drop="onDrop($event, col.id)">

        <!-- Column header -->
        <div class="flex items-center gap-1.5 px-2.5 md:px-3 py-2.5 shrink-0 min-w-0">
          <div class="w-1.5 h-1.5 rounded-full shrink-0" :class="col.dot"></div>
          <h3 class="text-[10px] font-semibold text-gray-500 dark:text-zinc-400 uppercase tracking-wider md:tracking-widest truncate">{{ col.title }}</h3>
          <span :class="[COUNT_BADGE, 'shrink-0 ml-auto']">{{ buckets[col.id].length }}</span>
        </div>

        <!-- Cards -->
        <div class="flex-1 overflow-y-auto custom-scrollbar px-2 pb-3 space-y-2 min-h-0">
          <template v-for="t in buckets[col.id]" :key="t.id">
            <!-- Insertion indicator -->
            <div v-if="dragOverColId === col.id && dragOverBeforeId === t.id && col.sortBy !== 'recent'" class="h-0.5 rounded-full bg-gray-900 dark:bg-white mx-1"></div>

            <!-- Cards carry the Active feed's layout: status dot, who it is on,
                 when it arrived, then up to two lines of title. A column is
                 narrower than that feed, so the title wraps instead of being
                 truncated — a one-line card here showed little more than the
                 first few words of most task titles. -->
            <div :draggable="canDrag(t)"
                 @dragstart="onDragStart($event, t, col.id)"
                 @dragend="onDragEnd"
                 @dragover="onCardDragOver($event, col.id, t)"
                 @click="openTask(t)"
                 @contextmenu.prevent.stop="!readOnly && openContextMenu($event, t)"
                 :class="[
                   'group relative p-3 pl-4 rounded-xl bg-gray-100 dark:bg-zinc-800 transition-all',
                   canDrag(t) ? 'cursor-grab active:cursor-grabbing hover:bg-gray-200 dark:hover:bg-zinc-700' : 'cursor-pointer',
                   draggingId === t.id ? 'opacity-40' : ''
                 ]">
              <!-- The card's only edge: no border, so the shape comes from the
                   fill against the canvas and the one bar that carries meaning.
                   Inset and rounded, the same bar the Active feed draws down a
                   selected task — there it marks the selection, here it marks
                   the status, and it is on every card rather than one. -->
              <div class="absolute left-0 top-3 bottom-3 w-1 rounded-full" :class="taskAccentClass(t)"></div>

              <div class="flex items-center justify-between gap-2 mb-2">
                <div class="flex items-center gap-2 min-w-0">
                  <span class="text-gray-500 dark:text-zinc-400 group-hover:text-gray-900 dark:group-hover:text-white transition-colors shrink-0" :title="t.assignee === 'agent' ? 'Agent' : 'Human'">
                    <svg v-if="t.assignee === 'agent'" class="w-3.5 h-3.5" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 8V4H8"></path><rect width="16" height="12" x="4" y="8" rx="2"></rect><path d="M2 14h2"></path><path d="M20 14h2"></path><path d="M15 13v2"></path><path d="M9 13v2"></path></svg>
                    <svg v-else class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M16 7a4 4 0 11-8 0 4 4 0 018 0zM12 14a7 7 0 00-7 7h14a7 7 0 00-7-7z" /></svg>
                  </span>
                  <!-- Across every workspace a card says whose it is, with the
                       same agent dot the sidebar draws beside that workspace. -->
                  <span v-if="isGlobal" data-test="card-workspace" class="flex items-center gap-1.5 min-w-0 text-[10px] font-medium text-gray-500 dark:text-zinc-400">
                    <OwnerAvatar v-if="inMode" :owner="t.owner" size="xs" data-test="card-owner" />
                    <span v-else class="w-1.5 h-1.5 rounded-full shrink-0"
                          :class="isAgentConnected(t) ? 'bg-green-500 dark:bg-green-400 shadow-[0_0_6px_rgba(34,197,94,0.4)]' : 'bg-gray-300 dark:bg-zinc-600'"
                          :title="isAgentConnected(t) ? 'Agent Online' : 'Agent Offline'"></span>
                    <span class="truncate">{{ workspaceName(t) }}</span>
                  </span>
                  <span v-else-if="isForks(t)" data-test="card-fork" :title="`In the fork ${workspaceName(t)}`"><ForkIcon class="size-3 text-gray-500 dark:text-zinc-400" /></span>
                </div>
                <div class="flex items-center gap-1 shrink-0">
                  <!-- The feed's Spin up button, on the card: hover on desktop,
                       always there on a touch screen, as the feed's row actions. -->
                  <button v-if="!readOnly && canSpinUp(t, workspaceStore.getWorkspace(workspaceOf(t)))" @click.stop="openSpinUp($event, t)"
                          class="opacity-100 md:opacity-0 md:group-hover:opacity-100 text-gray-500 hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-100 dark:hover:bg-zinc-700 p-1 -my-1 rounded-sm transition-all"
                          title="Spin up in a fork">
                    <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M13 10V3L4 14h7v7l9-11h-7z" /></svg>
                  </button>
                  <!-- A scheduled task says when it next runs, not when it was made. -->
                  <span v-if="t.status === 'cron'" data-test="card-next-run" :title="t.missedAt ? 'Not started' : 'Next run'"
                        class="flex items-center gap-1 text-[10px] text-gray-500 dark:text-zinc-400 font-medium uppercase tracking-wider tabular-nums">
                    <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M12 8v4l3 3m6-3a9 9 0 11-18 0 9 9 0 0118 0z" /></svg>
                    {{ getNextRunLabel(t.cronSchedule, t.missedAt) }}
                  </span>
                  <span v-else-if="t.status === 'paused'" data-test="card-paused" class="text-[10px] text-orange-600 dark:text-orange-400 font-medium uppercase tracking-wider">{{ PAUSED_LABEL }}</span>
                  <span v-else class="text-[10px] text-gray-500 dark:text-zinc-400 font-medium uppercase tracking-wider tabular-nums">
                    {{ formatTime(t.createdAt) }}
                  </span>
                </div>
              </div>

              <h3 class="text-[12px] md:text-[13px] leading-snug truncate font-medium transition-colors"
                  :class="['completed','rejected'].includes(t.status) ? 'text-gray-400 dark:text-zinc-500' : 'text-gray-700 dark:text-zinc-200 group-hover:text-black dark:group-hover:text-white'">
                {{ t.title }}
              </h3>

              <!-- The agent that last moved the card: the one on it now, or the
                   one that finished it. A row of its own, so the top row keeps
                   room for the workspace across every workspace. -->
              <div v-if="t.agent" data-test="card-agent" :title="`Agent: ${t.agent}`"
                   class="mt-1.5 flex items-center gap-1.5 min-w-0 text-[10px] font-medium text-gray-500 dark:text-zinc-400">
                <AgentIcon :name="t.agent" />
                <span class="truncate">{{ t.agent }}</span>
              </div>

              <WaitingOnLabel :task="t" class="mt-1.5" />

              <!-- How long it was worked on, and how long it has been where it
                   is. Text trimmed to cap height, or the icons sit low. -->
              <div v-if="footerOf(t)" data-test="card-timing"
                   class="mt-2 pt-1.5 border-t border-gray-200/70 dark:border-zinc-700/60 flex items-center gap-1 text-[10px] font-medium tabular-nums text-gray-500 dark:text-zinc-400">
                <template v-if="footerOf(t).total">
                  <svg class="w-3 h-3 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M12 8v4l3 3m6-3a9 9 0 11-18 0 9 9 0 0118 0z" /></svg>
                  <span data-test="card-worked" title="Time worked" class="[text-box:trim-both_cap_alphabetic]">{{ footerOf(t).total }}</span>
                </template>
                <span data-test="card-state" :title="footerTitle[footerOf(t).kind]" class="ml-auto flex items-center gap-1" :class="footerTone[footerOf(t).kind]">
                  <span v-if="footerOf(t).kind === 'working'" class="w-1.5 h-1.5 mx-[3px] rounded-full bg-green-500 animate-pulse"></span>
                  <svg v-else-if="footerOf(t).kind === 'blocked'" class="w-3 h-3 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M10 9v6m4-6v6m7-3a9 9 0 11-18 0 9 9 0 0118 0z" /></svg>
                  <span class="[text-box:trim-both_cap_alphabetic]">{{ footerOf(t).state }}</span>
                </span>
              </div>

              <!-- Quick actions for Pending -->
              <div v-if="!readOnly && waitsOnPerson(t) && requiresAllowDeny(t)" class="mt-3" @click.stop>
                <PermissionAnswer v-if="isAgentConnected(t) && asksToRun(t)" :task="t" name="card" @allow="handleAction(t, 'allow')" @deny="handleAction(t, 'deny')" @open="openTask(t)" />
                <div v-settled="t.id" class="flex flex-wrap gap-2" v-else-if="isAgentConnected(t)">
                  <button @click="handleAction(t, 'allow')" data-test="card-allow" :class="CHAT_PRIMARY_BUTTON">
                    Assign to agent
                  </button>
                  <button @click="handleAction(t, 'deny')" :class="CHAT_DANGER_BUTTON">
                    Deny
                  </button>
                </div>
              </div>
            </div>
          </template>

          <!-- Trailing insertion indicator (drop at end of column) -->
          <div v-if="dragOverColId === col.id && dragOverBeforeId === null && col.sortBy !== 'recent'" class="h-0.5 rounded-full bg-gray-900 dark:bg-white mx-1"></div>

          <!-- Empty state -->
          <div v-if="buckets[col.id].length === 0"
               class="py-6 px-3 border border-dashed border-gray-200 dark:border-zinc-800 rounded-xl text-[11px] text-gray-400 dark:text-zinc-600 font-medium text-center">
            No tasks
          </div>

          <LoadMoreButton v-if="hasMore[col.id]" @click="loadColumn(col.id, true)" />
        </div>
      </div>
    </div>

    <!-- Move Task Modal -->
    <MoveTaskModal
      :show="showMoveModal"
      :taskTitle="taskToMoveTitle"
      :currentWorkspaceId="taskToMoveWorkspaceId"
      @close="closeMoveModal"
      @confirm="onMoveConfirm"
    />

    <ExtensionViewPanel v-if="extensions.panel.value" :view="extensions.panel.value" :values="extensions.values"
                       @action="onExtensionAction" @input="extensions.setValue"
                       @submit="extensions.submit" @close="extensions.dismiss" />

    <SpinUpPopover :spin="spinUp" @done="onSpinUpDone" />

    <!-- Task Context Menu -->
    <ContextMenu
      :show="contextMenu.show"
      :x="contextMenu.x"
      :y="contextMenu.y"
      :items="contextMenuItems"
      @close="closeContextMenu"
      @select="onContextMenuSelect"
    />
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted, watch } from 'vue';
import { CHAT_DANGER_BUTTON, CHAT_PRIMARY_BUTTON, COUNT_BADGE } from '../utils/formStyles';
import { ongoingTaskLink } from '../utils/ongoingTask';
import { useRoute, useRouter } from 'vue-router';
import { fetchTasks, fetchGlobalTasks, updateTaskStatus, updateTaskOrder, moveTask, updateTaskAssignee, respondToTask } from '../api';
import { moveNotice } from '../utils/moveNotice';
import PermissionAnswer from '../components/PermissionAnswer.vue';
import WaitingOnLabel from '../components/WaitingOnLabel.vue';
import { vSettled } from '../composables/useSettledAnswer';
import { answerPendingPermission, pendingCard } from '../composables/usePendingPermission';
import { waitsOnPerson } from '../composables/useWaiting';
import { useEventBus } from '../useEventBus';
import { freshReads, useStreamReconnect } from '../composables/useStreamReconnect';
import { useToasts } from '../composables/useToasts';
import { useWorkspaceStore } from '../stores/workspaceStore';
import { menuItemsFor, parseSelection } from '../composables/useTaskContextMenu';
import { useExtensionSurfaces } from '../composables/useExtensionSurfaces';
import ExtensionViewPanel from '../components/ExtensionViewPanel.vue';
import AgentIcon from '../components/AgentIcon.vue';
import LoadingState from '../components/LoadingState.vue';
import { SERVER_AWAY, useServerWait } from '../composables/useServerWait';
import MoveTaskModal from '../components/MoveTaskModal.vue';
import ContextMenu from '../components/ContextMenu.vue';
import SpinUpPopover from '../components/SpinUpPopover.vue';
import { canSpinUp, useSpinUp } from '../composables/useSpinUp';
import { cacheTasks, sharedCache } from '../composables/useCachedTasks';
import { readCachedTasks, readAllCachedTasks, shouldPaintCache } from '../composables/useCachedReads';
import { PAUSED_LABEL, listedAs, taskAccentClass } from '../composables/useTaskStatusStyle';
import { cardFooter, timingAfterMove } from '../composables/useCardTiming';
import { getOrder, sortColumn, orderBetween } from '../composables/useKanbanOrder';
import { useCron } from '../composables/useCron';
import ForkIcon from '../components/ForkIcon.vue';
import LoadMoreButton from '../components/LoadMoreButton.vue';
import { listWorkspaceId } from '../composables/useWorkspaceForks';
import OwnerAvatar from '../components/OwnerAvatar.vue';
import { usePageMode } from '../composables/usePageMode';

const route = useRoute();
const router = useRouter();
const { getNextRunLabel } = useCron();
const { notifyError, notifySuccess } = useToasts();
const workspaceStore = useWorkspaceStore();

// Under a workspace the board is that workspace's; on its own page (/kanban)
// there is no workspace in the route and it holds every workspace's tasks.
// Either way a card is acted on in the workspace it belongs to. A workspace's
// board holds its forks' tasks too, and a fork's is its parent's.
const workspaceId = computed(() => (route.params.id ? listWorkspaceId(workspaceStore.getWorkspace(route.params.id)) || route.params.id : undefined));
const isGlobal = computed(() => !workspaceId.value);
const workspaceOf = (t) => t.workspaceId || workspaceId.value;
const isListed = (id) => isGlobal.value || String(id) === String(workspaceId.value) || String(workspaceStore.getWorkspace(id)?.forkOfId) === String(workspaceId.value);
const isForks = (t) => !isGlobal.value && String(workspaceOf(t)) !== String(workspaceId.value);

// In a page mode (pageModes.js) the board is its own, such as a team's
// (/teams/<id>/kanban): every shared workspace's tasks, read-only, each card
// naming whose it is. Only the board of every workspace has one.
const pageMode = usePageMode();
const { modeKey, link } = pageMode;
const inMode = computed(() => isGlobal.value && pageMode.inMode.value);
const readOnly = computed(() => isGlobal.value && pageMode.readOnly.value);

const isArchived = (t) => !!workspaceStore.getWorkspace(workspaceOf(t))?.archivedAt;
// Across every workspace, the cards may be there before the list that says which are archived.
const isKnown = (t) => inMode.value || !isGlobal.value || !!workspaceStore.getWorkspace(workspaceOf(t));
const canDrag = (t) => !readOnly.value && isKnown(t) && !isArchived(t) && t.status !== 'cron' && t.status !== 'paused';
const isAgentConnected = (t) => workspaceStore.isAgentConnected(workspaceOf(t));
const workspaceName = (t) => (inMode.value
  ? pageMode.cardWorkspace(t) || '...'
  : workspaceStore.getWorkspace(workspaceOf(t))?.name || '...');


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


// Each column buckets one or more task statuses. Dropping a card into a column
// from a different column sets its status to the column's `dropStatus`; dropping
// a card already in the column just reorders it. Done is the exception: it is
// sorted newest first, not by hand (see useKanbanOrder), so a drop within it
// does nothing and completed/rejected cards keep their exact status.
// Scheduled ('cron') tasks are templates with a status that never changes, so
// their column takes no drag in or out. Every board shows it.
const allColumns = [
  { id: 'scheduled', title: 'Scheduled', statuses: ['cron'], locked: true, dot: 'bg-cyan-300 shadow-[0_0_8px_rgba(103,232,249,0.4)]' },
  { id: 'notstarted', title: 'Not Started', statuses: ['notstarted'], dropStatus: 'notstarted', dot: 'bg-gray-400 dark:bg-zinc-500' },
  { id: 'ongoing', title: 'Ongoing', statuses: ['ongoing'], dropStatus: 'ongoing', dot: 'bg-green-500 shadow-[0_0_8px_rgba(34,197,94,0.4)]' },
  { id: 'blocked', title: 'Blocked', statuses: ['blocked'], dropStatus: 'blocked', dot: 'bg-red-500 shadow-[0_0_8px_rgba(239,68,68,0.4)]' },
  { id: 'done', title: 'Done', statuses: ['completed', 'rejected'], dropStatus: 'completed', sortBy: 'recent', dot: 'bg-green-500' },
];

// Hidden while a card's chat is open beside the board, which needs the room.
const scheduledShown = computed(() => !route.params.taskId);
const columns = computed(() => allColumns.filter(c => c.id !== 'scheduled' || scheduledShown.value));
const columnById = Object.fromEntries(allColumns.map(c => [c.id, c]));

const PAGE_SIZE = 10;
const loading = ref(true);
const tasks = ref([]);
const offsets = ref(Object.fromEntries(allColumns.map(c => [c.id, 0])));
const hasMore = ref(Object.fromEntries(allColumns.map(c => [c.id, false])));

function formatTime(dateStr) {
  if (!dateStr) return 'Just now';
  const d = new Date(dateStr);
  if (isNaN(d.getTime())) return 'Just now';
  
  const diff = Date.now() - d.getTime();
  const seconds = Math.floor(diff / 1000);
  const minutes = Math.floor(seconds / 60);
  const hours = Math.floor(minutes / 60);
  const days = Math.floor(hours / 24);
  const months = Math.floor(days / 30);
  const years = Math.floor(days / 365);
  
  if (years > 0) return `${years} ${years === 1 ? 'year' : 'years'} ago`;
  if (months > 0) return `${months} ${months === 1 ? 'month' : 'months'} ago`;
  if (days > 0) return `${days} ${days === 1 ? 'day' : 'days'} ago`;
  if (hours > 0) return `${hours} ${hours === 1 ? 'hour' : 'hours'} ago`;
  if (minutes > 0) return `${minutes} ${minutes === 1 ? 'minute' : 'minutes'} ago`;
  return 'Just now';
}

const buckets = computed(() => {
  const out = {};
  for (const c of allColumns) out[c.id] = sortColumn(c, tasks.value);
  return out;
});

function upsert(t) {
  if (!t || !t.id) return;
  const idx = tasks.value.findIndex(x => String(x.id) === String(t.id));
  if (idx === -1) {
    tasks.value.push(t);
  } else {
    const prev = tasks.value[idx];
    const next = { ...prev, ...t };
    // Left out of a task that is no longer missed, so the merge would keep it.
    if (t.createdAt) next.missedAt = t.missedAt;
    // A move that brings no timing (a drag, a live update) times itself.
    if (!('timing' in t) && t.status && t.status !== prev.status) next.timing = timingAfterMove(prev.timing, t.status, t.updatedAt);
    tasks.value[idx] = next;
  }
}

// The card footers count up: a clock that ticks, rather than each card its own.
const now = ref(Date.now());
let clock = null;
const footerOf = (t) => cardFooter(t, now.value);
const footerTone = {
  working: 'text-green-700 dark:text-green-400',
  blocked: 'text-red-600 dark:text-red-400',
  completed: 'text-gray-400 dark:text-zinc-500',
  rejected: 'text-gray-400 dark:text-zinc-500',
};
const footerTitle = { working: 'Ongoing for', blocked: 'Blocked for', completed: 'Completed', rejected: 'Rejected' };

function removeTask(id) {
  tasks.value = tasks.value.filter(x => String(x.id) !== String(id));
}

const spinUp = useSpinUp();

function openSpinUp(event, task) {
  const rect = event.currentTarget.getBoundingClientRect();
  spinUp.open(task, workspaceStore.getWorkspace(workspaceOf(task)), { x: rect.right, y: rect.bottom, top: rect.top });
}

// The same bookkeeping as a move: the card stays, named by its new workspace,
// unless that one is not on this board.
function onSpinUpDone({ task, fork, failedStep }) {
  if (!fork || failedStep === 'move') return;
  if (isListed(fork.id)) upsert({ ...task, workspaceId: fork.id });
  else removeTask(task.id);
}

/**
 * Paint the board from the local copy before the columns are fetched.
 *
 * Only into an empty board: the columns each replace their own tasks as they
 * arrive, so this is a first frame rather than a source the fetches merge into.
 */
async function paintFromCache() {
  if (inMode.value) return;
  const mine = shownBoard;
  const cached = isGlobal.value
    ? await readAllCachedTasks(sharedCache())
    : (await Promise.all([workspaceId.value, ...workspaceStore.workspaces.filter(w => String(w.forkOfId) === String(workspaceId.value)).map(w => w.id)]
      .map(id => readCachedTasks(sharedCache(), id)))).flat();
  if (mine === shownBoard && shouldPaintCache(tasks.value, cached)) tasks.value = cached;
}

// A live event that lands while a column is being read is newer than the
// column's answer: the read is done again rather than undo it.
const reads = freshReads();

const { read, abandon, waiting } = useServerWait();
const { read: readNames, abandon: abandonNames } = useServerWait();

// Which board this is: a later page of the one before is not for it.
let shownBoard = 0;

async function loadColumn(colId, isLoadMore = false) {
  const mine = shownBoard;
  // A later page has its button to try again with.
  const wait = (fetch) => (isLoadMore ? fetch() : read(fetch));
  try {
    const col = columnById[colId];
    const offset = isLoadMore ? offsets.value[colId] : 0;
    const query = { status: col.statuses.join(','), limit: PAGE_SIZE, offset };
    let res;
    if (inMode.value) {
      res = await reads.read(() => wait(() => pageMode.listTasks(query)));
    } else {
      res = await reads.read(() => wait(() => (isGlobal.value ? fetchGlobalTasks(query) : fetchTasks(workspaceId.value, { ...query, withForks: true }))));
      // Write-through, same as the other lists: what the server just returned is
      // what the local copy should hold. A teammate's tasks are never in it.
      cacheTasks(sharedCache(), res.tasks || []);
    }
    if (mine !== shownBoard) return;
    const fetched = res.tasks || [];
    if (!isLoadMore) {
      // Drop any locally-known tasks for this column that no longer exist server-side.
      tasks.value = tasks.value.filter(t => !col.statuses.includes(listedAs(t)));
    }
    fetched.forEach(upsert);
    offsets.value[colId] = offset + fetched.length;
    hasMore.value[colId] = fetched.length === PAGE_SIZE;
  } catch (err) {
    if (mine !== shownBoard) return;
    if (inMode.value && pageMode.lost(err)) return pageMode.leave();
    notifyError(`Failed to load ${colId} tasks: ` + err.message);
  }
}

async function loadAll() {
  abandon();
  const mine = (shownBoard += 1);
  loading.value = true;
  // Stale first: an empty board fills from the local copy, then each column
  // replaces its own tasks as the server answers for it.
  await paintFromCache();
  if (mine !== shownBoard) return;
  if (tasks.value.length > 0) loading.value = false;
  await loadColumns();
  loading.value = false;
}

function loadColumns() {
  return Promise.all(columns.value.map(c => loadColumn(c.id)));
}

// ---- Drag & drop ----
const draggingId = ref(null);
const dragFromColId = ref(null);
const dragOverColId = ref(null);
const dragOverBeforeId = ref(undefined); // task id to insert before, or null = end of column

function onDragStart(e, task, colId) {
  if (!canDrag(task)) return;
  draggingId.value = task.id;
  dragFromColId.value = colId;
  e.dataTransfer.effectAllowed = 'move';
  // Firefox requires data to be set for dnd to initiate.
  try { e.dataTransfer.setData('text/plain', String(task.id)); } catch (_) {}
}

function onDragEnd() {
  draggingId.value = null;
  dragFromColId.value = null;
  dragOverColId.value = null;
  dragOverBeforeId.value = undefined;
}

function onColumnDragOver(e, colId) {
  if (!draggingId.value || columnById[colId].locked) return;
  e.preventDefault();
  // Only initialize when entering a new column; card-level handler refines position.
  if (dragOverColId.value !== colId) {
    dragOverColId.value = colId;
    dragOverBeforeId.value = null;
  }
}

function onCardDragOver(e, colId, task) {
  if (!draggingId.value || columnById[colId].locked) return;
  e.preventDefault();
  const rect = e.currentTarget.getBoundingClientRect();
  const after = e.clientY > rect.top + rect.height / 2;
  dragOverColId.value = colId;
  if (!after) {
    dragOverBeforeId.value = task.id;
  } else {
    const col = buckets.value[colId];
    const idx = col.findIndex(t => String(t.id) === String(task.id));
    const next = col[idx + 1];
    dragOverBeforeId.value = next ? next.id : null;
  }
}

async function onDrop(e, colId) {
  if (!draggingId.value) return;
  e.preventDefault();
  const id = draggingId.value;
  const fromColId = dragFromColId.value;
  const beforeId = dragOverBeforeId.value;
  onDragEnd();

  const task = tasks.value.find(t => String(t.id) === String(id));
  if (!task) return;

  const col = columnById[colId];
  if (col.locked) return;
  // Moving in from another column adopts the column's drop-status; reordering
  // within a multi-status column (Done) preserves the card's exact status.
  const newStatus = col.statuses.includes(task.status) ? task.status : col.dropStatus;

  if (col.sortBy === 'recent') {
    if (task.status === newStatus) return;
    const snapshot = { status: task.status, updatedAt: task.updatedAt, timing: task.timing ?? null };
    upsert({ id: task.id, status: newStatus, updatedAt: new Date().toISOString() }); // optimistic: newest first
    try {
      // The server's timestamp replaces this clock's, or a live update stamped
      // earlier than it would be ignored as stale.
      const res = await updateTaskStatus(workspaceOf(task), id, newStatus);
      if (res?.task) upsert(res.task);
    } catch (err) {
      upsert({ id: task.id, ...snapshot }); // revert
      notifyError('Move failed: ' + ((err && err.message) || 'failed to move task'), null, ongoingTaskLink(err));
    }
    return;
  }

  // Neighbours in the target column, excluding the dragged task itself.
  const neighbours = buckets.value[colId].filter(t => String(t.id) !== String(id));
  let pos = beforeId == null ? neighbours.length : neighbours.findIndex(t => String(t.id) === String(beforeId));
  if (pos === -1) pos = neighbours.length;
  const prev = neighbours[pos - 1];
  const next = neighbours[pos];

  const newOrder = orderBetween(prev, next);

  // No-op: same column, same status, dropped in its current slot.
  if (fromColId === colId && task.status === newStatus && getOrder(task) === newOrder) return;

  const snapshot = { status: task.status, sortOrder: getOrder(task), timing: task.timing ?? null };
  upsert({ id: task.id, status: newStatus, sortOrder: newOrder }); // optimistic

  try {
    if (task.status !== newStatus) {
      await updateTaskStatus(workspaceOf(task), id, newStatus);
    }
    await updateTaskOrder(workspaceOf(task), id, newOrder);
  } catch (err) {
    upsert({ id: task.id, status: snapshot.status, sortOrder: snapshot.sortOrder, timing: snapshot.timing }); // revert
    const msg = (err && err.message) || 'failed to move task';
    notifyError('Move failed: ' + msg, null, ongoingTaskLink(err));
  }
}

// A card opens beside the board on a large screen, in the Pano's chat
// column, and as its own page otherwise.
function openTask(t) {
  if (draggingId.value) return;
  const beside = workspaceId.value ? `/workspaces/${workspaceOf(t)}/board/chat/${t.id}` : `/kanban/chat/${workspaceOf(t)}/${t.id}`;
  const wide = globalThis.matchMedia?.('(min-width: 1024px)').matches;
  router.push(link({ path: wide ? beside : `/workspaces/${workspaceOf(t)}/tasks/${t.id}`, query: route.query }));
}

// ---- Context menu / move task ----
const contextMenu = ref({ show: false, x: 0, y: 0, task: null });

// The same list TaskFeed reads. See useTaskContextMenu for why it is shared.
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
const showMoveModal = ref(false);
const taskToMoveId = ref(null);
const taskToMoveTitle = ref('');
const taskToMoveWorkspaceId = ref(null);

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
    taskToMoveId.value = task.id;
    taskToMoveTitle.value = task.title;
    taskToMoveWorkspaceId.value = workspaceOf(task);
    showMoveModal.value = true;
  }
}

function closeMoveModal() {
  showMoveModal.value = false;
  taskToMoveId.value = null;
  taskToMoveTitle.value = '';
  taskToMoveWorkspaceId.value = null;
}

async function onMoveConfirm(destinationWorkspaceId) {
  const taskId = taskToMoveId.value;
  if (!taskId) return;
  try {
    const moved = await moveTask(taskToMoveWorkspaceId.value, taskId, destinationWorkspaceId);
    // A moved task leaves the board unless its new workspace is on it too.
    if (isListed(destinationWorkspaceId)) upsert(moved.task);
    else removeTask(taskId);
    notifySuccess(moveNotice(moved));
  } catch (err) {
    notifyError('Move Error: ' + err.message);
  } finally {
    closeMoveModal();
  }
}

// ---- Live updates ----
// The account's stream: a workspace's own leaves out its forks' tasks.
const { connect, disconnect, events, isConnected } = useEventBus();
useStreamReconnect(isConnected, loadColumns);

watch(() => events.value.length, (newLen, oldLen) => {
  if (newLen <= oldLen) return;
  events.value.slice(oldLen).forEach(raw => {
    // In a page mode, its events and nothing else: your own tasks are not on
    // its board.
    const ev = inMode.value ? pageMode.event(raw) : raw;
    if (!ev) return;
    if (ev.type === 'task.deleted') {
      removeTask(ev.payload?.id);
      reads.changed();
      return;
    }
    if (['task.created', 'task.updated', 'status.updated', 'respond.ack'].includes(ev.type)) {
      const t = ev.payload;
      if (!t) return;
      if (t.workspaceId && !isListed(t.workspaceId)) return;
      // A task moved out of the board's workspace or member filter leaves it.
      if (inMode.value && !pageMode.inFilter(t)) {
        removeTask(t.id);
        reads.changed();
        return;
      }
      const existing = tasks.value.find(x => String(x.id) === String(t.id));
      if (existing && existing.updatedAt && t.updatedAt &&
          new Date(existing.updatedAt).getTime() > new Date(t.updatedAt).getTime()) return;
      upsert(t);
      reads.changed();
    }
  });
});

// The cards name their workspace, so the list has to be there to name it.
// The shell fetches it too; this only matters on a first load straight here.
// Beside the board, never before it: the tasks on this device show meanwhile.
function loadNames() {
  abandonNames();
  if (inMode.value) readNames(() => pageMode.loadWorkspaces()).catch(() => {});
  else if (isGlobal.value && workspaceStore.workspaces.length === 0) readNames(() => workspaceStore.fetchWorkspaces({ rethrow: true })).catch(() => {});
}

onMounted(() => {
  loadNames();
  loadAll();
  connect();
  clock = setInterval(() => { now.value = Date.now(); }, 30000);
});

onUnmounted(() => {
  disconnect();
  clearInterval(clock);
});

// A page mode's filters are in the URL: a new one reads the board again.
const modeFilters = computed(() => (inMode.value ? JSON.stringify(pageMode.filters.value) : ''));

watch([workspaceId, modeKey], loadNames);

watch([workspaceId, modeKey, modeFilters], () => {
  tasks.value = [];
  offsets.value = Object.fromEntries(allColumns.map(c => [c.id, 0]));
  hasMore.value = Object.fromEntries(allColumns.map(c => [c.id, false]));
  loadAll();
});

// Back once the chat beside the board closes: the column fetches its own tasks.
watch(scheduledShown, (on) => {
  if (on) loadColumn('scheduled');
});
</script>

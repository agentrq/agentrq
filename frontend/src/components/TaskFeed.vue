<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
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
      :currentWorkspaceId="actedOnWorkspaceId"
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
      <div class="space-y-4">
        <p v-if="!displayGroups.length && (waiting || !loadingTasks)" class="py-16 text-center text-xs text-gray-500 dark:text-zinc-400" data-test="task-list-empty">{{ waiting ? SERVER_AWAY : EMPTY[filter] }}</p>

        <ListGroup v-for="grp in displayGroups" :key="grp.id" :label="grp.title" :count="grp.tasks.length" :hint="grp.hint" sticky quiet-fold caps class="-mx-2"
                   :folded="isFolded(grp.id)" @update:folded="toggleFold(grp.id)">
          <template v-if="grp.tone" #icon><span class="size-5 shrink-0 flex items-center" :class="!narrow && 'justify-center'"><SidebarTaskMark :tone="grp.tone" /></span></template>
          <WorkspaceTaskRow v-for="t in grp.tasks" :key="t.id" :task="t" :narrow="narrow" :column="!wide" :fork="forkName(t)" :forks="forkIds.length > 0"
                            :actions="swipeActions(t, isArchived, { reorder: canReorder(grp, t), spinUp: canSpinUp(t, workspaceStore.getWorkspace(workspaceOf(t))) })"
                            @open="openTask(t)" @menu="openContextMenu($event, t)" @action="(key, e) => onSwipeAction(key, e, t)">
            <template v-if="filter === 'pending' && agentIsOn(t) && asksToRun(t)" #answer>
              <PermissionAnswer :task="t" name="feed" named @allow="handleAction(t, 'allow')" @deny="handleAction(t, 'deny')" @open="openTask(t)" />
            </template>
            <template v-else-if="filter === 'pending' && agentIsOn(t)" #quick>
              <AnswerIcons :card="String(t.id)" name="feed" :allow="requiresAllowDeny(t) ? 'Assign to agent' : ''" :deny="requiresAllowDeny(t)" @allow="handleAction(t, 'allow')" @deny="handleAction(t, 'deny')" @open="openTask(t)" />
            </template>
          </WorkspaceTaskRow>
        </ListGroup>

        <LoadMoreButton v-if="moreCategories.length" :loading="loadingMore" @click="loadMore" />
      </div>
    </div>
    

  </div>
</template>

<script setup>
import { ref, computed, watch, onMounted, onUnmounted } from 'vue';
import { useRouter } from 'vue-router';
import { deleteTask, respondToTask, updateTaskOrder, updateTaskStatus, updateTaskAssignee, moveTask, fetchTasks } from '../api';
import { moveNotice } from '../utils/moveNotice';
import AnswerIcons from './AnswerIcons.vue';
import PermissionAnswer from './PermissionAnswer.vue';
import { answerPendingPermission, pendingCard } from '../composables/usePendingPermission';
import { waitsOnPerson } from '../composables/useWaiting';
import { useCron } from '../composables/useCron';
import { listedAs } from '../composables/useTaskStatusStyle';
import { menuItemsFor, parseSelection } from '../composables/useTaskContextMenu';
import { useExtensionSurfaces } from '../composables/useExtensionSurfaces';
import ExtensionViewPanel from './ExtensionViewPanel.vue';
import DeleteModal from './DeleteModal.vue';
import MoveTaskModal from './MoveTaskModal.vue';
import { orderForStep } from '../composables/useKanbanOrder';
import ContextMenu from './ContextMenu.vue';
import LoadMoreButton from './LoadMoreButton.vue';
import { canEditTask, canDeleteTask, canMoveTask, swipeActions, taskEditPath } from '../composables/useTaskRowActions';
import ListGroup from './ListGroup.vue';
import SidebarTaskMark from './SidebarTaskMark.vue';
import WorkspaceTaskRow from './WorkspaceTaskRow.vue';
import { useFoldedRows } from '../composables/useFoldedRows';
import { buildTaskGroups, groupByDay, groupByNeed, lastMessageOf } from '../composables/useTaskGroups';
import { useToasts } from '../composables/useToasts';
import { canSpinUp, useSpinUp } from '../composables/useSpinUp';
import { useWorkspaceStore } from '../stores/workspaceStore';
import SpinUpPopover from './SpinUpPopover.vue';
import { SERVER_AWAY, useServerWait } from '../composables/useServerWait';
import { forkShortName } from '../composables/useWorkspaceForks';

const { getNextRunDate } = useCron();

const { read, abandon, waiting } = useServerWait();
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
const spinUp = useSpinUp();

// The list holds the workspace's tasks and its forks', each acted on in its own.
const workspaceOf = (t) => String(t.workspaceId || props.workspaceId);
const forkOf = (t) => (workspaceOf(t) === String(props.workspaceId) ? null : workspaceStore.getWorkspace(workspaceOf(t)));
// Its name without the parent's, which the page is titled by.
const forkName = (t) => (forkOf(t) ? forkShortName(forkOf(t), workspaceStore.getWorkspace(props.workspaceId)) : '');
const isListed = (id) => String(id) === String(props.workspaceId) || String(workspaceStore.getWorkspace(id)?.forkOfId) === String(props.workspaceId);
const agentIsOn = (t) => (workspaceOf(t) === String(props.workspaceId) ? props.isAgentConnected : workspaceStore.isAgentConnected(workspaceOf(t)));

const lists = () => [ongoingTasks, notStartedTasks, scheduledTasks, pendingTasks, completedTasks];
// A task moved: named by its new workspace, or gone when that is not on this list.
function onMoved(taskId, workspaceId) {
  for (const list of lists()) {
    list.value = isListed(workspaceId)
      ? list.value.map(x => (String(x.id) === String(taskId) ? { ...x, workspaceId } : x))
      : list.value.filter(x => String(x.id) !== String(taskId));
  }
  emitUpdatedTasks();
}

function onSwipeAction(key, event, task) {
  if (key === 'up' || key === 'down') reorderTask(task, key === 'up' ? -1 : 1);
  else if (key === 'spinUp') openSpinUp(event, task);
  else if (key === 'move') triggerMove(task);
  else if (key === 'edit') triggerEdit(task);
  else triggerDelete(task);
}

function openSpinUp(event, task) {
  const rect = event.currentTarget.getBoundingClientRect();
  spinUp.open(task, workspaceStore.getWorkspace(workspaceOf(task)), { x: rect.right, y: rect.bottom, top: rect.top });
}

// The task is the fork's now, unless the move itself is what failed.
function onSpinUpDone({ task, fork, failedStep }) {
  if (fork && failedStep !== 'move') onMoved(task.id, fork.id);
}

// The workspace of the task being moved or deleted.
const actedOnWorkspaceId = ref('');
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
const loadingMore = ref(false);
// The most the server answers at once: a section counts only what is loaded.
const PAGE_SIZE = 50;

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
    const fetch = () => fetchTasks(props.workspaceId, { ...query, limit: PAGE_SIZE, offset, withForks: true });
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

// Each status is paged by itself, and one section can hold several.
const SHOWN = { active: ['ongoing', 'notstarted', 'scheduled'], ongoing: ['ongoing'], notstarted: ['notstarted'], scheduled: ['scheduled'], pending: ['pending'], completed: ['completed'] };
const moreCategories = computed(() => {
  const more = { ongoing: ongoingHasMore, notstarted: notStartedHasMore, scheduled: scheduledHasMore, pending: pendingHasMore, completed: completedHasMore };
  return (SHOWN[props.filter] || []).filter((c) => more[c].value);
});
async function loadMore() {
  if (loadingMore.value) return;
  loadingMore.value = true;
  try {
    await Promise.all(moreCategories.value.map((c) => fetchGroup(c, true)));
  } finally {
    loadingMore.value = false;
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
});

// A fork merged back is gone, and its tasks are the workspace's.
const forkIds = computed(() => workspaceStore.workspaces.filter(w => String(w.forkOfId) === String(props.workspaceId)).map(w => String(w.id)));
watch(forkIds, (now, before) => {
  if (!before.some(id => !now.includes(id))) return;
  loadAllForFilter();
});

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
        emitUpdatedTasks();
        return;
      }

      if (ev.type === 'task.updated' || ev.type === 'task.created' || ev.type === 'status.updated' || ev.type === 'respond.ack') {
        let t = ev.payload;
        if (t && t.workspaceId && !isListed(t.workspaceId)) {
          if (lists().some(l => l.value.some(x => String(x.id) === String(t.id)))) onMoved(t.id, t.workspaceId);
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

        // An event carries the messages, not the list's last one.
        t = { ...t, lastMessage: lastMessageOf(t) || lists().flatMap(l => l.value).find(x => String(x.id) === String(t.id))?.lastMessage };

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
        emitUpdatedTasks();
      }
    });
  }
});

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

const { isFolded, toggleFold } = useFoldedRows('agentrq:tasksFoldedSections');
const EMPTY = {
  active: 'No active tasks found (includes not started and ongoing).', notstarted: 'No tasks waiting to start.', pending: 'No tasks pending your attention.',
  ongoing: 'No tasks currently in progress.', completed: 'No completed tasks found.', scheduled: 'No scheduled tasks configured.',
};
// The sections of every workspace's list, the workspace's last finished tasks after them.
const displayGroups = computed(() => {
  const f = props.filter;
  const loaded = {
    ongoing: ongoingTasks.value, scheduled: scheduledTasks.value, pending: pendingTasks.value, completed: completedTasks.value,
    notstarted: [...notStartedTasks.value].sort((a, b) => getTaskOrder(a) - getTaskOrder(b)),
  };
  const groups = buildTaskGroups((SHOWN[f] || []).flatMap((c) => loaded[c]), f, { nextRunAt: getNextRunDate });
  if (f === 'completed') return groupByDay(groups);
  const recent = f === 'active' ? [...completedTasks.value].sort((a, b) => new Date(b.updatedAt) - new Date(a.updatedAt)).slice(0, 3) : [];
  return [
    ...groupByNeed(groups, agentIsOn),
    ...(recent.length ? [{ id: 'recent', title: 'Recently completed', tone: 'completed', hint: '', tasks: recent }] : []),
  ];
});

function startCreate() {
  router.push(`/workspaces/${props.workspaceId}/tasks/new`);
}

function openTask(task) {
  const query = router.currentRoute.value.query;
  if (listedAs(task) === 'cron') {
    router.push({
      path: `/workspaces/${workspaceOf(task)}/tasks/${task.id}/instances`,
      query
    });
    return;
  }
  router.push({
    path: `/workspaces/${workspaceOf(task)}/tasks/${task.id}`,
    query
  });
}

function triggerEdit(task) {
  router.push(taskEditPath({ ...task, workspaceId: workspaceOf(task) }));
}

async function triggerDelete(task) {
  taskToDeleteId.value = task.id;
  actedOnWorkspaceId.value = workspaceOf(task);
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
    await deleteTask(actedOnWorkspaceId.value, taskId);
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
  actedOnWorkspaceId.value = workspaceOf(task);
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
    const moved = await moveTask(actedOnWorkspaceId.value, taskId, destinationWorkspaceId);
    onMoved(taskId, destinationWorkspaceId);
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

// Each workspace has a queue of its own, so a task moves among its own only.
const queueOf = (grp, task) => grp.tasks.filter(x => workspaceOf(x) === workspaceOf(task));

// A lone task has nowhere to move, so it gets no up/down buttons.
function canReorder(grp, task) {
  return !props.isArchived && task.status === 'notstarted' && grp.id === 'notstarted' && queueOf(grp, task).length > 1;
}

async function reorderTask(task, direction) {
  const group = displayGroups.value.find(g => g.id === 'notstarted');
  if (!group) return;
  const newOrder = orderForStep(queueOf(group, task), task, direction);
  if (newOrder === null) return;

  try {
    await updateTaskOrder(workspaceOf(task), task.id, newOrder);
    await fetchGroup('notstarted');
  } catch (err) {
    notifyError('Reorder Error: ' + err.message);
  }
}

defineExpose({ startCreate });
</script>

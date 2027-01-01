<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A task under its workspace, in a section that says how it stands: its
     title, what it needs of the person, its fork and its time. -->
<template>
  <TaskSwipeRow :row-key="task.id" :enabled="narrow && actions.length > 0" :actions="actions"
                @action="(key, e) => emit('action', key, e)" class="rounded-md">
    <div @click="emit('open')" @contextmenu.prevent.stop="emit('menu', $event)" data-test="workspace-task"
         class="group relative cursor-pointer rounded-md px-2 py-1 min-h-8 flex flex-col justify-center hover:bg-gray-50 dark:hover:bg-zinc-800/50">
      <!-- Every text stands on the title's line of writing, whatever its size; what is drawn is centred. -->
      <div class="flex items-baseline gap-2 min-w-0">
        <div class="relative flex-1 min-w-0 flex items-baseline gap-2.5">
          <h3 class="min-w-0 truncate text-[13px] leading-5 font-medium text-gray-800 dark:text-zinc-100" :class="!small && said && !named && 'shrink-0 max-w-[60%]'" :title="task.title">{{ task.title }}</h3>
          <p v-if="!small && said" class="truncate text-xs leading-4" :class="[saidClass, named ? 'shrink-0' : 'flex-1 min-w-0']" data-test="task-said" :title="said">{{ said }}</p>
          <!-- Over the end of that line, so nothing in the row moves as they show. A tablet never shows them: a tap is the row's. -->
          <div v-if="!narrow && actions.length" class="absolute right-0 inset-y-0 flex items-center gap-0.5 pl-3 bg-gray-50 dark:bg-[#1f1f22] opacity-0 pointer-coarse:pointer-events-none group-hover:opacity-100 focus-within:opacity-100">
            <button v-for="a in actions" :key="a.key" type="button" :title="ROW_ACTION_TITLES[a.key]" :aria-label="ROW_ACTION_TITLES[a.key]" @click.stop="emit('action', a.key, $event)"
                    :class="a.key === 'delete' ? 'hover:text-red-500 hover:bg-red-50 dark:hover:bg-red-500/10' : 'hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-200 dark:hover:bg-zinc-700'"
                    class="text-gray-500 p-1 rounded-md">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" :stroke-width="a.key === 'up' || a.key === 'down' ? 3 : 2"><path stroke-linecap="round" stroke-linejoin="round" :d="ROW_ACTION_ICONS[a.key]" /></svg>
            </button>
          </div>
        </div>

        <span v-if="isPaused" class="shrink-0 text-[11px] leading-4 text-orange-600 dark:text-orange-400" data-test="task-paused">{{ PAUSED_LABEL }}</span>
        <WaitingOnLabel v-if="!small" :task="task" class="shrink-0 items-baseline! *:[svg]:self-center" />
        <OwnerAvatar v-if="owner" :owner="owner" :label="!small" :class="!small && 'w-32'" class="shrink-0 self-center" data-test="task-owner" />
        <span v-if="!small && forks" data-test="task-fork" :title="fork && `In the fork ${fork}`" class="w-40 shrink-0 flex items-baseline gap-1.5 text-xs leading-4 text-gray-500 dark:text-zinc-400"><template v-if="fork"><ForkIcon class="size-3 shrink-0 self-center text-gray-400 dark:text-zinc-500" /><span class="truncate">{{ fork }}</span></template></span>
        <!-- What answers it where nothing more is to be read. -->
        <div v-if="$slots.quick && !small" class="shrink-0 self-center -my-1" @click.stop><slot name="quick" /></div>
        <!-- Its own: each fork may run another. Kept when empty, so the times and icons are columns. -->
        <span class="w-4 shrink-0 self-center flex justify-center" :role="task.agent && 'img'" :aria-label="task.agent" data-test="task-agent"><AgentLogo v-if="task.agent" :name="task.agent" :size="14" @pointerenter="showAgent" @pointerleave="hideAgent" /></span>
        <span :class="small ? !isSchedule && 'w-7' : isSchedule ? 'w-16' : 'w-9'" class="shrink-0 text-right text-[11px] leading-4 tabular-nums text-gray-500 dark:text-zinc-400" :title="whenTip" data-test="task-when">{{ when }}</span>
      </div>

      <!-- The second line, where there is something for it: what it needs, in a column its fork too. -->
      <div v-if="small && (place || said || task.waitingOn || $slots.quick)" class="min-w-0 flex items-center gap-1.5 text-[11px] leading-4 text-gray-500 dark:text-zinc-400">
        <span v-if="place" data-test="task-fork" :title="`In the fork ${fork}`" class="shrink-0 max-w-[45%] flex items-center gap-1"><ForkIcon class="size-3 shrink-0" /><span class="truncate">{{ fork }}</span></span>
        <span v-if="place && said" aria-hidden="true">·</span>
        <WaitingOnLabel v-if="!named" :task="task" class="shrink-0" />
        <span v-if="said" class="truncate" :class="[saidClass, named ? 'shrink-0' : 'min-w-0']" data-test="task-said">{{ said }}</span>
        <span v-if="$slots.quick" class="ml-auto -mr-1 -my-2.5 shrink-0" @click.stop><slot name="quick" /></span>
      </div>

      <!-- What answers it, where the person already is. -->
      <div v-if="$slots.answer" class="pt-1 pb-1" @click.stop><slot name="answer" /></div>
    </div>
  </TaskSwipeRow>
</template>

<script setup>
import { computed, onBeforeUnmount } from 'vue';
import AgentLogo from './AgentLogo.vue';
import ForkIcon from './ForkIcon.vue';
import OwnerAvatar from './OwnerAvatar.vue';
import TaskSwipeRow from './TaskSwipeRow.vue';
import WaitingOnLabel from './WaitingOnLabel.vue';
import { taskAgentTip } from '../composables/useAgentPicker';
import { shortAgo } from '../composables/useCardTiming';
import { isOneTime, useCron } from '../composables/useCron';
import { asksPerson, lastMessageOf } from '../composables/useTaskGroups';
import { ROW_ACTION_ICONS, ROW_ACTION_TITLES } from '../composables/useTaskRowActions';
import { pendingCard } from '../composables/usePendingPermission';
import { PAUSED_LABEL, listedAs } from '../composables/useTaskStatusStyle';
import { withClock } from '../composables/useTimeFormat';
import { fitsInRow, readToolInput } from '../composables/useToolInput';
import { waitsOnPerson } from '../composables/useWaiting';
import { useTooltipStore } from '../stores/tooltipStore';
import { useWorkspaceStore } from '../stores/workspaceStore';

const props = defineProps({
  task: { type: Object, required: true },
  actions: { type: Array, default: () => [] },
  /** A phone: its buttons behind a swipe. */
  narrow: { type: Boolean, default: false },
  /** A column beside another pane: two lines, its buttons on hover. */
  column: { type: Boolean, default: false },
  /** The name of the fork it is in, and whether the list keeps a column for one. */
  fork: { type: String, default: '' },
  forks: { type: Boolean, default: false },
  /** Whose task it is, on a list of several people's. */
  owner: { type: Object, default: null },
});
const emit = defineEmits(['open', 'menu', 'action']);
const { formatCron, getNextRunLabel, getNextRunDateTime } = useCron();

const small = computed(() => props.narrow || props.column);
// A phone's row is one line, unless it needs the person: its fork is on its page.
const place = computed(() => (props.column ? props.fork : ''));
const isSchedule = computed(() => listedAs(props.task) === 'cron');
const isPaused = computed(() => props.task.status === 'paused');
const last = computed(() => lastMessageOf(props.task));
const cadence = (cron) => (isOneTime(cron) ? `Once, ${getNextRunDateTime(cron)}` : formatCron(cron));
// A command waiting for the person's answer, which the task's own page takes.
const asked = computed(() => {
  const card = pendingCard(props.task);
  return card ? readToolInput(card.metadata) : null;
});
// Never cut: an Allow may be under it.
const named = computed(() => !!asked.value && fitsInRow(asked.value.tool || ''));
// A row says only what its task needs of the person; what was written is on its page.
const needs = computed(() => {
  if (asked.value) return `Asks to use ${asked.value.tool || 'a tool'}`;
  if (waitsOnPerson(props.task)) return props.task.status === 'notstarted' ? 'For you' : 'Asks you';
  return asksPerson(props.task) ? 'Asks you' : '';
});
const refused = computed(() => props.task.status === 'rejected');
const said = computed(() => needs.value || (refused.value ? 'Rejected' : isSchedule.value ? cadence(props.task.cronSchedule) : ''));
const saidClass = computed(() => (refused.value ? 'font-medium text-red-600 dark:text-red-400' : needs.value ? 'font-medium text-amber-700 dark:text-amber-400' : 'text-gray-500 dark:text-zinc-400'));

// A mouse's only: iOS takes a tap that shows one for a hover, and opens nothing.
// Hidden with the row too, which a live update can take from under the pointer.
let agentShown = false;
function showAgent(event) {
  if (event.pointerType !== 'mouse') return;
  agentShown = true;
  useTooltipStore().show(event, taskAgentTip(useWorkspaceStore().getWorkspace(props.task.workspaceId), props.task), 'left');
}
function hideAgent() {
  if (agentShown) useTooltipStore().hide();
  agentShown = false;
}
onBeforeUnmount(hideAgent);

const at = computed(() => last.value?.at || (props.task.status === 'notstarted' ? props.task.createdAt : props.task.updatedAt));
const when = computed(() => {
  // A paused schedule has no next run.
  if (isSchedule.value && isPaused.value) return '';
  if (isSchedule.value) return getNextRunLabel(props.task.cronSchedule, props.task.missedAt).replace(/^In /, 'in ');
  return shortAgo(at.value).replace(' ago', '');
});
const full = (iso) => new Date(iso).toLocaleString(undefined, withClock({ month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' }));
const whenTip = computed(() => (isSchedule.value
  ? (isPaused.value ? '' : `Runs next ${getNextRunDateTime(props.task.cronSchedule, props.task.missedAt)}`)
  : `${last.value ? 'Last message' : 'Changed'} ${full(at.value)}, made ${full(props.task.createdAt)}`));
</script>

<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A task under its workspace, in a section that says how it stands: its
     title under the workspace's name, then the last word said in it, as a
     mailbox shows a message's opening. -->
<template>
  <TaskSwipeRow :row-key="task.id" :enabled="narrow && actions.length > 0" :actions="actions"
                @action="(key, e) => emit('action', key, e)" class="rounded-md">
    <div @click="emit('open')" @contextmenu.prevent.stop="emit('menu', $event)" data-test="workspace-task"
         class="group relative cursor-pointer rounded-md px-2 py-1 min-h-8 flex flex-col justify-center hover:bg-gray-50 dark:hover:bg-zinc-800/50">
      <!-- Every text stands on the title's line of writing, whatever its size; what is drawn is centred. -->
      <div class="flex items-baseline gap-2 min-w-0">
        <!-- Under its workspace's name; a phone has no width for that, and starts where the workspace does. -->
        <span v-if="!narrow" class="w-5 shrink-0" data-test="task-indent" />

        <div class="relative flex-1 min-w-0 flex items-baseline gap-2.5">
          <h3 class="min-w-0 truncate text-[13px] leading-5 font-medium text-gray-800 dark:text-zinc-100" :class="!small && said && 'shrink-0 max-w-[60%]'" :title="task.title">{{ task.title }}</h3>
          <p v-if="!small && (lead || said)" class="flex-1 min-w-0 truncate text-xs leading-4 text-gray-500 dark:text-zinc-400" data-test="task-said" :title="said"><span v-if="lead" class="mr-1" :class="leadClass">{{ lead }}</span>{{ said }}</p>
          <!-- Over the end of that line, so nothing in the row moves as they show. -->
          <div v-if="!narrow && actions.length" class="absolute right-0 inset-y-0 flex items-center gap-0.5 pl-3 bg-gray-50 dark:bg-[#1f1f22] opacity-0 group-hover:opacity-100 focus-within:opacity-100">
            <button v-for="a in actions" :key="a.key" type="button" :title="ROW_ACTION_TITLES[a.key]" :aria-label="ROW_ACTION_TITLES[a.key]" @click.stop="emit('action', a.key, $event)"
                    :class="a.key === 'delete' ? 'hover:text-red-500 hover:bg-red-50 dark:hover:bg-red-500/10' : 'hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-200 dark:hover:bg-zinc-700'"
                    class="text-gray-500 p-1 rounded-md">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" :stroke-width="a.key === 'up' || a.key === 'down' ? 3 : 2"><path stroke-linecap="round" stroke-linejoin="round" :d="ROW_ACTION_ICONS[a.key]" /></svg>
            </button>
          </div>
        </div>

        <span v-if="task.status === 'paused'" class="shrink-0 text-[11px] leading-4 text-orange-600 dark:text-orange-400" data-test="task-paused">{{ PAUSED_LABEL }}</span>
        <WaitingOnLabel v-if="!small" :task="task" class="shrink-0 items-baseline! *:[svg]:self-center" />
        <OwnerAvatar v-if="owner" :owner="owner" :label="!small" :class="!small && 'w-32'" class="shrink-0 self-center" data-test="task-owner" />
        <span v-if="!small && forks" data-test="task-fork" :title="fork && `In the fork ${fork}`" class="w-40 shrink-0 flex items-baseline gap-1.5 text-xs leading-4 text-gray-500 dark:text-zinc-400"><template v-if="fork"><ForkIcon class="size-3 shrink-0 self-center text-gray-400 dark:text-zinc-500" /><span class="truncate">{{ fork }}</span></template></span>
        <!-- What answers it where nothing more is to be read. -->
        <div v-if="$slots.quick && !small" class="shrink-0 self-center -my-1" @click.stop><slot name="quick" /></div>
        <span :class="small ? '' : 'w-16'" class="shrink-0 text-right text-[11px] leading-4 tabular-nums text-gray-500 dark:text-zinc-400" :title="whenTip" data-test="task-when">{{ when }}</span>
      </div>

      <!-- The second line: where it is, then what it needs; a narrow column has room for the last word. -->
      <div v-if="small && (fork || lead || said || task.waitingOn || $slots.quick)" :class="!narrow && 'pl-7'" class="min-w-0 flex items-center gap-1.5 text-[11px] leading-4 text-gray-500 dark:text-zinc-400">
        <span v-if="fork" data-test="task-fork" :title="`In the fork ${fork}`" class="shrink-0 max-w-[45%] flex items-center gap-1"><ForkIcon class="size-3 shrink-0" /><span class="truncate">{{ fork }}</span></span>
        <span v-if="fork && (lead || said)" aria-hidden="true">·</span>
        <WaitingOnLabel :task="task" class="shrink-0" />
        <span v-if="lead || said" class="min-w-0 truncate" data-test="task-said"><span v-if="lead" class="mr-1" :class="leadClass">{{ lead }}</span>{{ said }}</span>
        <span v-if="$slots.quick" class="ml-auto -mr-1 -my-2.5 shrink-0" @click.stop><slot name="quick" /></span>
      </div>

      <!-- What answers it, where the person already is. -->
      <div v-if="$slots.answer" :class="!narrow && 'pl-7'" class="pt-1 pb-1" @click.stop><slot name="answer" /></div>
    </div>
  </TaskSwipeRow>
</template>

<script setup>
import { computed, useSlots } from 'vue';
import ForkIcon from './ForkIcon.vue';
import OwnerAvatar from './OwnerAvatar.vue';
import TaskSwipeRow from './TaskSwipeRow.vue';
import WaitingOnLabel from './WaitingOnLabel.vue';
import { shortAgo } from '../composables/useCardTiming';
import { isOneTime, useCron } from '../composables/useCron';
import { asksPerson, lastMessageOf } from '../composables/useTaskGroups';
import { ROW_ACTION_ICONS, ROW_ACTION_TITLES } from '../composables/useTaskRowActions';
import { pendingCard } from '../composables/usePendingPermission';
import { PAUSED_LABEL, listedAs } from '../composables/useTaskStatusStyle';
import { withClock } from '../composables/useTimeFormat';
import { readToolInput } from '../composables/useToolInput';
import { waitsOnPerson } from '../composables/useWaiting';
import { plainLine } from '../utils/plainLine';

const props = defineProps({
  task: { type: Object, required: true },
  actions: { type: Array, default: () => [] },
  /** A phone: two lines, its buttons behind a swipe. */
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
const isSchedule = computed(() => listedAs(props.task) === 'cron');
const last = computed(() => lastMessageOf(props.task));
const cadence = (cron) => (isOneTime(cron) ? `Once, ${getNextRunDateTime(cron)}` : formatCron(cron));
// A command waiting for the person's answer, which the task's own page takes.
const asked = computed(() => {
  const card = pendingCard(props.task);
  return card ? readToolInput(card.metadata) : null;
});
// The answer under the row shows the whole command, so the row only names the tool.
const slots = useSlots();
const said = computed(() => {
  if (asked.value && slots.answer) return '';
  if (isSchedule.value) return cadence(props.task.cronSchedule);
  // A phone says what the task needs, and leaves what was written to its page.
  if (props.narrow) return '';
  // As it was sent: a command's * and ` are its own, not markdown.
  if (asked.value) return asked.value.main.replace(/\s+/g, ' ');
  return plainLine(last.value?.text || props.task.body);
});
// What kind of word it is, where that tells something: one that needs the person, or their own.
const needs = computed(() => {
  if (asked.value) return `Asks to use ${asked.value.tool || 'a tool'}${asked.value.main && !slots.answer ? ':' : ''}`;
  if (waitsOnPerson(props.task)) return props.task.status === 'notstarted' ? 'For you:' : 'Asks you:';
  return asksPerson(props.task) ? 'Asks you:' : '';
});
const refused = computed(() => props.task.status === 'rejected');
const lead = computed(() => {
  const word = needs.value || (refused.value ? 'Rejected:' : '');
  if (props.narrow) return word.replace(/:$/, '');
  return word || (!isSchedule.value && !props.owner && last.value?.by === 'human' ? 'You:' : '');
});
const leadClass = computed(() => (refused.value ? 'font-medium text-red-600 dark:text-red-400' : needs.value ? 'font-medium text-amber-700 dark:text-amber-400' : 'text-gray-700 dark:text-zinc-300'));

const at = computed(() => last.value?.at || (props.task.status === 'notstarted' ? props.task.createdAt : props.task.updatedAt));
const when = computed(() => {
  if (isSchedule.value) return getNextRunLabel(props.task.cronSchedule, props.task.missedAt).replace(/^In /, 'in ');
  const ago = shortAgo(at.value);
  return small.value ? ago.replace(' ago', '') : ago;
});
const full = (iso) => new Date(iso).toLocaleString(undefined, withClock({ month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' }));
const whenTip = computed(() => (isSchedule.value
  ? `Runs next ${getNextRunDateTime(props.task.cronSchedule, props.task.missedAt)}`
  : `${last.value ? 'Last message' : 'Changed'} ${full(at.value)}, made ${full(props.task.createdAt)}`));
</script>

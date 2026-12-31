<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A task in a list: a workspace's, every workspace's or a team's, on one
     line, as an issue is in a project. `wide` is for a list with the page to
     itself; on less, what else there is to say goes small under the title.
     Its buttons show on hover, and behind a swipe left on a phone. -->
<template>
  <TaskSwipeRow :row-key="task.id" :enabled="narrow && actions.length > 0" :actions="actions"
                @action="(key, e) => emit('action', key, e)" class="rounded-md" :class="wide ? '-mx-3' : '-mx-2'">
    <div @click="emit('open')" @contextmenu.prevent.stop="emit('menu', $event)"
         class="cursor-pointer group relative flex flex-wrap items-center content-center min-h-10 py-1.5 rounded-md"
         :class="[wide ? 'gap-x-3 px-3' : 'gap-x-2.5 px-2', selected ? 'bg-gray-100 dark:bg-zinc-800' : 'hover:bg-gray-50 dark:hover:bg-zinc-800/50']">

      <div class="w-1.5 h-1.5 rounded-full shrink-0" :class="taskDotClass(task)"></div>
      <!-- Whose task it is: the workspace's where a list holds many, else who it is on. -->
      <span v-if="wide && workspace" data-test="task-workspace" :title="workspace"
            class="w-40 flex items-center gap-1 text-[10px] font-medium text-gray-500 dark:text-zinc-400 bg-gray-50 dark:bg-zinc-800/50 px-1.5 py-0.5 rounded uppercase tracking-tight group-hover:bg-gray-100 dark:group-hover:bg-zinc-700 group-hover:text-black dark:group-hover:text-white transition-colors"><ForkIcon v-if="fork" class="size-2.5 shrink-0" /><span class="truncate">{{ workspace }}</span></span>
      <span v-else-if="wide" data-test="task-assignee" :title="task.assignee === 'agent' ? 'Agent' : 'Human'"
            class="shrink-0 text-gray-500 dark:text-zinc-400 group-hover:text-gray-900 dark:group-hover:text-white transition-colors"><AssigneeIcon :human="task.assignee !== 'agent'" class="size-3.5" /></span>

      <h3 class="flex-1 min-w-0 text-[13px] leading-5 truncate transition-colors font-medium"
          :class="[ selected ? 'text-gray-800 dark:text-zinc-200' :
                    task.status === 'completed' ? 'text-gray-500 dark:text-zinc-500' :
                    'text-gray-700 dark:text-zinc-200 group-hover:text-black dark:group-hover:text-white' ]">
        {{ task.title }}
      </h3>

      <!-- Always laid out: shown only on hover they would move an Allow from under
           the pointer, and a click on a card that just moved is not taken. -->
      <div v-if="!narrow && actions.length" class="shrink-0 flex items-center gap-1 opacity-0 group-hover:opacity-100 focus-within:opacity-100 transition-opacity duration-150">
        <button v-for="a in actions" :key="a.key" type="button" :title="ROW_ACTION_TITLES[a.key]" @click.stop="emit('action', a.key, $event)"
                :class="a.key === 'delete' ? 'hover:text-red-500 hover:bg-red-50 dark:hover:bg-red-500/10' : 'hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-100 dark:hover:bg-zinc-700'"
                class="text-gray-500 p-1 rounded-sm transition-all">
          <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" :stroke-width="a.key === 'up' || a.key === 'down' ? 3 : 2"><path stroke-linecap="round" stroke-linejoin="round" :d="ROW_ACTION_ICONS[a.key]" /></svg>
        </button>
      </div>

      <div class="flex items-center gap-2 shrink-0" :class="wide && 'order-3'">
        <span v-if="fork && wide && !workspace" data-test="task-fork" :title="`In the fork ${fork}`"
              class="flex items-center gap-1 min-w-0 max-w-40 text-[11px] text-gray-500 dark:text-zinc-400"><ForkIcon class="size-3 shrink-0" /><span class="truncate">{{ fork }}</span></span>
        <OwnerAvatar v-if="owner && !wide" :owner="owner" data-test="task-owner" />
        <span :class="wide ? 'min-w-14 text-[10px] uppercase tracking-wider' : 'text-[11px]'" class="text-right text-gray-500 dark:text-zinc-400 font-medium tabular-nums">{{ madeAgo }}</span>
      </div>

      <OwnerAvatar v-if="owner && wide" :owner="owner" label class="order-2 max-w-40" data-test="task-owner" />

      <!-- What else there is to say: beside the title where there is room, else under it. -->
      <div :class="wide ? 'contents' : 'basis-full pl-4 min-w-0 flex items-center gap-x-2 text-[11px] leading-4 text-gray-500 dark:text-zinc-400'">
        <span v-if="(workspace || fork) && !wide" :data-test="workspace ? 'task-workspace' : 'task-fork'" class="flex items-center gap-1 min-w-0"><ForkIcon v-if="fork" class="size-3 shrink-0" /><span class="truncate">{{ workspace || fork }}</span></span>
        <WaitingOnLabel :task="task" class="order-2" />
        <div v-if="task.status === 'cron' && task.cronSchedule" class="order-2 flex items-center gap-1.5 text-[9px] text-gray-500 dark:text-zinc-500 font-medium uppercase tracking-tight shrink-0">
          <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M12 8v4l3 3m6-3a9 9 0 11-18 0 9 9 0 0118 0z" /></svg>
          <span>{{ getNextRunLabel(task.cronSchedule, task.missedAt) }}</span>
        </div>
        <div v-else-if="task.status === 'paused'" data-test="task-paused" class="order-2 text-[9px] text-orange-600 dark:text-orange-400 font-medium uppercase tracking-tight">{{ PAUSED_LABEL }}</div>
      </div>

      <!-- The buttons that answer it, on a list of what waits on the person. -->
      <div v-if="$slots.answer" :class="wide ? 'order-2' : 'basis-full pl-4 pt-1.5 pb-1'" @click.stop><slot name="answer" /></div>
    </div>
  </TaskSwipeRow>
</template>

<script setup>
import { computed } from 'vue';
import AssigneeIcon from './AssigneeIcon.vue';
import ForkIcon from './ForkIcon.vue';
import OwnerAvatar from './OwnerAvatar.vue';
import TaskSwipeRow from './TaskSwipeRow.vue';
import WaitingOnLabel from './WaitingOnLabel.vue';
import { useCron } from '../composables/useCron';
import { ROW_ACTION_ICONS, ROW_ACTION_TITLES } from '../composables/useTaskRowActions';
import { PAUSED_LABEL, taskDotClass } from '../composables/useTaskStatusStyle';

const props = defineProps({
  task: { type: Object, required: true },
  /** From `swipeActions`; none on a read-only list. */
  actions: { type: Array, default: () => [] },
  selected: { type: Boolean, default: false },
  wide: { type: Boolean, default: false },
  /** A phone's width: the buttons behind a swipe. */
  narrow: { type: Boolean, default: false },
  /** Its workspace's name, a fork's its own, on a list of many workspaces. */
  workspace: { type: String, default: '' },
  /** The name of the fork it is in, marked beside it. */
  fork: { type: String, default: '' },
  /** The teammate whose task it is. */
  owner: { type: Object, default: null },
});
const emit = defineEmits(['open', 'menu', 'action']);

const { getNextRunLabel } = useCron();

/** How long since it was made, by the day once a week old; a schedule's is its day. */
const madeAgo = computed(() => {
  const made = new Date(props.task.createdAt ?? NaN);
  if (isNaN(made.getTime())) return '';
  const minutes = Math.floor((Date.now() - made) / 60000);
  const hours = Math.floor(minutes / 60);
  if (props.task.status === 'cron' || hours >= 7 * 24) return made.toLocaleDateString([], { month: 'short', day: 'numeric' });
  const age = minutes < 1 ? '' : minutes < 60 ? `${minutes}m` : hours < 24 ? `${hours}h` : `${Math.floor(hours / 24)}d`;
  if (!age) return props.wide ? 'Just now' : 'now';
  return props.wide ? `${age} ago` : age;
});
</script>

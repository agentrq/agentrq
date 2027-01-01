<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <section v-if="total || waits" class="border border-gray-200 dark:border-zinc-700 rounded-sm bg-white dark:bg-zinc-900 overflow-hidden min-w-0"
           :class="pinned ? ['flex-col', folded ? '' : 'w-52'] : 'w-full'" data-testid="task-links" data-message-links :data-pinned="pinned || null">
    <button type="button" @click="expanded = !expanded" :aria-expanded="expanded" :title="folded ? 'Links' : null"
            class="w-full shrink-0 flex items-center gap-2 px-3 py-1.5 text-left bg-gray-50 dark:bg-zinc-800/80 hover:bg-gray-100 dark:hover:bg-zinc-800 transition-colors min-w-0"
            data-testid="task-links-toggle">
      <svg class="w-3.5 h-3.5 shrink-0 text-gray-500 dark:text-zinc-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="LINK_ICON" /></svg>
      <span v-if="!folded" class="text-[10px] font-semibold text-gray-800 dark:text-zinc-200 shrink-0">Links</span>
      <span v-if="total" class="text-[9px] font-semibold text-gray-500 dark:text-zinc-400 shrink-0" data-testid="task-links-count">{{ total }}</span>
      <span v-if="!pinned" class="text-[11px] text-gray-600 dark:text-zinc-400 truncate min-w-0" data-testid="task-links-summary">· {{ summary }}</span>
      <span v-if="!folded" class="flex-1"></span>
      <svg v-if="!folded" class="w-3 h-3 shrink-0 text-gray-400 dark:text-zinc-500 transition-transform" :class="expanded ? 'rotate-180' : ''" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
    </button>

    <div v-if="expanded" class="p-3 overflow-y-auto flex flex-col gap-2 min-w-0" :class="pinned ? 'min-h-0' : 'max-h-[45vh]'" data-testid="task-links-body">
      <TaskBlockers :task="task" :workspace-id="workspaceId" :blocked-by="blockedBy" :blocks="blocks" :read-only="readOnly" :pinned="pinned"
                    @changed="(res) => emit('changed', res)" @stale="emit('stale')" @follow="emit('follow')" />
      <div v-for="group in links.groups" :key="group.kind" class="min-w-0" :data-testid="`task-links-${group.kind}`">
        <span class="text-[9px] font-semibold uppercase tracking-wider text-gray-400 dark:text-zinc-500">{{ group.label }}</span>
        <ul class="mt-1 flex gap-1.5 min-w-0" :class="pinned ? 'flex-col' : 'flex-wrap'">
          <li v-for="link in group.links" :key="link.key" class="min-w-0 max-w-full">
            <RouterLink v-if="link.to && link.mark" :to="link.to" :title="link.name || link.to"
                        :class="chip" class="flex items-center gap-1 h-[calc(1.5em+6px)] [&>span]:[text-box:trim-both_cap_alphabetic]" @click="emit('follow')">
              <svg class="w-3 h-3 shrink-0" fill="currentColor" viewBox="0 0 24 24" aria-hidden="true" :data-testid="`task-links-${link.mark}`"><path :d="MARKS[link.mark]" /></svg><span v-if="link.code" class="shrink-0 font-mono" data-testid="task-links-code">{{ link.code }}</span><span v-if="link.code && link.name" class="ml-auto pl-1 py-1 -my-1 truncate min-w-0 text-gray-400 dark:text-zinc-500" data-testid="task-links-name">{{ link.name }}</span><span v-if="!link.code" class="py-1 -my-1 truncate min-w-0" data-testid="task-links-title">{{ link.label }}</span></RouterLink>
            <RouterLink v-else-if="link.to" :to="link.to" :title="link.to" :class="chip" class="block truncate" @click="emit('follow')">{{ link.label }}</RouterLink>
            <a v-else-if="link.number" :href="link.href" target="_blank" rel="noopener noreferrer" :title="link.href"
               :class="chip" class="flex items-center gap-1 h-[calc(1.5em+6px)] font-mono [&>span]:[text-box:trim-both_cap_alphabetic]" @click="emit('follow')">
              <svg class="w-3 h-3 shrink-0" fill="currentColor" viewBox="0 0 24 24" aria-hidden="true" :data-testid="`task-links-${link.mark}`"><path :d="MARKS[link.mark]" /></svg><span class="shrink-0" data-testid="task-links-number">{{ link.sigil }}{{ link.number }}</span><span class="ml-auto pl-1 py-1 -my-1 truncate min-w-0 text-gray-400 dark:text-zinc-500" data-testid="task-links-repo">{{ link.repo }}</span></a>
            <a v-else-if="link.mark" :href="link.href" target="_blank" rel="noopener noreferrer" :title="link.href"
               :class="chip" class="flex items-center gap-1 h-[calc(1.5em+6px)] [&>span]:[text-box:trim-both_cap_alphabetic]" @click="emit('follow')">
              <svg class="w-3 h-3 shrink-0" fill="currentColor" viewBox="0 0 24 24" aria-hidden="true" :data-testid="`task-links-${link.mark}`"><path :d="MARKS[link.mark]" /></svg><span v-if="link.code" class="shrink-0 font-mono" data-testid="task-links-code">{{ link.code }}</span><span v-if="link.code && link.name" class="ml-auto pl-1 py-1 -my-1 truncate min-w-0 text-gray-400 dark:text-zinc-500" data-testid="task-links-name">{{ link.name }}</span><span v-if="!link.code" class="py-1 -my-1 truncate min-w-0" data-testid="task-links-title">{{ link.label }}</span></a>
            <a v-else :href="link.href" target="_blank" rel="noopener noreferrer" :title="link.href"
               :class="chip" class="flex items-center gap-1 h-[calc(1.5em+6px)] [&>span]:[text-box:trim-both_cap_alphabetic]" @click="emit('follow')">
              <span class="py-1 -my-1 truncate max-w-full shrink-0" data-testid="task-links-title">{{ link.label }}</span><span v-if="link.site !== link.label" class="ml-auto pl-1 py-1 -my-1 truncate min-w-0 text-gray-400 dark:text-zinc-500" data-testid="task-links-site">{{ link.site }}</span></a>
          </li>
        </ul>
      </div>
    </div>
  </section>
</template>

<script setup>
/**
 * Every link the task mentions: pull and merge requests, issues (Jira, Linear
 * and Sentry ones with their marks), Actions runs and GitLab pipelines, Slack
 * messages (with Slack's mark), an add-on's pages (with the app's mark), Pano
 * docs, other tasks and the rest, so none has to be dug out of a long
 * conversation. The Pano docs linked to the task are listed too, mentioned or
 * not. First come the tasks it waits on and those that need it, which are
 * changed here.
 *
 * Pinned, it is a small note over the conversation's corner, open until folded
 * to just its icon and count, and folded while it has nothing to list.
 * Otherwise it is a one-line bar under the plan that opens to the list, for a
 * view too narrow to have room beside the conversation.
 */
import { computed, ref, watch } from 'vue';
import { linkPaths, useAddOns } from '../addons';
import { useServerOrigins } from '../composables/useServerOrigins';
import { blockedByLabel, mayChangeWaits } from '../composables/useTaskBlockers';
import { LINK_ICON, LINK_MARKS as MARKS, taskLinks } from '../composables/useTaskLinks';
import TaskBlockers from './TaskBlockers.vue';

const props = defineProps({
  task: { type: Object, required: true },
  taskId: { type: String, default: '' },
  pinned: { type: Boolean, default: false },
  // The Pano docs linked to the task, which the conversation may never name.
  panoDocs: { type: Array, default: () => [] },
  // TaskBlockers' own.
  workspaceId: { type: String, default: '' },
  blockedBy: { type: Array, default: () => [] },
  blocks: { type: Array, default: () => [] },
  readOnly: { type: Boolean, default: false },
});

const emit = defineEmits(['follow', 'changed', 'stale']);

const chip = 'max-w-full px-1.5 py-0.5 rounded border border-gray-200 dark:border-zinc-700 text-[11px] text-gray-700 dark:text-zinc-300 hover:border-gray-400 dark:hover:border-zinc-500 hover:text-gray-900 dark:hover:text-zinc-100 transition-colors';

const expanded = ref(false);
const folded = computed(() => props.pinned && !expanded.value);

// Links to this server are what make a task or Pano link: at any of its
// origins, as a region's app answers at more than one. In the desktop app the
// page's own origin is `app://`, so the server is asked for its address.
const origin = useServerOrigins();

// The add-ons that are on may serve pages of their own it lists, such as an issue.
const addOns = useAddOns();
const links = computed(() => taskLinks(props.task, { origin: origin.value, taskId: props.taskId, panoDocs: props.panoDocs, linkPaths: linkPaths(addOns.value), linked: [...props.blockedBy, ...props.blocks].map((t) => t.id) }));
const total = computed(() => links.value.total + props.blockedBy.length + props.blocks.length);
// Open over the conversation only for something to show: empty, it would cover
// the buttons of the messages under it.
watch(total, (now, before) => { if (props.pinned && now && !before) expanded.value = true; }, { immediate: true });
// With nothing to list it still is where a task is made to wait.
const waits = computed(() => !props.readOnly && mayChangeWaits(props.task));
const summary = computed(() => {
  const { task, blockedBy, blocks } = props;
  const label = blockedBy.length ? blockedByLabel(task, blockedBy) : '';
  return [
    // Only "Waiting on 2" has its number already.
    label && (/\d$/.test(label) ? label : `${label} ${blockedBy.length}`),
    blocks.length && `Needed by ${blocks.length}`,
    ...links.value.groups.flatMap((g) => g.links.map((l) => l.label)),
  ].filter(Boolean).join(' · ') || 'None yet';
});
</script>

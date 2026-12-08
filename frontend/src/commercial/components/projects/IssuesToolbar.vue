<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial
-->

<!-- The bar over a list or a board of issues: List | Board, whose issues,
     which priority (and, under its separator, blocked or not) and
     milestone, a search, and New issue. Every control is
     38px, the app's toolbar height; in a container under 48rem the pickers
     and the layout fold to icons, 34px as the phone's buttons, and the
     search takes the room left. `/` focuses the search (Esc clears it, then
     leaves it), `C` asks for a new issue. It only holds the choices: the
     page filters. -->
<template>
  <div class="flex items-center gap-2 @max-[48rem]:gap-1.5 min-w-0" data-test="issues-toolbar">
    <SegmentedControl v-model="view" :options="VIEWS" aria-label="Layout" class="shrink-0 !py-[3.5px] @max-[48rem]:!py-[2px] @max-[48rem]:[&_label]:!px-2.5">
      <template #default="{ option }">
        <svg class="hidden @max-[48rem]:block w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="option.icon" /></svg>
        <span class="@max-[48rem]:sr-only">{{ option.label }}</span>
      </template>
    </SegmentedControl>
    <ItemPicker v-model="who" :items="whoChoices" aria-label="Whose issues" :icon="ICONS.who" data-test="filter-who" class="max-w-[10rem]" />
    <ItemPicker v-model="priority" v-model:extra-value="blocked" :items="PRIORITY_CHOICES" :extra="BLOCKED_CHOICES" aria-label="Priority and blocked"
                :icon="ICONS.priority" data-test="filter-priority" class="max-w-[10rem]" />
    <ItemPicker v-model="milestone" :items="milestoneChoices" aria-label="Milestone" :icon="ICONS.milestone" data-test="filter-milestone" class="max-w-[10rem]" />
    <label class="relative flex-1 @min-[48rem]:flex-none @min-[48rem]:w-44 @min-[64rem]:w-56 min-w-0">
      <svg class="absolute left-2.5 top-1/2 -translate-y-1/2 w-3.5 h-3.5 text-gray-400 dark:text-zinc-500 pointer-events-none" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" /></svg>
      <input ref="search" v-model="query" type="search" placeholder="Search" aria-label="Search issues" aria-keyshortcuts="/" data-test="issue-search"
             class="peer w-full h-9.5 @max-[48rem]:h-8.5 pl-8 pr-2 @min-[48rem]:pr-7 rounded-lg bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-800 text-xs text-gray-800 dark:text-zinc-100 placeholder:text-gray-400 dark:placeholder:text-zinc-500 outline-none focus:border-gray-400 dark:focus:border-zinc-600 [&::-webkit-search-cancel-button]:hidden"
             @keydown.esc.stop="onEscape" />
      <!-- The key that gets here, while there is room and nothing typed. -->
      <kbd v-if="!query" class="absolute right-2 top-1/2 -translate-y-1/2 hidden @min-[48rem]:flex items-center justify-center w-4 h-4 rounded border border-gray-200 dark:border-zinc-700 text-[10px] text-gray-400 dark:text-zinc-500 font-sans pointer-events-none peer-focus:hidden" aria-hidden="true">/</kbd>
    </label>
    <PageActionButton class="ml-auto !h-9.5 @max-[48rem]:!h-8.5 @max-[48rem]:w-8.5 @max-[48rem]:px-0 @max-[48rem]:justify-center" aria-label="New issue" aria-keyshortcuts="C"
                      title="New issue (C)" data-test="new-issue" @click="emit('new-issue')">
      <span class="@max-[48rem]:hidden">New issue</span>
    </PageActionButton>
  </div>
</template>

<script setup>
import { computed, ref } from 'vue';
import ItemPicker from '../../../components/ItemPicker.vue';
import PageActionButton from '../../../components/PageActionButton.vue';
import SegmentedControl from '../../../components/SegmentedControl.vue';
import { PEOPLE, PRIORITIES, priorityLabel } from '../../utils/projects';
import { useShortcuts } from '../../../composables/useKeyboardShortcuts';
import { BLOCKED } from '../../composables/useIssues';

const props = defineProps({
  // The team's members, [{ userId, name, picture? }], you among them.
  members: { type: Array, default: () => [] },
  // Your userId.
  me: { type: String, default: '' },
  // The project's milestones, [{ id, name }].
  milestones: { type: Array, default: () => [] },
});
const emit = defineEmits(['new-issue']);

// 'list' or 'board'.
const view = defineModel('view', { type: String, default: 'list' });
// '' anyone, PEOPLE.mine, PEOPLE.worked, PEOPLE.unassigned or a userId.
const who = defineModel('who', { type: String, default: '' });
// '' any, or a priority's name.
const priority = defineModel('priority', { type: String, default: '' });
// '' either, or one of BLOCKED: waiting on an open issue, or not.
const blocked = defineModel('blocked', { type: String, default: '' });
// '' any, or a milestone's id.
const milestone = defineModel('milestone', { type: String, default: '' });
const query = defineModel('query', { type: String, default: '' });

const VIEWS = [
  { value: 'list', label: 'List', test: 'view-list', icon: 'M4 6h16M4 12h16M4 18h16' },
  { value: 'board', label: 'Board', test: 'view-board', icon: 'M4 5h4v14H4zM10 5h4v9h-4zM16 5h4v11h-4z' },
];
// What each picker folds to: a person, a pile of plates, a pennant.
const ICONS = {
  who: 'M16 7a4 4 0 11-8 0 4 4 0 018 0zM12 14a7 7 0 00-7 7h14a7 7 0 00-7-7z',
  priority: 'M4 19h16M7 14h10M10 9h4',
  milestone: 'M5 21V3M5 4h14l-3 4.5 3 4.5H5',
};
const BLOCKED_CHOICES = [{ value: BLOCKED.yes, label: 'Blocked' }, { value: BLOCKED.no, label: 'Not blocked' }];
const PRIORITY_CHOICES = [{ value: '', label: 'Any priority' }, ...PRIORITIES.map((p) => ({ value: p.value, label: priorityLabel(p.value) }))];

// Mine is who is assigned, not who happens to be working; Worked on by me is
// any of my tasks linked to it, open or closed.
const whoChoices = computed(() => [
  { value: '', label: 'Anyone' },
  { value: PEOPLE.mine, label: 'Mine', owner: props.members.find((m) => m.userId === props.me) },
  { value: PEOPLE.worked, label: 'Worked on by me' },
  { value: PEOPLE.unassigned, label: 'Unassigned' },
  ...props.members.filter((m) => m.userId !== props.me).map((m) => ({ value: m.userId, label: m.name || m.email, owner: m })),
]);
const milestoneChoices = computed(() => [{ value: '', label: 'Any milestone' }, ...props.milestones.map((m) => ({ value: m.id, label: m.name }))]);

const search = ref(null);
function onEscape(e) {
  if (query.value) query.value = '';
  else e.target.blur();
}

useShortcuts({
  'search-issues': () => search.value.focus(),
  'new-issue': () => emit('new-issue'),
});
</script>

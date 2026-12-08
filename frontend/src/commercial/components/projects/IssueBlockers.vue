<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial
-->

<!-- One of an issue's two "blocked by" properties, as a term and its value
     in the issue page's property list: the issues it waits on
     (`kind` blockedBy), or those waiting on it (blocks). Each is a compact
     row, its status, identifier and title, a link to it; the open ones come
     first, the completed and rejected muted. A row's remove button shows
     over the end of its title on hover or focus (beside it, always, on a
     touch screen) and names what it removes.

     "+ Add" is the property menu with a search field: any issue of the
     team, by title or identifier, but this one and those listed already.
     A refusal stays under it in the form's error style: a loop names its
     path, the cap names itself. The page reads the issue again from the
     `changed` it emits. -->
<template>
  <dt :class="PROP" :id="`${uid}-term`">{{ kind === 'blocks' ? 'Blocks' : 'Blocked by' }}</dt>
  <dd ref="value" class="min-w-0" :data-test="`issue-${kind}`">
    <ul v-if="list.length" :aria-labelledby="`${uid}-term`" class="-mx-1.5">
      <li v-for="b in list" :key="b.id" class="group relative flex items-center min-w-0" data-test="blocker">
        <router-link :to="linkOf(b)" :title="`${b.identifier} ${b.title}`" data-test="blocker-row" :data-open="isOpenBlocker(b) || null"
                     class="flex-1 min-w-0 flex items-center gap-1.5 h-7 px-1.5 rounded-md text-xs outline-none hover:bg-gray-100 dark:hover:bg-zinc-800 focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25">
          <StatusIcon :status="b.status" />
          <span class="shrink-0 tabular-nums font-medium text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic] py-1 -my-1">{{ b.identifier }}</span>
          <span class="truncate min-w-0 [text-box:trim-both_cap_alphabetic] py-1 -my-1"
                :class="isOpenBlocker(b) ? 'text-gray-800 dark:text-zinc-200' : 'text-gray-400 dark:text-zinc-500'">{{ b.title }}</span>
        </router-link>
        <button type="button" :aria-label="`Remove ${b.identifier} from ${kind === 'blocks' ? 'blocks' : 'blocked by'}`" data-test="blocker-remove"
                class="absolute right-0.5 pointer-coarse:static shrink-0 w-6 h-6 flex items-center justify-center rounded bg-gray-100 dark:bg-zinc-800 pointer-coarse:bg-transparent text-gray-400 dark:text-zinc-500 hover:text-gray-800 dark:hover:text-zinc-100 opacity-0 group-hover:opacity-100 focus-visible:opacity-100 pointer-coarse:opacity-100 outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25"
                @mouseenter="tooltip.show($event, 'Remove', 'top')" @mouseleave="tooltip.hide()" @click="remove(b)">
          <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" /></svg>
        </button>
      </li>
    </ul>
    <!-- Its menu opens from the column's right edge, so it never runs off the screen's. -->
    <PropertyMenu class="!flex w-full" align="right" model-value="" :options="options" searchable :search-label="searchLabel" :empty-text="emptyText"
                  :aria-label="kind === 'blocks' ? 'Add an issue it blocks' : 'Add an issue it is blocked by'" :data-test="`add-${kind}`"
                  @search="search" @update:model-value="add">
      <template #value>
        <svg class="w-3.5 h-3.5 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M12 4v16m8-8H4" /></svg>
        <span class="text-gray-500 dark:text-zinc-400 [text-box:trim-both_cap_alphabetic] py-1 -my-1">Add</span>
      </template>
      <template #icon="{ option }"><StatusIcon v-if="option" :status="option.status" /></template>
    </PropertyMenu>
    <div v-if="refusal" role="alert" data-test="blocker-refusal">
      <FieldError :message="refusal.message" class="!mt-0.5" />
      <!-- The loop, each issue in it a link, so it can be undone where it closes. -->
      <p v-if="refusal.path.length" class="mt-0.5 pl-[1.125rem] flex flex-wrap items-center gap-x-1 text-[11px] text-gray-500 dark:text-zinc-400" data-test="blocker-path">
        <template v-for="(ident, i) in refusal.path" :key="i">
          <span v-if="i" aria-hidden="true">→</span>
          <router-link :to="linkOf({ identifier: ident })" class="tabular-nums underline underline-offset-2 hover:text-gray-900 dark:hover:text-zinc-100">{{ ident }}</router-link>
        </template>
      </p>
    </div>
  </dd>
</template>

<script setup>
import { computed, onBeforeUnmount, ref, useId, watch } from 'vue';
import * as api from '../../api';
import FieldError from '../../../components/FieldError.vue';
import PropertyMenu from './PropertyMenu.vue';
import StatusIcon from './StatusIcon.vue';
import { debounced, issueProblem } from '../../composables/useIssues';
import { useToasts } from '../../../composables/useToasts';
import { useTooltipStore } from '../../../stores/tooltipStore';
import { isOpenBlocker } from '../../utils/projects';

const props = defineProps({
  teamId: { type: String, required: true },
  // The issue whose page this is: { id, identifier }.
  issue: { type: Object, required: true },
  // blockedBy: the issues it waits on; blocks: those waiting on it.
  kind: { type: String, default: 'blockedBy' },
  // [{ id, identifier, title, status }], open first.
  list: { type: Array, default: () => [] },
  // issue => its page, as a router location.
  linkOf: { type: Function, required: true },
});
// changed: { detail, own }: what the change answered, `own` when that is this issue.
const emit = defineEmits(['changed']);

const PROP = 'text-gray-500 dark:text-zinc-400 h-7 flex items-center';
const uid = useId();
const tooltip = useTooltipStore();
const { notifyError } = useToasts();

const found = ref(null);
const refusal = ref(null);
// What the field holds, and what `found` answers: they differ while typing
// waits for the search.
const asked = ref('');
const answered = ref('');
const key = computed(() => props.issue.identifier.split('-')[0]);
const searchLabel = computed(() => `Title or ${key.value}-12`);
const fresh = computed(() => answered.value.trim().toLowerCase() === asked.value.trim().toLowerCase());
const emptyText = computed(() => (found.value && fresh.value ? 'No issues match' : 'Searching…'));
// As the search matches: the identifier itself, or words of the title.
const matches = (i, t) => i.identifier.toLowerCase() === t || i.title.toLowerCase().includes(t);
// This issue and those listed already are left out. Until the search
// answers what is typed, only the earlier answer's matches are offered, so
// a quick Enter never picks an issue the words do not name.
const options = computed(() => {
  const t = asked.value.trim().toLowerCase();
  return (found.value || [])
    .filter((i) => fresh.value || matches(i, t))
    .filter((i) => i.id !== props.issue.id && !props.list.some((b) => b.id === i.id))
    .map((i) => ({ value: i.id, prefix: i.identifier, label: i.title, status: i.status }));
});

// Answers come back out of order as typing goes on: only the latest is shown.
let latest = 0;
async function find(q) {
  const id = ++latest;
  try {
    const page = await api.searchIssues(props.teamId, { q: q.trim(), limit: 20 });
    if (id === latest) found.value = page.issues || [];
  } catch (err) {
    if (id === latest) found.value = [];
    notifyError(issueProblem(err));
  }
  if (id === latest) answered.value = q;
}
const findSoon = debounced(find, 150);
onBeforeUnmount(() => findSoon.cancel());

// Opening searches at once; typing, as it pauses.
function search(q) {
  asked.value = q;
  if (q) {
    findSoon(q);
    return;
  }
  findSoon.cancel();
  refusal.value = null;
  found.value = null;
  find('');
}

// This issue waits on `other`, or `other` on it.
const edge = (other) => (props.kind === 'blocks' ? [other, props.issue.id] : [props.issue.id, other]);

async function add(otherId) {
  refusal.value = null;
  const [waiting, blocker] = edge(otherId);
  try {
    const detail = await api.addIssueBlocker(props.teamId, waiting, blocker);
    emit('changed', { detail, own: props.kind !== 'blocks' });
  } catch (err) {
    refusal.value = { message: issueProblem(err), path: err.path || [] };
  }
}

// The row a removal took the focus from: once the list no longer holds it,
// the focus goes to the row now in its place, else the one above, else Add,
// never to the page's start.
const value = ref(null);
let removedAt = null;
watch(() => props.list, (list) => {
  if (!removedAt || list.some((b) => b.id === removedAt.id)) return;
  const { index } = removedAt;
  removedAt = null;
  if (document.activeElement !== document.body) return;
  const rows = value.value.querySelectorAll('[data-test="blocker-row"]');
  (rows[Math.min(index, rows.length - 1)] || value.value.querySelector(`[data-test="add-${props.kind}"]`)).focus();
}, { flush: 'post' });

async function remove(b) {
  tooltip.hide();
  const [waiting, blocker] = edge(b.id);
  try {
    const detail = await api.removeIssueBlocker(props.teamId, waiting, blocker);
    removedAt = { id: b.id, index: props.list.indexOf(b) };
    emit('changed', { detail, own: props.kind !== 'blocks' });
  } catch (err) {
    notifyError(issueProblem(err));
  }
}
</script>

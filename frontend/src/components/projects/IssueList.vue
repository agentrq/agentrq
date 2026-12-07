<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Issues grouped by status, in the order work moves through them. An empty
     group is not shown; Completed and Rejected start folded, with their
     counts, since they only grow. Sub-issues sit under their parent.
     Keys: ↑ ↓ (or j k) walk the rows, Home End jump, Enter opens one, Esc
     leaves the list. A row a live update moves keeps the focus, and the
     times count on by the minute. -->
<template>
  <div ref="root" class="space-y-5" data-test="issue-list" @keydown="onKeydown">
    <section v-for="g in groups" :key="g.status" :data-test="`issue-group-${g.status}`" :aria-labelledby="`${uid}-${g.status}`">
      <button :id="`${uid}-${g.status}`" type="button" data-test="issue-group-toggle"
              class="flex items-center gap-2 h-8 px-2 rounded-md text-xs text-gray-800 dark:text-zinc-200 hover:bg-gray-50 dark:hover:bg-zinc-800/40 outline-none focus-visible:bg-gray-100 dark:focus-visible:bg-zinc-800/60"
              :aria-expanded="folded[g.status] ? 'false' : 'true'" @click="folded[g.status] = !folded[g.status]">
        <svg class="w-3 h-3 shrink-0 text-gray-400 dark:text-zinc-500 transition-transform" :class="folded[g.status] ? '-rotate-90' : ''" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
        <StatusIcon :status="g.status" />
        <span class="font-semibold [text-box:trim-both_cap_alphabetic]">{{ issueStatusLabel(g.status) }}</span>
        <span class="text-gray-400 dark:text-zinc-500 tabular-nums [text-box:trim-both_cap_alphabetic]" data-test="issue-group-count">{{ g.rows.length }}</span>
      </button>
      <div v-if="!folded[g.status]" class="mt-0.5">
        <IssueRow v-for="r in g.rows" :key="r.issue.id" :issue="r.issue" :depth="r.depth" :to="linkOf ? linkOf(r.issue) : ''" :now="now ?? tick" :data-focus-key="r.issue.id"
                  @open="emit('open', $event)" />
      </div>
    </section>
    <div v-if="!groups.length" class="px-2 py-10 flex flex-col items-center text-center" data-test="issue-list-empty">
      <ProjectMark name="no-issues" :size="48" class="w-12 h-12 text-gray-300 dark:text-zinc-600" />
      <p class="mt-3 text-[12px] text-gray-500 dark:text-zinc-400">{{ emptyText }}</p>
    </div>
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, reactive, ref, useId } from 'vue';
import IssueRow from './IssueRow.vue';
import ProjectMark from './ProjectMark.vue';
import StatusIcon from './StatusIcon.vue';
import { ISSUE_STATUSES, issueStatusLabel, nestIssues } from '../../utils/projects';
import { useFocusFollows } from '../../composables/useFocusFollows';

const props = defineProps({
  // IssueRow[] (utils/projects.js), already filtered.
  issues: { type: Array, default: () => [] },
  // issue => a router location, so rows are links; none: they emit `open`.
  linkOf: { type: Function, default: null },
  emptyText: { type: String, default: 'No issues match.' },
  // "now", for tests and a frozen screen; none: the clock, a tick a minute.
  now: { type: Number, default: undefined },
});
const emit = defineEmits(['open']);

const uid = useId();
const root = ref(null);
useFocusFollows(root);
const tick = ref(Date.now());
const timer = setInterval(() => { tick.value = Date.now(); }, 60_000);
onBeforeUnmount(() => clearInterval(timer));
const folded = reactive({ completed: true, rejected: true });
// A status this build does not know yet goes last, as it came.
const groups = computed(() => {
  const known = ISSUE_STATUSES.map((s) => s.value);
  const other = [...new Set(props.issues.map((i) => i.status))].filter((s) => !known.includes(s));
  return [...known, ...other]
    .map((status) => ({ status, rows: nestIssues(props.issues.filter((i) => i.status === status)) }))
    .filter((g) => g.rows.length);
});

const MOVES = { ArrowDown: 1, j: 1, ArrowUp: -1, k: -1 };

function onKeydown(e) {
  if (e.altKey || e.ctrlKey || e.metaKey) return;
  const rows = [...e.currentTarget.querySelectorAll('[data-row]')];
  const at = rows.indexOf(document.activeElement);
  if (e.key === 'Escape') {
    if (at >= 0) rows[at].blur();
    return;
  }
  let next = -1;
  if (e.key in MOVES) next = at < 0 ? 0 : Math.min(rows.length - 1, Math.max(0, at + MOVES[e.key]));
  else if (e.key === 'Home' && at >= 0) next = 0;
  else if (e.key === 'End' && at >= 0) next = rows.length - 1;
  if (next < 0 || !rows[next]) return;
  e.preventDefault();
  rows[next].focus();
}
</script>

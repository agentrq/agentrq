<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial
-->

<!-- A project's issues, as a list or a board, under the toolbar that narrows
     them. The server does the narrowing (Mine, Worked on by me, a member,
     priority, milestone, the search), so a teammate's change read again
     shows what the filters ask for (one that clears a blocker leaves
     Blocked as it happens); the reading is quiet, keeps the focus
     and the scroll, and drops an answer older than the newest asked.

     A card dropped on the board is moved at once and saved from the version
     the tab holds: a change someone made meanwhile is said, never
     overwritten, and the card goes back. ↓ from the search reaches the first
     row. With no issues at all the tab says what an issue is and offers New
     issue. -->
<template>
  <div class="flex flex-col min-h-0 gap-4" data-test="issues-tab" @keydown="onKeydown">
    <IssuesToolbar v-model:view="view" v-model:who="who" v-model:priority="priority" v-model:blocked="blocked" v-model:milestone="milestone" v-model:query="query"
                   :members="members" :me="me" :milestones="milestones" @new-issue="creating = true" />

    <div v-if="conflict" role="status" class="flex items-center gap-3 px-3 h-9 rounded-md bg-gray-100 dark:bg-zinc-800 text-xs text-gray-800 dark:text-zinc-100" data-test="issues-conflict">
      <span class="flex-1 min-w-0 truncate">{{ CHANGED_ELSEWHERE }}</span>
      <button type="button" class="shrink-0 font-semibold underline underline-offset-2" data-test="issues-reload" @click="reload">Reload</button>
    </div>

    <LoadingState v-if="loading" class="py-16" />
    <div v-else-if="failed" class="py-16 flex flex-col items-center text-center" data-test="issues-failed">
      <p class="text-sm font-semibold text-gray-800 dark:text-zinc-200">The issues didn't load</p>
      <p class="mt-1 text-xs text-gray-500 dark:text-zinc-400">{{ failed }}</p>
      <button type="button" class="mt-4 text-xs font-semibold text-gray-900 dark:text-zinc-100 underline underline-offset-2" data-test="issues-retry" @click="load()">Try again</button>
    </div>
    <!-- No issues at all: what one is, and the way to the first. -->
    <div v-else-if="!issues.length && !narrowed" class="py-16 flex flex-col items-center text-center" data-test="issues-empty">
      <p class="text-sm font-semibold text-gray-800 dark:text-zinc-200">No issues yet</p>
      <p class="mt-1 max-w-md text-xs leading-5 text-gray-500 dark:text-zinc-400">{{ ISSUE_ABOUT }}</p>
      <PageActionButton class="mt-5" data-test="issues-empty-new" @click="creating = true">New issue</PageActionButton>
    </div>
    <IssueBoard v-else-if="view === 'board'" :issues="issues" :link-of="linkOf" class="-mx-0.5" @move="move" />
    <IssueList v-else :issues="issues" :link-of="linkOf" class="-mx-2" empty-text="No issues match." />

    <NewIssueModal :show="creating" :team-id="teamId" :project-id="projectId" :members="members" @close="creating = false" @created="onCreated" />
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue';
import LoadingState from '../../../components/LoadingState.vue';
import PageActionButton from '../../../components/PageActionButton.vue';
import IssueBoard from './IssueBoard.vue';
import IssueList from './IssueList.vue';
import IssuesToolbar from './IssuesToolbar.vue';
import NewIssueModal from './NewIssueModal.vue';
import * as api from '../../api';
import { CHANGED_ELSEWHERE } from '../../composables/useProjects';
import { ISSUE_ABOUT, debounced, filtered, issueProblem, issueQuery, loadAllIssues } from '../../composables/useIssues';
import { useTeamMode } from '../../../composables/useTeamMode';
import { useToasts } from '../../../composables/useToasts';

const props = defineProps({
  teamId: { type: String, required: true },
  projectId: { type: String, required: true },
  // The team's members, [{ userId, name, picture? }].
  members: { type: Array, default: () => [] },
  me: { type: String, default: '' },
  // The project's milestones, [{ id, name }].
  milestones: { type: Array, default: () => [] },
});
const { link } = useTeamMode();
const { notifyError, notifySuccess } = useToasts();

const VIEW_KEY = 'agentrq:issues:view';
const stored = (() => {
  try {
    return globalThis.localStorage?.getItem(VIEW_KEY);
  } catch {
    return null;
  }
})();
const view = ref(stored === 'board' ? 'board' : 'list');
const who = ref('');
const priority = ref('');
const milestone = ref('');
const blocked = ref('');
const query = ref('');
const issues = ref([]);
const loading = ref(true);
const failed = ref('');
const conflict = ref(false);
const creating = ref(false);

const narrowed = computed(() => filtered({ who: who.value, priority: priority.value, milestone: milestone.value, blocked: blocked.value, q: query.value }));
const linkOf = (issue) => link(`/issues/${issue.identifier}`);

watch(view, (v) => {
  try {
    globalThis.localStorage?.setItem(VIEW_KEY, v);
  } catch {
    // Storage blocked: the layout is this visit's only.
  }
});

// Reads overlap (typing, a teammate's change): only the latest may write.
let latest = 0;
async function load({ quiet = false } = {}) {
  const id = ++latest;
  if (!quiet) loading.value = true;
  try {
    const rows = await loadAllIssues(api, props.teamId, issueQuery({
      projectId: props.projectId, who: who.value, priority: priority.value, milestone: milestone.value, blocked: blocked.value, q: query.value,
    }));
    if (id !== latest) return;
    // A row the tab saved since this read left is newer than the read's.
    const held = new Map(issues.value.map((i) => [i.id, i]));
    issues.value = rows.map((r) => (held.get(r.id)?.version > r.version ? held.get(r.id) : r));
    failed.value = '';
  } catch (err) {
    if (id !== latest) return;
    // A list on screen stays; a first read that failed says so, with Try again.
    if (quiet && !failed.value) notifyError(issueProblem(err));
    else failed.value = issueProblem(err);
  } finally {
    if (id === latest) loading.value = false;
  }
}

const reloadSoon = debounced(() => load({ quiet: true }), 200);
onBeforeUnmount(() => reloadSoon.cancel());

/** Reads the issues again, quietly: a teammate's change, or the Reload of a conflict. */
function reload() {
  conflict.value = false;
  return load({ quiet: true });
}

// A filter reads again at once, the search as typing pauses.
watch([who, priority, milestone, blocked], () => load({ quiet: true }));
watch(query, () => reloadSoon());

// A card moved on the board: shown where it was dropped, then saved, one
// move after another, so a second drop is sent from the version the first
// made. A refused move puts back only that card, as it was before it.
const place = (id, fields) => {
  issues.value = issues.value.map((i) => (i.id === id ? { ...i, ...fields } : i));
};
let moving = Promise.resolve();
function move({ issue, status, sortOrder }) {
  const held = issues.value.find((i) => i.id === issue.id) || issue;
  const was = { status: held.status, sortOrder: held.sortOrder };
  place(issue.id, { status, sortOrder });
  moving = moving.then(async () => {
    const version = (issues.value.find((i) => i.id === issue.id) || issue).version;
    try {
      const saved = await api.updateIssue(props.teamId, issue.id, { status, sortOrder }, version);
      place(issue.id, { version: saved.version, updatedAt: saved.updatedAt });
    } catch (err) {
      place(issue.id, was);
      if (err.status === 409 && err.conflict) conflict.value = true;
      else notifyError(issueProblem(err));
    }
  });
  return moving;
}

function onCreated(detail) {
  creating.value = false;
  notifySuccess(`${detail.issue.identifier} created`);
  load({ quiet: true });
}

// ↓ from the search reaches the first row or card.
function onKeydown(e) {
  if (e.key !== 'ArrowDown' || e.target?.dataset?.test !== 'issue-search') return;
  const first = e.currentTarget.querySelector('[data-row], [data-card]');
  if (!first) return;
  e.preventDefault();
  first.focus();
}

defineExpose({ reload: reloadSoon });
load();
</script>

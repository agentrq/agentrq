<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The key in every one of a team's issue identifiers (PLT-12), under the
     team's name on its settings page. Set once, here or with the team's
     first project, and read-only after: no issue's identifier ever changes. -->
<template>
  <div v-if="team?.issueKey" class="mt-3 flex items-center gap-2 text-xs text-gray-500 dark:text-zinc-400" data-test="team-issue-key">
    <span>Issue key</span>
    <span class="inline-flex items-center gap-1 h-6 px-2 rounded-md bg-gray-100 dark:bg-zinc-800 text-gray-900 dark:text-zinc-100 font-semibold tracking-[0.15em] tabular-nums" data-test="team-issue-key-value">
      <svg class="w-3 h-3 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="LOCK" /></svg>
      <span class="[text-box:trim-both_cap_alphabetic]">{{ team.issueKey }}</span>
    </span>
    <span>· set once, can't be changed</span>
  </div>

  <form v-else-if="team && team.projectsEnabled !== false" class="mt-3 flex flex-wrap items-center gap-2 text-xs text-gray-500 dark:text-zinc-400" data-test="team-issue-key-form" @submit.prevent="set">
    <label :for="id">Issue key</label>
    <input :id="id" :value="key" type="text" maxlength="3" autocomplete="off" spellcheck="false" placeholder="ABC" data-test="team-issue-key-input"
           :aria-describedby="`${id}-note`" class="w-16 h-7 px-2 rounded-md border border-gray-200 dark:border-zinc-700 bg-white dark:bg-zinc-900 text-gray-900 dark:text-zinc-100 font-semibold uppercase tracking-[0.15em] tabular-nums outline-none focus:border-gray-400 dark:focus:border-zinc-500"
           @input="type" />
    <button type="submit" :disabled="!KEY_PATTERN.test(key) || busy" data-test="team-issue-key-set"
            class="h-7 px-2.5 rounded-md text-[11px] font-semibold text-gray-900 dark:text-zinc-100 border border-gray-200 dark:border-zinc-700 hover:bg-gray-100 dark:hover:bg-zinc-800 disabled:opacity-40">Set</button>
    <span :id="`${id}-note`">· 3 capital letters, as in {{ key || 'ABC' }}-1; it can never be changed</span>
    <span v-if="error" role="alert" class="basis-full font-semibold text-red-600 dark:text-red-400" data-test="team-issue-key-error">{{ error }}</span>
  </form>
</template>

<script setup>
import { ref, useId, watch } from 'vue';
import { setTeamIssueKey } from '../../api';
import { KEY_PATTERN, projectProblem, suggestKey, typedKey } from '../../composables/useProjects';
import { useTeamStore } from '../../stores/teamStore';

const props = defineProps({
  // The team as the team store has it.
  team: { type: Object, default: null },
});
const store = useTeamStore();
const id = useId();
const LOCK = 'M16.5 10.5V6.75a4.5 4.5 0 10-9 0v3.75m-.75 11.25h10.5a2.25 2.25 0 002.25-2.25v-6.75a2.25 2.25 0 00-2.25-2.25H6.75a2.25 2.25 0 00-2.25 2.25v6.75a2.25 2.25 0 002.25 2.25z';

const key = ref('');
const busy = ref(false);
const error = ref('');
// Suggested from the name, until something is typed.
watch(() => props.team?.name, (name) => { key.value = suggestKey(name); }, { immediate: true });

function type(e) {
  error.value = '';
  key.value = typedKey(e.target.value);
  e.target.value = key.value;
}

async function set() {
  if (!KEY_PATTERN.test(key.value) || busy.value) return;
  busy.value = true;
  error.value = '';
  try {
    store.upsert(await setTeamIssueKey(props.team.id, key.value, props.team.version));
  } catch (err) {
    // Someone changed the team meanwhile, or set its key: read it again.
    if (err.status === 409) await store.refresh(props.team.id).catch(() => {});
    error.value = err.conflict ? 'Someone changed the team meanwhile: set it again.' : projectProblem(err);
  } finally {
    busy.value = false;
  }
}
</script>

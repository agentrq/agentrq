<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial
-->

<!-- Puts one of your workspaces to work on a project. Only yours, shared
     with the team with its tasks visible, can: with none, it says how to
     share one rather than offering nothing. -->
<template>
  <ModalShell :show="show" title="Add my workspace" anchored data-test="add-workspace-modal" @close="emit('close')">
    <template #icon>
      <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="WORKSPACE_ICON" /></svg>
    </template>

    <LoadingState v-if="loading" class="py-6" />
    <template v-else-if="candidates.length">
      <p>Its agent's work on this project shows here for the whole team.</p>
      <ul class="-mx-2 text-gray-800 dark:text-zinc-200" data-test="workspace-candidates">
        <li v-for="w in candidates" :key="w.id">
          <button type="button" :disabled="busy" data-test="workspace-candidate"
                  class="w-full flex items-center gap-2.5 h-9 px-2 rounded-md text-[13px] text-left hover:bg-gray-100 dark:hover:bg-zinc-800/60 focus-visible:bg-gray-100 dark:focus-visible:bg-zinc-800/60 outline-none disabled:opacity-50"
                  @click="add(w)">
            <svg class="w-3.5 h-3.5 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="WORKSPACE_ICON" /></svg>
            <span class="flex-1 min-w-0 truncate [text-box:trim-both_cap_alphabetic] py-1 -my-1">{{ w.name }}</span>
            <span v-if="w.sharedName && w.sharedName !== w.name" class="shrink-0 text-[11px] text-gray-400 dark:text-zinc-500">in {{ w.sharedName }}</span>
          </button>
        </li>
      </ul>
    </template>
    <template v-else>
      <p data-test="workspace-none">None of your workspaces can join yet: only one shared with the team, with its tasks visible, works on a project.</p>
      <p><router-link :to="sharing" class="font-semibold text-gray-900 dark:text-zinc-100 underline underline-offset-2" data-test="workspace-share-link" @click="emit('close')">Share a workspace with the team</router-link></p>
    </template>
    <FieldError v-if="error" :message="error" data-test="workspace-error" />

    <template #footer>
      <button type="button" :class="SECONDARY_BUTTON" @click="emit('close')">Close</button>
    </template>
  </ModalShell>
</template>

<script setup>
import { computed, ref, watch } from 'vue';
import FieldError from '../../../components/FieldError.vue';
import LoadingState from '../../../components/LoadingState.vue';
import ModalShell from '../../../components/ModalShell.vue';
import { addProjectWorkspace } from '../../api';
import { WORKSPACE_ICON, teamSettings } from '../../../composables/useTeamMode';
import { projectProblem, workspaceCandidates } from '../../composables/useProjects';
import { useTeamStore } from '../../../stores/teamStore';
import { SECONDARY_BUTTON } from '../../../utils/formStyles';

const props = defineProps({
  show: Boolean,
  teamId: { type: String, required: true },
  projectId: { type: String, required: true },
  me: { type: String, default: '' },
  // The workspaces on the project already.
  workspaces: { type: Array, default: () => [] },
});
const emit = defineEmits(['close', 'added']);
const store = useTeamStore();

const loading = ref(false);
const busy = ref(false);
const error = ref('');
const sharing = computed(() => teamSettings(props.teamId, 'workspaces'));
const candidates = computed(() => workspaceCandidates(store.workspacesOf(props.teamId), props.me, props.workspaces));

watch(() => props.show, async (open) => {
  if (!open) return;
  error.value = '';
  loading.value = true;
  // Read again: a share made in another tab counts.
  await store.loadWorkspaces(props.teamId).catch(() => {});
  loading.value = false;
}, { immediate: true });

async function add(w) {
  busy.value = true;
  error.value = '';
  try {
    emit('added', await addProjectWorkspace(props.teamId, props.projectId, w.id));
  } catch (err) {
    error.value = projectProblem(err);
  } finally {
    busy.value = false;
  }
}
</script>

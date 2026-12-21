<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- "Clone to my workspace" on a teammate's task: pick one of your workspaces
     (the one named like the task's workspace, or the team workspace it is in,
     comes first) and who the copy is assigned to, a human unless you say an
     agent. The copy is yours; the original is not touched. -->
<template>
  <ModalShell :show="show" title="Clone to my workspace" as="form" teleport data-test="clone-modal" @close="emit('close')" @submit="clone">
    <p>
      A copy of <span class="font-semibold text-gray-900 dark:text-white">{{ task?.title }}</span>, with its attachments, in a workspace of yours.
    </p>
    <p v-if="mine.length === 0" data-test="clone-no-workspace" class="text-[12px]">
      You have no workspace to clone into. <router-link to="/workspaces/new" class="font-semibold underline text-gray-900 dark:text-white" @click="emit('close')">Create one</router-link> first.
    </p>
    <template v-else>
      <div class="space-y-1.5">
        <span :class="LABEL">Workspace</span>
        <ItemPicker v-model="workspaceId" :items="workspaceItems" block data-test="clone-workspace" aria-label="Workspace" />
      </div>
      <div class="space-y-1.5">
        <span id="clone-assignee-label" :class="LABEL">Assign to</span>
        <SegmentedControl uppercase stretch aria-labelledby="clone-assignee-label" data-test="clone-assignee" :options="ASSIGNEES" v-model="assignee" />
      </div>
    </template>
    <template #footer>
      <button type="button" @click="emit('close')" :class="CANCEL_BUTTON">Cancel</button>
      <button type="submit" data-test="clone-confirm" :disabled="busy || !workspaceId" :class="PRIMARY_BUTTON">
        {{ busy ? 'Cloning…' : 'Clone' }}
      </button>
    </template>
  </ModalShell>
</template>

<script setup>
import { computed, ref, watch } from 'vue';
import { cloneTeamTask } from '../api';
import { useWorkspaceStore } from '../../../src/stores/workspaceStore';
import { useToasts } from '../../../src/composables/useToasts';
import { preferredWorkspace } from '../useTeamMode';
import ItemPicker from '../../../src/components/ItemPicker.vue';
import SegmentedControl from '../../../src/components/SegmentedControl.vue';
import ModalShell from '../../../src/components/ModalShell.vue';
import { CANCEL_BUTTON, LABEL, PRIMARY_BUTTON } from '../../../src/utils/formStyles';

const ASSIGNEES = [
  { value: 'human', label: 'Human', test: 'clone-assignee-human' },
  { value: 'agent', label: 'Agent', test: 'clone-assignee-agent' },
];

const props = defineProps({
  show: { type: Boolean, default: false },
  teamId: { type: String, default: '' },
  task: { type: Object, default: null },
  // The task's workspace as the team sees it: { name, sharedName }.
  workspace: { type: Object, default: null },
});
const emit = defineEmits(['close']);

const workspaceStore = useWorkspaceStore();
const { notifySuccess, notifyError } = useToasts();

const mine = computed(() => workspaceStore.workspaces.filter((w) => !w.archivedAt));
const workspaceItems = computed(() => mine.value.map((w) => ({ value: String(w.id), label: w.name })));
const workspaceId = ref('');
const assignee = ref('human');
const busy = ref(false);

watch(() => props.show, async (open) => {
  if (!open) return;
  assignee.value = 'human';
  // The store reports its own failures: the picker then offers to make one.
  if (workspaceStore.workspaces.length === 0) await workspaceStore.fetchWorkspaces();
  workspaceId.value = preferredWorkspace(mine.value, { workspaceName: props.workspace?.name, sharedName: props.workspace?.sharedName });
}, { immediate: true });

async function clone() {
  busy.value = true;
  try {
    const res = await cloneTeamTask(props.teamId, props.task.id, workspaceId.value, assignee.value);
    const copy = res?.task ?? res ?? {};
    const wsId = String(copy.workspaceId ?? workspaceId.value);
    notifySuccess('Task cloned', null, copy.id ? { taskId: String(copy.id), workspaceId: wsId, label: 'Open' } : null);
    emit('close');
  } catch (err) {
    notifyError(err.message);
  } finally {
    busy.value = false;
  }
}
</script>

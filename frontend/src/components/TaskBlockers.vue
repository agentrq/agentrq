<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The tasks this one waits on, changed here until it starts, and the tasks
     that need it, each changed until that one starts: two groups of the task's
     Links panel. -->
<template>
  <LinkedTasks v-if="blockedBy.length || waits" data-test="task-blocked-by" name="blocker" chip="blocker-chip" :label="blockedBy.length ? blockedByLabel(task, blockedBy) : 'Waits on'"
               :tasks="blockedBy" :pinned="pinned" :saving="saving" :can-add="waits && blockedBy.length < MAX_BLOCKERS" :exclude="linked"
               :removable="() => waits" :remove-label="(t) => `Stop waiting on ${t.title}`"
               @add="(t) => save({ addTaskIds: [t.id] })" @remove="(t) => save({ removeTaskIds: [t.id] })" @follow="emit('follow')" />
  <LinkedTasks v-if="blocks.length || needable" data-test="task-blocks" name="needed-by" chip="needed-by-chip" label="Needed by"
               :tasks="blocks" :pinned="pinned" :saving="saving" :can-add="needable" :exclude="linked" to-wait
               :removable="(t) => !readOnly && mayWait(t)" :remove-label="(t) => `${t.title} no longer waits on this task`"
               @add="(t) => saveOn(t, { addTaskIds: [task.id] })" @remove="(t) => saveOn(t, { removeTaskIds: [task.id] })" @follow="emit('follow')" />
</template>

<script setup>
import { computed, ref } from 'vue';
import { updateTaskBlockers } from '../api';
import { useToasts } from '../composables/useToasts';
import { blockedByLabel, mayBeNeeded, MAX_BLOCKERS, mayChangeWaits, mayWait } from '../composables/useTaskBlockers';
import LinkedTasks from './LinkedTasks.vue';

const props = defineProps({
  task: { type: Object, required: true },
  workspaceId: { type: String, required: true },
  // [{ id, workspaceId, title, status }]
  blockedBy: { type: Array, default: () => [] },
  blocks: { type: Array, default: () => [] },
  readOnly: { type: Boolean, default: false },
  pinned: { type: Boolean, default: false },
});
// changed: the server's answer to a change of this task, { task, blockedBy, blocks }.
// stale: another task's links to this one changed, and are to be read again.
const emit = defineEmits(['changed', 'stale', 'follow']);

const { notifyError } = useToasts();
const saving = ref(false);

// Offered on neither side: one linked already, the other way round, would be a loop.
const linked = computed(() => [props.task, ...props.blockedBy, ...props.blocks].map((t) => t.id));
const waits = computed(() => !props.readOnly && mayChangeWaits(props.task));
const needable = computed(() => !props.readOnly && mayBeNeeded(props.task));

async function change(send) {
  if (saving.value) return;
  saving.value = true;
  try {
    await send();
  } catch (err) {
    notifyError(err.message);
  } finally {
    saving.value = false;
  }
}
const save = (links) => change(async () => emit('changed', await updateTaskBlockers(props.workspaceId, props.task.id, links)));
// What needs this task is kept on the other one, so its answer is about that one.
const saveOn = (other, links) => change(async () => {
  await updateTaskBlockers(other.workspaceId, other.id, links);
  emit('stale');
});
</script>

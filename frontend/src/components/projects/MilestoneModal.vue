<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A project's milestone, new or changed: its name, target day and a line
     on it. A change sends the version it was read at, and one that lost to
     a teammate's says so rather than overwriting it. -->
<template>
  <ModalShell :show="show" :title="milestone ? 'Edit milestone' : 'New milestone'" as="form" anchored data-test="milestone-modal" @close="emit('close')" @submit="submit">
    <template #icon>
      <svg class="w-5 h-5" viewBox="0 0 14 14" fill="none" stroke="currentColor" stroke-width="1.2" aria-hidden="true"><path d="M7 1.5L12.5 7 7 12.5 1.5 7z" stroke-linejoin="round" /></svg>
    </template>

    <div class="space-y-5 text-gray-800 dark:text-zinc-200">
      <FormField label="Name" required>
        <template #default="f">
          <input :id="f.id" ref="nameInput" v-model="name" type="text" maxlength="128" placeholder="Beta" data-test="milestone-name" autocomplete="off" :class="fieldClass(false)" />
        </template>
      </FormField>
      <FormField label="Target date" optional>
        <template #default="f"><input :id="f.id" v-model="targetDate" type="date" data-test="milestone-target" :class="fieldClass(false)" /></template>
      </FormField>
      <FormField label="Description" optional>
        <template #default="f">
          <input :id="f.id" v-model="description" type="text" maxlength="255" placeholder="What reaching it means" data-test="milestone-description" :class="fieldClass(false)" />
        </template>
      </FormField>
      <FieldError v-if="error" :message="error" data-test="milestone-error" />
    </div>

    <template #footer>
      <button v-if="milestone" type="button" :class="QUIET_DANGER_BUTTON" class="mr-auto" :disabled="busy" data-test="milestone-delete" @click="remove">Delete</button>
      <button type="button" :class="SECONDARY_BUTTON" @click="emit('close')">Cancel</button>
      <button type="submit" :class="PRIMARY_BUTTON" :disabled="!name.trim() || busy" data-test="milestone-save">{{ milestone ? 'Save' : 'Add milestone' }}</button>
    </template>
  </ModalShell>
</template>

<script setup>
import { nextTick, ref, watch } from 'vue';
import FieldError from '../FieldError.vue';
import FormField from '../FormField.vue';
import ModalShell from '../ModalShell.vue';
import { createMilestone, deleteMilestone, updateMilestone } from '../../api';
import { projectProblem } from '../../composables/useProjects';
import { PRIMARY_BUTTON, QUIET_DANGER_BUTTON, SECONDARY_BUTTON, fieldClass } from '../../utils/formStyles';

const props = defineProps({
  show: Boolean,
  teamId: { type: String, required: true },
  projectId: { type: String, required: true },
  // The milestone to change; null for a new one.
  milestone: { type: Object, default: null },
});
// saved: the milestone; removed: its id.
const emit = defineEmits(['close', 'saved', 'removed']);

const name = ref('');
const targetDate = ref('');
const description = ref('');
const busy = ref(false);
const error = ref('');
const nameInput = ref(null);

watch(() => props.show, async (open) => {
  if (!open) return;
  name.value = props.milestone?.name || '';
  targetDate.value = props.milestone?.targetDate || '';
  description.value = props.milestone?.description || '';
  error.value = '';
  await nextTick();
  nameInput.value?.focus();
}, { immediate: true });

async function run(fn) {
  busy.value = true;
  error.value = '';
  try {
    await fn();
  } catch (err) {
    error.value = projectProblem(err);
  } finally {
    busy.value = false;
  }
}

function submit() {
  if (!name.value.trim() || busy.value) return;
  const fields = { name: name.value.trim(), targetDate: targetDate.value, description: description.value.trim() };
  return run(async () => {
    const m = props.milestone;
    const save = m
      ? () => updateMilestone(props.teamId, props.projectId, m.id, fields, m.version)
      : () => createMilestone(props.teamId, props.projectId, fields);
    emit('saved', await save());
  });
}

function remove() {
  const m = props.milestone;
  return run(async () => {
    await deleteMilestone(props.teamId, props.projectId, m.id, m.version);
    emit('removed', m.id);
  });
}
</script>

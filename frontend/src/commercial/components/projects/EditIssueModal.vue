<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial
-->

<!-- An issue's words: its title and markdown description. Its other facts
     are edited where the page shows them. The save sends the version the
     form was filled from, and one that lost to a teammate's change says so
     rather than overwriting it. -->
<template>
  <ModalShell :show="show" title="Edit issue" as="form" large anchored data-test="edit-issue-modal" @close="emit('close')" @submit="submit">
    <template #icon><StatusIcon :status="issue?.status || 'backlog'" class="!w-5 !h-5" /></template>

    <div class="space-y-5 text-gray-800 dark:text-zinc-200">
      <FormField label="Title" required>
        <template #default="f">
          <input :id="f.id" ref="titleInput" v-model="title" type="text" maxlength="255" data-test="edit-issue-title" autocomplete="off" :class="fieldClass(false)" />
        </template>
      </FormField>
      <FormField label="Description" optional description="Markdown, as in a task's messages.">
        <template #default="f">
          <textarea :id="f.id" v-model="description" rows="10" data-test="edit-issue-description" :class="fieldClass(false)" class="!h-auto font-mono text-[13px] leading-relaxed" @keydown.enter.stop></textarea>
        </template>
      </FormField>
      <FieldError v-if="error" :message="error" data-test="edit-issue-error" />
    </div>

    <template #footer>
      <button type="button" :class="SECONDARY_BUTTON" @click="emit('close')">Cancel</button>
      <button type="submit" :class="PRIMARY_BUTTON" :disabled="!title.trim() || busy" data-test="edit-issue-save">Save</button>
    </template>
  </ModalShell>
</template>

<script setup>
import { nextTick, ref, watch } from 'vue';
import FieldError from '../../../components/FieldError.vue';
import FormField from '../../../components/FormField.vue';
import ModalShell from '../../../components/ModalShell.vue';
import StatusIcon from './StatusIcon.vue';
import { updateIssue } from '../../api';
import { issueProblem } from '../../composables/useIssues';
import { PRIMARY_BUTTON, SECONDARY_BUTTON, fieldClass } from '../../../utils/formStyles';

const props = defineProps({
  show: Boolean,
  teamId: { type: String, required: true },
  issue: { type: Object, default: null },
});
const emit = defineEmits(['close', 'saved']);

const title = ref('');
const description = ref('');
const busy = ref(false);
const error = ref('');
const titleInput = ref(null);
// The version the form was filled from: the page reads the issue again as
// teammates change it, and saving from a newer version would put these
// words over their change unseen.
let version = 0;

watch(() => props.show, async (open) => {
  if (!open || !props.issue) return;
  title.value = props.issue.title;
  description.value = props.issue.description || '';
  version = props.issue.version;
  error.value = '';
  await nextTick();
  titleInput.value?.focus();
}, { immediate: true });

async function submit() {
  if (!title.value.trim() || busy.value) return;
  busy.value = true;
  error.value = '';
  try {
    emit('saved', await updateIssue(props.teamId, props.issue.id, { title: title.value.trim(), description: description.value }, version));
  } catch (err) {
    error.value = issueProblem(err);
  } finally {
    busy.value = false;
  }
}
</script>

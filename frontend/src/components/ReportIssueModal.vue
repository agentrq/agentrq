<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Report an issue: a GitHub issue written here and finished on GitHub,
     which opens in a new tab with the form filled in. Nothing is sent to our
     server; screenshots are added in GitHub's own editor. -->
<script setup>
import { computed, nextTick, ref, useTemplateRef, watch } from 'vue';
import ModalShell from './ModalShell.vue';
import FormField from './FormField.vue';
import SegmentedControl from './SegmentedControl.vue';
import { LABEL, HELP, ERROR, PRIMARY_BUTTON, SECONDARY_BUTTON, fieldClass } from '../utils/formStyles';
import { ISSUE_KINDS, MAX_ISSUE_URL, issueKind } from '../utils/githubIssue';
import { useIssueReport } from '../composables/useIssueReport';

const props = defineProps({
  show: Boolean,
  version: { type: String, required: true },
  platform: { type: String, default: 'web' },
  // Opens the filled-in form; a seam for tests.
  open: { type: Function, default: (url) => window.open(url, '_blank', 'noopener') },
});
const emit = defineEmits(['close', 'sent']);

const report = useIssueReport({ version: props.version, platform: () => props.platform });
const { kind, title, description, tooLong } = report;

const titleError = ref('');
const titleInput = useTemplateRef('titleInput');
const kinds = ISSUE_KINDS.map(({ value, label }) => ({ value, label, test: `issue-kind-${value}` }));
const placeholder = computed(() => issueKind(kind.value).placeholder);
const overBy = computed(() => report.url.value.length - MAX_ISSUE_URL);

watch(() => props.show, async (open) => {
  if (!open) return;
  await nextTick();
  titleInput.value?.focus();
}, { immediate: true });
watch(title, () => { titleError.value = ''; });

function close() {
  report.reset();
  titleError.value = '';
  emit('close');
}

function submit() {
  if (!title.value.trim()) {
    titleError.value = 'Give the issue a title';
    titleInput.value?.focus();
    return;
  }
  if (!report.canSubmit.value) return;
  props.open(report.url.value);
  emit('sent');
  close();
}
</script>

<template>
  <ModalShell :show="show" title="Report an issue" as="form" large data-test="report-issue-modal" @close="close" @submit="submit">
    <template #icon>
      <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
        <path stroke-linecap="round" stroke-linejoin="round" d="M21 12a9 9 0 11-18 0 9 9 0 0118 0zM13.5 12a1.5 1.5 0 11-3 0 1.5 1.5 0 013 0z" />
      </svg>
    </template>

    <p>Write it here; GitHub opens in a new tab with everything filled in, for you to check and post.</p>

    <fieldset>
      <legend :class="LABEL" class="mb-1.5">Kind</legend>
      <SegmentedControl :model-value="kind" :options="kinds" stretch @update:model-value="report.setKind" />
    </fieldset>

    <FormField label="Title" required :error="titleError">
      <template #default="f">
        <input :id="f.id" ref="titleInput" v-model="title" type="text" maxlength="200" data-test="issue-title"
               :placeholder="placeholder" :aria-describedby="f.describedBy" :aria-invalid="f.invalid"
               :class="fieldClass(f.invalid)" />
      </template>
    </FormField>

    <FormField label="Description" optional>
      <template #default="f">
        <textarea :id="f.id" v-model="description" rows="9" data-test="issue-description"
                  :aria-describedby="f.describedBy" :aria-invalid="tooLong"
                  :class="['resize-y min-h-28', fieldClass(tooLong)]"></textarea>
        <p v-if="tooLong" data-test="issue-too-long" :class="ERROR" class="mt-1.5">
          Too long for a GitHub link: shorten it by about {{ overBy }} characters.
        </p>
        <p :class="HELP" class="mt-1.5">Screenshots: drag or paste them into GitHub's editor once it opens.</p>
      </template>
    </FormField>

    <template #footer>
      <button type="button" :class="SECONDARY_BUTTON" @click="close">Cancel</button>
      <button type="submit" data-test="issue-submit" :disabled="tooLong" :class="PRIMARY_BUTTON">Continue on GitHub</button>
    </template>
  </ModalShell>
</template>

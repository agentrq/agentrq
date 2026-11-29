<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Naming a new workspace fork. Laid out like the Move Task dialog, which is
     the other thing done to a workspace from a menu. -->
<script setup>
import { nextTick, ref, watch } from 'vue';
import ForkIcon from './ForkIcon.vue';
import ModalShell from './ModalShell.vue';
import { FIELD, LABEL, PRIMARY_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles';
import { MAX_WORKSPACE_NAME, kebabName } from '../composables/useWorkspaceForks';
import { useFormat } from '../composables/useFormat';

const props = defineProps({
  show: Boolean,
  parentName: { type: String, default: '' },
  modelValue: { type: String, default: '' },
  busy: Boolean
});

const emit = defineEmits(['close', 'confirm', 'update:modelValue']);
const input = ref(null);
const { liveKebabCase } = useFormat();

watch(() => props.show, async (open) => {
  if (!open) return;
  await nextTick();
  input.value?.focus();
  input.value?.select();
});

// Named as the workspace form names a workspace: kebab-case as it is typed.
// The field is rewritten too, since a keystroke that is dropped leaves the
// model, and so the prop, unchanged.
function onInput(event) {
  const formatted = liveKebabCase(event.target.value);
  event.target.value = formatted;
  emit('update:modelValue', formatted);
}

function confirm() {
  if (!kebabName(props.modelValue) || props.busy) return;
  emit('confirm', props.modelValue);
}
</script>

<template>
  <ModalShell :show="show" title="Fork workspace" as="form" data-test="fork-modal" @close="emit('close')" @submit="confirm">
    <template #icon><ForkIcon class="h-5 w-5" /></template>
    <p>
      A workspace of its own, with its own queue and agent. Settings, memory and skills stay
      <span class="text-black dark:text-white font-semibold">{{ parentName }}</span>'s, and it is merged back when its tasks are done.
    </p>
    <div class="space-y-1.5">
      <label for="fork-name" :class="LABEL">Name</label>
      <input id="fork-name" ref="input" type="text" :value="modelValue" :maxlength="MAX_WORKSPACE_NAME"
             @input="onInput"
             spellcheck="false" autocapitalize="off" autocorrect="off"
             :class="FIELD" />
    </div>
    <template #footer>
      <button type="button" @click="emit('close')" :class="SECONDARY_BUTTON">Cancel</button>
      <button type="submit" :disabled="!kebabName(modelValue) || busy" :class="PRIMARY_BUTTON">
        {{ busy ? 'Forking…' : 'Fork' }}
      </button>
    </template>
  </ModalShell>
</template>

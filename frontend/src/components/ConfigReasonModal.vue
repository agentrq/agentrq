<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * Asks an admin why the config changes, before it does: the reason is kept in
 * the config's history. The slot says what is about to happen.
 */
import { nextTick, ref, useId, watch } from 'vue'
import ModalShell from './ModalShell.vue'
import { CANCEL_BUTTON, FIELD, HELP, LABEL, PRIMARY_BUTTON } from '../utils/formStyles'

const reason = defineModel({ type: String, default: '' })
const props = defineProps({
  show: Boolean,
  title: { type: String, default: 'Save the config' },
  confirmLabel: { type: String, default: 'Save' },
  // The most characters the server takes.
  max: { type: Number, default: 255 },
})
const emit = defineEmits(['close', 'confirm'])

const id = `config-reason-${useId()}`
const input = ref(null)
watch(() => props.show, async (open) => {
  if (!open) return
  await nextTick()
  input.value?.focus()
})

function confirm() {
  if (reason.value.trim()) emit('confirm')
}
</script>

<template>
  <ModalShell :show="show" :title="title" as="form" teleport anchored data-test="config-reason-modal" @close="emit('close')" @submit="confirm">
    <slot />
    <div class="space-y-1.5">
      <label :for="id" :class="LABEL">Reason</label>
      <textarea :id="id" ref="input" v-model="reason" data-test="config-reason" rows="3" :maxlength="max" required
        :aria-describedby="`${id}-help`" :class="FIELD"></textarea>
      <p :id="`${id}-help`" class="flex justify-between gap-4" :class="HELP">
        <span>Kept in the config's history.</span>
        <span data-test="config-reason-count" class="tabular-nums">{{ reason.length }}/{{ max }}</span>
      </p>
    </div>
    <template #footer>
      <button type="button" data-test="config-reason-cancel" :class="CANCEL_BUTTON" @click="emit('close')">Cancel</button>
      <button type="submit" data-test="config-reason-confirm" :disabled="!reason.trim()" :class="PRIMARY_BUTTON">{{ confirmLabel }}</button>
    </template>
  </ModalShell>
</template>

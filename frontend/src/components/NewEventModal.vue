<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * A new event: its name, with the focus, then its payload guidelines. The
 * name is cleaned as it is typed (lowercase, spaces to underscores), Enter
 * in it creates the event, and Cmd/Ctrl+Enter from the guidelines does too.
 * A name the server refuses, one already taken, is said under the field and
 * what was typed stays.
 */
import { nextTick, ref, watch } from 'vue'
import { createEvent } from '../api'
import { usesCommandKey } from '../composables/useKeyboardShortcuts'
import { CANCEL_BUTTON, PRIMARY_BUTTON, fieldClass } from '../utils/formStyles'
import { submitHint } from '../utils/forms'
import { eventNameProblem, identifierName } from '../utils/eventNames'
import FormField from './FormField.vue'
import ModalShell from './ModalShell.vue'

const props = defineProps({ show: Boolean })
// created: the new event.
const emit = defineEmits(['close', 'created'])

const saveKeys = submitHint(usesCommandKey())
const nameInput = ref(null)
const name = ref('')
const guidelines = ref('')
const nameError = ref('')
const busy = ref(false)

watch(() => props.show, async (open) => {
  if (!open) return
  name.value = ''
  guidelines.value = ''
  nameError.value = ''
  await nextTick()
  nameInput.value.focus()
}, { immediate: true })

function onName(e) {
  name.value = identifierName(e.target.value)
  nameError.value = ''
}

async function submit() {
  if (busy.value) return
  nameError.value = eventNameProblem(name.value, 'event')
  if (nameError.value) {
    nameInput.value.focus()
    return
  }
  busy.value = true
  try {
    const { event } = await createEvent(name.value, guidelines.value.trim())
    emit('created', event)
  } catch (e) {
    nameError.value = e.message
    nameInput.value.focus()
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <ModalShell :show="show" title="New event" as="form" large anchored novalidate data-test="new-event-modal" @close="emit('close')" @submit="submit">
    <div class="space-y-5 text-gray-800 dark:text-zinc-200">
      <p class="text-xs text-gray-500 dark:text-zinc-400">Agents and hooks fire it by name; its triggers turn it into tasks.</p>
      <FormField v-slot="f" label="Name" required :error="nameError"
        description="Lowercase letters, digits and underscores. Spaces turn into underscores as you type.">
        <input :id="f.id" ref="nameInput" :value="name" type="text" maxlength="129" data-test="event-name-input"
          spellcheck="false" autocapitalize="off" autocorrect="off" autocomplete="off" placeholder="deploy_done"
          :aria-describedby="f.describedBy" :aria-invalid="f.invalid" :class="[fieldClass(f.invalid), 'font-mono']" @input="onName" />
      </FormField>
      <FormField v-slot="f" label="Payload guidelines" optional
        description="Agents read this before they fire the event, so the payload carries what its tasks need.">
        <textarea :id="f.id" v-model="guidelines" rows="4" data-test="event-guidelines-new"
          placeholder="The commit SHA, the failing job's name and a link to its log."
          :aria-describedby="f.describedBy" :class="[fieldClass(), 'leading-relaxed resize-y custom-scrollbar']"
          @keydown.enter.ctrl.prevent="submit" @keydown.enter.meta.prevent="submit"></textarea>
      </FormField>
    </div>
    <template #footer>
      <span class="hidden sm:inline text-[10px] font-medium text-gray-400 dark:text-zinc-500 mr-auto">{{ saveKeys }} to create · Esc to cancel</span>
      <button type="button" data-test="event-cancel" :class="CANCEL_BUTTON" @click="emit('close')">Cancel</button>
      <button type="submit" data-test="event-submit" :disabled="busy" :class="PRIMARY_BUTTON">{{ busy ? 'Creating…' : 'Create event' }}</button>
    </template>
  </ModalShell>
</template>

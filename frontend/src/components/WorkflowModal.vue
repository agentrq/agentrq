<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * A workflow's name, with the focus, what it does, and the event that starts
 * a run, which can wait: a new one, or the one given to edit. The name is
 * cleaned as it is typed and Enter in it saves. A name the server refuses is
 * said under the field and what was typed stays.
 */
import { computed, nextTick, ref, watch } from 'vue'
import { createWorkflow, updateWorkflow } from '../api'
import { usesCommandKey } from '../composables/useKeyboardShortcuts'
import { CANCEL_BUTTON, PRIMARY_BUTTON, fieldClass } from '../utils/formStyles'
import { submitHint } from '../utils/forms'
import { MAX_NAME, eventNameProblem, identifierName } from '../utils/eventNames'
import FormField from './FormField.vue'
import ModalShell from './ModalShell.vue'

const props = defineProps({
  show: Boolean,
  // The account's events, [{ id, name }], for the start event.
  events: { type: Array, default: () => [] },
  // The workflow to edit; none for a new one.
  workflow: { type: Object, default: null },
})
// created: the new workflow. saved: the edited one.
const emit = defineEmits(['close', 'created', 'saved'])

const editing = computed(() => !!props.workflow)
const saveKeys = submitHint(usesCommandKey())
const nameInput = ref(null)
const name = ref('')
const description = ref('')
const startEventId = ref('')
// What the dialog opened with: an edit sends only what differs from it.
let opened = {}
const nameError = ref('')
const busy = ref(false)

watch(() => props.show, async (open) => {
  if (!open) return
  const w = props.workflow ?? { name: '', description: '' }
  name.value = w.name
  description.value = w.description
  // Absent, not empty, on a workflow without one.
  startEventId.value = w.startEventId ?? ''
  opened = { name: name.value, description: description.value.trim(), startEventId: startEventId.value }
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
  nameError.value = eventNameProblem(name.value, 'workflow')
  if (nameError.value) {
    nameInput.value.focus()
    return
  }
  busy.value = true
  const fields = { name: name.value, description: description.value.trim(), startEventId: startEventId.value }
  try {
    if (editing.value) {
      // Only what was changed here: the rest may have been changed elsewhere
      // since the dialog opened, and the server keeps what it is not sent.
      const changes = Object.fromEntries(Object.entries(fields).filter(([key, value]) => value !== opened[key]))
      if (Object.keys(changes).length === 0) return emit('close')
      const { workflow } = await updateWorkflow(props.workflow.id, changes)
      emit('saved', workflow)
    } else {
      const { workflow } = await createWorkflow(fields)
      emit('created', workflow)
    }
  } catch (e) {
    nameError.value = e.message
    nameInput.value.focus()
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <ModalShell :show="show" :title="editing ? 'Edit workflow' : 'New workflow'" as="form" large anchored novalidate data-test="workflow-modal" @close="emit('close')" @submit="submit">
    <div class="space-y-5 text-gray-800 dark:text-zinc-200">
      <p v-if="!editing" class="text-xs text-gray-500 dark:text-zinc-400">A task set to run it fires its start event on completion; from there, each step turns an event into a task in a workspace.</p>
      <FormField v-slot="f" label="Name" required :error="nameError" description="Lowercase letters, digits and underscores.">
        <input :id="f.id" ref="nameInput" :value="name" type="text" :maxlength="MAX_NAME" data-test="workflow-name-input"
          spellcheck="false" autocapitalize="off" autocorrect="off" autocomplete="off" placeholder="release_pipeline"
          :aria-describedby="f.describedBy" :aria-invalid="f.invalid" :class="[fieldClass(f.invalid), 'font-mono']" @input="onName" />
      </FormField>
      <FormField v-slot="f" label="Description" optional>
        <textarea :id="f.id" v-model="description" rows="3" data-test="workflow-description-input" placeholder="What this workflow does"
          :aria-describedby="f.describedBy" :class="[fieldClass(), 'leading-relaxed resize-y custom-scrollbar']"
          @keydown.enter.ctrl.prevent="submit" @keydown.enter.meta.prevent="submit"></textarea>
      </FormField>
      <FormField v-slot="f" label="Start event" optional
        :description="editing ? 'The event that starts a run. Each step stays with the event it reacts to.' : 'The event that starts a run. It can wait, but no task can run the workflow until it has one.'">
        <select :id="f.id" v-model="startEventId" data-test="workflow-start-input" :aria-describedby="f.describedBy" :class="[fieldClass(), 'font-mono']">
          <option value="">{{ editing ? 'None: nothing can run it' : 'Choose later' }}</option>
          <option v-for="ev in events" :key="ev.id" :value="ev.id">{{ ev.name }}</option>
        </select>
      </FormField>
    </div>
    <template #footer>
      <span class="hidden sm:inline text-[10px] font-medium text-gray-400 dark:text-zinc-500 mr-auto">{{ saveKeys }} to {{ editing ? 'save' : 'create' }} · Esc to cancel</span>
      <button type="button" data-test="workflow-cancel" :class="CANCEL_BUTTON" @click="emit('close')">Cancel</button>
      <button type="submit" data-test="workflow-submit" :disabled="busy" :class="PRIMARY_BUTTON">
        {{ editing ? (busy ? 'Saving…' : 'Save changes') : (busy ? 'Creating…' : 'Create workflow') }}
      </button>
    </template>
  </ModalShell>
</template>

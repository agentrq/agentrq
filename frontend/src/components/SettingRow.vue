<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * One setting: its label, technical name and help in the first column, its
 * control in the second; one above the other where the panel is narrow. As
 * FormField, the default slot is handed `id`, `describedBy` and `invalid` to
 * bind on the control. An error is said aloud as it appears, since the cursor
 * may be in the field already. `after` is for what puts an error right, as a Reload.
 */
import { computed, useId } from 'vue'
import FieldError from './FieldError.vue'
import HelpText from './HelpText.vue'

const props = defineProps({
  label: { type: String, required: true },
  // The setting's name in the config, as `app.baseUrl`; always shown.
  name: { type: String, default: '' },
  // How it stands, beside its name.
  note: { type: String, default: '' },
  help: { type: String, default: '' },
  // The rest of the help, behind "More".
  more: { type: String, default: '' },
  error: { type: String, default: '' },
  // The control's id, when the page needs to know it; one is made otherwise.
  id: { type: String, default: '' },
  // A switch, which stays beside its label where the panel is narrow.
  beside: Boolean,
  // The page says the error aloud itself, so the row does not say it again.
  announced: Boolean,
})

const COLUMNS = '@min-[40rem]/settings:grid-cols-[minmax(0,18rem)_minmax(0,1fr)]'

const made = useId()
const id = computed(() => props.id || `setting-${made}`)
const errorId = computed(() => `${id.value}-error`)
const helpId = computed(() => `${id.value}-help`)
const noteId = computed(() => `${id.value}-note`)
const describedBy = computed(() => [
  props.error && errorId.value,
  props.help && helpId.value,
  props.name && props.note && noteId.value,
].filter(Boolean).join(' ') || undefined)
</script>

<template>
  <div data-test="setting-row"
    class="grid gap-x-10 gap-y-2 py-2.5" :class="[beside && 'grid-cols-[minmax(0,1fr)_auto]', COLUMNS]">
    <!-- Beside its control, the label's line is centred on the control's 42px. -->
    <div class="min-w-0 @min-[40rem]/settings:pt-[9px]" :class="beside && 'pt-[9px]'">
      <label :for="id" class="block text-sm/6 font-medium text-ink">{{ label }}</label>
      <p v-if="name" data-test="setting-name" class="text-[10px]/4 text-quiet"><span class="font-mono leading-none break-all">{{ name }}</span><span v-if="note" :id="noteId" data-test="setting-note" class="leading-none"> · {{ note }}</span></p>
      <HelpText v-if="help" :key="help" :id="helpId" data-test="setting-help" class="text-xs/5" :help="help" :more="more" :label="label" />
    </div>
    <!-- Beside its label a switch has only its own width: what is said of it goes below both. -->
    <div class="min-w-0" :class="beside && 'contents @min-[40rem]/settings:block'">
      <slot :id="id" :describedBy="describedBy" :invalid="!!error" />
      <FieldError v-if="error" :id="errorId" :role="announced ? undefined : 'alert'" class="col-span-full" :message="error" />
      <div v-if="$slots.after" class="col-span-full"><slot name="after" /></div>
    </div>
  </div>
</template>

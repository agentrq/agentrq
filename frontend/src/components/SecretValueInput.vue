<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * A secret's value: masked, with Show to check what was pasted. Bind it
 * inside a FormField, handing on the field's id, describedBy and invalid.
 * A text field masked by CSS, not a password field: browsers ignore
 * autocomplete="off" on those, filling in the site's saved password and
 * offering to save the secret as one.
 */
import { ref } from 'vue'
import { fieldClass } from '../utils/formStyles'

defineProps({
  modelValue: { type: String, default: '' },
  id: { type: String, default: '' },
  describedBy: { type: String, default: undefined },
  invalid: Boolean,
  autofocus: Boolean,
  placeholder: { type: String, default: '' },
})
const emit = defineEmits(['update:modelValue'])
const shown = ref(false)
</script>

<template>
  <div class="relative">
    <input :id="id" data-test="secret-value" type="text" :value="modelValue"
      autocomplete="off" autocapitalize="off" autocorrect="off" spellcheck="false" data-1p-ignore data-lpignore="true" data-bwignore data-form-type="other" :autofocus="autofocus" :placeholder="placeholder"
      :aria-describedby="describedBy" :aria-invalid="invalid"
      :class="[fieldClass(invalid), 'font-mono pr-10', shown ? '' : '[-webkit-text-security:disc]']" @input="emit('update:modelValue', $event.target.value)" />
    <button type="button" data-test="secret-reveal" :aria-label="shown ? 'Hide the value' : 'Show the value'" :aria-pressed="shown"
      class="absolute inset-y-0 right-0 flex items-center px-3 text-gray-400 dark:text-zinc-500 hover:text-gray-700 dark:hover:text-zinc-300"
      @click="shown = !shown">
      <svg v-if="shown" class="w-4 h-4" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M3.28 2.22a.75.75 0 0 0-1.06 1.06l14.5 14.5a.75.75 0 1 0 1.06-1.06l-1.745-1.745a10.029 10.029 0 0 0 3.3-4.38 1.651 1.651 0 0 0 0-1.185A10.004 10.004 0 0 0 9.999 3a9.956 9.956 0 0 0-4.744 1.194L3.28 2.22ZM7.752 6.69l1.092 1.092a2.5 2.5 0 0 1 3.374 3.373l1.091 1.092a4 4 0 0 0-5.557-5.557Z" clip-rule="evenodd" /><path d="m10.748 13.93 2.523 2.523a9.987 9.987 0 0 1-3.27.547c-4.258 0-7.894-2.66-9.337-6.41a1.651 1.651 0 0 1 0-1.186A10.007 10.007 0 0 1 2.839 6.02L6.07 9.252a4 4 0 0 0 4.678 4.678Z" /></svg>
      <svg v-else class="w-4 h-4" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path d="M10 12.5a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5Z" /><path fill-rule="evenodd" d="M.664 10.59a1.651 1.651 0 0 1 0-1.186A10.004 10.004 0 0 1 10 3c4.257 0 7.893 2.66 9.336 6.41.147.381.146.804 0 1.186A10.004 10.004 0 0 1 10 17c-4.257 0-7.893-2.66-9.336-6.41ZM14 10a4 4 0 1 1-8 0 4 4 0 0 1 8 0Z" clip-rule="evenodd" /></svg>
    </button>
  </div>
</template>

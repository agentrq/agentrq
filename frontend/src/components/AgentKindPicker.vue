<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  What to run: Claude Code or the gateway.

  A SegmentedControl rather than a dropdown, because there are exactly two of
  them and a dropdown hides one of the two behind a click. It lives in a
  component because both launch forms — the machine page's and the workspace
  panel's — have to offer the same choice, and a copy of the markup in each is
  how the two start disagreeing about what the options are called.

  `idPrefix` gives each option a stable id so the form around it, and the tests
  of it, can address a particular option rather than guessing at a position.
-->
<script setup>
import { computed } from 'vue'
import { KINDS } from '../composables/useAgentLaunch'
import SegmentedControl from './SegmentedControl.vue'

const props = defineProps({
  modelValue: { type: String, default: '' },
  idPrefix: { type: String, required: true },
  label: { type: String, default: 'What to run' },
})

defineEmits(['update:modelValue'])

const options = computed(() => KINDS.map((k) => ({ value: k.id, label: k.label, id: `${props.idPrefix}-${k.id}` })))

/** The description under the control, which belongs to whichever is chosen. */
const description = computed(() => KINDS.find((k) => k.id === props.modelValue)?.description ?? '')
</script>

<template>
  <div>
    <p :id="`${idPrefix}-label`" class="block text-[10px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500 mb-1">
      {{ label }}
    </p>
    <SegmentedControl uppercase :options="options" :model-value="modelValue" :aria-labelledby="`${idPrefix}-label`"
                      @update:model-value="$emit('update:modelValue', $event)" />
    <p v-if="description" class="text-[11px] text-gray-500 dark:text-zinc-400 mt-1.5">{{ description }}</p>
  </div>
</template>

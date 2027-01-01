<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * A field for a whole number, as wide as a number, its unit beside it. The
 * value stays the text that was typed, so the page can say what is wrong with
 * it. The placeholder says what empty means, as "Unlimited". Attributes, an id
 * among them, go to the input.
 */
import { computed, useId } from 'vue'
import { fieldClass } from '../utils/formStyles'

defineOptions({ inheritAttrs: false })
const value = defineModel({ type: String, default: '' })
const props = defineProps({
  unit: { type: String, default: '' },
  invalid: Boolean,
  describedBy: { type: String, default: '' },
})
const unitId = `unit-${useId()}`
const describedByAll = computed(() => [props.describedBy, props.unit && unitId].filter(Boolean).join(' ') || undefined)
</script>

<template>
  <div class="flex items-center gap-3">
    <!-- Text, not number: that one drops what is no number and changes under the wheel. -->
    <input v-bind="$attrs" v-model="value" type="text" inputmode="numeric" autocomplete="off"
      :aria-invalid="invalid || undefined" :aria-describedby="describedByAll"
      :class="fieldClass(invalid)" class="max-w-28 tabular-nums placeholder:text-quiet!" />
    <span v-if="unit" :id="unitId" class="text-sm text-quiet">{{ unit }}</span>
  </div>
</template>

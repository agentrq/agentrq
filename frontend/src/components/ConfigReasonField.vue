<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <input ref="input" v-model="reason" type="text" data-test="config-reason" maxlength="255" autocomplete="off"
    aria-label="Reason for the change, optional" placeholder="Reason (optional), kept in the history"
    :class="[FIELD, 'py-2! placeholder:text-quiet! sm:w-auto sm:flex-1 min-w-0']" />
</template>

<script setup>
/**
 * Why the config changes, for an admin who wants to say so: a line beside
 * Cancel and Save in a StickyActions and as tall as they are, shown while there
 * is something to save.
 */
import { onMounted, ref } from 'vue'
import { FIELD } from '../utils/formStyles'

const reason = defineModel({ type: String, default: '' })
const input = ref(null)

// It appears with the first character typed in a setting. On a phone it is a
// row of its own, and the taller bar must not cover that setting.
onMounted(() => {
  const setting = document.activeElement
  const bar = input.value.parentElement
  // Not one of this form, such as the tab that opened it: it stays where it is.
  if (!bar.parentElement.contains(setting) || bar.contains(setting)) return
  if (setting.getBoundingClientRect().bottom > bar.getBoundingClientRect().top) setting.scrollIntoView({ block: 'center' })
})
</script>

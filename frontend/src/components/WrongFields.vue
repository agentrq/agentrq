<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * Which fields a save was refused for, as links beside Cancel and Save. What is
 * wrong with each is said at the field, and aloud there first. A field is `{ id, label }`.
 */
import { ACTIONS_MESSAGE } from '../utils/adminRegions'
import { goToField } from '../utils/forms'

defineProps({ fields: { type: Array, required: true } })
</script>

<template>
  <!-- Under a finger every line of links is 44px high, so that no two overlap. -->
  <p v-if="fields.length" role="status" data-test="wrong-fields" class="text-xs/5 pointer-coarse:leading-11 pointer-coarse:-my-2 text-ink" :class="ACTIONS_MESSAGE">
    <b class="text-red-600 dark:text-red-400">Check:</b>
    <template v-for="(f, i) in fields" :key="f.id">{{ i ? ', ' : ' ' }}<a :href="`#${f.id}`"
      class="pointer-coarse:inline-block font-medium underline underline-offset-2 rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25"
      @click.prevent="goToField(f.id)">{{ f.label }}</a></template>
  </p>
</template>

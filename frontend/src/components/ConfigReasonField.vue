<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <input v-model="reason" type="text" data-test="config-reason" maxlength="255" autocomplete="off"
    aria-label="Reason for the change, optional" placeholder="Reason (optional), kept in the history"
    :class="[FIELD, 'py-2! placeholder:text-quiet! sm:w-auto sm:flex-1 min-w-0']" />
</template>

<script setup>
/**
 * Why the config changes, for an admin who wants to say so: a line beside
 * Cancel and Save in a StickyActions and as tall as they are, shown while there
 * is something to save.
 */
import { FIELD } from '../utils/formStyles'

const reason = defineModel({ type: String, default: '' })
</script>

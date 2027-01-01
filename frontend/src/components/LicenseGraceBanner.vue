<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div v-if="notice && !notice.locked" data-test="license-grace" role="status"
    class="flex items-center justify-center gap-2 px-4 py-1.5 text-xs text-center bg-amber-50 dark:bg-amber-500/10 border-b border-amber-200 dark:border-amber-500/30 text-amber-800 dark:text-amber-200">
    <span>{{ notice.message }}<template v-if="notice.locksAt"> The server locks on {{ new Date(notice.locksAt).toLocaleDateString() }}.</template></span>
  </div>
</template>

<script setup>
/**
 * What every user is told of the license: when the server locks, through an
 * expired key's grace, or that it has more people than the key allows.
 */
import { onMounted, ref } from 'vue'
import { fetchUser } from '../api'

const props = defineProps({
  load: { type: Function, default: fetchUser },
})

const notice = ref(null)

onMounted(async () => {
  notice.value = (await props.load().catch(() => null))?.license ?? null
})
</script>

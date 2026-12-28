<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- What an address no page answers shows, and a page of an add-on that is
     off: it says so, with the way back. -->
<template>
  <div data-test="not-found" class="flex-1 flex flex-col items-center justify-center m-4 max-md:mb-12 p-8 text-center bg-gray-50 dark:bg-zinc-900/50 rounded-sm border border-dashed border-gray-200 dark:border-zinc-800">
    <h1 class="text-lg font-bold text-gray-800 dark:text-zinc-200 tracking-tight">This page does not exist</h1>
    <p class="text-sm text-gray-500 dark:text-zinc-400 mt-2 mb-5 max-w-[420px] leading-relaxed">Check the address, or start again from your workspaces.</p>
    <router-link to="/" :class="PRIMARY_BUTTON">Go to Workspaces</router-link>
  </div>
</template>

<script setup>
import { watch } from 'vue'
import { useRoute } from 'vue-router'
import { PRIMARY_BUTTON } from '../utils/formStyles'

defineOptions({ name: 'NotFoundView' })

// Set here: the shell names a tab by its section, and an add-on's page that is
// off has a section's address. After the shell's own, and again at each
// address this page is drawn for.
const route = useRoute()
watch(() => route.fullPath, () => { document.title = 'Page not found | AgentRQ' }, { immediate: true, flush: 'post' })
</script>

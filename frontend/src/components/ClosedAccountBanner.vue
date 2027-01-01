<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div v-if="closedAccount && !onItsPage" data-test="account-closed" role="status"
    class="flex flex-wrap items-center justify-center gap-x-3 gap-y-1 px-4 py-1.5 text-xs bg-amber-50 dark:bg-amber-500/10 border-b border-amber-200 dark:border-amber-500/30 text-amber-800 dark:text-amber-200">
    <span>{{ closedAccount.message }}</span>
    <router-link :to="closedAccount.pages[0]" class="font-bold underline">Continue</router-link>
  </div>
</template>

<script setup>
/** A closed account is told why on every page it can still use but the add-on's own. */
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { closedAccount } from '../utils/closedAccount'

const route = useRoute()
const onItsPage = computed(() => closedAccount.value.pages.some((page) => route.path === page || route.path.startsWith(`${page}/`)))
</script>

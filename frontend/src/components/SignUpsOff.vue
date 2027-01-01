<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- That the server takes no new accounts, and where its admin sends people. -->
<template>
  <span>This server takes no new accounts.<template v-if="url"> Sign up at <a :href="url" target="_blank" rel="noopener" class="font-bold text-gray-900 dark:text-zinc-50 underline underline-offset-2 wrap-anywhere">{{ url }}</a></template></span>
</template>

<script setup>
defineProps({ url: { type: String, default: '' } })
</script>

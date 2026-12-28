<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- What going on agrees to, under the buttons that sign somebody in. An
     add-on's page that signs people in shows it too. Nothing where the
     server's operator names no terms. -->
<template>
  <p v-if="config?.termsUrl" data-test="terms-line" class="text-center text-balance text-[11px] text-gray-500 dark:text-zinc-400">
    By continuing, you agree to the <a :href="config.termsUrl" target="_blank" rel="noopener" :class="LINK">Terms of Service</a><span v-if="config.privacyUrl"> and the <a :href="config.privacyUrl" target="_blank" rel="noopener" :class="LINK">Privacy Policy</a></span>.
  </p>
</template>

<script setup>
// The server's answer to GET /auth/config.
defineProps({ config: { type: Object, default: null } })

const LINK = 'whitespace-nowrap underline underline-offset-2 hover:text-gray-900 dark:hover:text-zinc-50 transition-colors'
</script>

<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- What to know of a file that is exported or imported: each a sentence, with
     where in the app to go on. -->
<template>
  <ul class="text-xs text-amber-700 dark:text-amber-400 max-w-prose space-y-1 break-words">
    <li v-for="(note, i) in notes" :key="i">
      {{ note.text }}<template v-if="note.link">{{ ' ' }}<router-link :to="note.link" class="font-bold underline underline-offset-2">{{ note.linkText }}</router-link></template>
    </li>
  </ul>
</template>

<script setup>
defineProps({ notes: { type: Array, required: true } })
</script>

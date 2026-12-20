<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<!-- A team with nothing shared yet (§9): say how it fills up. -->
<template>
  <div data-test="team-empty" class="mx-4 py-6 px-4 border border-dashed border-gray-200 dark:border-zinc-800 rounded-xl text-[12px] text-gray-500 dark:text-zinc-400 font-medium space-y-3">
    <p>Nothing shared yet. Members choose which workspaces to share.</p>
    <router-link :to="teamSettings(modeKey, 'workspaces')"
                 :class="CHAT_PRIMARY_BUTTON">Share your workspaces</router-link>
  </div>
</template>

<script setup>
import { teamSettings } from '../composables/useTeamMode';
import { CHAT_PRIMARY_BUTTON } from '../utils/formStyles';

defineProps({
  // The team.
  modeKey: { type: String, default: '' },
});
</script>

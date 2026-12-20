<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<!-- A workspace's Sharing tab: which of your teams see it, and as what, and
     whose memory its agent reads. Core's team code's settings tab
     (teamAddOn.js), as an add-on's would be. -->
<template>
  <div class="space-y-4 animate-in fade-in slide-in-from-bottom-2 duration-300">
    <div class="space-y-1">
      <h3 class="text-[10px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest ml-1">Sharing</h3>
      <p class="text-[11px] text-gray-500 dark:text-zinc-400 font-medium ml-1">Teammates see a shared workspace and its tasks, read-only.</p>
    </div>
    <WorkspaceSharing :workspace-id="String(workspaceId)" @changed="changed" />
    <!-- A fork reads its parent's memory, so it has none of its own to choose. -->
    <TeammateMemories v-if="!isFork" ref="teammateMemories" :workspace-id="String(workspaceId)" class="pt-4" />
  </div>
</template>

<script setup>
import { ref } from 'vue';
import TeammateMemories from './TeammateMemories.vue';
import WorkspaceSharing from './WorkspaceSharing.vue';

defineProps({
  workspaceId: { type: [String, Number], required: true },
  isFork: { type: Boolean, default: false },
});
// A share changed: whose memory the agent reads may have, and so may what the
// workspace's answer holds, such as which team's mission and note it gets.
const emit = defineEmits(['changed']);
const teammateMemories = ref(null);

function changed() {
  teammateMemories.value?.reload();
  emit('changed');
}
</script>

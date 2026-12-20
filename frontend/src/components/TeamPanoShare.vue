<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<!-- A Pano doc's sharing with your teams, only when you are in one: core's
     team code's part of a doc (teamAddOn.js), as an add-on's would be. -->
<template>
  <section v-if="teams.length" data-test="pano-share" class="space-y-1">
    <h3 class="text-[10px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest">Share with a team</h3>
    <p class="text-[11px] text-gray-400 dark:text-zinc-500">Its members read it on the team's Pano, without editing it.</p>
    <PanoSharing :doc-id="doc.id" :title="doc.title" />
  </section>
</template>

<script setup>
import { storeToRefs } from 'pinia';
import PanoSharing from './PanoSharing.vue';
import { useTeamStore } from '../stores/teamStore';

defineProps({
  // The doc: { id, title }.
  doc: { type: Object, required: true },
});
const { teams } = storeToRefs(useTeamStore());
</script>

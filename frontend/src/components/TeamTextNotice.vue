<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<!-- Under a workspace's mission or self-learning strategy: the team
     workspace's its agent gets instead, and a way to copy it in. Core's team
     code's notice (teamAddOn.js), as an add-on's would be. -->
<template>
  <p v-if="field === 'mission' && inUse" data-test="team-mission-in-use" :class="HELP">
    Its agent gets the mission of {{ inUse.name }} in {{ inUse.teamName }} instead.
    <button type="button" data-test="copy-team-mission" class="font-semibold underline" @click="emit('copy', inUse.mission)">Copy it here</button>
  </p>
  <p v-else-if="inUse" data-test="team-note-in-use" :class="HELP">
    Its agent gets the self-learning strategy of {{ inUse.name }} in {{ inUse.teamName }} instead.
    <button type="button" data-test="copy-team-note" class="font-semibold underline" @click="emit('copy', inUse.selfLearningLoopNote)">Copy it here</button>
  </p>
</template>

<script setup>
import { computed } from 'vue';
import { teamTextInUse } from '../composables/useTeamTexts';
import { HELP } from '../utils/formStyles';

const props = defineProps({
  // The workspace's answer, its teamTexts with it.
  workspace: { type: Object, default: null },
  // 'mission' or 'selfLearningLoopNote'.
  field: { type: String, required: true },
});
const emit = defineEmits(['copy']);
const inUse = computed(() => teamTextInUse(props.workspace?.teamTexts, props.field));
</script>

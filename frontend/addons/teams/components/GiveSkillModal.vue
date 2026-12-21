<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Confirms giving one of your skills to a team workspace, the workspace's
     only one or the one picked here. The skill moves: it stops being yours.
     A refusal (a name the team workspace has, a full one) stays on screen in
     the server's words, so another can be picked. -->
<template>
  <ModalShell :show="show" title="Give to team" teleport data-test="give-skill-modal" @close="emit('close')">
    <p>
      <span class="font-mono font-semibold text-gray-900 dark:text-white">{{ name }}</span>
      moves out of your skills and belongs to the team workspace<span v-if="teamWorkspaces.length === 1">{{ ' ' }}<span class="font-semibold text-gray-900 dark:text-white">{{ teamWorkspaces[0].name }}</span> in {{ teamWorkspaces[0].teamName }}</span>.
      Every teammate can then read and change it.
    </p>
    <div v-if="teamWorkspaces.length > 1" class="space-y-1.5">
      <label for="give-skill-target" :class="LABEL">Team workspace</label>
      <select id="give-skill-target" v-model="picked" data-test="give-skill-target" :class="FIELD">
        <option v-for="t in teamWorkspaces" :key="t.id" :value="t.id">{{ t.name }} · {{ t.teamName }}</option>
      </select>
    </div>
    <p v-if="error" data-test="give-skill-error" role="alert" :class="['break-words', ERROR]">{{ error }}</p>
    <template #footer>
      <button type="button" data-test="give-skill-cancel" @click="emit('close')" :class="CANCEL_BUTTON">Cancel</button>
      <button type="button" data-test="give-skill-confirm" :disabled="busy || !picked" @click="emit('confirm', picked)" :class="PRIMARY_BUTTON">
        {{ busy ? 'Giving…' : 'Give' }}
      </button>
    </template>
  </ModalShell>
</template>

<script setup>
import { ref, watch } from 'vue';
import ModalShell from '../../../src/components/ModalShell.vue';
import { CANCEL_BUTTON, ERROR, FIELD, LABEL, PRIMARY_BUTTON } from '../../../src/utils/formStyles';

const props = defineProps({
  show: { type: Boolean, default: false },
  name: { type: String, default: '' },
  // [{ id, name, teamId, teamName }]
  teamWorkspaces: { type: Array, default: () => [] },
  busy: { type: Boolean, default: false },
  error: { type: String, default: '' },
});
const emit = defineEmits(['close', 'confirm']);

// The first one to start with, each time it opens.
const picked = ref('');
watch(() => [props.show, props.teamWorkspaces], () => {
  if (props.show && !props.teamWorkspaces.some((t) => t.id === picked.value)) picked.value = props.teamWorkspaces[0]?.id ?? '';
}, { immediate: true });
</script>

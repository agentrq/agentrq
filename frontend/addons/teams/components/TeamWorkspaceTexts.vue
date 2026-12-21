<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A team workspace's mission and self-learning note, which the agents of
     the workspaces shared into it get in place of their own (unless a share
     keeps its own). Any member edits them, or copies both from a member's
     workspace shared into it. The General tab of its settings page. -->
<template>
  <div data-test="team-workspace-texts" class="space-y-6 animate-in fade-in slide-in-from-bottom-2 duration-300">
    <LoadingState v-if="!form" />
    <!-- Save is the settings card's footer band, as Update Workspace's is. -->
    <form v-else @submit.prevent="save()">
      <div class="space-y-5">
        <MissionStrategyFields v-model:mission="form.mission" v-model:strategy="form.selfLearningLoopNote" mission-id="tw-mission" strategy-id="tw-note">
          <template #strategy-help>
            <p :class="HELP">Every workspace shared into {{ name }} gives its agent these in place of its own, unless its share keeps its own.</p>
          </template>
        </MissionStrategyFields>
        <div v-if="shared.length" class="flex flex-wrap items-center gap-2">
          <select v-model="form.from" data-test="tw-from" :aria-label="`Copy into ${name} from`" :class="['max-w-xs', FIELD]">
            <option value="">Copy from a workspace…</option>
            <option v-for="w in shared" :key="w.id" :value="w.id">{{ w.ownerName ? `${w.ownerName}'s ${w.name}` : w.name }}</option>
          </select>
          <button type="button" data-test="tw-copy" :disabled="busy || !form.from" :class="SECONDARY_BUTTON" @click="save(form.from)">Copy</button>
        </div>
      </div>
      <div data-test="tw-actions" :class="[ACTIONS, CARD_FOOT]">
        <button type="submit" data-test="tw-save" :disabled="busy" :class="PRIMARY_BUTTON">Save</button>
      </div>
    </form>
  </div>
</template>

<script setup>
import { computed, ref, watch } from 'vue';
import { getTeamWorkspace, setTeamWorkspace } from '../api';
import { useTeamStore } from '../teamStore';
import { useToasts } from '../../../src/composables/useToasts';
import { useTeamMode } from '../useTeamMode';
import { teamWorkspacesOf } from '../useTeamTexts';
import { ACTIONS, CARD_FOOT, FIELD, HELP, PRIMARY_BUTTON, SECONDARY_BUTTON } from '../../../src/utils/formStyles';
import LoadingState from '../../../src/components/LoadingState.vue';
import MissionStrategyFields from '../../../src/components/MissionStrategyFields.vue';

const props = defineProps({
  teamId: { type: String, required: true },
  teamWorkspaceId: { type: String, required: true },
});

const teamStore = useTeamStore();
const { notifySuccess, notifyError } = useToasts();
const { changeFailed } = useTeamMode();

// The members' workspaces shared into it, to copy from.
const current = computed(() => teamWorkspacesOf(teamStore.workspacesOf(props.teamId)).find((tw) => String(tw.id) === props.teamWorkspaceId));
const shared = computed(() => current.value?.workspaces || []);
// The texts as edited, and the workspace to copy from.
const form = ref(null);
const name = ref('');
const busy = ref(false);

function fill(res) {
  name.value = res?.name || current.value?.name || 'this team workspace';
  form.value = { mission: res?.mission || '', selfLearningLoopNote: res?.selfLearningLoopNote || '', from: '' };
}

async function load() {
  form.value = null;
  try {
    fill(await getTeamWorkspace(props.teamId, props.teamWorkspaceId));
  } catch (err) {
    notifyError(err.message);
  }
}

// Saves the texts as edited, or copies both from a workspace: against the
// team's version, which the answer moves on. One made over someone else's
// change reads the team workspace again.
async function save(fromWorkspaceId = '') {
  busy.value = true;
  try {
    const res = await setTeamWorkspace(props.teamId, props.teamWorkspaceId, teamStore.getTeam(props.teamId)?.version, {
      mission: form.value.mission, selfLearningLoopNote: form.value.selfLearningLoopNote, fromWorkspaceId,
    });
    teamStore.setVersion(props.teamId, res?.version);
    fill(res);
    notifySuccess(fromWorkspaceId ? `Copied into ${name.value}` : `Saved ${name.value}`);
  } catch (err) {
    if (await changeFailed(err, props.teamId) === 'conflict') await load();
  } finally {
    busy.value = false;
  }
}

watch(() => [props.teamId, props.teamWorkspaceId], load, { immediate: true });
</script>

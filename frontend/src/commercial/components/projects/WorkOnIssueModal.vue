<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial
-->

<!-- Work on an issue in one of your workspaces: a task is created there,
     linked to the issue, which follows it from then on. One quiet line says
     who the assignee will be. Your workspaces on the project come first;
     picking one of your others shared with the team (tasks visible) adds it
     to the project, and the dialog says so before it happens. With one
     workspace to offer, it is named, not asked. The task's title and body
     start from the issue and can be changed; who runs it is the New Task
     form's own choice. -->
<template>
  <ModalShell :show="show" title="Work on it in my workspace" as="form" large anchored data-test="work-modal" @close="emit('close')" @submit="submit">
    <template #icon>
      <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="WORKSPACE_ICON" /></svg>
    </template>

    <p>A task is created in the workspace, linked to <span class="font-semibold text-gray-900 dark:text-zinc-100 tabular-nums">{{ issue.identifier }}</span>: the issue follows it from then on.</p>
    <!-- Taking the work does not take the issue from whoever it is assigned to. -->
    <p v-if="assigneeNote" :class="HELP" class="!-mt-2 flex items-center gap-1.5" data-test="work-assignee-note">
      <OwnerAvatar v-if="issue.assignee" :owner="issue.assignee" size="sm" />
      <span class="[text-box:trim-both_cap_alphabetic]">{{ assigneeNote }}</span>
    </p>

    <LoadingState v-if="loading" class="py-8" />
    <template v-else-if="!choices.length">
      <p data-test="work-none">None of your workspaces can work on it yet: only one shared with the team, with its tasks visible, can.</p>
      <p><router-link :to="sharing" class="font-semibold text-gray-900 dark:text-zinc-100 underline underline-offset-2" data-test="work-share-link" @click="emit('close')">Share a workspace with the team</router-link></p>
    </template>
    <div v-else class="space-y-5 text-gray-800 dark:text-zinc-200">
      <div v-if="choices.length > 1">
        <span :id="`${uid}-ws`" :class="LABEL" class="mb-1.5">Workspace</span>
        <LaunchTargetInput v-model="workspaceId" :items="items" :icon="WORKSPACE_ICON" :id-prefix="`${uid}-ws-opt`" :labelled-by="`${uid}-ws`"
                           list-label="Your workspaces" placeholder="Search your workspaces" data-test="work-workspace" />
        <p v-if="picked && !picked.mapped" :class="HELP" class="mt-1.5" data-test="work-adds">
          <span class="font-semibold text-gray-700 dark:text-zinc-300">{{ picked.name }}</span> isn't working on {{ projectName }} yet. Working on it here adds it, so its agent can reach this project's issues.
        </p>
      </div>
      <p v-else-if="picked" :class="HELP" data-test="work-single">
        In <span class="font-semibold text-gray-700 dark:text-zinc-300">{{ picked.name }}</span><template v-if="picked.mapped">, your workspace on {{ projectName }}.</template><template v-else>, which this adds to {{ projectName }}.</template>
      </p>

      <FormField label="Task title" required>
        <template #default="f"><input :id="f.id" v-model="title" type="text" maxlength="255" :class="fieldClass(false)" data-test="work-title" /></template>
      </FormField>
      <FormField label="Instructions">
        <template #default="f"><textarea :id="f.id" v-model="body" rows="6" :class="['resize-y min-h-28', fieldClass(false)]" data-test="work-body"></textarea></template>
      </FormField>

      <fieldset>
        <legend :class="LABEL" class="mb-1.5">Who works on it</legend>
        <div class="@container flex flex-wrap items-center gap-2">
          <SegmentedControl v-model="assignee" :options="ASSIGNEES" aria-label="Who works on it" />
          <AgentPickerChip v-if="assignee === 'agent'" variant="form" :workspace="workspace" v-model:choice="choice" />
        </div>
      </fieldset>

      <!-- Waiting is a warning, never a refusal: who starts decides. -->
      <p v-if="waitsOn" class="flex items-center gap-1.5 text-xs text-gray-600 dark:text-zinc-300" data-test="work-waits">
        <BlockedMark :label="waitsOn" decorative />
        <span class="[text-box:trim-both_cap_alphabetic]">{{ waitsOn }}</span>
      </p>
      <FieldError v-if="error" :message="error" data-test="work-error" />
    </div>

    <template #footer>
      <button type="button" :class="SECONDARY_BUTTON" @click="emit('close')">Cancel</button>
      <button v-if="choices.length" type="submit" :class="PRIMARY_BUTTON" :disabled="!canSubmit || busy" data-test="work-submit">Create task</button>
    </template>
  </ModalShell>
</template>

<script setup>
import { computed, ref, useId, watch } from 'vue';
import AgentPickerChip from '../../../components/AgentPickerChip.vue';
import BlockedMark from './BlockedMark.vue';
import FieldError from '../../../components/FieldError.vue';
import FormField from '../../../components/FormField.vue';
import LaunchTargetInput from '../../../components/LaunchTargetInput.vue';
import LoadingState from '../../../components/LoadingState.vue';
import ModalShell from '../../../components/ModalShell.vue';
import OwnerAvatar from '../../../components/OwnerAvatar.vue';
import SegmentedControl from '../../../components/SegmentedControl.vue';
import * as api from '../../api';
import { HELP, LABEL, PRIMARY_BUTTON, SECONDARY_BUTTON, fieldClass } from '../../../utils/formStyles';
import { WORKSPACE_ICON, teamSettings } from '../../../composables/useTeamMode';
import { issueProblem, workBody, workChoices } from '../../composables/useIssues';
import { useTeamStore } from '../../../stores/teamStore';
import { useWorkspaceStore } from '../../../stores/workspaceStore';
import { waitsOnNote } from '../../utils/projects';

const props = defineProps({
  show: Boolean,
  teamId: { type: String, required: true },
  // The issue, as the issue page holds it (an IssueRow with its description).
  issue: { type: Object, required: true },
  projectName: { type: String, default: '' },
  // The project's workspaces, as getProject answers them.
  projectWorkspaces: { type: Array, default: () => [] },
  // Your userId.
  me: { type: String, default: '' },
  // What it is blocked by, [{ identifier, status }]: the open ones are said before it starts.
  blockedBy: { type: Array, default: () => [] },
});
// started: what workOnIssue answered.
const emit = defineEmits(['close', 'started']);
const uid = useId();
const teams = useTeamStore();
const workspaces = useWorkspaceStore();

const ASSIGNEES = [{ value: 'agent', label: 'Agent', test: 'work-agent' }, { value: 'human', label: 'Human', test: 'work-human' }];

const loading = ref(false);
const busy = ref(false);
const error = ref('');
const workspaceId = ref('');
const title = ref('');
const body = ref('');
// What the body started as: sent only once changed, so the server writes the link with its own address.
const startBody = ref('');
const assignee = ref('agent');
const choice = ref(null);

const sharing = computed(() => teamSettings(props.teamId, 'workspaces'));
const choices = computed(() => workChoices(teams.workspacesOf(props.teamId), props.me, props.projectWorkspaces));
const items = computed(() => choices.value.map((w) => ({ id: w.id, name: w.name, note: w.mapped ? 'on this project' : 'adds it to the project' })));
const picked = computed(() => choices.value.find((w) => w.id === workspaceId.value) || null);
const workspace = computed(() => workspaces.getWorkspace(workspaceId.value) || null);
// Nobody's: it becomes yours. Someone else's: it stays theirs. Yours: nothing to say.
const assigneeNote = computed(() => {
  const a = props.issue.assignee;
  if (!a) return 'You\'ll be the assignee';
  return String(a.userId) === String(props.me) ? '' : `Assigned to ${a.name || 'someone else'}; that stays`;
});
const waitsOn = computed(() => waitsOnNote(props.blockedBy));
const canSubmit = computed(() => !!picked.value && !!title.value.trim());

watch(() => props.show, async (open) => {
  if (!open) return;
  error.value = '';
  assignee.value = 'agent';
  choice.value = null;
  // A task's title is at most 255 characters, as an issue's is: the identifier
  // in front of a long title is cut at the end.
  title.value = [...`${props.issue.identifier} ${props.issue.title}`].slice(0, 255).join('');
  loading.value = true;
  // Read again: a share made in another tab counts, and the agent picker reads your workspaces.
  const [origin] = await Promise.all([
    api.serverOrigin().catch(() => window.location.origin),
    teams.loadWorkspaces(props.teamId).catch(() => {}),
    workspaces.workspaces.length ? null : workspaces.fetchWorkspaces(),
  ]);
  startBody.value = workBody(props.issue, `${origin}/teams/${props.teamId}/issues/${props.issue.identifier}`);
  body.value = startBody.value;
  workspaceId.value = choices.value[0]?.id || '';
  loading.value = false;
}, { immediate: true });

// A share made meanwhile (another tab, a teammate) changes the list: a
// workspace no longer offered gives way to the first one that is.
watch(choices, (list) => {
  if (!list.some((w) => w.id === workspaceId.value)) workspaceId.value = list.length ? list[0].id : '';
});

async function submit() {
  if (!canSubmit.value || busy.value) return;
  busy.value = true;
  error.value = '';
  const fields = { workspaceId: workspaceId.value, assignee: assignee.value, title: title.value.trim() };
  if (body.value !== startBody.value) fields.body = body.value;
  if (assignee.value === 'agent' && choice.value) {
    Object.assign(fields, { chosenAgent: choice.value.agent, chosenModel: choice.value.model || '', chosenEffort: choice.value.effort || '' });
  }
  try {
    emit('started', await api.workOnIssue(props.teamId, props.issue.id, fields));
  } catch (err) {
    error.value = issueProblem(err);
  } finally {
    busy.value = false;
  }
}
</script>

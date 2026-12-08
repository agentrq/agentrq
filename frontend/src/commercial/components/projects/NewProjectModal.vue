<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial
-->

<!-- A new project. Issues are numbered across the team with the team's key
     (PLT-1, PLT-2…): a team with none yet sets it here, with its first
     project, from a suggestion made from the team's name, and is told it is
     for good. A team at its cap is told so, with the admin's number, instead
     of being given a form the server would refuse. -->
<template>
  <ModalShell :show="show" :title="cap ? 'Project limit reached' : 'New project'" as="form" :large="!cap" anchored data-test="new-project-modal" @close="emit('close')" @submit="submit">
    <template #icon>
      <svg class="w-5 h-5" fill="none" viewBox="-1 -1 16 16" stroke="currentColor" stroke-width="1" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="STACK" /></svg>
    </template>

    <template v-if="cap === 'projects'">
      <p data-test="project-cap">This team has reached its limit of {{ limitOf(caps.maxProjects, 'projects') }}.</p>
      <p>Archived projects count too. Delete one the team no longer needs, or ask your server's admin to raise the limit.</p>
    </template>
    <template v-else-if="cap === 'active'">
      <p data-test="project-cap">This team has reached its limit of {{ limitOf(caps.maxActiveProjects, 'active projects') }}.</p>
      <p>Complete or archive one first, or ask your server's admin to raise the limit.</p>
    </template>

    <div v-else class="space-y-5 text-gray-800 dark:text-zinc-200">
      <!-- The team's first project: the team's issue key first, once. -->
      <div v-if="!teamKey" class="pb-5 border-b border-gray-100 dark:border-zinc-800" data-test="team-key-setup">
        <FormField label="Your team's issue key" required>
          <template #default="f">
            <input :id="f.id" :value="key" type="text" maxlength="3" data-test="team-key-input" placeholder="ABC"
                   :aria-describedby="`${uid}-key-note`" :aria-invalid="keyError ? 'true' : 'false'" autocomplete="off" spellcheck="false"
                   :class="[fieldClass(!!keyError), '!w-28 uppercase tracking-[0.2em] font-semibold tabular-nums']" @input="typeKey" />
          </template>
        </FormField>
        <div :id="`${uid}-key-note`" class="mt-1.5">
          <FieldError v-if="keyError" :message="keyError" class="!mt-0 mb-1" />
          <p :class="HELP" data-test="team-key-help">
            3 capital letters, used in every issue's identifier, like <span class="font-semibold text-gray-700 dark:text-zinc-300 tabular-nums">{{ key || 'ABC' }}-1</span>; it can never be changed.
          </p>
        </div>
      </div>

      <FormField label="Name" required>
        <template #default="f">
          <input :id="f.id" ref="nameInput" v-model="name" type="text" maxlength="128" data-test="project-name" placeholder="Desktop sync"
                 :class="fieldClass(false)" autocomplete="off" />
        </template>
      </FormField>

      <FormField label="Summary" optional>
        <template #default="f">
          <input :id="f.id" v-model="summary" type="text" maxlength="255" data-test="project-summary" placeholder="One line on what it delivers"
                 :class="fieldClass(false)" />
        </template>
      </FormField>

      <div class="grid grid-cols-2 lg:grid-cols-3 gap-4">
        <div>
          <span :class="LABEL" class="mb-1.5">Status</span>
          <PropertyMenu v-model="status" :options="STATUSES" field aria-label="Status" data-test="project-status">
            <template #icon="{ option }"><StatusIcon v-if="option" :status="option.value" /></template>
          </PropertyMenu>
        </div>
        <div>
          <span :class="LABEL" class="mb-1.5">Priority</span>
          <PropertyMenu v-model="priority" :options="PRIORITIES" field aria-label="Priority" data-test="project-priority">
            <template #icon="{ option }"><PriorityIcon v-if="option" :priority="option.value" /></template>
          </PropertyMenu>
        </div>
        <div class="col-span-2 lg:col-span-1">
          <span :class="LABEL" class="mb-1.5">Lead</span>
          <PropertyMenu v-model="lead" :options="leads" field aria-label="Lead" placeholder="No lead" data-test="project-lead">
            <template #icon="{ option }"><OwnerAvatar v-if="option?.owner" :owner="option.owner" size="sm" /></template>
          </PropertyMenu>
        </div>
        <FormField label="Start date" optional>
          <template #default="f"><input :id="f.id" v-model="startDate" type="date" data-test="project-start" :class="fieldClass(false)" /></template>
        </FormField>
        <FormField label="Target date" optional :error="dateError">
          <template #default="f"><input :id="f.id" v-model="targetDate" type="date" data-test="project-target" :min="startDate || undefined" :class="fieldClass(f.invalid)" /></template>
        </FormField>
      </div>

      <FieldError v-if="error" :message="error" data-test="project-create-error" />
    </div>

    <template #footer>
      <button v-if="cap" type="button" :class="SECONDARY_BUTTON" data-test="project-cap-close" @click="emit('close')">Close</button>
      <template v-else>
        <button type="button" :class="SECONDARY_BUTTON" @click="emit('close')">Cancel</button>
        <button type="submit" :class="PRIMARY_BUTTON" :disabled="!canCreate || busy" data-test="project-create">Create project</button>
      </template>
    </template>
  </ModalShell>
</template>

<script setup>
import { computed, nextTick, ref, useId, watch } from 'vue';
import FieldError from '../../../components/FieldError.vue';
import FormField from '../../../components/FormField.vue';
import ModalShell from '../../../components/ModalShell.vue';
import OwnerAvatar from '../../../components/OwnerAvatar.vue';
import PriorityIcon from './PriorityIcon.vue';
import PropertyMenu from './PropertyMenu.vue';
import StatusIcon from './StatusIcon.vue';
import { createProject } from '../../api';
import { HELP, LABEL, PRIMARY_BUTTON, SECONDARY_BUTTON, fieldClass } from '../../../utils/formStyles';
import { PRIORITIES, PROJECT_ICONS, PROJECT_STATUSES } from '../../utils/projects';
import { KEY_PATTERN, capReached, limitOf, projectProblem, suggestKey, typedKey } from '../../composables/useProjects';

const props = defineProps({
  show: Boolean,
  teamId: { type: String, required: true },
  // The team as the team store has it: its name, version and issueKey ('' until set).
  team: { type: Object, default: null },
  // { maxProjects, maxActiveProjects, projectCount, activeProjectCount }
  caps: { type: Object, default: () => ({}) },
  members: { type: Array, default: () => [] },
  // The signed-in member's user id: the lead to start with.
  me: { type: String, default: '' },
});
// created: the new project's detail; teamChanged: the key was taken, or someone changed the team.
const emit = defineEmits(['close', 'created', 'teamChanged']);
const uid = useId();
const STACK = PROJECT_ICONS[0].path;

// A new project is not created archived.
const STATUSES = PROJECT_STATUSES.filter((s) => s.value !== 'archived');
const leads = computed(() => [{ value: '', label: 'No lead' }, ...props.members.map((m) => ({ value: m.userId, label: m.name || m.email, owner: m }))]);
const teamKey = computed(() => props.team?.issueKey || '');
// Which cap the button meets, decided as it opens and kept while it is open.
const cap = ref('');

const nameInput = ref(null);
const name = ref('');
const key = ref('');
const summary = ref('');
const status = ref('backlog');
const priority = ref('none');
const lead = ref('');
const startDate = ref('');
const targetDate = ref('');
const busy = ref(false);
const keyServerError = ref('');
const error = ref('');

watch(() => props.show, async (open) => {
  if (!open) return;
  cap.value = capReached(props.caps);
  name.value = ''; summary.value = ''; status.value = 'backlog'; priority.value = 'none';
  key.value = suggestKey(props.team?.name);
  lead.value = props.members.some((m) => m.userId === props.me) ? props.me : '';
  startDate.value = ''; targetDate.value = ''; keyServerError.value = ''; error.value = '';
  await nextTick();
  nameInput.value?.focus();
}, { immediate: true });

function typeKey(e) {
  keyServerError.value = '';
  key.value = typedKey(e.target.value);
  e.target.value = key.value;
}

const keyError = computed(() => {
  if (teamKey.value) return '';
  return keyServerError.value || (key.value && !KEY_PATTERN.test(key.value) ? 'Three letters, A to Z.' : '');
});
const dateError = computed(() => (startDate.value && targetDate.value && targetDate.value < startDate.value ? 'After the start date.' : ''));
const canCreate = computed(() => !!name.value.trim() && (!!teamKey.value || KEY_PATTERN.test(key.value)) && !keyError.value && !dateError.value);

async function submit() {
  if (cap.value || !canCreate.value || busy.value) return;
  busy.value = true;
  error.value = '';
  const fields = {
    name: name.value.trim(), summary: summary.value.trim(), status: status.value, priority: priority.value,
    leadUserId: lead.value, startDate: startDate.value, targetDate: targetDate.value,
  };
  if (!teamKey.value) Object.assign(fields, { issueKey: key.value, teamVersion: props.team?.version });
  try {
    emit('created', await createProject(props.teamId, fields));
  } catch (err) {
    // A teammate set the key, or changed the team, meanwhile: the team is
    // read again, and the form keeps what was typed for another try.
    if (fields.issueKey && err.status === 409) {
      emit('teamChanged');
      error.value = 'Someone changed the team meanwhile: check its issue key, then create the project again.';
    } else if (fields.issueKey && /issue key/i.test(err.message)) {
      keyServerError.value = projectProblem(err);
    } else {
      error.value = projectProblem(err);
    }
  } finally {
    busy.value = false;
  }
}
</script>

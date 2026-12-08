<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial
-->

<!-- A new issue: its title first, with the focus, then its description, and
     where it goes and who has it. It starts in the project (and under the
     parent) it was asked from; choosing another project offers that
     project's milestones and issues. Enter in the title creates it. A
     reached cap or the creation limit is said in the server's words, which
     name it, and what was typed stays for another try. -->
<template>
  <ModalShell :show="show" title="New issue" as="form" large anchored data-test="new-issue-modal" @close="emit('close')" @submit="submit">
    <template #icon>
      <StatusIcon status="backlog" class="!w-5 !h-5" />
    </template>

    <div class="space-y-5 text-gray-800 dark:text-zinc-200">
      <FormField label="Title" required>
        <template #default="f">
          <input :id="f.id" ref="titleInput" v-model="title" type="text" maxlength="255" data-test="issue-title-input" placeholder="What needs doing"
                 :class="fieldClass(false)" autocomplete="off" />
        </template>
      </FormField>

      <FormField label="Description" optional>
        <template #default="f">
          <textarea :id="f.id" v-model="description" rows="5" data-test="issue-description-input" placeholder="Markdown"
                    :class="['resize-y min-h-24', fieldClass(false)]" @keydown.enter.ctrl.prevent="submit" @keydown.enter.meta.prevent="submit"></textarea>
        </template>
      </FormField>

      <div class="grid grid-cols-2 lg:grid-cols-3 gap-4">
        <div class="col-span-2 lg:col-span-1">
          <span :class="LABEL" class="mb-1.5">Project</span>
          <PropertyMenu v-model="projectId" :options="projectOptions" field aria-label="Project" placeholder="Choose a project" data-test="issue-project">
            <template #icon="{ option }"><ProjectIcon v-if="option" :icon="option.icon" :color="option.color" /></template>
          </PropertyMenu>
        </div>
        <div>
          <span :class="LABEL" class="mb-1.5">Milestone</span>
          <PropertyMenu v-model="milestoneId" :options="milestoneOptions" field aria-label="Milestone" placeholder="No milestone" data-test="issue-milestone">
            <template #icon="{ option }"><MilestoneIcon v-if="option?.value" /></template>
          </PropertyMenu>
        </div>
        <div>
          <span :class="LABEL" class="mb-1.5">Parent</span>
          <PropertyMenu v-model="parentId" :options="parentOptions" field aria-label="Parent" placeholder="No parent" data-test="issue-parent">
            <template #icon="{ option }"><StatusIcon v-if="option?.status" :status="option.status" /></template>
          </PropertyMenu>
        </div>
        <div>
          <span :class="LABEL" class="mb-1.5">Priority</span>
          <PropertyMenu v-model="priority" :options="PRIORITIES" field aria-label="Priority" data-test="issue-priority">
            <template #icon="{ option }"><PriorityIcon v-if="option" :priority="option.value" /></template>
          </PropertyMenu>
        </div>
        <div>
          <span :class="LABEL" class="mb-1.5">Assignee</span>
          <PropertyMenu v-model="assignee" :options="assignees" field aria-label="Assignee" placeholder="Unassigned" data-test="issue-assignee">
            <template #icon="{ option }"><OwnerAvatar v-if="option?.owner" :owner="option.owner" size="sm" /></template>
          </PropertyMenu>
        </div>
      </div>

      <FieldError v-if="error" :message="error" data-test="issue-create-error" />
    </div>

    <template #footer>
      <button type="button" :class="SECONDARY_BUTTON" @click="emit('close')">Cancel</button>
      <button type="submit" :class="PRIMARY_BUTTON" :disabled="!canCreate || busy" data-test="issue-create">Create issue</button>
    </template>
  </ModalShell>
</template>

<script setup>
import { computed, nextTick, ref, watch } from 'vue';
import FieldError from '../../../components/FieldError.vue';
import FormField from '../../../components/FormField.vue';
import ModalShell from '../../../components/ModalShell.vue';
import OwnerAvatar from '../../../components/OwnerAvatar.vue';
import MilestoneIcon from './MilestoneIcon.vue';
import PriorityIcon from './PriorityIcon.vue';
import ProjectIcon from './ProjectIcon.vue';
import PropertyMenu from './PropertyMenu.vue';
import StatusIcon from './StatusIcon.vue';
import * as api from '../../api';
import { LABEL, PRIMARY_BUTTON, SECONDARY_BUTTON, fieldClass } from '../../../utils/formStyles';
import { PRIORITIES } from '../../utils/projects';
import { issueProblem, loadAllIssues } from '../../composables/useIssues';
import { loadAllProjects } from '../../composables/useProjects';

const props = defineProps({
  show: Boolean,
  teamId: { type: String, required: true },
  // Where it starts: the project, and the parent for a sub-issue.
  projectId: { type: String, default: '' },
  parentId: { type: String, default: '' },
  members: { type: Array, default: () => [] },
});
// created: the new issue's detail.
const emit = defineEmits(['close', 'created']);

const titleInput = ref(null);
const title = ref('');
const description = ref('');
const projectId = ref('');
const milestoneId = ref('');
const parentId = ref('');
const priority = ref('none');
const assignee = ref('');
const busy = ref(false);
const error = ref('');
const projects = ref([]);
const milestones = ref([]);
const parents = ref([]);
// The project the dialog last opened on, until someone picks another.
let seeded = null;

const projectOptions = computed(() => projects.value.map((p) => ({ value: p.id, label: p.name, icon: p.icon, color: p.color })));
const milestoneOptions = computed(() => [{ value: '', label: 'No milestone' }, ...milestones.value.map((m) => ({ value: m.id, label: m.name }))]);
const parentOptions = computed(() => [{ value: '', label: 'No parent' },
  ...parents.value.map((i) => ({ value: i.id, label: `${i.identifier} ${i.title}`, status: i.status }))]);
const assignees = computed(() => [{ value: '', label: 'Unassigned' }, ...props.members.map((m) => ({ value: m.userId, label: m.name || m.email, owner: m }))]);
const canCreate = computed(() => !!title.value.trim() && !!projectId.value);

watch(() => props.show, async (open) => {
  if (!open) return;
  title.value = ''; description.value = ''; priority.value = 'none'; assignee.value = ''; error.value = '';
  seeded = props.projectId;
  projectId.value = props.projectId;
  parentId.value = props.parentId;
  milestoneId.value = '';
  await nextTick();
  titleInput.value?.focus();
  // Archived projects take no new issues.
  loadAllProjects(api, props.teamId)
    .then(({ projects: all }) => { projects.value = all.filter((p) => p.status !== 'archived'); })
    .catch((err) => { error.value = issueProblem(err); });
  loadParts(projectId.value);
}, { immediate: true });

// Another project: its own milestones and top-level issues, and what was
// picked of the last one cleared.
watch(projectId, (id) => {
  // Opening sets the project it was asked from, and its parts are read there.
  if (!props.show || id === seeded) return;
  seeded = null;
  milestoneId.value = '';
  parentId.value = '';
  loadParts(id);
});

let asked = 0;
async function loadParts(id) {
  const mine = ++asked;
  milestones.value = [];
  parents.value = [];
  if (!id) return;
  try {
    const [detail, top] = await Promise.all([
      api.getProject(props.teamId, id),
      loadAllIssues(api, props.teamId, { project: id, parent: 'none' }),
    ]);
    if (mine !== asked) return;
    milestones.value = detail.milestones || [];
    parents.value = top;
  } catch (err) {
    if (mine === asked) error.value = issueProblem(err);
  }
}

async function submit() {
  if (!canCreate.value || busy.value) return;
  busy.value = true;
  error.value = '';
  try {
    emit('created', await api.createIssue(props.teamId, {
      projectId: projectId.value, title: title.value.trim(), description: description.value, priority: priority.value,
      milestoneId: milestoneId.value, parentId: parentId.value, assigneeUserId: assignee.value,
    }));
  } catch (err) {
    error.value = issueProblem(err);
  } finally {
    busy.value = false;
  }
}
</script>

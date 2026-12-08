<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial
-->

<!-- A project's words and look: its name, summary, markdown description,
     icon and colour. Its other facts are edited where the page shows them.
     The save sends the version the page read, and one that lost to a
     teammate's change says so rather than overwriting it. -->
<template>
  <ModalShell :show="show" title="Edit project" as="form" large anchored data-test="edit-project-modal" @close="emit('close')" @submit="submit">
    <template #icon><ProjectIcon :icon="icon" :color="color" size="md" /></template>

    <div class="space-y-5 text-gray-800 dark:text-zinc-200">
      <FormField label="Name" required>
        <template #default="f">
          <input :id="f.id" ref="nameInput" v-model="name" type="text" maxlength="128" data-test="edit-name" autocomplete="off" :class="fieldClass(false)" />
        </template>
      </FormField>
      <FormField label="Summary" optional>
        <template #default="f">
          <input :id="f.id" v-model="summary" type="text" maxlength="255" placeholder="One line on what it delivers" data-test="edit-summary" :class="fieldClass(false)" />
        </template>
      </FormField>
      <FormField label="Description" optional description="Markdown, as in a task's messages.">
        <template #default="f">
          <textarea :id="f.id" v-model="description" rows="8" data-test="edit-description" :class="fieldClass(false)" class="!h-auto font-mono text-[13px] leading-relaxed" @keydown.enter.stop></textarea>
        </template>
      </FormField>
      <div class="flex flex-wrap gap-x-8 gap-y-4">
        <fieldset>
          <legend :class="LABEL" class="mb-1.5">Icon</legend>
          <div class="flex flex-wrap gap-1" role="radiogroup" aria-label="Icon">
            <button v-for="i in PROJECT_ICONS" :key="i.value" type="button" role="radio" :aria-checked="icon === i.value ? 'true' : 'false'" :aria-label="i.label" :title="i.label"
                    :data-test="`edit-icon-${i.value}`" :class="CHIP(icon === i.value)" @click="icon = i.value">
              <ProjectIcon :icon="i.value" :color="color" size="md" />
            </button>
          </div>
        </fieldset>
        <fieldset>
          <legend :class="LABEL" class="mb-1.5">Colour</legend>
          <div class="flex flex-wrap gap-1" role="radiogroup" aria-label="Colour">
            <button v-for="c in PROJECT_COLORS" :key="c.value" type="button" role="radio" :aria-checked="color === c.value ? 'true' : 'false'" :aria-label="c.label" :title="c.label"
                    :data-test="`edit-color-${c.value}`" :class="CHIP(color === c.value)" @click="color = c.value">
              <span class="w-3.5 h-3.5 rounded-full bg-current" :class="c.text" aria-hidden="true"></span>
            </button>
          </div>
        </fieldset>
      </div>
      <FieldError v-if="error" :message="error" data-test="edit-error" />
    </div>

    <template #footer>
      <button type="button" :class="SECONDARY_BUTTON" @click="emit('close')">Cancel</button>
      <button type="submit" :class="PRIMARY_BUTTON" :disabled="!name.trim() || busy" data-test="edit-save">Save</button>
    </template>
  </ModalShell>
</template>

<script setup>
import { nextTick, ref, watch } from 'vue';
import FieldError from '../../../components/FieldError.vue';
import FormField from '../../../components/FormField.vue';
import ModalShell from '../../../components/ModalShell.vue';
import ProjectIcon from './ProjectIcon.vue';
import { updateProject } from '../../api';
import { projectProblem } from '../../composables/useProjects';
import { LABEL, PRIMARY_BUTTON, SECONDARY_BUTTON, fieldClass } from '../../../utils/formStyles';
import { PROJECT_COLORS, PROJECT_ICONS, projectIconKey } from '../../utils/projects';

const props = defineProps({
  show: Boolean,
  teamId: { type: String, required: true },
  project: { type: Object, default: null },
});
const emit = defineEmits(['close', 'saved']);

const CHIP = (on) => ['w-8 h-8 flex items-center justify-center rounded-md border outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25',
  on ? 'border-gray-400 dark:border-zinc-500 bg-gray-50 dark:bg-zinc-800' : 'border-transparent hover:bg-gray-100 dark:hover:bg-zinc-800'];

const name = ref('');
const summary = ref('');
const description = ref('');
const icon = ref(PROJECT_ICONS[0].value);
const color = ref('gray');
const busy = ref(false);
const error = ref('');
const nameInput = ref(null);
// The version the form was filled from. The page reads the project again as
// teammates change it, but the form keeps what it showed: saving it from the
// newer version would put the old fields over their change unseen.
let version = 0;

watch(() => props.show, async (open) => {
  if (!open || !props.project) return;
  ({ name: name.value, summary: summary.value, icon: icon.value, color: color.value } = props.project);
  // A key stored before the set had its current names shows as the icon it
  // draws; one this build does not know is kept, so saving never replaces it.
  icon.value = projectIconKey(icon.value);
  description.value = props.project.description || '';
  version = props.project.version;
  error.value = '';
  await nextTick();
  nameInput.value?.focus();
}, { immediate: true });

async function submit() {
  if (!name.value.trim() || busy.value) return;
  busy.value = true;
  error.value = '';
  try {
    const fields = { name: name.value.trim(), summary: summary.value.trim(), description: description.value, icon: icon.value, color: color.value };
    emit('saved', await updateProject(props.teamId, props.project.id, fields, version));
  } catch (err) {
    error.value = projectProblem(err);
  } finally {
    busy.value = false;
  }
}
</script>

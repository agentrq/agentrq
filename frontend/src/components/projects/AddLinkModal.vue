<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Links a Pano doc or a URL to a project, or with issueId to one of its
     issues. The docs offered are the ones
     shared with the team and your own; picking one of yours that is not
     shared yet says that linking it shares it with the team, as it does. -->
<template>
  <ModalShell :show="show" title="Add a link" as="form" anchored data-test="add-link-modal" @close="emit('close')" @submit="submit">
    <template #icon>
      <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="LINK_ICON" /></svg>
    </template>

    <div class="space-y-4 text-gray-800 dark:text-zinc-200">
      <SegmentedControl v-model="kind" :options="KINDS" aria-label="What to link" />

      <template v-if="kind === 'pano'">
        <input ref="docSearch" v-model="q" type="search" placeholder="Search docs" aria-label="Search Pano docs" data-test="link-doc-search" :class="fieldClass(false)" />
        <LoadingState v-if="loadingDocs" class="py-6" />
        <ul v-else class="max-h-60 overflow-y-auto custom-scrollbar -mx-2" aria-label="Pano docs" data-test="link-docs">
          <!-- Buttons, so a doc is picked from the keyboard as from the mouse. -->
          <li v-for="d in shownDocs" :key="d.id">
            <button type="button" :aria-pressed="docId === d.id ? 'true' : 'false'" :disabled="d.linked" data-test="link-doc"
                    :class="[docId === d.id ? 'bg-gray-100 dark:bg-zinc-800' : '', d.linked ? 'opacity-50 cursor-default' : 'hover:bg-gray-100 dark:hover:bg-zinc-800/60']"
                    class="w-full flex items-center gap-2 h-8 px-2 rounded-md text-[13px] text-left min-w-0 outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25" @click="pickDoc(d)">
              <svg class="w-3.5 h-3.5 shrink-0 text-gray-500 dark:text-zinc-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" aria-hidden="true"><path transform="rotate(-5 12 12)" stroke-linecap="round" stroke-linejoin="round" :d="PANO_ICON" /></svg>
              <span class="flex-1 min-w-0 truncate [text-box:trim-both_cap_alphabetic] py-1 -my-1">{{ d.title || 'Untitled' }}</span>
              <span class="shrink-0 text-[11px] text-gray-400 dark:text-zinc-500">{{ d.linked ? 'Linked' : d.mine ? (d.shared ? 'Yours, shared' : 'Yours') : d.ownerName }}</span>
            </button>
          </li>
          <li v-if="!shownDocs.length" class="px-2 py-3 text-[12px] text-gray-500 dark:text-zinc-400" data-test="link-docs-empty">{{ q ? 'No doc matches.' : 'No Pano doc to link yet.' }}</li>
        </ul>
        <p v-if="sharesOnLink" :class="HELP" data-test="link-shares">Linking it shares it with the team, so every member can read it. Removing the link later leaves it shared.</p>
      </template>

      <template v-else>
        <FormField label="URL" required>
          <template #default="f">
            <input :id="f.id" ref="urlInput" v-model="url" type="url" inputmode="url" placeholder="https://" data-test="link-url" autocomplete="off" :class="fieldClass(false)" />
          </template>
        </FormField>
        <FormField label="Title" optional>
          <template #default="f">
            <input :id="f.id" v-model="title" type="text" maxlength="255" placeholder="Named from the URL when left out" data-test="link-title" :class="fieldClass(false)" />
          </template>
        </FormField>
      </template>

      <FieldError v-if="error" :message="error" data-test="link-error" />
    </div>

    <template #footer>
      <button type="button" :class="SECONDARY_BUTTON" @click="emit('close')">Cancel</button>
      <button type="submit" :class="PRIMARY_BUTTON" :disabled="!ready || busy" data-test="link-add">Add link</button>
    </template>
  </ModalShell>
</template>

<script setup>
import { computed, nextTick, ref, watch } from 'vue';
import FieldError from '../FieldError.vue';
import FormField from '../FormField.vue';
import LoadingState from '../LoadingState.vue';
import ModalShell from '../ModalShell.vue';
import SegmentedControl from '../SegmentedControl.vue';
import { addIssueLink, addProjectLink, listPanoDocs, listTeamPanoDocs } from '../../api';
import { LINK_ICON } from '../../composables/useTaskLinks';
import { projectProblem } from '../../composables/useProjects';
import { HELP, PRIMARY_BUTTON, SECONDARY_BUTTON, fieldClass } from '../../utils/formStyles';

const props = defineProps({
  show: Boolean,
  teamId: { type: String, required: true },
  projectId: { type: String, default: '' },
  // The issue the link goes on; '' for the project.
  issueId: { type: String, default: '' },
  // The project's or issue's links, so a doc already linked is shown so.
  links: { type: Array, default: () => [] },
});
const emit = defineEmits(['close', 'added']);

const PANO_ICON = 'M5 4h14a1 1 0 0 1 1 1v10l-5 5H5a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1zM20 15h-4a1 1 0 0 0-1 1v4';
const KINDS = [{ value: 'pano', label: 'Pano doc', test: 'link-kind-pano' }, { value: 'url', label: 'URL', test: 'link-kind-url' }];

const kind = ref('pano');
const q = ref('');
const docs = ref([]);
const loadingDocs = ref(false);
const docId = ref('');
const url = ref('');
const title = ref('');
const busy = ref(false);
const error = ref('');
const docSearch = ref(null);
const urlInput = ref(null);

// The team's docs and your own, once each: yours first, then the team's by
// their last update, as each list comes.
const shownDocs = computed(() => {
  const words = q.value.trim().toLowerCase();
  const linked = new Set(props.links.map((l) => l.docId).filter(Boolean));
  return docs.value.filter((d) => !words || (d.title || '').toLowerCase().includes(words)).map((d) => ({ ...d, linked: linked.has(d.id) }));
});
const picked = computed(() => docs.value.find((d) => d.id === docId.value));
const sharesOnLink = computed(() => !!picked.value?.mine && !picked.value.shared);
const ready = computed(() => (kind.value === 'pano' ? !!picked.value : /^https?:\/\/\S+$/i.test(url.value.trim())));

// Reopening the dialog reads again: only the latest read may write.
let latest = 0;
async function loadDocs() {
  const id = ++latest;
  loadingDocs.value = true;
  const [mine, team] = await Promise.all([
    listPanoDocs().catch(() => ({ docs: [] })),
    listTeamPanoDocs(props.teamId).catch(() => ({ docs: [] })),
  ]);
  if (id !== latest) return;
  const shared = new Set((team.docs || []).map((d) => d.id));
  const own = (mine.docs || []).map((d) => ({ id: d.id, title: d.title, mine: true, shared: shared.has(d.id) }));
  const ownIds = new Set(own.map((d) => d.id));
  docs.value = [...own, ...(team.docs || []).filter((d) => !ownIds.has(d.id)).map((d) => ({ id: d.id, title: d.title, ownerName: d.ownerName || 'A teammate' }))];
  loadingDocs.value = false;
}

watch(() => props.show, async (open) => {
  if (!open) return;
  kind.value = 'pano'; q.value = ''; docId.value = ''; url.value = ''; title.value = ''; error.value = '';
  loadDocs();
  await nextTick();
  docSearch.value?.focus();
}, { immediate: true });

watch(kind, async (k) => {
  error.value = '';
  await nextTick();
  (k === 'url' ? urlInput : docSearch).value?.focus();
});

function pickDoc(d) {
  docId.value = d.id;
}

async function submit() {
  if (!ready.value || busy.value) return;
  busy.value = true;
  error.value = '';
  try {
    const body = kind.value === 'pano' ? { docId: docId.value } : { url: url.value.trim(), title: title.value.trim() };
    emit('added', await (props.issueId ? addIssueLink(props.teamId, props.issueId, body) : addProjectLink(props.teamId, props.projectId, body)));
  } catch (err) {
    // An issue's cap counts the links removed from it too, so removing one makes no room.
    error.value = projectProblem(err) + (props.issueId && err?.status === 429 ? '. Links removed from it count too.' : '');
  } finally {
    busy.value = false;
  }
}
</script>

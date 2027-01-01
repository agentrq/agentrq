<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <figure class="rich-block my-2" data-test="diagram-block">

    <figcaption class="rich-head">
      <span class="rich-lang" data-test="diagram-label">{{ format }}</span>
      <div class="rich-actions">
        <SegmentedControl v-model="view" block :options="VIEWS" />
        <!-- Copied by the app's own delegated handler, as a code block's is. -->
        <button type="button" class="rich-btn" data-test="diagram-copy" title="Copy code" aria-label="Copy code"
                :data-copy-text="source" data-copy-kind="code">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="9" y="9" width="11" height="11" rx="2" /><path d="M5 15V5a2 2 0 0 1 2-2h10" /></svg>
          <span class="rich-btn-label">Copy</span>
        </button>
        <button type="button" class="rich-btn" data-test="diagram-expand" title="Expand" aria-label="Expand" @click="expanded = true">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M15 3h6v6M9 21H3v-6M21 3l-7 7M3 21l7-7" /></svg>
          <span class="rich-btn-label">Expand</span>
        </button>
      </div>
    </figcaption>

    <DiagramView :view="view" :source="source" :error="error" :frame="frame" :light="light" @failed="onFailed" />

    <!-- On the body: a message is clipped and contained, and a dialog inside it
         would be too. -->
    <ModalShell :show="expanded" panel full teleport :title="format" data-test="diagram-expanded" @close="expanded = false">
      <div class="max-h-[78vh] overflow-auto p-5">
        <div class="rich-block">
          <DiagramView :view="view" :source="source" :error="error" :frame="frame" wide @failed="onFailed" />
        </div>
      </div>
    </ModalShell>

  </figure>
</template>

<script setup>
/**
 * A diagram, and the text it was drawn from.
 *
 * **Nothing is drawn here.** The drawer runs in a sandboxed frame with an
 * opaque origin — see `useDrawerFrame.js` — so the markup it makes from a
 * message never reaches this page. This component decides what the block shows.
 */
import { computed, ref, watch } from 'vue';

import DiagramView from './DiagramView.vue';
import ModalShell from './ModalShell.vue';
import SegmentedControl from './SegmentedControl.vue';
import { builtInFrameUrl } from '../composables/useDrawerFrame';

const VIEWS = [
  { value: 'preview', label: 'Preview', test: 'diagram-view-preview' },
  { value: 'code', label: 'Code', test: 'diagram-view-code' },
];

const props = defineProps({
  format: { type: String, required: true },
  source: { type: String, required: true },
  /** In a Pano doc, whose paper stays light in the dark theme. Its dialog does not. */
  light: Boolean,
});

/** The document the drawing happens in. */
const frame = computed(() => builtInFrameUrl(props.format));
const error = ref('');
/** Preview draws it; Code shows what it was drawn from. */
const view = ref('preview');
/** Opened to read, in a dialog as wide as the screen. */
const expanded = ref(false);

/** A drawer that threw, or never answered. The source is still worth showing. */
function onFailed(reason) {
  error.value = reason;
}

// Another source may draw where the last one did not.
watch(() => [props.format, props.source], () => { error.value = ''; });
</script>

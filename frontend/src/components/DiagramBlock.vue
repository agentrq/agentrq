<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <figure class="rich-block my-2" data-test="diagram-block">

    <figcaption class="rich-head">
      <span class="rich-lang" data-test="diagram-label">{{ label || format }}</span>
      <!-- The controls belong to the block rather than to whoever drew it, so
           every diagram behaves the same and an extension gets them free. -->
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

    <DiagramView :view="view" :source="source" :error="error" :frame="frame" :url="url" :light="light" @failed="onFailed" />

    <!-- On the body: a message is clipped and contained, and a dialog inside it
         would be too. -->
    <ModalShell :show="expanded" panel full teleport :title="label || format" data-test="diagram-expanded" @close="expanded = false">
      <div class="max-h-[78vh] overflow-auto p-5">
        <div class="rich-block">
          <DiagramView :view="view" :source="source" :error="error" :frame="frame" :url="url" wide @failed="onFailed" />
        </div>
      </div>
    </ModalShell>

  </figure>
</template>

<script setup>
/**
 * A diagram, and the text it was drawn from.
 *
 * **Nothing is drawn here.** The extension that claimed the fence supplies the
 * code, and it runs in a sandboxed frame with an opaque origin — see
 * `useDrawerFrame.js`. This component decides what the block shows and never
 * touches the drawing itself.
 *
 * That is why there is no `v-html` in this file any more. There used to be: the
 * host drew mermaid itself, turned it into an `<svg>` string, and put it in the
 * page behind a sanitiser. The frame replaces that entirely — markup produced
 * from an extension's source now stays inside a document that can reach
 * nothing, so there is no sanitiser to get right and no third-party markup on a
 * privileged origin at all.
 */
import { ref, watch } from 'vue';

import DiagramView from './DiagramView.vue';
import ModalShell from './ModalShell.vue';
import SegmentedControl from './SegmentedControl.vue';
import { createDrawerSource } from '../composables/useDrawerFrame';

const VIEWS = [
  { value: 'preview', label: 'Preview', test: 'diagram-view-preview' },
  { value: 'code', label: 'Code', test: 'diagram-view-code' },
];

const props = defineProps({
  format: { type: String, required: true },
  source: { type: String, required: true },
  label: { type: String, default: '' },
  /** In a Pano doc, whose paper stays light in the dark theme. Its dialog does not. */
  light: Boolean,
});

const drawers = createDrawerSource();

/** Where the frame imports the drawer from. The page never holds the code. */
const url = ref('');
/** The document the drawing happens in; empty until a drawer is found. */
const frame = ref('');
const error = ref('');
/** Preview draws it; Code shows what it was drawn from. */
const view = ref('preview');
/** Opened to read, in a dialog as wide as the screen. */
const expanded = ref(false);

/** Which lookup is the current one, so a slow answer cannot land on a new source. */
let finding = 0;

async function find() {
  const token = (finding += 1);
  url.value = '';
  frame.value = '';
  error.value = '';

  const found = await drawers.find(props.format);
  if (token !== finding) return;

  if (found.ok) {
    url.value = found.url;
    frame.value = found.frame;
  }
  // Said rather than left blank: a format nothing draws is the commonest reason
  // a block does not become a picture, and the reader is owed the sentence.
  else error.value = found.reason || `Nothing installed draws ${props.format}.`;
}

/** A drawer that threw, or never answered. The source is still worth showing. */
function onFailed(reason) {
  frame.value = '';
  error.value = reason || 'This could not be drawn.';
}

// The format is watched as well as the source: it decides which drawer runs.
watch(() => [props.format, props.source], find, { immediate: true });
</script>

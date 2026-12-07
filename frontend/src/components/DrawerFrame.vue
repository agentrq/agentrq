<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <iframe ref="frame"
          :sandbox="FRAME_SANDBOX"
          :src="frameUrl"
          :style="{ height: `${height}px` }"
          class="block w-full border-0 bg-transparent [color-scheme:light]"
          referrerpolicy="no-referrer"
          title="" />
</template>

<script setup>
/**
 * An extension's drawer, running where it cannot reach anything.
 *
 * The sandbox is the whole security story and it is one attribute:
 * `allow-scripts` with **no** `allow-same-origin` gives the document an opaque
 * origin — no access to this page, no bridge, no cookies, no storage. Adding
 * `allow-same-origin` would make it same-origin with `app://` and hand a
 * stranger's code the machine through the bridge. See `useDrawerFrame.js`.
 *
 * This component is deliberately thin. The rules — what the frame document
 * contains, which messages are believed, the timeout — are in that module,
 * where they are tested; a `.vue` file is not in the coverage include list and
 * logic here is logic nobody can check.
 */
import { computed, onBeforeUnmount, ref, watch } from 'vue';
import { storeToRefs } from 'pinia';

import { drawerFrameUrl, DRAW_TIMEOUT_MS, FRAME_SANDBOX, readFrameMessage } from '../composables/useDrawerFrame';
import { useThemeStore } from '../stores/themeStore';

const props = defineProps({
  /** The drawer an extension's frame imports; a built-in frame carries its own. */
  url: { type: String, default: '' },
  source: { type: String, required: true },
  /** The document to frame: an extension's drawer frame unless named. */
  src: { type: String, default: '' },
  /** In the dialog that opens it to read: the drawer draws it larger. */
  wide: Boolean,
  /** On paper that stays light in the dark theme, a Pano doc's: drawn light. */
  light: Boolean,
});

const emit = defineEmits(['failed', 'drawn']);

const themeStore = useThemeStore();
const { isDark: appDark } = storeToRefs(themeStore);
const isDark = computed(() => appDark.value && !props.light);

const frame = ref(null);
const height = ref(1);
const frameUrl = props.src || drawerFrameUrl();

// The element's `[color-scheme:light]` holds whatever the theme: a frame whose
// scheme differs from its element's is painted opaque, a white box in the dark.

/**
 * The `src` never changes, which is the point.
 *
 * Reloading the frame would throw away the imported drawer and blink every
 * diagram on the page on a theme toggle, so the theme is posted instead.
 */

let timer = null;
let ready = false;

function stopTimer() {
  if (timer) clearTimeout(timer);
  timer = null;
}

/** Ask the frame to draw, and start the clock on it answering. */
function draw() {
  if (!ready || !frame.value?.contentWindow) return;

  stopTimer();
  timer = setTimeout(() => {
    // A drawer that never answers must not leave "Drawing…" on screen forever.
    emit('failed', 'This drawer did not answer.');
  }, DRAW_TIMEOUT_MS);

  frame.value.contentWindow.postMessage(
    {
      type: 'draw',
      url: props.url,
      source: props.source,
      theme: isDark.value ? 'dark' : 'light',
      wide: props.wide,
      // The frame cannot read this page's stylesheet, so the colour it should
      // draw in is handed over with the request.
      colour: isDark.value ? '#e4e4e7' : '#18181b',
    },
    '*',
  );
}

function onMessage(event) {
  const message = readFrameMessage(event, frame.value?.contentWindow);
  if (!message) return;

  if (message.type === 'ready') {
    ready = true;
    draw();
    return;
  }

  stopTimer();
  if (message.type === 'drawn') {
    height.value = message.height;
    emit('drawn');
  } else {
    emit('failed', message.reason);
  }
}

window.addEventListener('message', onMessage);

onBeforeUnmount(() => {
  stopTimer();
  window.removeEventListener('message', onMessage);
});

watch(() => [props.url, props.source, isDark.value], draw);
</script>

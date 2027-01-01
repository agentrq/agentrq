<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/** Settings that belong together: a heading, a thin line above all but the first, and SettingRows. */
import { useId } from 'vue'
import HelpText from './HelpText.vue'

defineProps({
  title: { type: String, required: true },
  // Its name in the config, as `artifacts.s3`; always shown.
  name: { type: String, default: '' },
  // How it stands, beside its name.
  note: { type: String, default: '' },
  help: { type: String, default: '' },
  // The rest of the help, behind "More".
  more: { type: String, default: '' },
  // Its heading is the page's own already: said to a screen reader alone.
  untitled: Boolean,
})
const helpId = `category-${useId()}`
</script>

<template>
  <fieldset :aria-describedby="[help && helpId, note && `${helpId}-note`].filter(Boolean).join(' ') || undefined" data-test="settings-category"
    class="min-w-0 py-5 border-t border-line first:border-t-0 last:pb-0">
    <!-- Floated, or a browser draws a legend across its fieldset's border. -->
    <legend :class="untitled ? 'sr-only' : 'float-left w-full'"><h3 class="text-sm/6 font-bold text-ink">{{ title }}</h3></legend>
    <div class="clear-both">
      <p v-if="name" data-test="setting-name" class="text-[10px]/4 text-quiet"><span class="font-mono leading-none break-all">{{ name }}</span><span v-if="note" :id="`${helpId}-note`" data-test="setting-note" class="leading-none"> · {{ note }}</span></p>
      <HelpText v-if="help" :key="help" data-test="setting-help" :id="helpId" class="text-xs/5" :help="help" :more="more" :label="title" />
      <div class="pt-1"><slot /></div>
    </div>
  </fieldset>
</template>

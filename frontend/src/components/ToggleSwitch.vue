<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * The app's one on/off switch: a 44×24 track, dark when on, styled by its own
 * aria-checked so the look cannot disagree with what a screen reader is told.
 * Name it with an `aria-label` or `aria-labelledby`, or wrap it in a <label>;
 * attributes and classes pass through to the button. With v-model it flips
 * itself; with `:model-value` and `@update:model-value`, the parent decides,
 * as a switch that saves before it moves does.
 */
import { SWITCH, SWITCH_KNOB } from '../utils/formStyles';

const on = defineModel({ type: Boolean, default: false });
defineProps({ disabled: Boolean });
</script>

<template>
  <button type="button" role="switch" :aria-checked="on" :disabled="disabled" :class="SWITCH" @click="on = !on">
    <span :class="SWITCH_KNOB"></span>
  </button>
</template>

<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A mission, with its templates, and a self-learning strategy: the General
     tab of a workspace's settings and of a team workspace's. A page adds its
     own notes under either through the mission-help and strategy-help slots. -->
<template>
  <div class="space-y-8">
    <div class="space-y-2">
      <label :for="missionId" :class="LABEL">Mission Description</label>
      <MissionTemplatePicker v-model="mission" class="pb-1" />
      <textarea :id="missionId" v-model="mission" rows="8" :class="['resize-none', FIELD]" placeholder="What are we building together?"></textarea>
      <slot name="mission-help" />
    </div>

    <fieldset :disabled="strategyDisabled" class="space-y-2 disabled:opacity-60">
      <label :for="strategyId" :class="LABEL">Self-Learning Strategy</label>
      <textarea :id="strategyId" v-model="strategy" rows="6" :class="['resize-none', FIELD]" placeholder="Extract successful workarounds and record them in skills md files..."></textarea>
      <p :class="HELP">Guidance for the agent to optimize its strategy over time.</p>
      <slot name="strategy-help" />
    </fieldset>
  </div>
</template>

<script setup>
import { FIELD, HELP, LABEL } from '../utils/formStyles';
import MissionTemplatePicker from './MissionTemplatePicker.vue';

defineProps({
  missionId: { type: String, required: true },
  strategyId: { type: String, required: true },
  // A fork reads its parent's strategy.
  strategyDisabled: Boolean,
});

const mission = defineModel('mission', { type: String, default: '' });
const strategy = defineModel('strategy', { type: String, default: '' });
</script>

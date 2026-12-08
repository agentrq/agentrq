<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial
-->

<!-- Who is on an issue, at a row's or a card's end. Once work has started,
     the last person (16px) and the last agent (14px) beside them: the owner
     and agent of the open task, else of the most recent one, so a finished
     issue still shows who did it. Before any task, the assignee's picture,
     or an empty seat when nobody is assigned; an agent without an icon of
     its own, a small head. Always 16px tall and as wide
     as its content allows, so the row around it never moves. The tooltip,
     to the left so it stays on screen, says it in words:
     "Ada · agentrq-code · Claude Code. Assigned to Bea". -->
<template>
  <span class="inline-flex items-center gap-1 shrink-0 h-4" data-test="issue-person"
        @mouseenter="tooltip.show($event, tip, 'left')" @mouseleave="tooltip.hide()">
    <template v-if="last">
      <OwnerAvatar :owner="last.owner" size="sm" title="" aria-hidden="true" />
      <AgentIcon v-if="last.agent && agentIconFor(last.agent)" :name="last.agent" />
      <ProjectMark v-else-if="last.agent" name="agent" :size="14" class="w-3.5 h-3.5 text-gray-400 dark:text-zinc-500" data-test="agent-fallback" />
    </template>
    <OwnerAvatar v-else-if="assignee" :owner="assignee" size="sm" title="" aria-hidden="true" />
    <ProjectMark v-else name="unassigned" :size="16" class="w-4 h-4 text-gray-400 dark:text-zinc-500" data-test="unassigned" />
    <span class="sr-only" data-test="issue-person-label">{{ tip }}</span>
  </span>
</template>

<script setup>
import { computed } from 'vue';
import AgentIcon from '../../../components/AgentIcon.vue';
import OwnerAvatar from '../../../components/OwnerAvatar.vue';
import ProjectMark from './ProjectMark.vue';
import { agentIconFor } from '../../../composables/useAgentIcon';
import { personTip } from '../../utils/projects';
import { useTooltipStore } from '../../../stores/tooltipStore';

const props = defineProps({
  // The last task's { owner, workspace, agent }, or null before any task.
  last: { type: Object, default: null },
  // The member someone picked, or null.
  assignee: { type: Object, default: null },
});
const tooltip = useTooltipStore();
const tip = computed(() => personTip({ last: props.last, assignee: props.assignee }));
</script>

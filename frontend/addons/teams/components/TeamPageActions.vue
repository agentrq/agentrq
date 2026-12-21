<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<!-- Team mode's controls on the task list and the board: its other pages',
     the workspace page's set; whose tasks and which workspace stand where
     New Task does. -->
<template>
  <TeamWorkspaceActions>
    <ToolbarDivider />
    <TeamTaskFilters />
  </TeamWorkspaceActions>
</template>

<script setup>
import TeamTaskFilters from './TeamTaskFilters.vue';
import TeamWorkspaceActions from './TeamWorkspaceActions.vue';
import ToolbarDivider from '../../../src/components/ToolbarDivider.vue';
</script>

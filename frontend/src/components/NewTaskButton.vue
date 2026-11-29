<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- New Task on a page that spans every workspace. The task form belongs to
     one, so it does what N does there: the shell asks which, in the
     workspace switcher, unless there is only one. -->
<template>
  <PageActionButton data-test="new-task" title="New Task" @click="openNewTask">
    <span class="hidden @min-[40rem]:inline">New Task</span>
  </PageActionButton>
</template>

<script setup>
import PageActionButton from './PageActionButton.vue'

function openNewTask() {
  window.dispatchEvent(new CustomEvent('open-new-task'))
}
</script>

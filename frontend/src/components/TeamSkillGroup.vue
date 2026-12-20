<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<!-- A workspace's team skills, in its Skills tab, once it is shared into a
     team workspace: core's team code's skill group (teamSkillGroup.js). -->
<template>
  <WorkspaceTeamSkills :workspace-id="workspaceId" :skills="group.skills || []" @update="update" @changed="emit('changed')" />
</template>

<script setup>
import WorkspaceTeamSkills from './WorkspaceTeamSkills.vue';

const props = defineProps({
  workspaceId: { type: String, required: true },
  // The group as listWorkspaceTeamSkills answers it: { skills, teamWorkspaces }.
  group: { type: Object, required: true },
});
const emit = defineEmits(['update', 'changed']);

/** One team skill changed here: the group with it in place. */
function update(skill) {
  emit('update', { ...props.group, skills: props.group.skills.map((x) => (x.id === skill.id ? skill : x)) });
}
</script>

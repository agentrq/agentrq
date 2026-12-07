<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- One issue on one line: priority, identifier, status, the blocked mark
     while it waits on an open issue, title, its
     sub-issues and milestone, then who is on it and when it last changed.
     Each sits in a slot of its own width, so a column of rows lines up and
     nothing moves when a value changes length; text is trimmed to its cap
     height, so it centres on the icons. A sub-issue is one step in.
     A link when `to` is given (a new tab works), else a button that emits
     `open`. -->
<template>
  <component :is="to ? 'router-link' : 'button'" :to="to || undefined" :type="to ? undefined : 'button'"
             data-row data-test="issue-row" :data-depth="depth"
             class="group w-full flex items-center gap-2.5 h-9 pr-2 rounded-md text-left text-[13px] outline-none transition-colors min-w-0 hover:bg-gray-100 dark:hover:bg-zinc-800/60 focus-visible:bg-gray-100 dark:focus-visible:bg-zinc-800/60 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-gray-900/10 dark:focus-visible:ring-white/15"
             :class="[depth ? 'pl-8' : 'pl-2', here ? 'bg-gray-50 dark:bg-zinc-800/40' : '']" :aria-current="here ? 'page' : undefined" @click="onClick">
    <span class="w-3.5 flex justify-center shrink-0"><PriorityIcon :priority="issue.priority" /></span>
    <span class="w-[3.25rem] shrink-0 truncate text-[12px] font-medium tabular-nums text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic] py-1 -my-1" data-test="issue-id">{{ issue.identifier }}</span>
    <StatusIcon :status="issue.status" />
    <!-- Kept when empty, so a mark arriving moves nothing. -->
    <span class="w-3.5 -ml-1 shrink-0 flex justify-center" data-test="issue-blocked-slot"><BlockedMark v-if="blocked" :label="blocked" /></span>
    <span class="flex items-center gap-2 min-w-0 flex-1">
      <span class="truncate min-w-0 [text-box:trim-both_cap_alphabetic] py-1 -my-1" data-test="issue-title"
            :class="closed ? 'text-gray-500 dark:text-zinc-500' : 'text-gray-900 dark:text-zinc-100'">{{ issue.title }}</span>
      <span v-if="here" class="shrink-0 text-[11px] text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic]" data-test="issue-here">This issue</span>
      <span v-if="subs" :class="['inline-flex', CHIP]" data-test="issue-subs" :title="subsTip">
        <SubIssueRing :completed="subs.completed" :total="subs.total" />
        <span class="tabular-nums [text-box:trim-both_cap_alphabetic]">{{ subs.completed }}/{{ subs.total }}</span>
      </span>
      <!-- Wide enough only: on a phone the title needs the room. -->
      <span v-if="issue.milestone?.name" :class="CHIP" class="hidden @min-[48rem]:inline-flex" data-test="issue-milestone" :title="`Milestone: ${issue.milestone.name}`">
        <ProjectMark name="milestone" :size="12" class="w-3 h-3" />
        <span class="truncate max-w-28 [text-box:trim-both_cap_alphabetic] py-1 -my-1">{{ issue.milestone.name }}</span>
      </span>
    </span>
    <!-- The pictures start the slot, so they make one column down the list. -->
    <span class="w-[2.375rem] shrink-0 flex items-center" data-test="issue-who"><IssuePerson :last="last" :assignee="issue.assignee || null" /></span>
    <span v-if="aged" class="w-9 shrink-0 text-right text-[11px] tabular-nums text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic]"
          :title="updatedTip" data-test="issue-updated">{{ ago }}</span>
  </component>
</template>

<script setup>
import { computed } from 'vue';
import BlockedMark from './BlockedMark.vue';
import IssuePerson from './IssuePerson.vue';
import PriorityIcon from './PriorityIcon.vue';
import ProjectMark from './ProjectMark.vue';
import StatusIcon from './StatusIcon.vue';
import SubIssueRing from './SubIssueRing.vue';
import { blockedTip, lastWorker, moment, shortAgo } from '../../utils/projects';

const props = defineProps({
  // An IssueRow (utils/projects.js).
  issue: { type: Object, required: true },
  // 1 for a sub-issue shown under its parent.
  depth: { type: Number, default: 0 },
  // Where the row leads, as a router location; none: it emits `open`.
  to: { type: [String, Object], default: '' },
  // "now", for tests and a frozen screen.
  now: { type: Number, default: undefined },
  // The issue whose page this is, among its parent's sub-issues.
  here: Boolean,
  // How long since it changed, at the end; a sub-issue list leaves it out.
  aged: { type: Boolean, default: true },
});
const emit = defineEmits(['open']);

const CHIP = 'items-center gap-1 h-5 px-1.5 shrink-0 rounded border border-gray-200 dark:border-zinc-700 text-[11px] text-gray-500 dark:text-zinc-400';

const closed = computed(() => ['completed', 'rejected'].includes(props.issue.status));
const blocked = computed(() => blockedTip(props.issue));
const subs = computed(() => (props.issue.subIssues?.total ? props.issue.subIssues : null));
const subsTip = computed(() => `${subs.value.completed} of ${subs.value.total} sub-issues completed`);
const last = computed(() => lastWorker(props.issue));
const ago = computed(() => shortAgo(props.issue.updatedAt, props.now));
const updatedTip = computed(() => `Updated ${moment(props.issue.updatedAt)}`);

function onClick() {
  if (!props.to) emit('open', props.issue);
}
</script>

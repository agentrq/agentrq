<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial
-->

<!-- One issue, addressed by its identifier (/teams/<id>/issues/PLT-12): what
     it asks on the left, its properties on the right (under the title on a
     phone), what it is blocked by and what it blocks among them, then its
     sub-issues, everyone who worked on it with their agent, the links its
     tasks brought, and what happened to it. While anything it waits on is
     open, a line under the title says so. While a task is
     open the status is the task's, and the page says so where the status
     is. Each property is saved as it is changed, from the version the page
     read; a teammate's or an agent's change shows as it is made. -->
<template>
  <div class="@container flex-1 min-w-0 flex flex-col h-full overflow-y-auto custom-scrollbar" data-test="team-issue">
    <LoadingState v-if="loading" class="py-20" />

    <div v-else-if="off" class="px-4 py-20 flex flex-col items-center text-center" data-test="issue-off">
      <h1 class="text-lg font-black text-gray-800 dark:text-zinc-200">Projects are turned off</h1>
      <p class="mt-1 text-xs text-gray-500 dark:text-zinc-400">This server's admin has turned Projects off for every team.</p>
    </div>

    <div v-else-if="failed" class="px-4 py-20 flex flex-col items-center text-center" data-test="issue-failed">
      <h1 class="text-lg font-black text-gray-800 dark:text-zinc-200">The issue didn't load</h1>
      <p class="mt-1 text-xs text-gray-500 dark:text-zinc-400">{{ failed }}</p>
      <button type="button" class="mt-4 text-xs font-semibold text-gray-900 dark:text-zinc-100 underline underline-offset-2" data-test="issue-retry" @click="load()">Try again</button>
    </div>

    <div v-else-if="!issue" class="px-4 py-20 flex flex-col items-center text-center" data-test="issue-missing">
      <h1 class="text-lg font-black text-gray-800 dark:text-zinc-200">Issue not found</h1>
      <p class="mt-1 text-xs text-gray-500 dark:text-zinc-400">It was deleted, or it is not one of this team's.</p>
      <router-link :to="link('/projects')" class="mt-4 text-xs font-semibold text-gray-900 dark:text-zinc-100 underline underline-offset-2" data-test="issue-missing-back">Back to Projects</router-link>
    </div>

    <template v-else>
      <div v-if="conflict" role="status" class="mx-4 mb-3 flex items-center gap-3 px-3 h-9 rounded-md bg-gray-100 dark:bg-zinc-800 text-xs text-gray-800 dark:text-zinc-100" data-test="issue-conflict">
        <span class="flex-1 min-w-0 truncate">{{ CHANGED_ELSEWHERE }}</span>
        <button type="button" class="shrink-0 font-semibold underline underline-offset-2" data-test="issue-reload" @click="reload">Reload</button>
      </div>

      <!-- On a phone the breadcrumb shares the top line with the actions and
           the title takes the whole width under them; wider, the actions sit
           beside the title. -->
      <div class="group/title w-full px-4 py-2 mb-6 shrink-0 grid grid-cols-[minmax(0,1fr)_auto] items-start gap-x-4" data-test="issue-header">
        <nav class="col-start-1 row-start-1 self-center @min-[40rem]:self-start flex items-center gap-1.5 text-xs text-gray-500 dark:text-zinc-400 @min-[40rem]:mb-1 min-w-0" aria-label="Breadcrumb">
          <router-link :to="projectLink" class="inline-flex items-center gap-1.5 min-w-0 hover:text-gray-900 dark:hover:text-zinc-100" data-test="issue-project-crumb">
            <ProjectIcon :icon="project?.icon" :color="project?.color" />
            <span class="truncate [text-box:trim-both_cap_alphabetic] py-1 -my-1">{{ issue.projectName }}</span>
          </router-link>
          <span class="text-gray-300 dark:text-zinc-600" aria-hidden="true">/</span>
          <span class="shrink-0 font-medium tabular-nums [text-box:trim-both_cap_alphabetic]" data-test="issue-ident">{{ issue.identifier }}</span>
        </nav>
        <h1 class="col-span-2 @min-[40rem]:col-span-1 mt-2 @min-[40rem]:mt-0 text-lg @min-[48rem]:text-2xl font-black text-gray-800 dark:text-zinc-200 leading-tight break-words" data-test="issue-heading">{{ issue.title }}</h1>
        <!-- While anything it waits on is open; its status stays its own. -->
        <p v-if="waitingOn.length" class="col-span-2 @min-[40rem]:col-span-1 mt-1.5 flex items-center gap-1.5 min-w-0 text-xs text-gray-500 dark:text-zinc-400" data-test="issue-waiting">
          <BlockedMark :label="waitingTip" decorative />
          <span class="min-w-0 truncate [text-box:trim-both_cap_alphabetic] py-1 -my-1">Waiting on <router-link :to="issueLink(waitingOn[0])" class="font-medium tabular-nums text-gray-800 dark:text-zinc-200 hover:underline" data-test="issue-waiting-first">{{ waitingOn[0].identifier }}</router-link><template v-if="waitingOn.length > 1"> and <button type="button" class="font-medium text-gray-800 dark:text-zinc-200 hover:underline outline-none focus-visible:underline" data-test="issue-waiting-more" :aria-label="`and ${waitingOn.length - 1} more: ${waitingTip}`" @click="showBlockers">{{ waitingOn.length - 1 }} more</button></template></span>
        </p>
        <!-- Why "Work on it" is off: one open task at a time. -->
        <p v-if="openNote" id="issue-open-note" class="col-span-2 @min-[40rem]:col-span-1 mt-1.5 text-xs text-gray-500 dark:text-zinc-400" data-test="open-task-note">{{ openNote }}</p>
        <!-- The edit and delete icons show on hover, keeping their space, so the
             primary action beside them, always shown, never moves. -->
        <div class="col-start-2 row-start-1 @min-[40rem]:row-end-4 flex items-center gap-2">
          <div class="shrink-0" :class="TITLE_ACTIONS" data-test="issue-actions">
            <button type="button" :class="ICON_BUTTON" aria-label="Edit issue" data-test="issue-edit" @mouseenter="tip($event, 'Edit title and description')" @mouseleave="tooltip.hide()" @click="editing = true">
              <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="PENCIL" /></svg>
            </button>
            <button type="button" :class="ICON_BUTTON" class="hover:!text-red-600 dark:hover:!text-red-400" aria-label="Delete issue" data-test="issue-delete"
                    @mouseenter="tip($event, 'Delete')" @mouseleave="tooltip.hide()" @click="deleting = true">
              <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="TRASH" /></svg>
            </button>
          </div>
          <PageActionButton class="disabled:cursor-not-allowed" data-test="work-open" aria-label="Work on it in my workspace" aria-keyshortcuts="S"
                            :aria-describedby="openNote ? 'issue-open-note' : undefined" :disabled="!!openTask"
                            @mouseenter="tip($event, openTask ? 'One open task at a time' : 'Work on it in my workspace · S')" @mouseleave="tooltip.hide()" @click="workOnIt">
            <span class="hidden @min-[48rem]:inline">Work on it in my workspace</span>
            <span class="@min-[48rem]:hidden">Work on it</span>
          </PageActionButton>
        </div>
      </div>

      <div class="px-4 pb-10 flex flex-col @min-[64rem]:flex-row gap-8 @min-[64rem]:gap-10">
        <!-- Properties: beside the issue on a wide screen, under its title on a phone. -->
        <aside class="@min-[64rem]:order-2 @min-[64rem]:w-72 shrink-0 @min-[64rem]:border-l border-gray-100 dark:border-zinc-800 @min-[64rem]:pl-6" data-test="issue-props">
          <h2 :class="SECTION" class="hidden @min-[64rem]:block">Properties</h2>
          <dl class="grid grid-cols-[5.5rem_minmax(0,1fr)] items-start gap-y-0.5 text-xs">
            <dt :class="PROP">Assignee</dt>
            <dd class="min-w-0">
              <PropertyMenu :model-value="issue.assignee?.userId || ''" :options="assignees" aria-label="Assignee" placeholder="Unassigned" data-test="issue-assignee"
                            @update:model-value="save({ assigneeUserId: $event })">
                <template #icon="{ option }">
                  <OwnerAvatar v-if="option?.owner" :owner="option.owner" size="sm" />
                  <span v-else class="w-4 h-4 shrink-0 rounded-full border border-dashed border-gray-400 dark:border-zinc-500" aria-hidden="true"></span>
                </template>
              </PropertyMenu>
            </dd>

            <dt :class="PROP">Status</dt>
            <dd class="min-w-0">
              <PropertyMenu :model-value="issue.status" :options="ISSUE_STATUSES" aria-label="Status" :disabled="!!openTask" :reason="statusReason"
                            :locked-tip="openTask ? STATUS_LOCKED_TIP : ''" data-test="issue-status" @update:model-value="save({ status: $event })">
                <template #icon="{ option }"><StatusIcon v-if="option" :status="option.value" /></template>
              </PropertyMenu>
            </dd>

            <dt :class="PROP">Priority</dt>
            <dd class="min-w-0">
              <PropertyMenu :model-value="issue.priority" :options="PRIORITIES" aria-label="Priority" data-test="issue-priority" @update:model-value="save({ priority: $event })">
                <template #icon="{ option }"><PriorityIcon v-if="option" :priority="option.value" /></template>
              </PropertyMenu>
            </dd>

            <dt :class="PROP">Milestone</dt>
            <dd class="min-w-0">
              <PropertyMenu :model-value="issue.milestoneId || ''" :options="milestoneOptions" aria-label="Milestone" placeholder="No milestone" data-test="issue-milestone"
                            @update:model-value="save({ milestoneId: $event })">
                <template #icon="{ option }"><MilestoneIcon v-if="option?.value" /><span v-else :class="NO_ICON" aria-hidden="true"></span></template>
              </PropertyMenu>
            </dd>

            <dt :class="PROP">Project</dt>
            <dd class="min-w-0">
              <PropertyMenu :model-value="issue.projectId" :options="projectOptions" aria-label="Project" data-test="issue-project" @update:model-value="save({ projectId: $event })">
                <template #icon="{ option }"><ProjectIcon v-if="option" :icon="option.icon" :color="option.color" /></template>
              </PropertyMenu>
            </dd>

            <dt :class="PROP">Parent</dt>
            <dd class="min-w-0">
              <PropertyMenu :model-value="issue.parentId" :options="parentOptions" aria-label="Parent" placeholder="No parent" :full-title="true" data-test="issue-parent"
                            :disabled="!!issue.subIssues" :locked-tip="issue.subIssues ? PARENT_LOCKED_TIP : ''"
                            @update:model-value="save({ parentId: $event })">
                <template #icon="{ option }"><StatusIcon v-if="option?.status" :status="option.status" /><span v-else :class="NO_ICON" aria-hidden="true"></span></template>
              </PropertyMenu>
            </dd>

            <IssueBlockers :team-id="teamId" :issue="issue" kind="blockedBy" :list="blockers.blockedBy" :link-of="issueLink" @changed="onBlockersChanged" />
            <IssueBlockers :team-id="teamId" :issue="issue" kind="blocks" :list="blockers.blocks" :link-of="issueLink" @changed="onBlockersChanged" />

            <dt :class="PROP">Due date</dt>
            <dd class="min-w-0 h-7 flex items-center gap-2">
              <svg class="w-3.5 h-3.5 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" aria-hidden="true" data-test="due-icon"><path stroke-linecap="round" stroke-linejoin="round" :d="CALENDAR" /></svg>
              <DayButton class="-ml-1" :model-value="issue.dueDate" label="Due date" placeholder="No due date" :past-warning="!closed" @update:model-value="save({ dueDate: $event })" /></dd>

            <dt :class="PROP" class="@max-[64rem]:hidden">Created</dt>
            <dd class="min-w-0 @max-[64rem]:hidden flex items-center gap-1.5 h-7 text-gray-600 dark:text-zinc-300" data-test="issue-created">
              <OwnerAvatar :owner="issue.createdBy" size="sm" />
              <span class="truncate [text-box:trim-both_cap_alphabetic] py-1 -my-1" :title="moment(issue.createdAt)">{{ issue.createdBy?.name }}{{ issue.triggerId ? '\'s event trigger' : '' }} · {{ shortDate(issue.createdAt) }}</span>
            </dd>
          </dl>
        </aside>

        <div class="@min-[64rem]:order-1 flex-1 min-w-0 space-y-9">
          <!-- The task messages' own renderer and .md-body styling. -->
          <MarkdownBody v-if="issue.description" :text="issue.description" class="text-[14px] text-gray-700 dark:text-zinc-300" data-test="issue-description" />
          <button v-else type="button" :class="QUIET_ADD" data-test="issue-describe" @click="editing = true">
            <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M12 4v16m8-8H4" /></svg>
            <span class="[text-box:trim-both_cap_alphabetic]">Add a description</span>
          </button>

          <!-- One level: a sub-issue shows its parent's sub-issues, itself among them. -->
          <section data-test="issue-subissues">
            <div :class="SECTION_ROW">
              <h2 :class="SECTION" class="!mb-0">Sub-issues<template v-if="parent"> of <router-link :to="issueLink(parent)" class="tabular-nums hover:underline" data-test="subissues-parent">{{ parent.identifier }}</router-link></template></h2>
              <span v-if="siblings.length" class="flex items-center gap-2 text-[11px] text-gray-500 dark:text-zinc-400" data-test="subissue-progress">
                <ProgressMeter :done="subProgress.done" :total="subProgress.total" bare class="w-14" />
                <span class="[text-box:trim-both_cap_alphabetic]">{{ subProgress.done }} of {{ subProgress.total }} completed</span>
              </span>
            </div>
            <div class="-mx-2">
              <IssueRow v-for="s in siblings" :key="s.id" :issue="s" :to="issueLink(s)" :here="s.id === issue.id" :aged="false" />
            </div>
            <button type="button" :class="QUIET_ADD" class="mt-1" data-test="add-subissue" @click="addSubIssue">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M12 4v16m8-8H4" /></svg>
              <span class="[text-box:trim-both_cap_alphabetic]">{{ parent ? `Add to ${parent.identifier}` : 'Add a sub-issue' }}</span>
            </button>
          </section>

          <!-- Every task linked to it, the open one on top, then the newest:
               everyone who worked on it, with their agent. -->
          <section data-test="issue-working">
            <h2 :class="SECTION">Worked on by <span class="font-normal text-gray-400 dark:text-zinc-500 tabular-nums">{{ tasks.length }}</span></h2>
            <ul class="-mx-2">
              <li v-for="t in tasks" :key="t.taskId" class="group relative flex items-center" data-test="issue-task">
                <router-link :to="link(`/workspaces/${t.workspace.workspaceId}/tasks/${t.taskId}`)" :title="t.title"
                             class="flex-1 min-w-0 flex items-center gap-2.5 h-9 px-2 rounded-md text-[13px] outline-none hover:bg-gray-100 dark:hover:bg-zinc-800/60 focus-visible:bg-gray-100 dark:focus-visible:bg-zinc-800/60">
                  <StatusIcon :status="t.status" />
                  <span class="max-w-24 @min-[40rem]:max-w-none @min-[40rem]:w-[4.5rem] @min-[48rem]:w-24 shrink-0 flex items-center gap-1.5 min-w-0">
                    <OwnerAvatar :owner="t.owner" size="sm" title="" />
                    <span class="truncate text-gray-900 dark:text-zinc-100 [text-box:trim-both_cap_alphabetic] py-1 -my-1">{{ t.owner?.name }}</span>
                  </span>
                  <!-- On a phone the member and agent keep their names and the workspace takes what is left. -->
                  <span class="flex-1 min-w-0 @min-[40rem]:flex-none @min-[40rem]:w-28 @min-[48rem]:w-40 shrink @min-[40rem]:shrink-0 truncate text-gray-500 dark:text-zinc-400 [text-box:trim-both_cap_alphabetic] py-1 -my-1" data-test="issue-task-workspace">{{ t.workspace.name }}</span>
                  <span class="shrink-0 @min-[40rem]:shrink @min-[40rem]:flex-1 min-w-0 flex items-center gap-1.5" data-test="issue-task-agent">
                    <template v-if="t.agent">
                      <AgentIcon :name="t.agent" />
                      <span class="truncate text-gray-700 dark:text-zinc-300 [text-box:trim-both_cap_alphabetic] py-1 -my-1">{{ agentLabel(t.agent) }}</span>
                    </template>
                  </span>
                  <span class="hidden @min-[40rem]:block w-20 shrink-0 text-right text-[12px] text-gray-500 dark:text-zinc-400 [text-box:trim-both_cap_alphabetic]">{{ issueStatusLabel(t.status) }}</span>
                  <span class="w-14 shrink-0 text-right text-[11px] tabular-nums text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic]" :title="moment(t.createdAt)">{{ shortDate(t.createdAt) }}</span>
                </router-link>
                <!-- An abandoned task holds the issue: any member frees it. -->
                <button type="button" :aria-label="`Unlink ${t.owner?.name}'s task`" data-test="issue-task-unlink"
                        class="absolute -right-7 w-6 h-6 flex items-center justify-center rounded text-gray-400 dark:text-zinc-500 hover:text-gray-800 dark:hover:text-zinc-100 opacity-0 group-hover:opacity-100 focus-visible:opacity-100 pointer-coarse:opacity-100 pointer-coarse:static outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25"
                        @mouseenter="tip($event, 'Unlink the task')" @mouseleave="tooltip.hide()" @click="unlinking = t">
                  <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="UNLINK" /></svg>
                </button>
              </li>
            </ul>
            <p v-if="!tasks.length" class="py-2 text-[12px] text-gray-500 dark:text-zinc-400" data-test="issue-no-tasks">No one yet. Use Work on it above, and your workspace's agent picks it up.</p>
          </section>

          <!-- What its tasks' replies linked, and what members added, grouped as a task's Links panel. A removed link stays removed. -->
          <section data-test="issue-links">
            <h2 :class="SECTION">Links <span class="font-normal text-gray-400 dark:text-zinc-500 tabular-nums">{{ links.length }}</span></h2>
            <LinkGroups :links="linkItems(links)" :team-id="teamId" removable empty="No links yet: the pull requests, runs and docs its tasks mention show here." @remove="removeLink" />
            <button type="button" :class="QUIET_ADD" class="mt-2" data-test="issue-add-link" @click="addingLink = true">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M12 4v16m8-8H4" /></svg>
              <span class="[text-box:trim-both_cap_alphabetic]">Add a link</span>
            </button>
          </section>

          <section data-test="issue-history">
            <h2 :class="SECTION">History</h2>
            <ol class="relative">
              <span class="absolute left-[7px] top-3 bottom-3 w-px bg-gray-200 dark:bg-zinc-800" aria-hidden="true"></span>
              <li v-for="h in history" :key="h.id" class="relative flex items-center gap-2.5 min-h-7 py-1 text-xs min-w-0" data-test="history-row">
                <span class="w-4 h-4 shrink-0 flex items-center justify-center rounded-full page-surface">
                  <AgentIcon v-if="h.agent" :name="h.agent" />
                  <OwnerAvatar v-else :owner="h.actor" size="sm" title="" />
                </span>
                <span class="min-w-0 flex-1 text-gray-600 dark:text-zinc-400 [text-box:trim-both_cap_alphabetic]">
                  <span class="font-medium text-gray-900 dark:text-zinc-100">{{ historyWho(h, workspaceNames, !!issue.triggerId).name }}</span>
                  <template v-if="historyWho(h, workspaceNames).where"> in {{ historyWho(h, workspaceNames).where }}</template>
                  {{ ' ' + historyPhrase(h) }}
                </span>
                <span class="shrink-0 pl-3 text-[11px] tabular-nums text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic]">{{ moment(h.createdAt) }}</span>
              </li>
            </ol>
          </section>
        </div>
      </div>

      <WorkOnIssueModal :show="working" :team-id="teamId" :issue="issue" :project-name="issue.projectName" :project-workspaces="project.workspaces" :me="me" :blocked-by="blockers.blockedBy"
                        @close="working = false" @started="onStarted" />
      <NewIssueModal :show="creating" :team-id="teamId" :project-id="issue.projectId" :parent-id="creatingParent" :members="members"
                     @close="creating = false" @created="onCreated" />
      <AddLinkModal :show="addingLink" :team-id="teamId" :issue-id="issue.id" :links="links" @close="addingLink = false" @added="onLinkAdded" />
      <EditIssueModal :show="editing" :team-id="teamId" :issue="issue" @close="editing = false" @saved="onEdited" />
      <DeleteModal :show="deleting" title="Delete issue" :message="deleteMessage" confirm-label="Delete issue" @close="deleting = false" @confirm="remove" />
      <DeleteModal :show="!!unlinking" title="Unlink the task" :message="unlinkMessage" confirm-label="Unlink" @close="unlinking = null" @confirm="unlink" />
    </template>
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import * as api from '../api';
import AgentIcon from '../../components/AgentIcon.vue';
import AddLinkModal from '../components/projects/AddLinkModal.vue';
import BlockedMark from '../components/projects/BlockedMark.vue';
import DeleteModal from '../../components/DeleteModal.vue';
import LoadingState from '../../components/LoadingState.vue';
import MarkdownBody from '../../components/MarkdownBody.vue';
import OwnerAvatar from '../../components/OwnerAvatar.vue';
import PageActionButton from '../../components/PageActionButton.vue';
import DayButton from '../components/projects/DayButton.vue';
import EditIssueModal from '../components/projects/EditIssueModal.vue';
import IssueBlockers from '../components/projects/IssueBlockers.vue';
import IssueRow from '../components/projects/IssueRow.vue';
import LinkGroups from '../components/projects/LinkGroups.vue';
import MilestoneIcon from '../components/projects/MilestoneIcon.vue';
import NewIssueModal from '../components/projects/NewIssueModal.vue';
import PriorityIcon from '../components/projects/PriorityIcon.vue';
import ProgressMeter from '../components/projects/ProgressMeter.vue';
import ProjectIcon from '../components/projects/ProjectIcon.vue';
import PropertyMenu from '../components/projects/PropertyMenu.vue';
import StatusIcon from '../components/projects/StatusIcon.vue';
import WorkOnIssueModal from '../components/projects/WorkOnIssueModal.vue';
import { CHANGED_ELSEWHERE, linkItems, loadAllProjects, useProjectEvents } from '../composables/useProjects';
import { blockersOf, debounced, historyPhrase, historyWho, issueProblem, loadAllIssues, loadHistory, openTaskNote, sortTasks } from '../composables/useIssues';
import { isTypingTarget, useShortcuts } from '../../composables/useKeyboardShortcuts';
import { useEscapeKey } from '../../composables/useEscapeKey';
import { useTeamMode } from '../../composables/useTeamMode';
import { useToasts } from '../../composables/useToasts';
import { useTooltipStore } from '../../stores/tooltipStore';
import { ISSUE_STATUSES, PRIORITIES, TITLE_ACTIONS, agentLabel, blockedTip, isOpenBlocker, isOpenTask, issueRowOf, issueStatusLabel, moment } from '../utils/projects';

const SECTION = 'text-xs font-semibold text-gray-800 dark:text-zinc-200 mb-2';
const SECTION_ROW = 'flex items-center justify-between gap-3 mb-2 min-h-7';
const PROP = 'text-gray-500 dark:text-zinc-400 h-7 flex items-center';
// An empty property keeps its icon's 14px, so every value starts in one column.
const NO_ICON = 'w-3.5 h-3.5 shrink-0';
const CALENDAR = 'M6.75 3v2.25M17.25 3v2.25M3 18.75V7.5a2.25 2.25 0 012.25-2.25h13.5A2.25 2.25 0 0121 7.5v11.25m-18 0A2.25 2.25 0 005.25 21h13.5A2.25 2.25 0 0021 18.75m-18 0v-7.5A2.25 2.25 0 015.25 9h13.5A2.25 2.25 0 0121 11.25v7.5';
const QUIET_ADD = 'inline-flex items-center gap-1.5 h-7 px-2 -mx-2 rounded-md text-xs text-gray-500 dark:text-zinc-400 hover:text-gray-900 dark:hover:text-zinc-100 hover:bg-gray-100 dark:hover:bg-zinc-800 transition-colors outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25';
const ICON_BUTTON = 'w-8 h-8 flex items-center justify-center rounded-md text-gray-500 dark:text-zinc-400 hover:text-gray-900 dark:hover:text-zinc-100 hover:bg-gray-100 dark:hover:bg-zinc-800 transition-colors outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25';
const PENCIL = 'M16.862 4.487l1.687-1.688a1.875 1.875 0 112.652 2.652L10.582 16.07a4.5 4.5 0 01-1.897 1.13L6 18l.8-2.685a4.5 4.5 0 011.13-1.897l8.932-8.931zm0 0L19.5 7.125';
const TRASH = 'M14.74 9l-.346 9m-4.788 0L9.26 9m9.968-3.21c.342.052.682.107 1.022.166m-1.022-.165L18.16 19.673a2.25 2.25 0 01-2.244 2.077H8.084a2.25 2.25 0 01-2.244-2.077L4.772 5.79m14.456 0a48.108 48.108 0 00-3.478-.397m-12 .562c.34-.059.68-.114 1.022-.165m0 0a48.11 48.11 0 013.478-.397m7.5 0v-.916c0-1.18-.91-2.164-2.09-2.201a51.964 51.964 0 00-3.32 0c-1.18.037-2.09 1.022-2.09 2.201v.916m7.5 0a48.667 48.667 0 00-7.5 0';
const UNLINK = 'M13.181 8.68a4.503 4.503 0 011.903 6.405m-9.768-2.782L3.56 14.06a4.5 4.5 0 006.364 6.365l3.129-3.129m5.614-5.615l1.757-1.757a4.5 4.5 0 00-6.364-6.365l-4.5 4.5c-.258.26-.479.541-.661.84m1.903 6.405a4.495 4.495 0 01-1.242-.88 4.483 4.483 0 01-1.062-1.683m6.587 2.345l5.907 5.907m-5.907-5.907L8.898 8.898M2.991 2.99L8.898 8.9';
// Two short lines: the properties sit at the window's right edge, and a tip
// centred over one must not run off it.
const STATUS_LOCKED_TIP = 'Follows the open task: once it closes,\nset it here, or unlink the task.';
const PARENT_LOCKED_TIP = 'It has sub-issues of its own:\none level only';

const route = useRoute();
const router = useRouter();
const { teamId, link } = useTeamMode();
const { notifyError, notifySuccess } = useToasts();
const tooltip = useTooltipStore();
const issueRef = String(route.params.issueRef);

const loading = ref(true);
const raw = ref(null);
const parent = ref(null);
const siblings = ref([]);
const tasks = ref([]);
const links = ref([]);
const blockers = ref({ blockedBy: [], blocks: [] });
const addingLink = ref(false);
const history = ref([]);
const project = ref(null);
const projects = ref([]);
const topIssues = ref([]);
const members = ref([]);
const me = ref('');
const conflict = ref(false);
const off = ref(false);
const failed = ref('');
const working = ref(false);
const creating = ref(false);
const creatingParent = ref('');
const editing = ref(false);
const deleting = ref(false);
const unlinking = ref(null);

const tip = (e, text) => tooltip.show(e, text, 'bottom');
const issue = computed(() => (raw.value ? issueRowOf(raw.value) : null));
const closed = computed(() => ['completed', 'rejected'].includes(issue.value.status));
const issueLink = (i) => link(`/issues/${i.identifier}`);
const projectLink = computed(() => link({ path: `/projects/${issue.value.projectId}`, query: { tab: 'issues' } }));
const openTask = computed(() => tasks.value.find((t) => isOpenTask(t.status)) || null);
const openNote = computed(() => openTaskNote(issue.value.identifier, tasks.value));
const waitingOn = computed(() => blockers.value.blockedBy.filter(isOpenBlocker));
const waitingTip = computed(() => blockedTip({ openBlockers: waitingOn.value.map((b) => b.identifier) }));
const statusReason = computed(() => {
  if (openTask.value) return openTask.value.owner?.name ? `Follows ${openTask.value.owner.name}'s open task` : 'Follows its open task';
  return tasks.value.length ? 'Its tasks are closed; set it by hand. The next change to a task sets it again.' : '';
});
const assignees = computed(() => [{ value: '', label: 'Unassigned' }, ...members.value.map((m) => ({ value: m.userId, label: m.name || m.email, owner: m }))]);
const milestoneOptions = computed(() => [{ value: '', label: 'No milestone' }, ...project.value.milestones.map((m) => ({ value: m.id, label: m.name }))]);
const projectOptions = computed(() => {
  const list = projects.value.filter((p) => p.status !== 'archived' || p.id === issue.value.projectId);
  const known = list.some((p) => p.id === issue.value.projectId) ? [] : [{ id: issue.value.projectId, name: issue.value.projectName, ...project.value }];
  return [...known, ...list].map((p) => ({ value: p.id, label: p.name, icon: p.icon, color: p.color }));
});
const parentOptions = computed(() => [{ value: '', label: 'No parent' },
  ...topIssues.value.filter((i) => i.id !== issue.value.id).map((i) => ({ value: i.id, label: `${i.identifier} ${i.title}`, status: i.status }))]);
// Rejected sub-issues are left out, as they are of a project's progress.
const subProgress = computed(() => {
  const counted = siblings.value.filter((s) => s.status !== 'rejected');
  return { done: counted.filter((s) => s.status === 'completed').length, total: counted.length };
});
// A workspace's name by its id, for an agent's line in the history.
const workspaceNames = computed(() => Object.fromEntries(tasks.value.map((t) => [t.workspace.workspaceId, t.workspace.name])));
const deleteMessage = computed(() => `Delete ${issue.value.identifier} for the whole team? Its history goes with it. Its tasks stay, and stop working on it${siblings.value.length && !parent.value ? '; its sub-issues become top-level issues' : ''}.`);
const unlinkMessage = computed(() => (unlinking.value
  ? `${unlinking.value.owner?.name ? `${unlinking.value.owner.name}'s task` : 'The task'} in ${unlinking.value.workspace.name || 'its workspace'} stops working on ${issue.value.identifier}. The task itself stays, and the issue ${
    // It follows another only when the one leaving is the one it follows, and one is left.
    tasks.value.length > 1 && unlinking.value.taskId === issue.value.taskId ? 'follows its other tasks again' : 'keeps its status'}.`
  : ''));

const shortDate = (at) => (at ? new Date(at).toLocaleDateString('en-US', { month: 'short', day: 'numeric' }) : '');

// Reads overlap (a teammate's change while the first is out): only the latest may write.
let latest = 0;
async function load({ quiet = false } = {}) {
  const id = ++latest;
  if (!quiet) loading.value = true;
  try {
    const detail = await api.getIssue(teamId.value, issueRef);
    const at = detail.issue;
    const parentId = at.parentId || '';
    const [roster, user, proj, history_, parentDetail, all, top] = await Promise.all([
      api.listTeamMembers(teamId.value),
      api.fetchUser(),
      api.getProject(teamId.value, at.projectId),
      loadHistory(api, teamId.value, at.id),
      parentId ? api.getIssue(teamId.value, parentId) : null,
      loadAllProjects(api, teamId.value),
      loadAllIssues(api, teamId.value, { project: at.projectId, parent: 'none' }),
    ]);
    if (id !== latest) return;
    // A read that left before this page's own save answered is older than
    // what the page holds: its version would make the next change a conflict.
    if (!raw.value || raw.value.id !== at.id || at.version >= raw.value.version) raw.value = at;
    parent.value = detail.parent ? issueRowOf(detail.parent) : null;
    siblings.value = (parentDetail ? parentDetail.subIssues : detail.subIssues || []).map(issueRowOf);
    tasks.value = sortTasks(detail.tasks || []);
    links.value = detail.links || [];
    blockers.value = blockersOf(detail);
    history.value = history_;
    project.value = { ...proj.project, milestones: proj.milestones || [], workspaces: proj.workspaces || [] };
    projects.value = all.projects;
    topIssues.value = top;
    members.value = roster.members || [];
    me.value = user?.id || '';
    conflict.value = false;
    failed.value = '';
  } catch (err) {
    if (id !== latest) return;
    // Projects turned off is 403 on every route; gone, or not this team's, 404.
    if (err.status === 404) raw.value = null;
    else if (err.status === 403) off.value = true;
    else if (raw.value) notifyError(issueProblem(err));
    else failed.value = issueProblem(err);
  } finally {
    if (id === latest) loading.value = false;
  }
}

function reload() {
  return load({ quiet: true });
}
const reloadSoon = debounced(reload, 200);
onBeforeUnmount(() => reloadSoon.cancel());

// The issue as a change answered it. An empty description is left out of
// the answer, so it is cleared here rather than kept from before.
const merged = (saved) => ({ ...raw.value, ...saved, description: saved.description ?? '' });

// A change, made from the version the page read, one after another, so a
// second made before the first answers is sent from the version the first
// made. One that lost to a teammate's change is said, never retried.
let saving = Promise.resolve();
function save(fields) {
  const run = saving.then(async () => {
    try {
      const before = raw.value.projectId;
      raw.value = merged(await api.updateIssue(teamId.value, raw.value.id, fields, raw.value.version));
      // Another project: its milestones, workspaces and issues.
      if (raw.value.projectId !== before) await reload();
      return true;
    } catch (err) {
      if (err.status === 409 && err.conflict) conflict.value = true;
      else notifyError(issueProblem(err));
      return false;
    }
  });
  saving = run;
  return run;
}

function onEdited(saved) {
  editing.value = false;
  raw.value = merged(saved);
}

function onStarted(res) {
  working.value = false;
  notifySuccess(`Task created in ${res.workspace?.name || 'your workspace'}`);
  raw.value = res.issue.issue;
  tasks.value = sortTasks(res.issue.tasks || []);
  reload();
}

function onCreated(detail) {
  creating.value = false;
  notifySuccess(`${detail.issue.identifier} created`);
  reload();
}

// Set once this page deleted the issue, so its own delete, coming back on
// the stream, does not show "not found" on the way out.
let deletedHere = false;
async function remove() {
  deleting.value = false;
  try {
    await api.deleteIssue(teamId.value, raw.value.id, raw.value.version);
    deletedHere = true;
    notifySuccess(`${issue.value.identifier} deleted`);
    router.push(projectLink.value);
  } catch (err) {
    if (err.status === 409 && err.conflict) conflict.value = true;
    else notifyError(issueProblem(err));
  }
}

async function unlink() {
  const t = unlinking.value;
  unlinking.value = null;
  try {
    await api.unlinkIssueTask(teamId.value, raw.value.id, t.taskId);
    tasks.value = tasks.value.filter((x) => x.taskId !== t.taskId);
    reload();
  } catch (err) {
    notifyError(issueProblem(err));
  }
}

function onLinkAdded(l) {
  addingLink.value = false;
  links.value = [...links.value.filter((x) => x.id !== l.id), l];
  reload();
}

// A blocker added or removed here: this issue's own answer shows at once,
// and the page reads again for the history and the other side's.
function onBlockersChanged({ detail, own }) {
  if (own) blockers.value = blockersOf(detail);
  reload();
}

// "and 1 more" under the title: the list that names them, its first row focused.
function showBlockers() {
  const first = document.querySelector('[data-test="issue-blockedBy"] [data-test="blocker-row"]');
  first.scrollIntoView?.({ block: 'nearest' });
  first.focus();
}

// Removed, it stays removed: a task mentioning it again does not bring it back.
async function removeLink(item) {
  try {
    await api.removeIssueLink(teamId.value, raw.value.id, item.id);
    links.value = links.value.filter((l) => l.id !== item.id);
    reload();
  } catch (err) {
    notifyError(issueProblem(err));
  }
}

// A change to this issue, its parent, a sibling, its project, or an issue
// it waits on or holds up reads the page again; this issue deleted leaves
// it saying so.
useProjectEvents(() => teamId.value, (ev) => {
  const id = ev?.payload?.id;
  if (ev?.type === 'issue.deleted' && id === raw.value?.id) {
    if (!deletedHere) raw.value = null;
    return;
  }
  if (!ev || ev.type === 'issue.created' || !id || id === raw.value?.id || id === parent.value?.id
    || siblings.value.some((s) => s.id === id) || id === raw.value?.projectId
    || [...blockers.value.blockedBy, ...blockers.value.blocks].some((b) => b.id === id)) reloadSoon();
}, { issues: true });

// Add: a sub-issue of this one, or of its parent, one level only.
function addSubIssue() {
  creatingParent.value = parent.value ? parent.value.id : raw.value.id;
  creating.value = true;
}

// While one is open, a key belongs to it: no shortcut opens a second over it.
const dialogOpen = computed(() => working.value || creating.value || addingLink.value || editing.value || deleting.value || !!unlinking.value);

// The title row's primary action; refused while a task is open, as its button is.
function workOnIt() {
  tooltip.hide();
  if (!openTask.value) working.value = true;
}

// C: a new issue in this one's project. S: work on this one. Only on a loaded
// issue, with no dialog open.
useShortcuts({
  'new-issue': () => {
    if (!issue.value || dialogOpen.value) return;
    creatingParent.value = '';
    creating.value = true;
  },
  'work-on-issue': () => {
    if (issue.value && !dialogOpen.value) workOnIt();
  },
});

// Esc goes back where the issue was opened from (its project's issues, most
// often), once no dialog, menu or field on the page has it.
useEscapeKey(() => {
  if (dialogOpen.value || isTypingTarget(document.activeElement)) return false;
  if (window.history.state?.back) router.back();
  else router.push(raw.value ? projectLink.value : link('/projects'));
  return true;
});

onMounted(load);
</script>

<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial
-->

<!-- Issues as a board, a column a status, frameless like the task board.
     A card is dragged between columns and within one; where it lands sets
     its status and its `sortOrder`, and the board emits `move` with both.
     An issue with an open task never lifts, since its status follows the
     task: pointed at, its card shows a small lock that says so. Only on
     hover, so a column of finished work is not a column of locks.

     Without a mouse: Tab or the arrow keys reach a card, Enter opens it,
     and its ⋯ menu (or a right-click) moves it to another column. On a
     phone, where nothing drags, the columns scroll sideways one at a time
     and the ⋯ is always shown. Completed and Rejected show their first few,
     the rest a click away. A status this build does not know yet gets a
     column of its own at the end, so no issue goes missing. -->
<template>
  <div class="flex gap-3 min-h-0 overflow-x-auto custom-scrollbar pb-2 @max-[48rem]:snap-x @max-[48rem]:snap-mandatory @max-[48rem]:gap-2"
       data-test="issue-board" ref="root" @keydown="onKeydown">
    <section v-for="col in columns" :key="col.status" :data-test="`board-col-${col.status}`" :aria-labelledby="`${uid}-${col.status}`"
             class="flex-1 min-w-[11rem] @max-[48rem]:min-w-[82%] @max-[48rem]:snap-start flex flex-col min-h-0 rounded-xl transition-colors"
             :class="over?.status === col.status ? 'bg-gray-100/80 dark:bg-zinc-800/40' : ''"
             @dragover.prevent="onColumnOver(col)" @dragleave="onColumnLeave($event, col)" @drop.prevent="drop(col)">
      <div class="flex items-center gap-2 h-9 px-2 shrink-0 min-w-0">
        <StatusIcon :status="col.status" />
        <h3 :id="`${uid}-${col.status}`" class="text-xs font-semibold text-gray-800 dark:text-zinc-200 truncate [text-box:trim-both_cap_alphabetic] py-1 -my-1">{{ issueStatusLabel(col.status) }}</h3>
        <span class="text-xs text-gray-400 dark:text-zinc-500 tabular-nums [text-box:trim-both_cap_alphabetic]" data-test="board-count">{{ col.issues.length }}</span>
      </div>
      <ul class="flex-1 min-h-0 overflow-y-auto custom-scrollbar space-y-2 px-0.5 pb-2" role="list">
        <li v-for="(issue, i) in col.shown" :key="issue.id" class="relative"
            @dragover.prevent.stop="onCardOver($event, col, i)">
          <span v-if="over?.status === col.status && over.index === i" class="absolute -top-[5px] inset-x-1 h-0.5 rounded-full bg-gray-400 dark:bg-zinc-500" data-test="drop-line" aria-hidden="true"></span>
          <div data-test="board-card" :data-focus-key="issue.id" :data-locked="followsTask(issue) || null" draggable="true"
               class="group relative p-3 rounded-xl bg-gray-100 dark:bg-zinc-800 transition-colors has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-gray-900/20 dark:has-[:focus-visible]:ring-white/25"
               :class="[followsTask(issue) ? 'hover:bg-gray-200/70 dark:hover:bg-zinc-700/70' : 'cursor-grab active:cursor-grabbing hover:bg-gray-200 dark:hover:bg-zinc-700', dragging?.id === issue.id ? 'opacity-40' : '']"
               @dragstart="onDragstart($event, issue)" @dragend="endDrag" @contextmenu="onContextmenu($event, issue)"
               @mouseleave="followsTask(issue) && tooltip.hide()">
            <div class="flex items-center gap-2 h-4 pr-5">
              <PriorityIcon :priority="issue.priority" />
              <span class="text-[11px] font-medium tabular-nums text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic]">{{ issue.identifier }}</span>
              <!-- The column says the status; the mark keeps its slot after it, so nothing moves when it comes. -->
              <span class="relative z-[1] w-3 shrink-0 flex" data-test="card-blocked-slot"><BlockedMark v-if="blockedTip(issue)" :label="blockedTip(issue)" :size="12" /></span>
            </div>
            <!-- The whole card opens it: the title's ::after covers the card,
                 under the menu and the people, which sit above it. -->
            <!-- Not draggable itself: a drag is the card's, never the link's URL. -->
            <component :is="linkOf ? 'router-link' : 'button'" :to="linkOf ? linkOf(issue) : undefined" :type="linkOf ? undefined : 'button'"
                       draggable="false" data-card data-test="card-open" :aria-describedby="followsTask(issue) ? `${uid}-lock-${issue.id}` : undefined"
                       class="mt-2 block w-full text-left text-[13px] leading-snug line-clamp-2 outline-none after:absolute after:inset-0 after:rounded-xl after:content-['']"
                       :class="CLOSED.includes(issue.status) ? 'text-gray-500 dark:text-zinc-500' : 'text-gray-800 dark:text-zinc-100'"
                       @click="!linkOf && emit('open', issue)">{{ issue.title }}</component>
            <div class="mt-2.5 flex items-center gap-2 h-4">
              <span v-if="issue.subIssues?.total" class="inline-flex items-center gap-1 text-[11px] tabular-nums text-gray-500 dark:text-zinc-400" data-test="card-subs"
                    :title="`${issue.subIssues.completed} of ${issue.subIssues.total} sub-issues completed`">
                <SubIssueRing :completed="issue.subIssues.completed" :total="issue.subIssues.total" />
                <span class="[text-box:trim-both_cap_alphabetic]">{{ issue.subIssues.completed }}/{{ issue.subIssues.total }}</span>
              </span>
              <IssuePerson :last="lastWorker(issue)" :assignee="issue.assignee || null" class="relative ml-auto" />
            </div>
            <span v-if="followsTask(issue)" :id="`${uid}-lock-${issue.id}`" data-test="card-lock"
                  class="absolute top-2 right-2 p-1 text-gray-400 dark:text-zinc-500 opacity-0 group-hover:opacity-100 group-focus-within:opacity-100 pointer-coarse:opacity-100 transition-opacity"
                  @mouseenter="tooltip.show($event, LOCKED_TIP, 'top')" @mouseleave="tooltip.hide()">
              <ProjectMark name="lock" :size="12" class="block w-3 h-3" />
              <span class="sr-only">{{ LOCKED_TIP }}</span>
            </span>
            <button v-else type="button" data-test="card-menu" :data-menu-for="issue.id" :aria-label="`Move ${issue.identifier}`" aria-haspopup="menu"
                    class="absolute top-1.5 right-1.5 w-6 h-6 pointer-coarse:w-8 pointer-coarse:h-8 pointer-coarse:top-0.5 pointer-coarse:right-0.5 flex items-center justify-center rounded-md text-gray-400 dark:text-zinc-500 hover:text-gray-700 dark:hover:text-zinc-200 hover:bg-gray-300/60 dark:hover:bg-zinc-600/60 outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25 opacity-0 group-hover:opacity-100 focus-visible:opacity-100 group-focus-within:opacity-100 pointer-coarse:opacity-100 transition-opacity"
                    @click.stop="openMenu($event, issue)">
              <svg class="w-3.5 h-3.5" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><circle cx="3" cy="8" r="1.4" /><circle cx="8" cy="8" r="1.4" /><circle cx="13" cy="8" r="1.4" /></svg>
            </button>
          </div>
        </li>
        <li v-if="over?.status === col.status && over.index >= col.shown.length && col.shown.length" class="relative h-0" aria-hidden="true">
          <span class="absolute -top-[5px] inset-x-1 h-0.5 rounded-full bg-gray-400 dark:bg-zinc-500" data-test="drop-line"></span>
        </li>
        <li v-if="col.hidden"><LoadMoreButton :label="`Show ${col.hidden} more`" data-test="board-more" @click="opened[col.status] = true" /></li>
        <li v-if="!col.issues.length" class="py-6 px-3 border border-dashed border-gray-200 dark:border-zinc-800 rounded-xl text-[11px] text-gray-400 dark:text-zinc-600 font-medium text-center" data-test="board-empty">No issues</li>
      </ul>
    </section>
    <ContextMenu :show="!!menu" :x="menu?.x" :y="menu?.y" :items="menuItems" :autofocus="menu?.keyboard" @close="closeMenu" @select="onMenuSelect" />
    <p class="sr-only" aria-live="polite" data-test="board-announce">{{ announce }}</p>
  </div>
</template>

<script setup>
import { computed, nextTick, reactive, ref, useId } from 'vue';
import { useFocusFollows } from '../../../composables/useFocusFollows';
import ContextMenu from '../../../components/ContextMenu.vue';
import BlockedMark from './BlockedMark.vue';
import IssuePerson from './IssuePerson.vue';
import LoadMoreButton from '../../../components/LoadMoreButton.vue';
import PriorityIcon from './PriorityIcon.vue';
import ProjectMark from './ProjectMark.vue';
import StatusIcon from './StatusIcon.vue';
import SubIssueRing from './SubIssueRing.vue';
import { ISSUE_STATUSES, LOCKED_TIP, blockedTip, bySortOrder, followsTask, issueStatusLabel, lastWorker, orderBetween } from '../../utils/projects';
import { useTooltipStore } from '../../../stores/tooltipStore';

const props = defineProps({
  // IssueRow[] (utils/projects.js), already filtered.
  issues: { type: Array, default: () => [] },
  // issue => a router location, so cards are links; none: they emit `open`.
  linkOf: { type: Function, default: null },
});
// move: { issue, status, sortOrder }, where it was dropped or sent.
const emit = defineEmits(['open', 'move']);

const CLOSED = ['completed', 'rejected'];
const FOLD_AT = 4;
const uid = useId();
const tooltip = useTooltipStore();
const opened = reactive({});
const dragging = ref(null);
// Where a dragged card would land: its column and its place in the shown cards.
const over = ref(null);
const announce = ref('');
const root = ref(null);
useFocusFollows(root);

const KNOWN = ISSUE_STATUSES.map((s) => s.value);
const columns = computed(() => [
  ...KNOWN,
  ...new Set(props.issues.map((i) => i.status).filter((s) => !KNOWN.includes(s))),
].map((status) => {
  const issues = props.issues.filter((i) => i.status === status).sort(bySortOrder);
  // Folded only when that hides more than one card.
  const fold = CLOSED.includes(status) && !opened[status] && issues.length > FOLD_AT + 1;
  const shown = fold ? issues.slice(0, FOLD_AT) : issues;
  return { status, issues, shown, hidden: issues.length - shown.length };
}));

// --- Moving -----------------------------------------------------------------

/**
 * Moves `issue` into `col` before the card now at `index` of the column's
 * cards (the end when past them). Nothing is emitted when it would land where
 * it already is.
 */
function moveTo(issue, col, index) {
  const before = col.issues[index - 1];
  const after = col.issues[index];
  // Only in its own column can a neighbour be itself: then it stays put.
  if (before?.id === issue.id || after?.id === issue.id) return;
  emit('move', { issue, status: col.status, sortOrder: orderBetween(before, after) });
  announce.value = `${issue.identifier} moved to ${issueStatusLabel(col.status)}`;
}

function onDragstart(e, issue) {
  if (followsTask(issue)) {
    // Refused, and says why where the lock is, until the pointer leaves.
    e.preventDefault();
    const lock = e.currentTarget.querySelector('[data-test=card-lock]');
    tooltip.show({ currentTarget: lock }, LOCKED_TIP, 'top');
    return;
  }
  dragging.value = issue;
  if (e.dataTransfer) {
    e.dataTransfer.effectAllowed = 'move';
    e.dataTransfer.setData('text/plain', issue.identifier);
  }
}
function endDrag() {
  dragging.value = null;
  over.value = null;
}
function onCardOver(e, col, i) {
  if (!dragging.value) return;
  const rect = e.currentTarget.getBoundingClientRect();
  over.value = { status: col.status, index: e.clientY > rect.top + rect.height / 2 ? i + 1 : i };
}
// Over a column's empty space: its end.
function onColumnOver(col) {
  if (dragging.value && over.value?.status !== col.status) over.value = { status: col.status, index: col.shown.length };
}
function onColumnLeave(e, col) {
  if (over.value?.status === col.status && !e.currentTarget.contains(e.relatedTarget)) over.value = null;
}
function drop(col) {
  const issue = dragging.value;
  const index = over.value?.status === col.status ? over.value.index : col.shown.length;
  endDrag();
  if (!issue) return;
  // Into a folded column: unfold it, so the card is seen where it landed.
  if (col.hidden) opened[col.status] = true;
  moveTo(issue, col, index);
}

// --- The ⋯ menu ---------------------------------------------------------------

const menu = ref(null);
// ContextMenu's widest, so its right edge meets the ⋯ and stays on screen.
const MENU_W = 280;
const MENU_H = 240;
function placeMenu(issue, x, y, keyboard) {
  const left = Math.max(8, Math.min(x, window.innerWidth - MENU_W - 8));
  const top = y + MENU_H > window.innerHeight ? Math.max(8, y - MENU_H) : y;
  menu.value = { issue, x: left, y: top, keyboard };
}
function openMenu(e, issue) {
  const r = e.currentTarget.getBoundingClientRect();
  // A click from the keyboard has no pointer position: detail 0.
  placeMenu(issue, r.right - MENU_W, r.bottom + 4, e.detail === 0);
}
function onContextmenu(e, issue) {
  if (followsTask(issue)) return;
  e.preventDefault();
  e.stopPropagation();
  placeMenu(issue, e.clientX, e.clientY, false);
}
const menuItems = computed(() => {
  const issue = menu.value?.issue;
  if (!issue) return [];
  return ISSUE_STATUSES.map((s) => ({
    key: s.value,
    label: `Move to ${s.label}`,
    disabled: s.value === issue.status,
    detail: s.value === issue.status ? 'Here now' : '',
  }));
});
function closeMenu() {
  const issue = menu.value?.issue;
  menu.value = null;
  // Back to the card the menu came from, so the keys carry on from there.
  if (issue) nextTick(() => document.querySelector(`[data-menu-for="${issue.id}"]`)?.focus());
}
function onMenuSelect(status) {
  const issue = menu.value.issue;
  const col = columns.value.find((c) => c.status === status);
  moveTo(issue, col, col.issues.length);
}

// --- Keys -------------------------------------------------------------------

// ↑ ↓ within a column, ← → to the next column with cards, at the same height;
// Shift+F10 or the menu key opens the card's menu, its first choice focused.
function onKeydown(e) {
  const card = e.target.closest('[data-card]');
  if (!card || e.altKey || e.ctrlKey || e.metaKey) return;
  if ((e.shiftKey && e.key === 'F10') || e.key === 'ContextMenu') {
    const button = card.parentElement.querySelector('[data-test=card-menu]');
    if (!button) return;
    e.preventDefault();
    const r = button.getBoundingClientRect();
    placeMenu(props.issues.find((i) => i.id === button.dataset.menuFor), r.right - MENU_W, r.bottom + 4, true);
    return;
  }
  const grid = [...e.currentTarget.querySelectorAll('section')]
    .map((s) => [...s.querySelectorAll('[data-card]')])
    .filter((c) => c.length);
  const c = grid.findIndex((cards) => cards.includes(card));
  const r = grid[c].indexOf(card);
  let target = null;
  if (e.key === 'ArrowDown') target = grid[c][r + 1];
  else if (e.key === 'ArrowUp') target = grid[c][r - 1];
  else if (e.key === 'ArrowRight' && grid[c + 1]) target = grid[c + 1][Math.min(r, grid[c + 1].length - 1)];
  else if (e.key === 'ArrowLeft' && grid[c - 1]) target = grid[c - 1][Math.min(r, grid[c - 1].length - 1)];
  if (!target) return;
  e.preventDefault();
  target.focus();
  target.scrollIntoView?.({ block: 'nearest', inline: 'nearest' });
}
</script>

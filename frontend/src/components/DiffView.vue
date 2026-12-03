<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * A unified diff, drawn unified or side by side, under its +/− counts: one
 * table per file, each hunk under its header. Side by side, each half wraps
 * its lines, so neither is cut off.
 */
import { computed, ref } from 'vue'
import SegmentedControl from './SegmentedControl.vue'
import { parseUnifiedDiff, splitRows } from '../utils/unifiedDiff'
import { shortPath } from '../composables/useToolActivity'

const props = defineProps({
  diff: { type: String, required: true },
  added: { type: Number, default: 0 },
  removed: { type: Number, default: 0 },
})

const MODES = [
  { value: 'unified', label: 'Unified', test: 'diff-unified' },
  { value: 'split', label: 'Split', test: 'diff-split' },
]
const mode = ref('unified')
const files = computed(() => parseUnifiedDiff(props.diff))

const ROW = { '+': 'bg-emerald-50 dark:bg-emerald-500/10', '-': 'bg-red-50 dark:bg-red-500/10', ' ': '' }
const SIGN = { '+': 'text-emerald-700 dark:text-emerald-400', '-': 'text-red-700 dark:text-red-400', ' ': 'text-gray-400 dark:text-zinc-600' }
const rowClass = (line) => (line ? ROW[line.type] : 'bg-gray-50 dark:bg-zinc-900')
</script>

<template>
  <div class="flex flex-col gap-2 min-w-0" data-test="diff-view">
    <div class="flex items-center gap-2">
      <span class="text-[10px] font-semibold text-emerald-700 dark:text-emerald-400" data-test="diff-added">+{{ added }}</span>
      <span class="text-[10px] font-semibold text-red-700 dark:text-red-400" data-test="diff-removed">−{{ removed }}</span>
      <span class="flex-1"></span>
      <SegmentedControl chat v-model="mode" :options="MODES" aria-label="Diff layout" />
    </div>
    <div v-for="(file, f) in files" :key="f" class="border border-gray-200 dark:border-zinc-700 rounded-sm overflow-hidden min-w-0">
      <div class="px-2 py-1 bg-gray-50 dark:bg-zinc-800/80 border-b border-gray-200 dark:border-zinc-700 text-[10px] font-mono text-gray-700 dark:text-zinc-300 truncate" :title="file.path" data-test="diff-file">{{ shortPath(file.path) }}</div>
      <div class="overflow-x-auto custom-scrollbar">
        <table class="w-full text-[10px] font-mono leading-[15px] border-collapse" :class="mode === 'split' ? 'table-fixed' : ''">
          <colgroup v-if="mode === 'split'"><col class="w-8" /><col /><col class="w-8" /><col /></colgroup>
          <tbody v-for="(hunk, h) in file.hunks" :key="h">
            <tr><td colspan="4" class="px-2 py-0.5 text-gray-400 dark:text-zinc-500 bg-gray-50/60 dark:bg-zinc-900/60">{{ hunk.header }}</td></tr>
            <template v-if="mode === 'unified'">
              <tr v-for="(line, i) in hunk.lines" :key="i" :class="rowClass(line)" data-test="diff-line">
                <td class="w-8 px-1 text-right select-none text-gray-400 dark:text-zinc-600">{{ line.old ?? '' }}</td>
                <td class="w-8 px-1 text-right select-none text-gray-400 dark:text-zinc-600">{{ line.new ?? '' }}</td>
                <td class="w-3 select-none" :class="SIGN[line.type]">{{ line.type }}</td>
                <td class="pr-2 whitespace-pre text-gray-800 dark:text-zinc-200">{{ line.text }}</td>
              </tr>
            </template>
            <template v-else>
              <tr v-for="(row, i) in splitRows(hunk.lines)" :key="i" data-test="diff-split-row">
                <td class="w-8 px-1 text-right select-none text-gray-400 dark:text-zinc-600" :class="rowClass(row.left)">{{ row.left?.old ?? '' }}</td>
                <td class="pr-2 whitespace-pre-wrap break-all text-gray-800 dark:text-zinc-200" :class="rowClass(row.left)">{{ row.left?.text ?? '' }}</td>
                <td class="w-8 px-1 text-right select-none text-gray-400 dark:text-zinc-600 border-l border-gray-200 dark:border-zinc-700" :class="rowClass(row.right)">{{ row.right?.new ?? '' }}</td>
                <td class="pr-2 whitespace-pre-wrap break-all text-gray-800 dark:text-zinc-200" :class="rowClass(row.right)">{{ row.right?.text ?? '' }}</td>
              </tr>
            </template>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>

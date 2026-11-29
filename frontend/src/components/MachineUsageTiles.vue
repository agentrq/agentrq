<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * A machine's CPU and memory tiles, drawn the same on the machines list and on
 * Machine Info. Two root tiles, so they drop into whatever grid holds them.
 */
import {
  formatBytes,
  formatPercent,
  memoryUsedPercent,
  nearlyFull,
  cpuHot,
  meterCells,
  METER_CELLS,
} from '../composables/useMachineFormat'

defineProps({
  metrics: { type: Object, required: true },
})

const TILE = 'border border-gray-100 dark:border-zinc-800 rounded-lg p-3 bg-gray-50/60 dark:bg-zinc-800/30'
const TILE_LABEL = 'text-[10px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500'
// A figure is coloured only when the machine is close to its limit.
const CRITICAL = 'text-red-800 dark:text-red-700'
// The charts' palette: gray then black in light, neon in dark.
const METER_FILL = 'bg-gray-500 dark:bg-[#aec477]'
const METER_WARN = 'bg-black dark:bg-[#aec477]'
const METER_EMPTY = 'bg-gray-200 dark:bg-zinc-700'
</script>

<template>
  <div :class="TILE" data-testid="tile-cpu">
    <p :class="TILE_LABEL">CPU</p>
    <p
      class="text-base font-bold tabular-nums"
      :class="nearlyFull(metrics.cpuPercent) ? CRITICAL : 'text-gray-900 dark:text-zinc-100'"
    >
      {{ formatPercent(metrics.cpuPercent) }}
    </p>
    <div class="flex gap-1 mt-1.5" aria-hidden="true">
      <span
        v-for="c in METER_CELLS"
        :key="c"
        class="h-1.5 flex-1 rounded-sm"
        :class="c > meterCells(metrics.cpuPercent) ? METER_EMPTY : cpuHot(metrics.cpuPercent) ? METER_WARN : METER_FILL"
      />
    </div>
  </div>
  <div :class="TILE" data-testid="tile-memory">
    <p :class="TILE_LABEL">Memory</p>
    <p class="text-base font-bold text-gray-900 dark:text-zinc-100 tabular-nums">
      {{ formatBytes(metrics.memAvailable) }}
    </p>
    <!-- The meter first, so it lines up with the CPU meter beside it. -->
    <div class="flex gap-1 mt-1.5" aria-hidden="true">
      <span
        v-for="c in METER_CELLS"
        :key="c"
        class="h-1.5 flex-1 rounded-sm"
        :class="c > meterCells(memoryUsedPercent(metrics))
          ? METER_EMPTY
          : nearlyFull(memoryUsedPercent(metrics)) ? METER_WARN : METER_FILL"
      />
    </div>
    <p class="text-[11px] text-gray-400 dark:text-zinc-500 mt-1">
      free of {{ formatBytes(metrics.memTotal) }}
    </p>
  </div>
</template>

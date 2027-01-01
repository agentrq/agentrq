<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <!-- Bleeds over its card's padding, so the bar is the card's whole bottom edge; a pixel past it, or on a
       screen scaled to 150% a row of the text under it shows below. -->
  <div ref="bar" data-test="sticky-actions"
    class="sticky -bottom-px z-10 mt-auto -mx-4 -mb-4 sm:-mx-8 sm:-mb-8 px-4 sm:px-8 py-3 flex flex-wrap items-center justify-end gap-2 border-t border-gray-100 dark:border-zinc-800 bg-white dark:bg-zinc-900 rounded-b-sm">
    <slot />
  </div>
</template>

<script setup>
/**
 * A form's Cancel and Save, kept in view at the bottom of the page however
 * long the form is. Its card is padded p-4 sm:p-8, which the bar bleeds over.
 */
import { onBeforeUnmount, onMounted, ref } from 'vue'

const bar = ref(null)
let observer = null

// The bar grows by what is said in it, as the reason or a refused save, and must
// not cover the field that has the focus.
function uncover() {
  const field = document.activeElement
  // Not one of this form, such as the tab that opened it: it stays where it is. So does a list gone to, held at its heading.
  if (field.tagName === 'FIELDSET' || !bar.value.parentElement.contains(field) || bar.value.contains(field)) return
  if (field.getBoundingClientRect().bottom > bar.value.getBoundingClientRect().top) field.scrollIntoView({ block: 'center' })
}

onMounted(() => {
  if (!globalThis.ResizeObserver) return
  observer = new ResizeObserver(uncover)
  observer.observe(bar.value)
})
onBeforeUnmount(() => observer?.disconnect())
</script>

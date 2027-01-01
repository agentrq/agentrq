<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Install app, on a computer: the command that installs the native desktop
     app, this computer's own first. -->
<script setup>
import { ref, watch } from 'vue'
import CopyField from './CopyField.vue'
import ModalShell from './ModalShell.vue'
import SegmentedControl from './SegmentedControl.vue'
import { INSTALL_COMMANDS } from '../utils/installPrompt'

const props = defineProps({
  show: Boolean,
  // A key of INSTALL_COMMANDS, or '' where there is no native app.
  os: { type: String, default: '' },
})
const emit = defineEmits(['close'])

const SYSTEMS = [
  { value: 'unix', label: 'macOS / Linux', test: 'install-os-unix' },
  { value: 'windows', label: 'Windows', test: 'install-os-windows' },
]

const picked = ref('unix')
watch(() => props.show, () => { picked.value = props.os || 'unix' }, { immediate: true })
</script>

<template>
  <ModalShell :show="show" large title="Install the desktop app" data-test="install-app" @close="emit('close')">
    <p>AgentRQ for your computer is a fast, native app. Run this in {{ picked === 'windows' ? 'PowerShell' : 'a terminal' }} to install it, and again to update it.</p>
    <SegmentedControl v-model="picked" :options="SYSTEMS" aria-label="Operating system" />
    <CopyField wrap :value="INSTALL_COMMANDS[picked]" label="Install command" copy-label="Copy command"
               input-test="install-command" button-test="install-copy" />
  </ModalShell>
</template>

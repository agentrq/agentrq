<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- What an account's export does not hold, and what to do about each, for
     whoever moves to another server: under Export my data, as part of it can
     only be done while the old server and its machines are there. Kept in step
     with docs/MOVING.md. -->
<template>
  <details class="text-xs text-gray-600 dark:text-zinc-300 max-w-prose" data-test="left-behind">
    <summary class="cursor-pointer font-bold">What does not come along, and what to do about it</summary>
    <div class="mt-2 space-y-3 break-words">
      <div v-for="part in PARTS" :key="part.title" class="space-y-1">
        <p class="font-bold">{{ part.title }}</p>
        <ul class="list-disc pl-4 space-y-1">
          <li v-for="[what, todo] in part.items" :key="what"><span class="font-bold">{{ what }}:</span> {{ todo }}</li>
        </ul>
      </div>
    </div>
  </details>
</template>

<script setup>
const PARTS = [
  {
    title: 'Before you leave the old server',
    items: [
      ['Custom agents of your machines', 'open each machine’s page and write down the id, name and command of every custom agent, the ACP gateway if you set one, and your agents’ keys. They are kept on the machine only, and enrolling it on another server removes them.'],
      ['Attachments and files of Pano docs', 'do not come along yet. The file only lists them, with a link to each where this server has public ones. Keep the file, as a later version may fetch them from it, and keep it private: whoever has it can open those links. Download the ones you need before this server is gone.'],
      ['Teams and their projects', 'are not in this file. Export each team on its own page, and import it there on the new server. One person does it for all.'],
    ],
  },
  {
    title: 'Set up again on the new server',
    items: [
      ['Machines', 'connect each machine to the new server by hand and add its custom agents, then choose machine and agent for each workspace again. Nothing in the file points to a machine.'],
      ['Hooks', 'add them again and enter their inputs. Each gets a new URL and token, so change the address in the service that calls it.'],
      ['Connections', 'connect GitHub, GitLab, Slack, shared websites and browser notifications again, then Git Sync.'],
      ['Allowed tools and Allow all commands', 'turn them on again where you want them. A file never turns them on, but the import names the workspaces that had them.'],
    ],
  },
  {
    title: 'Stays behind',
    items: [
      ['History', 'tool calls, plans, cards in messages, comments on Pano docs, which tasks a doc was linked to, which task waited for which, which person wrote a message, the order you gave tasks by hand, and statistics.'],
    ],
  },
]
</script>

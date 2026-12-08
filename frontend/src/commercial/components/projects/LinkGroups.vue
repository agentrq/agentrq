<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial
-->

<!-- A project's or an issue's links, read and grouped by the task Links
     panel's own rules (useTaskLinks' classifyLink and groupLinks) and drawn
     with its marks: a pull request or run by its number and repository with
     the host's mark, a Pano doc by its title, anything else by its title and
     site. One flat row each, and at its end whoever found it: the agent, or
     the member who added it. A link found in a task's reply names that task
     beside it, and in the tooltip who found it there. A removed link is not drawn. With `removable`,
     each row has a labelled remove button, shown on hover or focus. -->
<template>
  <div class="space-y-3" data-test="link-groups">
    <div v-for="g in groups" :key="g.kind" :data-test="`links-${g.kind}`">
      <h3 class="text-[11px] text-gray-400 dark:text-zinc-500 mb-0.5">{{ g.label }}</h3>
      <ul class="-mx-2">
        <li v-for="l in g.links" :key="l.source.id ?? l.key" data-test="link-row"
            class="group flex items-center h-8 rounded-md hover:bg-gray-100 dark:hover:bg-zinc-800/60 focus-within:bg-gray-100 dark:focus-within:bg-zinc-800/60 min-w-0">
          <component :is="l.to ? 'router-link' : 'a'" v-bind="l.to ? { to: l.to } : { href: l.href, target: '_blank', rel: 'noopener noreferrer' }"
                     :title="l.title || l.href || l.label" data-test="link-target"
                     class="flex-1 flex items-center gap-2 h-full pl-2 min-w-0 text-[13px] rounded-md outline-none">
            <svg v-if="l.mark" class="w-3.5 h-3.5 shrink-0 text-gray-700 dark:text-zinc-300" fill="currentColor" viewBox="0 0 24 24" aria-hidden="true" :data-test="`link-mark-${l.mark}`"><path :d="LINK_MARKS[l.mark]" /></svg>
            <svg v-else-if="l.kind === 'pano'" class="w-3.5 h-3.5 shrink-0 text-gray-500 dark:text-zinc-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" aria-hidden="true" data-test="link-mark-pano"><path transform="rotate(-5 12 12)" stroke-linecap="round" stroke-linejoin="round" d="M5 4h14a1 1 0 0 1 1 1v10l-5 5H5a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1zM20 15h-4a1 1 0 0 0-1 1v4" /></svg>
            <svg v-else class="w-3.5 h-3.5 shrink-0 text-gray-500 dark:text-zinc-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true" data-test="link-mark-link"><path stroke-linecap="round" stroke-linejoin="round" :d="LINK_ICON" /></svg>
            <template v-if="l.number">
              <span class="shrink-0 font-medium tabular-nums text-gray-900 dark:text-zinc-100 [text-box:trim-both_cap_alphabetic]">{{ l.sigil }}{{ l.number }}</span>
              <span v-if="l.title" class="min-w-0 truncate text-gray-700 dark:text-zinc-300 [text-box:trim-both_cap_alphabetic] py-1 -my-1" data-test="link-title">{{ l.title }}</span>
              <span class="shrink-0 text-[12px] text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic]" data-test="link-repo">{{ l.repo }}</span>
            </template>
            <template v-else>
              <span class="min-w-0 truncate text-gray-900 dark:text-zinc-100 [text-box:trim-both_cap_alphabetic] py-1 -my-1" data-test="link-label">{{ l.label }}</span>
              <span v-if="l.site && l.site !== l.label" class="shrink-0 text-[12px] text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic]" data-test="link-site">{{ l.site }}</span>
            </template>
          </component>
          <span v-if="l.fromTask" class="shrink min-w-0 max-w-[40%] truncate pl-2 text-[12px] text-gray-400 dark:text-zinc-500 max-sm:hidden [text-box:trim-both_cap_alphabetic] py-1 -my-1"
                :title="l.foundBy" data-test="link-from">{{ l.fromTask }}</span>
          <button v-if="removable" type="button" :aria-label="`Remove ${l.label || l.title || 'link'}`" data-test="link-remove"
                  class="shrink-0 w-6 h-6 flex items-center justify-center rounded text-gray-400 dark:text-zinc-500 hover:text-gray-800 dark:hover:text-zinc-100 opacity-0 group-hover:opacity-100 focus-visible:opacity-100 pointer-coarse:opacity-100 outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25"
                  @click="emit('remove', l.source)">
            <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" /></svg>
          </button>
          <!-- Last, so whoever found it sits on the column's edge, as a workspace's owner does beside it. -->
          <span class="shrink-0 w-6 mr-2 flex items-center justify-end" :title="l.foundBy || null" :aria-label="l.foundBy || null" :role="l.foundBy ? 'img' : null" data-test="link-by">
            <AgentIcon v-if="l.agent" :name="l.agent" />
            <OwnerAvatar v-else-if="l.addedBy" :owner="l.addedBy" size="sm" title="" />
          </span>
        </li>
      </ul>
    </div>
    <p v-if="!groups.length" class="text-[12px] text-gray-500 dark:text-zinc-400" data-test="links-empty">{{ empty }}</p>
  </div>
</template>

<script setup>
import { computed, ref } from 'vue';
import AgentIcon from '../../../components/AgentIcon.vue';
import OwnerAvatar from '../../../components/OwnerAvatar.vue';
import { serverOrigin } from '../../api';
import { LINK_ICON, LINK_MARKS, classifyLink, groupLinks } from '../../../composables/useTaskLinks';
import { agentLabel } from '../../utils/projects';
import { withTeam } from '../../../composables/useTeamMode';

const props = defineProps({
  // [{ id, kind: 'pano' | 'url', url, targetId, title, removedAt, agent, workspace, addedBy,
  // found, fromTask }], as linkItems reads the server's: found for a link read
  // from a task's reply, fromTask that task's title while it works on the issue.
  links: { type: Array, default: () => [] },
  // The team whose pages a Pano link opens under; '' for Me.
  teamId: { type: String, default: '' },
  removable: Boolean,
  empty: { type: String, default: 'No links yet.' },
});
const emit = defineEmits(['remove']);

// A link to this server makes a task or Pano link. In the desktop app the
// page's own origin is `app://`, so the server is asked for its address, as
// the task Links panel does.
const origin = ref(window.location.origin);
Promise.resolve()
  .then(() => serverOrigin())
  .then((o) => { origin.value = o; })
  .catch(() => {});

// "Found by Claude Code in Backend, in the task “Fix login”"; "Added by Ada".
function foundBy(l) {
  const task = l.fromTask ? `the task “${l.fromTask}”` : 'a task';
  const who = l.addedBy ? l.addedBy.name || l.addedBy.email : '';
  if (l.agent) return `Found by ${agentLabel(l.agent)}${l.workspace ? ` in ${l.workspace}` : ''}${l.found ? `, in ${task}` : ''}`;
  if (l.found) return `Found in ${task}${who ? ` of ${who}` : ''}`;
  return who ? `Added by ${who}` : '';
}

function read(l) {
  const by = { agent: l.agent, addedBy: l.addedBy, foundBy: foundBy(l), fromTask: l.fromTask || '', source: l };
  if (l.kind === 'pano') {
    return { kind: 'pano', key: `pano ${l.targetId}`, to: withTeam(`/pano/${l.targetId}`, props.teamId), label: l.title || l.targetId, ...by };
  }
  const found = classifyLink({ href: l.url, text: l.title || '' }, origin.value);
  if (!found) return null;
  const to = found.to ? withTeam(found.to, props.teamId) : undefined;
  // A numbered link shows its number and repository, and its title beside
  // them, unless the title only says them again ("agentrq#1758").
  const says = found.number && (l.title || '').endsWith(`${found.sigil}${found.number}`);
  return { ...found, to, title: found.number && !says ? l.title : '', key: `${found.kind} ${found.key}`, ...by };
}

const groups = computed(() => groupLinks(props.links.filter((l) => !l.removedAt).map(read).filter(Boolean)).groups);
</script>

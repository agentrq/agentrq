<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * One attachment, previewed in full screen, with Download, Open in browser,
 * Copy link and Close. Draws nothing while `attachment` is null; Escape closes it.
 */
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { downloadAttachment, isHtmlFile, isInlineImage, mediaKind, textFileKind } from '../composables/useAttachmentDownload'
import { useEscapeKey } from '../composables/useEscapeKey'
import { useToasts } from '../composables/useToasts'
import { recordUiAction } from '../composables/useUiTelemetry'
import { writeClipboard } from '../composables/useMarkdownLinks'
import { apiFetch, TELEMETRY_UI_COPY_LINK } from '../api'
import { usePlatformStore } from '../stores/platformStore'
import HtmlPageFrame from './HtmlPageFrame.vue'
import TextFile from './TextFile.vue'
import CopiedIcon from './CopiedIcon.vue'

const props = defineProps({
  attachment: { type: Object, default: null },
  // The signed-in route to the file's bytes.
  src: { type: String, default: '' },
  // The file's public link, '' when it has none.
  publicLink: { type: String, default: '' },
})
const emit = defineEmits(['close'])

const route = useRoute()
const { notifyError } = useToasts()
const copied = ref('')

const platformStore = usePlatformStore()

useEscapeKey(() => {
  if (!props.attachment) return false
  emit('close')
})

// A file can be gone from storage: deleting a schedule once took its runs'.
const gone = ref(false)

const textKind = computed(() => textFileKind(props.attachment))
// Said by the preview, which reads the file: such a file is only named.
const tooLarge = ref(false)
const media = computed(() => mediaKind(props.attachment))
// A video or audio format this browser does not play: such a file is only named.
const unplayable = ref(false)

// The headers alone say it: the file itself is not read a second time.
async function checkGone() {
  const att = props.attachment
  const res = await apiFetch(props.src, { method: 'HEAD' }).catch(() => null)
  if (res?.status === 404 && att === props.attachment) gone.value = true
}

async function cannotPlay() {
  const att = props.attachment
  await checkGone()
  if (att === props.attachment) unplayable.value = true
}

// A frame says nothing when its file is not there, and a page only that it
// could not load, so it is asked first.
watch(() => props.attachment, (att) => {
  gone.value = false
  tooLarge.value = false
  unplayable.value = false
  if (att && (media.value === 'pdf' || isHtmlFile(att) || textKind.value)) checkGone()
}, { immediate: true })

// The file is read whole before it is saved, which takes a while for a large
// one: the button says so, and a second click waits for the first.
const downloading = ref(false)

async function download() {
  if (downloading.value) return
  downloading.value = true
  try {
    const att = props.attachment
    const saved = await downloadAttachment(att, { source: props.src, fallback: props.publicLink || props.src })
    // Another file may be open by now.
    if (saved === null && att === props.attachment) gone.value = true
  } finally {
    downloading.value = false
  }
}

async function copyLink() {
  const id = props.attachment.id
  try {
    await writeClipboard(props.publicLink, { bridge: window.agentrq?.clipboard, clipboard: navigator.clipboard })
  } catch {
    notifyError('Could not copy to the clipboard.')
    return
  }
  recordUiAction(TELEMETRY_UI_COPY_LINK, route)
  copied.value = id
  setTimeout(() => { if (copied.value === id) copied.value = '' }, 1500)
}
</script>

<template>
  <div v-if="attachment" data-test="preview-panel" class="fixed inset-0 z-[110] flex flex-col bg-black pb-[env(safe-area-inset-bottom)]"
       :class="platformStore.isMacDesktop ? 'pt-10' : 'pt-[env(safe-area-inset-top)]'">
    <!-- The padding keeps clear of a phone's notch, and of the Mac app's title bar, which is drawn over the page. -->
    <div class="flex-1 min-h-0 w-full overflow-hidden flex items-center justify-center">
      <p v-if="gone" role="alert" class="p-8 text-sm font-bold text-white">File no longer available</p>
      <img v-else-if="isInlineImage(attachment)" :src="src" class="w-full h-full object-scale-down" @error="checkGone()" />
      <!-- Before the video: browsers send a TypeScript file as one. -->
      <TextFile v-else-if="textKind && !tooLarge" :key="src" :src="src" :kind="textKind" :workspace-id="route.params.id" class="w-full h-full" @too-large="tooLarge = true" />
      <video v-else-if="media === 'video' && !unplayable" controls autoplay playsinline :src="src" class="w-full h-full" @error="cannotPlay()" />
      <div v-else-if="media === 'audio' && !unplayable" class="p-16 flex flex-col items-center gap-6">
        <div class="w-20 h-20 rounded-full bg-gray-900 dark:bg-white flex items-center justify-center shadow-lg">
          <svg class="w-10 h-10 text-white" fill="currentColor" viewBox="0 0 24 24"><path d="M8 5v14l11-7z"/></svg>
        </div>
        <audio controls autoplay :src="src" class="w-[min(400px,70vw)]" @error="cannotPlay()" />
      </div>
      <HtmlPageFrame v-else-if="isHtmlFile(attachment)" :key="src" :src="src" class="w-full h-full" />
      <iframe v-else-if="media === 'pdf'" :src="src" class="w-full h-full" frameborder="0"></iframe>
      <div v-else class="p-8 @min-[40rem]:p-20 flex flex-col items-center gap-4 min-w-0">
        <svg class="w-24 h-24 text-white/20" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1"><path d="M7 21h10a2 2 0 002-2V9.414a1 1 0 00-.293-.707l-5.414-5.414A1 1 0 0012.586 3H7a2 2 0 00-2 2v14a2 2 0 002 2z" /></svg>
        <p class="text-white font-bold text-sm text-center break-all">{{ attachment.filename }}</p>
      </div>
    </div>
    <div class="shrink-0 w-full flex items-center justify-center gap-3 @min-[40rem]:gap-4 px-4 @min-[40rem]:px-6 py-3 bg-zinc-900 border-t border-zinc-800">
      <div class="flex flex-col min-w-0">
        <p class="text-xs font-semibold text-white truncate @min-[40rem]:max-w-[250px]" :title="attachment.filename">{{ attachment.filename }}</p>
        <p class="text-[9px] font-semibold text-zinc-400 truncate">{{ attachment.mimeType }}</p>
      </div>
      <div class="w-px h-8 bg-zinc-700 shrink-0"></div>
      <!-- Icons alone until the labels fit beside a long name, which they would squeeze to nothing. -->
      <!-- The public link when there is one; previews above stay on the signed-in
           route, which the desktop app's CSP allows and the attachment cache serves.
           A click saves from that route instead, so the file keeps its name and type. -->
      <a :href="publicLink || src" :download="attachment.filename"
         :target="publicLink ? '_blank' : undefined" :rel="publicLink ? 'noopener noreferrer' : undefined" @click.prevent="download"
         :title="downloading ? 'Downloading…' : 'Download'" aria-label="Download" :aria-busy="downloading"
         class="shrink-0 flex items-center justify-center gap-2 @min-[56rem]:min-w-[8.5rem] px-3 @min-[56rem]:px-4 py-2 rounded-sm bg-white text-black text-[10px] font-semibold hover:bg-gray-100 transition-all"
         :class="{ 'cursor-wait': downloading }">
        <svg v-if="downloading" class="w-4 h-4 animate-spin" viewBox="0 0 24 24" fill="none" stroke="currentColor" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 12a8 8 0 018-8v8H4z" /></svg>
        <svg v-else class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path d="M4 16v1a2 2 0 002 2h12a2 2 0 002-2v-1m-4-4l-4 4m0 0l-4-4m4 4V4"></path></svg>
        <span class="hidden @min-[56rem]:inline">{{ downloading ? 'Downloading…' : 'Download' }}</span>
      </a>
      <!-- The public link, never the signed-in route: in the desktop app that route is
           on app:// and would open in-app, not in the browser. -->
      <a v-if="publicLink" :href="publicLink" target="_blank" rel="noopener noreferrer"
         title="Open in browser" aria-label="Open in browser"
         class="shrink-0 flex items-center justify-center gap-2 px-3 @min-[56rem]:px-4 py-2 rounded-sm border border-zinc-700 text-white text-[10px] font-semibold hover:bg-zinc-800 transition-all">
        <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M10 6H6a2 2 0 00-2 2v10a2 2 0 002 2h10a2 2 0 002-2v-4M14 4h6m0 0v6m0-6L10 14"/></svg>
        <span class="hidden @min-[56rem]:inline">Open in browser</span>
      </a>
      <!-- Only a public link is worth sharing: the signed-in route opens for nobody else. -->
      <button v-if="publicLink" type="button" @click="copyLink"
              :title="copied === attachment.id ? 'Copied' : 'Copy link'" :aria-label="copied === attachment.id ? 'Copied' : 'Copy link'"
              class="shrink-0 flex items-center justify-center gap-2 @min-[56rem]:min-w-[7.5rem] px-3 @min-[56rem]:px-4 py-2 rounded-sm border border-zinc-700 text-white text-[10px] font-semibold hover:bg-zinc-800 transition-all">
        <svg v-if="copied !== attachment.id" class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M13.828 10.172a4 4 0 00-5.656 0l-4 4a4 4 0 105.656 5.656l1.102-1.101m-.758-4.899a4 4 0 005.656 0l4-4a4 4 0 00-5.656-5.656l-1.1 1.1"/></svg>
        <CopiedIcon v-else class="w-4 h-4" />
        <span class="hidden @min-[56rem]:inline">{{ copied === attachment.id ? 'Copied' : 'Copy link' }}</span>
      </button>
      <button type="button" @click="emit('close')" title="Close (Esc)" aria-label="Close"
              class="shrink-0 flex items-center justify-center gap-2 px-3 @min-[56rem]:px-4 py-2 rounded-sm border border-zinc-700 text-white text-[10px] font-semibold hover:bg-zinc-800 transition-all">
        <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M6 18L18 6M6 6l12 12" /></svg>
        <span class="hidden @min-[56rem]:inline">Close</span>
      </button>
    </div>
  </div>
</template>

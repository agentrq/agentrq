// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Saves an attachment under its own filename and type.
 *
 * A plain `<a download>` names the file only when the link is same-origin. The
 * public `/storage/` link often is not, and in the desktop app no server URL is
 * — the renderer lives on `app://` — so the file came down under its storage id
 * with whatever type the server guessed. The bytes are therefore fetched from
 * the signed-in route, which is same-origin everywhere, and saved from a Blob
 * typed with the attachment's `mimeType`.
 *
 * If the fetch fails, the link is followed as before: a file under the wrong
 * name is better than no file.
 */

/**
 * The image types the server sends as images. Any other, SVG included, comes
 * as a download (so no script in it runs on the app's origin), and an <img>
 * of it would show broken.
 */
const INLINE_IMAGES = new Set(['image/png', 'image/jpeg', 'image/gif', 'image/webp', 'image/bmp', 'image/avif'])

// The server's mediaTypes (service/storage/public.go) is the same list.
const MEDIA_TYPES = new Map(Object.entries({
  png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', gif: 'image/gif', webp: 'image/webp', bmp: 'image/bmp', avif: 'image/avif',
  mp3: 'audio/mpeg', m4a: 'audio/mp4', aac: 'audio/aac', wav: 'audio/wav', flac: 'audio/flac', ogg: 'audio/ogg', oga: 'audio/ogg', opus: 'audio/ogg', weba: 'audio/webm',
  mp4: 'video/mp4', m4v: 'video/mp4', mov: 'video/quicktime', webm: 'video/webm', ogv: 'video/ogg',
  pdf: 'application/pdf',
}))

/** An attachment's type or, sent without one, the media type its name says. */
const typeOf = (att) => {
  const type = String(att?.mimeType || '').trim().toLowerCase()
  if (type && type !== 'application/octet-stream') return type
  const [, ending] = /\.(\w+)$/.exec(att?.filename || '') ?? []
  return MEDIA_TYPES.get(ending?.toLowerCase()) ?? type
}

/** Whether an attachment is drawn as an image rather than offered as a file. */
export const isInlineImage = (att) => INLINE_IMAGES.has(typeOf(att))

/** What plays or shows an attachment, 'video', 'audio' or 'pdf'; '' when it is none of them. */
export const mediaKind = (att) => /^(?:(video|audio)\/|application\/(pdf))/.exec(typeOf(att))?.slice(1).find(Boolean) ?? ''

/** Whether an attachment is a web page, by its type or, sent without one, its name. */
export const isHtmlFile = (att) => {
  const type = String(att?.mimeType || '').split(';')[0].trim().toLowerCase()
  return type === 'text/html' || ((!type || type === 'application/octet-stream') && /\.html?$/i.test(att?.filename || ''))
}

/** Any text file but markdown is previewed under this size, in bytes. */
export const MAX_PREVIEW_BYTES = 64 * 1024

const TEXT_KINDS = new Map([
  ['text/markdown', 'markdown'],
  ['text/x-markdown', 'markdown'],
  ['text/csv', 'csv'],
  ['text/plain', 'text'],
  ['application/json', 'json'],
  ['text/json', 'json'],
  // Never source to read: a page has its own preview, and RTF is a document.
  ['text/html', ''],
  ['text/rtf', ''],
])
// Any other text type, and the application/ ones that are text.
const CODE_TYPE = /^(text\/.+|application\/(.+\+(json|xml|yaml)|(x-)?(yaml|toml|sh|shellscript|python|python-code|perl|ruby|php|httpd-php|javascript|typescript|sql|ndjson)|xml|graphql))$/
// Types that leave it to the name. Windows with Excel sends a CSV as Excel's,
// and browsers send TypeScript as MPEG video, which shares its .ts.
const UNTOLD_TYPES = new Set(['', 'text/plain', 'application/octet-stream', 'application/vnd.ms-excel', 'video/mp2t'])
const CODE_EXTENSIONS = [
  'ya?ml|toml|ini|cfg|conf|config|properties|env|lock|xml|xsd|plist|jsonc|json5|jsonl|ndjson|tf|tfvars|hcl|nix',
  'sh|bash|zsh|fish|ps1|bat|cmd|py|pyi|rb|pl|pm|php|lua|r|jl|go|mod|sum|rs|c|h|cc|cpp|cxx|hh|hpp|cs|fs|m|mm|swift|zig',
  'java|kt|kts|scala|groovy|gradle|clj|cljs|ex|exs|erl|hs|ml|mli|dart|sol|asm|s',
  '[cm]?jsx?|[cm]?tsx?|vue|svelte|astro|css|scss|sass|less|sql|graphql|gql|proto|diff|patch|tex|rst|adoc|tsv|cmake|mk',
].join('|')
const NAMED_KINDS = [
  [/\.(md|markdown)$/i, 'markdown'],
  [/\.csv$/i, 'csv'],
  [/\.(txt|log)$/i, 'text'],
  [/\.json$/i, 'json'],
  [new RegExp(`\\.(${CODE_EXTENSIONS})$`, 'i'), 'code'],
  // Known by the whole name, with or without an ending of their own: Dockerfile.dev, .env.local.
  [/^((docker|container|make|gem|rake|proc|jenkins|vagrant|brew)file|\.env)(\.[\w-]+)?$/i, 'code'],
  [/^\.(git(ignore|attributes|modules)|dockerignore|npmrc|editorconfig|bashrc|zshrc|profile)$/i, 'code'],
]

/**
 * The kind of text file an attachment is previewed as, 'markdown', 'csv',
 * 'json', 'code' or 'text', by its type or, sent as plain text or without
 * one, its name; '' when it is none of them.
 */
export const textFileKind = (att) => {
  const type = String(att?.mimeType || '').split(';')[0].trim().toLowerCase()
  const named = UNTOLD_TYPES.has(type) && NAMED_KINDS.find(([name]) => name.test(att?.filename || ''))
  if (named) return named[1]
  return TEXT_KINDS.get(type) ?? (CODE_TYPE.test(type) ? 'code' : '')
}

/** Long enough for the browser to start reading the blob before it goes. */
export const REVOKE_DELAY_MS = 40_000

/**
 * @param {object} att                  the attachment: `{ id, filename, mimeType }`
 * @param {object} links
 * @param {string} links.source          same-origin URL to read the bytes from
 * @param {string} links.fallback        URL to follow when that read fails
 * @param {object} [deps]
 * @returns {Promise<boolean|null>} whether the named, typed copy was saved;
 *   null when the server no longer has the file, and nothing is followed
 */
export async function downloadAttachment(att, { source, fallback }, deps = {}) {
  const {
    fetchImpl = (input) => fetch(input),
    doc = document,
    urls = URL,
    schedule = setTimeout,
  } = deps

  let objectUrl = null
  try {
    const res = await fetchImpl(source)
    if (res.status === 404) return null
    if (!res.ok) throw new Error(`attachment fetch failed: ${res.status}`)
    const bytes = await res.blob()
    const type = att.mimeType || bytes.type || 'application/octet-stream'
    objectUrl = urls.createObjectURL(new Blob([bytes], { type }))
  } catch {
    // Followed below instead.
  }

  const a = doc.createElement('a')
  a.href = objectUrl || fallback
  a.download = att.filename || att.id
  // A public link opens in a tab of its own, as the button's link does.
  if (!objectUrl && fallback !== source) {
    a.target = '_blank'
    a.rel = 'noopener noreferrer'
  }
  doc.body.appendChild(a)
  a.click()
  a.remove()

  if (objectUrl) schedule(() => urls.revokeObjectURL(objectUrl), REVOKE_DELAY_MS)
  return Boolean(objectUrl)
}

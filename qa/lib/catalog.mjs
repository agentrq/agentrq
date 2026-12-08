// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// A hooks catalog for the run, laid out as the real one is: an index, a
// hook.json beside its icon, and a release holding the module and its
// SHA-256. Its one hook is this repository's sentry hook, built here, with a
// hook.json made from the module's own manifest, so an install passes every
// check the server makes. Nothing reaches GitHub.

import { createHash } from 'node:crypto'
import { execFileSync } from 'node:child_process'
import { closeSync, existsSync, mkdtempSync, openSync, readFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { WASI } from 'node:wasi'

const repo = join(dirname(fileURLToPath(import.meta.url)), '..', '..')
const port = Number(process.env.QA_CATALOG_PORT || 3913)
const NAME = 'sentry'
const wasm = join(repo, 'wasm-hooks', 'dist', `${NAME}.wasm`)

if (!existsSync(wasm)) execFileSync('make', ['wasm-hooks'], { cwd: repo, stdio: 'ignore' })
const module = readFileSync(wasm)

// The module prints its manifest when run with "manifest".
async function manifestOf(bytes) {
  const out = join(mkdtempSync(join(tmpdir(), 'agentrq-qa-catalog-')), 'manifest.json')
  const fd = openSync(out, 'w')
  const wasi = new WASI({ version: 'preview1', args: [NAME, 'manifest'], env: {}, stdout: fd, returnOnExit: true })
  const { instance } = await WebAssembly.instantiate(bytes, wasi.getImportObject())
  wasi.start(instance)
  closeSync(fd)
  return JSON.parse(readFileSync(out, 'utf8'))
}

const manifest = await manifestOf(module)
const hookJSON = {
  ...manifest,
  icon: 'icon.svg',
  group: 'Observability',
  category: 'Error tracking',
  setup: {
    vendor: 'Sentry',
    docs: 'https://docs.sentry.io/organization/integrations/integration-platform/webhooks/',
    steps: [
      { text: 'In Sentry, open **Settings › Developer Settings** and create an internal integration.' },
      { text: 'Set its **Webhook URL** to this registration\'s URL.', copy: '{{url}}' },
      { text: 'Turn on the alerts it should send.', events: ['issue', 'event_alert'] },
    ],
  },
}
const tag = `${NAME}-v${manifest.version}`
const files = {
  '/o/r/main/mesher-hooks.json': JSON.stringify({ manifestVersion: 1, hooks: [{ manifest: `hooks/${NAME}/hook.json` }] }),
  [`/o/r/main/hooks/${NAME}/hook.json`]: JSON.stringify(hookJSON),
  [`/o/r/main/hooks/${NAME}/icon.svg`]: readFileSync(join(repo, 'wasm-hooks', NAME, 'icon.svg')),
  [`/releases/${tag}/${NAME}.wasm`]: module,
  [`/releases/${tag}/${NAME}.wasm.sha256`]: `${createHash('sha256').update(module).digest('hex')}  ${NAME}.wasm\n`,
}

createServer((req, res) => {
  const body = files[new URL(req.url, 'http://x').pathname]
  res.writeHead(body === undefined ? 404 : 200)
  res.end(body)
}).listen(port, () => console.log(`qa catalog on http://localhost:${port}/o/r/main/mesher-hooks.json`))

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// vite-plugin-pwa writes the worker's address into its registration code from
// vite's `base`. That is '' here, so the address is relative, and on
// /tasks/active the browser asks for /tasks/sw.js. `base` cannot be '/': under
// the server's base path, assets and lazy pages would be asked for at the
// root. So the address starts with the base path the server injects.

const BASE_PATH = 'String(window.__AGENTRQ_BASE_PATH__ || "").replace(/\\/$/, "")'
const SCRIPT = '"./sw.js"'
const SCOPE = 'scope: "./"'

export function serviceWorkerAddress() {
  return {
    name: 'agentrq:service-worker-address',
    // The dev server registers no worker.
    apply: 'build',
    transform(code, id) {
      if (!id.endsWith('virtual:pwa-register/vue')) return null
      if (!code.includes(SCRIPT) || !code.includes(SCOPE)) {
        this.error('vite-plugin-pwa no longer writes the registration code serviceWorker.vite.js rewrites')
      }
      return {
        code: code
          .replaceAll(SCRIPT, () => `${BASE_PATH} + "/sw.js"`)
          .replace(SCOPE, () => `scope: ${BASE_PATH} + "/"`),
        map: null,
      }
    },
  }
}

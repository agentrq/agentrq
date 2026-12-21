// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { defineConfig } from '@playwright/test'
import { generateKeyPairSync } from 'node:crypto'
import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { apiPort, githubAppSlug, jwtSecret, metricsToken, rootToken, webPort } from './lib/settings.js'

// The suite runs its own backend and frontend, on ports of their own, so it
// never talks to (or kills) the dev server somebody is already using on
// 3000/5173. Each run starts from an empty SQLite database in a temp folder.
const repo = resolve(import.meta.dirname, '..')
// Kept in the environment, so the test workers, which load this file again,
// get the same folder rather than a new one (lib/users.js writes to it).
const dataDir = process.env.QA_DATA_DIR ||= mkdtempSync(join(tmpdir(), 'agentrq-qa-'))

// A host without Chromium's system libraries can point at a folder holding
// them. It is given to the browser alone: set for the whole run, it would
// shadow the libraries Go and Node load too.
// The servers' own logs, shown only when asked for: the backend logs every
// request, which buries the test report.
const serverLogs = process.env.QA_SERVER_LOGS ? 'pipe' : 'ignore'

const browserEnv = process.env.QA_BROWSER_LIBRARY_PATH
  ? { ...process.env, LD_LIBRARY_PATH: process.env.QA_BROWSER_LIBRARY_PATH }
  : undefined

export default defineConfig({
  // Core's specs are in tests/; an add-on in this repository keeps its own
  // in backend/addons/<name>/qa/, importing lib/ from here, so the add-on's
  // folder carries them wherever it goes. The walk from the repository's
  // root skips what git ignores (node_modules, builds).
  testDir: repo,
  testMatch: ['qa/tests/*.spec.js', 'backend/addons/*/qa/*.spec.js'],
  respectGitIgnore: true,
  // The server limits how fast one user may create workspaces and tasks, and
  // every test signs in as the same root user, so the tests take turns.
  workers: 1,
  fullyParallel: false,
  timeout: 120_000,
  expect: { timeout: 15_000 },
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  use: {
    baseURL: `http://localhost:${webPort}`,
    viewport: { width: 1400, height: 900 },
    // The app marks elements for tests with data-test, as its own unit tests do.
    testIdAttribute: 'data-test',
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    launchOptions: browserEnv ? { env: browserEnv } : {},
  },
  webServer: [
    {
      name: 'backend',
      // The server reads its config relative to its working directory.
      // QA_BACKEND_CMD runs a prebuilt server instead (the Postgres rig).
      // lib/backend.mjs builds and runs it, and restarts it when a test asks.
      command: `node ${JSON.stringify(join(repo, 'qa/lib/backend.mjs'))}`,
      cwd: join(repo, 'backend/cmd/server'),
      url: `http://localhost:${apiPort}/api/v1/auth/user`,
      // Unauthenticated, /auth/user answers 401, which Playwright counts as up.
      reuseExistingServer: !process.env.CI,
      timeout: 300_000,
      stdout: 'ignore',
      stderr: serverLogs,
      env: {
        ...process.env,
        PORT: String(apiPort),
        AGENTRQ_AUTH_ROOT_LOGIN_ENABLED: 'true',
        AGENTRQ_AUTH_ROOT_ACCESS_TOKEN: rootToken,
        AGENTRQ_PROMETHEUS_ENABLED: 'true',
        AGENTRQ_PROMETHEUS_TOKEN: metricsToken,
        // The server refuses to start without one; this one signs only the
        // run's own throwaway sessions.
        AGENTRQ_AUTH_JWT_SECRET: jwtSecret,
        AGENTRQ_SQLITE_DSN: join(dataDir, 'agentrq.db'),
        AGENTRQ_STORAGE_DIR: dataDir,
        AGENTRQ_RATELIMIT_ENABLED: 'false',
        AGENTRQ_DDOS_ENABLED: 'false',
        // Chosen, so the admin pages open without the setup step;
        // license.spec.js clears it to walk that step.
        AGENTRQ_LICENSE_EDITION: 'agplv3',
        // Teams is an add-on, off by default; the team specs need it on.
        AGENTRQ_TEAMS_ENABLED: 'true',
        // Low, so teams.spec.js reaches a team's daily invitation cap.
        AGENTRQ_TEAMS_MAX_INVITES_PER_DAY: '2',
        // The admin sign-in allows one try per client every ten minutes; each
        // test names a client of its own with X-Real-IP, believed from here.
        AGENTRQ_TRUSTED_PROXIES: '127.0.0.1,::1',
        // A GitHub App the server offers private skill imports through. No
        // install reaches GitHub in a run: github-connect.spec.js stops at
        // the link to it, and at the return that is not the account's.
        AGENTRQ_GITHUB_APP_ENABLED: 'true',
        AGENTRQ_GITHUB_APP_ID: '1',
        AGENTRQ_GITHUB_APP_SLUG: githubAppSlug,
        AGENTRQ_GITHUB_APP_CLIENT_ID: 'Iv1.agentrqqa',
        AGENTRQ_GITHUB_APP_CLIENT_SECRET: 'agentrq-qa-github-secret',
        // Its lines break as a pasted key's do: the server must take it.
        AGENTRQ_GITHUB_APP_PRIVATE_KEY: generateKeyPairSync('rsa', {
          modulusLength: 2048,
          privateKeyEncoding: { type: 'pkcs1', format: 'pem' },
          publicKeyEncoding: { type: 'spki', format: 'pem' },
        }).privateKey,
        // Public file links are made from it, so they point at this server.
        AGENTRQ_BASE_URL: `http://localhost:${apiPort}`,
        // QA_POSTGRES_HOST runs the server on Postgres instead of SQLite.
        ...(process.env.QA_POSTGRES_HOST
          ? { AGENTRQ_SQLITE_ENABLED: 'false', AGENTRQ_POSTGRES_ENABLED: 'true', AGENTRQ_POSTGRES_HOST: process.env.QA_POSTGRES_HOST }
          : {}),
      },
    },
    {
      name: 'frontend',
      command: `npx vite --port ${webPort} --strictPort`,
      cwd: join(repo, 'frontend'),
      url: `http://localhost:${webPort}`,
      reuseExistingServer: !process.env.CI,
      timeout: 120_000,
      stdout: 'ignore',
      stderr: serverLogs,
      env: { ...process.env, AGENTRQ_DEV_API_TARGET: `http://localhost:${apiPort}` },
    },
  ],
})

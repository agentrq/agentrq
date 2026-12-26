// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { randomBytes } from 'node:crypto'

// Read by the Playwright config, which starts the servers, and by the tests,
// which sign in to them, so both always agree.
export const apiPort = Number(process.env.QA_API_PORT || 3911)
export const webPort = Number(process.env.QA_WEB_PORT || 5912)
// The run's own, as the server takes no default. Kept in the environment, so the
// test workers, which load this file again, get the same one.
export const rootToken = (process.env.QA_ROOT_TOKEN ||= randomBytes(24).toString('hex'))
export const metricsToken = '0123456789abcdef0123456789abcdef'
// The run's database and files. Set once, by the config, so the test workers
// it starts read the same folder.
export const dataDir = process.env.QA_DATA_DIR || ''
// What the run's server signs sessions with, made for the run as the root token
// is. A QA_DATA_DIR kept from an earlier run holds that run's: give it again.
export const jwtSecret = (process.env.AGENTRQ_AUTH_JWT_SECRET ||= randomBytes(32).toString('hex'))
// What the run's server encrypts with, made and kept as the session secret is.
export const encryptionKey = (process.env.AGENTRQ_SECRETS_ENCRYPTION_KEY ||= randomBytes(16).toString('hex'))
// The name of the run's GitHub App, in its github.com/apps/<slug> link.
export const githubAppSlug = 'agentrq-qa'

#!/usr/bin/env node
// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

import { createRequire } from 'node:module'

import { main } from '../src/launcher.js'

// The release key is written into package.json when the package is published,
// from the secret the binaries are built with.
const { agentrq } = createRequire(import.meta.url)('../package.json')

process.exitCode = await main({ argv: process.argv.slice(2), key: agentrq?.releaseKey })

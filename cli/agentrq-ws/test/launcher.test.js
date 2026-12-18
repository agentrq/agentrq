// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import * as fs from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'

import { MANIFEST_URL, binaryPath, cacheDir, install, main, platformName } from '../src/launcher.js'
import { keys, signed } from './release.js'

const BUILD = Buffer.from('#!/bin/sh\necho a build\n')
const sha = (bytes) => createHash('sha256').update(bytes).digest('hex')

/** A release: its manifest signed with a key of its own, and the build. */
function release({ size = BUILD.length, digest = sha(BUILD), bytes = BUILD } = {}) {
  const { privateKey, hex } = keys()
  const manifest = signed(
    { version: '2.0.0', artifacts: { 'linux/amd64': { url: 'https://dl.test/agentrq-ws_linux_amd64', sha256: digest, size } } },
    privateKey,
  )
  const responses = {
    [MANIFEST_URL]: { ok: true, status: 200, json: async () => manifest },
    'https://dl.test/agentrq-ws_linux_amd64': { ok: true, status: 200, arrayBuffer: async () => bytes },
  }
  const fetched = []
  const fetchFn = async (url) => {
    fetched.push(url)
    return responses[url]
  }
  return { hex, fetchFn, fetched, responses }
}

function tempDir(t) {
  const dir = fs.mkdtempSync(join(tmpdir(), 'agentrq-ws-launcher-'))
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }))
  return dir
}

function recorder() {
  const lines = []
  return { lines, write: (line) => lines.push(line) }
}

test('names this machine the way release builds are named', () => {
  assert.equal(platformName('linux', 'x64'), 'linux/amd64')
  assert.equal(platformName('darwin', 'arm64'), 'darwin/arm64')
  assert.equal(platformName('win32', 'arm64'), 'windows/arm64')
  assert.equal(platformName('freebsd', 'x64'), null)
  assert.equal(platformName('linux', 'ia32'), null)
})

// The same folder the binary keeps its update check in, platform by platform.
test('installs into the binary’s own cache folder', () => {
  assert.equal(cacheDir({ XDG_CACHE_HOME: '/xdg', HOME: '/h' }, 'darwin'), join('/xdg', 'agentrq-ws'))
  assert.equal(cacheDir({ XDG_CACHE_HOME: '', HOME: '/h' }, 'linux'), join('/h', '.cache', 'agentrq-ws'))
  assert.equal(cacheDir({ HOME: '/h' }, 'darwin'), join('/h', 'Library', 'Caches', 'agentrq-ws'))
  assert.equal(cacheDir({ LOCALAPPDATA: 'C:\\L', HOME: '/h' }, 'win32'), join('C:\\L', 'agentrq-ws'))
  assert.equal(cacheDir({ HOME: '/h' }, 'win32'), null)
  assert.equal(cacheDir({}, 'darwin'), null)
  assert.equal(cacheDir({}, 'linux'), null)
  assert.equal(binaryPath('/c', 'win32'), join('/c', 'bin', 'agentrq-ws.exe'))
  assert.equal(binaryPath('/c', 'linux'), join('/c', 'bin', 'agentrq-ws'))
})

test('installs a verified build, whole, and says which', async (t) => {
  const dir = tempDir(t)
  const { hex, fetchFn, fetched } = release()
  const target = join(dir, 'bin', 'agentrq-ws')
  assert.equal(await install({ fetchFn, key: hex, platform: 'linux/amd64', target }), '2.0.0')
  assert.deepEqual(fs.readFileSync(target), BUILD)
  if (process.platform !== 'win32') assert.equal(fs.statSync(target).mode & 0o777, 0o755)
  assert.deepEqual(fetched, [MANIFEST_URL, 'https://dl.test/agentrq-ws_linux_amd64'])
  assert.deepEqual(fs.readdirSync(join(dir, 'bin')), ['agentrq-ws'])
})

test('refuses a download that is not the build the release names, and installs nothing', async (t) => {
  const dir = tempDir(t)
  const target = join(dir, 'bin', 'agentrq-ws')
  const attempt = (r, more = {}) => install({ fetchFn: r.fetchFn, key: r.hex, platform: 'linux/amd64', target, ...more })

  await assert.rejects(attempt(release({ size: 3 })), /download is not the build the release names: 23 bytes, not 3/)
  await assert.rejects(attempt(release({ digest: sha(Buffer.from('other')) })), /its sha256 differs/)
  await assert.rejects(attempt(release({ size: 0, digest: sha(Buffer.from('other')) })), /its sha256 differs/)
  await assert.rejects(attempt(release(), { maxBytes: 10 }), /larger than any build/)
  await assert.rejects(attempt(release(), { key: keys().hex }), /signature does not verify/)
  await assert.rejects(attempt(release(), { platform: 'darwin/arm64' }), /nothing for this platform/)
  assert.equal(fs.existsSync(target), false)
})

test('says what went wrong with a download', async (t) => {
  const target = join(tempDir(t), 'agentrq-ws')
  const offline = async () => {
    throw new Error('getaddrinfo ENOTFOUND github.com')
  }
  await assert.rejects(install({ fetchFn: offline, key: 'k', platform: 'linux/amd64', target }), {
    message: 'cannot download the latest release: getaddrinfo ENOTFOUND github.com',
  })

  const r = release()
  r.responses[MANIFEST_URL] = { ok: false, status: 404 }
  await assert.rejects(install({ fetchFn: r.fetchFn, key: r.hex, platform: 'linux/amd64', target }), {
    message: 'cannot download the latest release: HTTP 404',
  })
  r.responses[MANIFEST_URL] = { ok: true, status: 200, json: async () => JSON.parse('<html>') }
  await assert.rejects(install({ fetchFn: r.fetchFn, key: r.hex, platform: 'linux/amd64', target }), {
    message: 'the release manifest is not valid JSON',
  })

  const build = release()
  build.responses['https://dl.test/agentrq-ws_linux_amd64'] = { ok: false, status: 503 }
  await assert.rejects(install({ fetchFn: build.fetchFn, key: build.hex, platform: 'linux/amd64', target }), {
    message: 'cannot download https://dl.test/agentrq-ws_linux_amd64: HTTP 503',
  })
})

// Two first runs at once: the second finds the first's build in place.
test('a build already in place when it renames is kept', async (t) => {
  const dir = tempDir(t)
  const target = join(dir, 'agentrq-ws')
  fs.mkdirSync(join(target, 'in-use'), { recursive: true })
  const r = release()
  assert.equal(await install({ fetchFn: r.fetchFn, key: r.hex, platform: 'linux/amd64', target }), '2.0.0')
  assert.deepEqual(fs.readdirSync(dir), ['agentrq-ws'])

  const nowhere = join(dir, 'x'.repeat(300))
  await assert.rejects(install({ fetchFn: r.fetchFn, key: r.hex, platform: 'linux/amd64', target: nowhere }), /ENAMETOOLONG/)
  assert.deepEqual(fs.readdirSync(dir), ['agentrq-ws'])
})

test('runs the installed build with the arguments, passing its exit code on', async (t) => {
  const home = tempDir(t)
  const binary = join(home, '.cache', 'agentrq-ws', 'bin', 'agentrq-ws')
  fs.mkdirSync(join(binary, '..'), { recursive: true })
  fs.writeFileSync(binary, BUILD)
  const ran = []
  const stderr = recorder()
  const code = await main({
    argv: ['task', 'next'],
    env: { HOME: home },
    platform: 'linux',
    arch: 'x64',
    fetchFn: () => assert.fail('nothing is downloaded when the build is there'),
    run: (path, args) => {
      ran.push([path, args])
      return { status: 3 }
    },
    stderr,
  })
  assert.equal(code, 3)
  assert.deepEqual(ran, [[binary, ['task', 'next']]])
  assert.deepEqual(stderr.lines, [])
})

test('installs the build on the first run, then runs it', async (t) => {
  const home = tempDir(t)
  const r = release()
  const stderr = recorder()
  const ran = []
  const code = await main({
    argv: ['--version'],
    key: r.hex,
    env: { XDG_CACHE_HOME: home },
    platform: 'linux',
    arch: 'x64',
    fetchFn: r.fetchFn,
    run: (path, args) => {
      ran.push([path, args])
      return { status: 0 }
    },
    stderr,
  })
  const binary = join(home, 'agentrq-ws', 'bin', 'agentrq-ws')
  assert.equal(code, 0)
  assert.deepEqual(ran, [[binary, ['--version']]])
  assert.deepEqual(stderr.lines, [
    `agentrq-ws: installing the latest release for linux/amd64 in ${join(home, 'agentrq-ws', 'bin')}\n`,
    'agentrq-ws: installed 2.0.0\n',
  ])
})

test('a run killed by a signal exits as the shell reports it', async (t) => {
  const home = tempDir(t)
  fs.mkdirSync(join(home, 'agentrq-ws', 'bin'), { recursive: true })
  fs.writeFileSync(join(home, 'agentrq-ws', 'bin', 'agentrq-ws'), BUILD)
  const exit = (result) =>
    main({ argv: [], env: { XDG_CACHE_HOME: home }, platform: 'linux', arch: 'arm64', run: () => result, stderr: recorder() })
  assert.equal(await exit({ status: null, signal: 'SIGINT' }), 130)
  assert.equal(await exit({ status: null, signal: 'SIGKILL' }), 137)
  assert.equal(await exit({ status: null, signal: null }), 143)
})

test('every failure is one line on stderr and exit 1', async (t) => {
  const home = tempDir(t)
  const failing = async (options) => {
    const stderr = recorder()
    const code = await main({ argv: [], env: { HOME: home }, platform: 'linux', arch: 'x64', stderr, ...options })
    return [code, stderr.lines.at(-1)]
  }
  assert.deepEqual(await failing({ arch: 'ia32' }), [1, 'agentrq-ws: there is no build for linux/ia32\n'])
  assert.deepEqual(await failing({ env: {} }), [1, 'agentrq-ws: cannot find a cache directory: set HOME or XDG_CACHE_HOME\n'])
  assert.deepEqual(await failing({ key: '', fetchFn: release().fetchFn }), [1, 'agentrq-ws: this package has no release key and cannot verify a release\n'])

  const binary = join(home, '.cache', 'agentrq-ws', 'bin', 'agentrq-ws')
  fs.mkdirSync(join(binary, '..'), { recursive: true })
  fs.writeFileSync(binary, 'not a build')
  assert.deepEqual(await failing({ run: () => ({ error: new Error('spawn EACCES') }) }), [
    1,
    `agentrq-ws: cannot run ${binary}: spawn EACCES. Delete it to install it again.\n`,
  ])
})

test('runs the build itself, its output straight to the terminal', { skip: process.platform === 'win32' }, async (t) => {
  const home = tempDir(t)
  const binary = join(home, 'agentrq-ws', 'bin', 'agentrq-ws')
  fs.mkdirSync(join(binary, '..'), { recursive: true })
  fs.writeFileSync(binary, '#!/bin/sh\n[ "$1" = next ] && exit 7\n', { mode: 0o755 })
  assert.equal(await main({ argv: ['next'], env: { XDG_CACHE_HOME: home }, stderr: recorder() }), 7)
})

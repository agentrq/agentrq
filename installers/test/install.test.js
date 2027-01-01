// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

// Tests for install.sh, run under `sh` against a fake GitHub: which asset it
// picks, how it checks the download, and what it writes.
// Run with `node --test installers/test/`.
'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { spawnSync } = require('node:child_process');

const SCRIPT = path.join(__dirname, '../install.sh');
const TAG = 'v1.2.3';
const DOWNLOAD = `https://github.com/agentrq/agentrq-desktop/releases/download/${TAG}`;
// The SHA-256 of the empty file the fake curl downloads.
const EMPTY_SHA256 = 'e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855';

// Prints the URL it was asked for instead of downloading it, and serves the
// release JSON for the API calls. Only the icons under $ICONS_AT exist.
const FAKE_CURL = `#!/bin/sh
out=""
url=""
while [ $# -gt 0 ]; do
	case "$1" in
	-o) out="$2"; shift 2 ;;
	-H) shift 2 ;;
	-*) shift ;;
	*) url="$1"; shift ;;
	esac
done
case "$url" in
*api.github.com*) echo "API $url" >> "$LOG"; cat "$RELEASE" ;;
*/icons/*)
	echo "ICON $url" >> "$LOG"
	case "$url" in *"$ICONS_AT"*) printf png > "$out" ;; *) exit 22 ;; esac
	;;
*)
	echo "DOWNLOAD $url" >> "$LOG"
	if [ -n "$MOCK_INSTALL" ]; then
		[ -n "$out" ] && : > "$out"
		exit 0
	fi
	exit 22
	;;
esac
`;

const NATIVE_ICONS = 'src/native/bundle/icons';
const OLD_ICONS = 'src/tauri/src-tauri/icons';

// The Mac tools: attaching an image puts an app holding the download in it,
// and clearing quarantine leaves a file behind to look for.
const MAC_TOOLS = {
  pgrep: 'exit 1',
  hdiutil: '[ "$1" = detach ]',
  diskutil: `[ "$2" = attach ] || exit 0
while [ $# -gt 0 ] && [ "$1" != --mountPoint ]; do shift; done
[ $# = 3 ] || exit 1
mkdir -p "$2/AgentRQ.app/Contents/MacOS"
cp "$3" "$2/AgentRQ.app/Contents/MacOS/agentrq-tauri"`,
  xattr: `[ "$1 $2" = "-dr com.apple.quarantine" ] || exit 1
case "$3" in */.AgentRQ.app.incoming.*) : > "$3/cleared" ;; esac`,
};

// `digests` maps an asset name to the digest GitHub lists for it.
// `pathTail` replaces /usr/bin:/bin after the fakes.
function run({ arch, names, args = [], osName = 'Linux', env = {}, digests = {}, pathTail = '/usr/bin:/bin' }) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'install-'));
  const bin = path.join(root, 'bin');
  fs.mkdirSync(bin);
  fs.mkdirSync(path.join(root, 'home'));
  fs.writeFileSync(path.join(bin, 'curl'), FAKE_CURL, { mode: 0o755 });
  fs.writeFileSync(path.join(bin, 'uname'), `#!/bin/sh\ncase "$1" in -s) echo ${osName} ;; -m) echo ${arch} ;; esac\n`, { mode: 0o755 });
  if (osName === 'Darwin') {
    for (const [name, body] of Object.entries(MAC_TOOLS)) fs.writeFileSync(path.join(bin, name), `#!/bin/sh\n${body}\n`, { mode: 0o755 });
  }
  // The members in GitHub's order: content_type, then digest, then the URL.
  const assets = names.map((n) => ({ name: n, uploader: { login: 'x', url: 'https://api.github.com/users/x' }, content_type: 'application/octet-stream', digest: digests[n] ?? null, browser_download_url: `${DOWNLOAD}/${n}` }));
  const releaseFile = path.join(root, 'release.json');
  fs.writeFileSync(releaseFile, JSON.stringify({ tag_name: TAG, assets }));
  const log = path.join(root, 'log');
  fs.writeFileSync(log, '');
  const r = spawnSync('sh', [SCRIPT, ...args], {
    env: { HOME: path.join(root, 'home'), PATH: `${bin}:${pathTail}`, RELEASE: releaseFile, LOG: log, TMPDIR: root, ICONS_AT: NATIVE_ICONS, ...env },
    encoding: 'utf8',
  });
  const lines = fs.readFileSync(log, 'utf8').split('\n').filter(Boolean);
  const downloads = lines.filter((l) => l.startsWith('DOWNLOAD '));
  const apis = lines.filter((l) => l.startsWith('API '));
  const icons = lines.filter((l) => l.startsWith('ICON '));
  return { r, downloads, apis, icons, root };
}

const ELECTRON = ['AgentRQ-1.2.3.AppImage', 'AgentRQ-1.2.3-arm64.AppImage', 'agentrq-desktop_1.2.3_amd64.deb'];
const RENAMED = ['AgentRQ-Tauri-1.2.3-x64.AppImage', 'AgentRQ-Tauri-1.2.3-arm64.AppImage', 'AgentRQ-Tauri-1.2.3-x64.deb'];
const DEFAULTS = ['AgentRQ.Tauri_1.2.3_amd64.AppImage', 'AgentRQ.Tauri_1.2.3_aarch64.AppImage'];

for (const [label, names, x64, arm64] of [
  ['release', RENAMED, 'AgentRQ-Tauri-1.2.3-x64.AppImage', 'AgentRQ-Tauri-1.2.3-arm64.AppImage'],
  ["Tauri's default", DEFAULTS, 'AgentRQ.Tauri_1.2.3_amd64.AppImage', 'AgentRQ.Tauri_1.2.3_aarch64.AppImage'],
]) {
  for (const [arch, want] of [['x86_64', x64], ['aarch64', arm64]]) {
    for (const order of ['as listed', 'reversed', 'after Electron assets']) {
      test(`Linux ${arch}: picks the ${label} AppImage (${order})`, () => {
        const list = order === 'reversed' ? [...names].reverse() : order === 'after Electron assets' ? [...ELECTRON, ...names] : names;
        const { downloads } = run({ arch, names: list });
        assert.deepEqual(downloads, [`DOWNLOAD ${DOWNLOAD}/${want}`]);
      });
    }
  }
}

const MAC = ['AgentRQ-1.2.3-arm64.dmg', 'AgentRQ-Tauri-1.2.3-arm64.dmg', 'AgentRQ-Tauri-1.2.3-x64.dmg'];

for (const [arch, want] of [['arm64', 'AgentRQ-Tauri-1.2.3-arm64.dmg'], ['x86_64', 'AgentRQ-Tauri-1.2.3-x64.dmg']]) {
  for (const order of ['as listed', 'reversed']) {
    test(`macOS ${arch}: picks the disk image for its architecture (${order})`, () => {
      const names = order === 'reversed' ? [...MAC].reverse() : MAC;
      const { downloads } = run({ arch, names, osName: 'Darwin' });
      assert.deepEqual(downloads, [`DOWNLOAD ${DOWNLOAD}/${want}`]);
    });
  }
}

test('macOS arm64: picks Tauri\'s default aarch64 name', () => {
  const { downloads } = run({ arch: 'arm64', names: ['AgentRQ.Tauri_1.2.3_x64.dmg', 'AgentRQ.Tauri_1.2.3_aarch64.dmg'], osName: 'Darwin' });
  assert.deepEqual(downloads, [`DOWNLOAD ${DOWNLOAD}/AgentRQ.Tauri_1.2.3_aarch64.dmg`]);
});

test('asks agentrq-desktop for its releases, with or without --tauri', () => {
  for (const args of [[], ['--tauri']]) {
    const { r, apis } = run({ arch: 'x86_64', names: RENAMED, args });
    assert.deepEqual(apis, ['API https://api.github.com/repos/agentrq/agentrq-desktop/releases/latest']);
    assert.doesNotMatch(r.stderr, /unknown option/);
  }
});

for (const [label, extra] of [
  ['--version v1.2.3', { args: ['--version', 'v1.2.3'] }],
  ['--version 1.2.3', { args: ['--version', '1.2.3'] }],
  ['AGENTRQ_VERSION=1.2.3', { env: { AGENTRQ_VERSION: '1.2.3' } }],
]) {
  test(`${label} asks for tag v1.2.3`, () => {
    const { apis } = run({ arch: 'x86_64', names: RENAMED, ...extra });
    assert.deepEqual(apis, ['API https://api.github.com/repos/agentrq/agentrq-desktop/releases/tags/v1.2.3']);
  });
}

test('--help lists every option and asks GitHub for nothing', () => {
  const { r, apis } = run({ arch: 'x86_64', names: RENAMED, args: ['--help'] });
  assert.equal(r.status, 0);
  for (const flag of ['--version', '--dir', '--quit', '--force']) assert.match(r.stdout, new RegExp(`^  ${flag} `, 'm'));
  assert.deepEqual(apis, []);
});

test('a release with no app assets is refused', () => {
  const { r, downloads } = run({ arch: 'x86_64', names: ELECTRON });
  assert.notEqual(r.status, 0);
  assert.match(r.stderr, /release v1\.2\.3 has no downloadable assets/);
  assert.deepEqual(downloads, []);
});

test('a release with no build for this architecture is refused', () => {
  const { r, downloads } = run({ arch: 'aarch64', names: ['AgentRQ-Tauri-1.2.3-x64.AppImage'] });
  assert.notEqual(r.status, 0);
  assert.match(r.stderr, /has no Linux arm64 AppImage/);
  assert.deepEqual(downloads, []);
});

test('an unknown option is refused', () => {
  const { r } = run({ arch: 'x86_64', names: RENAMED, args: ['--electron'] });
  assert.notEqual(r.status, 0);
  assert.match(r.stderr, /unknown option: --electron/);
});

const X64 = 'AgentRQ-Tauri-1.2.3-x64.AppImage';
const install = (digests, extra = {}) => run({ arch: 'x86_64', names: RENAMED, env: { MOCK_INSTALL: '1' }, digests, ...extra });
const installed = (root) => fs.existsSync(path.join(root, 'home', '.local', 'bin', 'agentrq-tauri'));

test('a download matching GitHub\'s digest is verified and installed', () => {
  const { r, root } = install({ [X64]: `sha256:${EMPTY_SHA256}`, 'AgentRQ-Tauri-1.2.3-arm64.AppImage': `sha256:${'0'.repeat(64)}` });
  assert.equal(r.status, 0, r.stderr);
  assert.match(r.stdout, /Checksum verified\./);
  assert.ok(installed(root));
  assert.equal(fs.readFileSync(path.join(root, 'home', '.local', 'bin', '.agentrq-tauri-version'), 'utf8'), '1.2.3\n');
});

test('a download not matching GitHub\'s digest is refused and nothing is installed', () => {
  const { r, root } = install({ [X64]: `sha256:${'f'.repeat(64)}` });
  assert.notEqual(r.status, 0);
  assert.match(r.stderr, /checksum mismatch for AgentRQ-Tauri-1\.2\.3-x64\.AppImage/);
  assert.ok(!installed(root));
});

test('an upper-case digest still matches', () => {
  const { r } = install({ [X64]: `sha256:${EMPTY_SHA256.toUpperCase()}` });
  assert.equal(r.status, 0, r.stderr);
  assert.match(r.stdout, /Checksum verified\./);
});

test('another asset\'s digest is never read as this one\'s', () => {
  // The asset before this one has a digest and this one has none: a reader
  // that carried it over would refuse the download.
  const { r, root } = run({ arch: 'x86_64', names: ['AgentRQ-Tauri-1.2.3-arm64.AppImage', X64], env: { MOCK_INSTALL: '1' }, digests: { 'AgentRQ-Tauri-1.2.3-arm64.AppImage': `sha256:${'0'.repeat(64)}` } });
  assert.equal(r.status, 0, r.stderr);
  assert.match(r.stdout, /GitHub lists no checksum for AgentRQ-Tauri-1\.2\.3-x64\.AppImage; skipping verification\./);
  assert.ok(installed(root));
});

test('without a SHA-256 tool the check is skipped, not failed', () => {
  // A PATH holding only what the script needs besides a hashing tool.
  const { r, root } = (() => {
    const tools = fs.mkdtempSync(path.join(os.tmpdir(), 'tools-'));
    for (const t of ['sh', 'grep', 'sed', 'awk', 'tr', 'head', 'cat', 'mktemp', 'mkdir', 'rm', 'cp', 'chmod', 'mv', 'printf']) {
      const found = ['/usr/bin', '/bin'].map((d) => path.join(d, t)).find((f) => fs.existsSync(f));
      if (found) fs.symlinkSync(found, path.join(tools, t));
    }
    return install({ [X64]: `sha256:${EMPTY_SHA256}` }, { pathTail: tools });
  })();
  assert.equal(r.status, 0, r.stderr);
  assert.match(r.stdout, /No SHA-256 tool found; skipping checksum verification\./);
  assert.ok(installed(root));
});

const RAW = `https://raw.githubusercontent.com/agentrq/agentrq-desktop/${TAG}`;
const iconFile = (root, size) => path.join(root, 'home', '.local', 'share', 'icons', 'hicolor', size, 'apps', 'agentrq-tauri.png');

test('Linux: a release from before the icons moved still gets them', () => {
  const { r, root, icons } = install({}, { env: { MOCK_INSTALL: '1', ICONS_AT: OLD_ICONS } });
  assert.equal(r.status, 0, r.stderr);
  assert.deepEqual(icons, ['icon.png', '128x128@2x.png'].flatMap((f) => [`ICON ${RAW}/${NATIVE_ICONS}/${f}`, `ICON ${RAW}/${OLD_ICONS}/${f}`]));
  for (const size of ['512x512', '256x256']) assert.ok(fs.existsSync(iconFile(root, size)));
  assert.doesNotMatch(r.stdout, /Could not fetch the application icon/);
});

test('Linux: missing icons are noted and the install still succeeds', () => {
  const { r, root } = install({}, { env: { MOCK_INSTALL: '1', ICONS_AT: 'nowhere' } });
  assert.equal(r.status, 0, r.stderr);
  assert.match(r.stdout, /Could not fetch the application icon/);
  assert.ok(!fs.existsSync(iconFile(root, '512x512')));
  assert.ok(installed(root));
});

test('Linux: writes the launcher entry for the app, with the icons from the release\'s tag', () => {
  const { r, root, icons } = install({});
  assert.deepEqual(icons, [`ICON ${RAW}/${NATIVE_ICONS}/icon.png`, `ICON ${RAW}/${NATIVE_ICONS}/128x128@2x.png`]);
  for (const size of ['512x512', '256x256']) assert.ok(fs.existsSync(iconFile(root, size)));
  assert.equal(r.status, 0, r.stderr);
  const content = fs.readFileSync(path.join(root, 'home', '.local', 'share', 'applications', 'agentrq-tauri.desktop'), 'utf8');
  const expected = [
    '[Desktop Entry]',
    'Type=Application',
    'Name=AgentRQ',
    'Comment=Task orchestration for coding agents',
    `Exec=${path.join(root, 'home', '.local', 'bin', 'agentrq-tauri')} %u`,
    'Icon=agentrq-tauri',
    'Terminal=false',
    'Categories=Development;',
    'MimeType=x-scheme-handler/agentrq-tauri;',
    'StartupWMClass=agentrq-tauri',
    '',
  ].join('\n');
  assert.equal(content, expected);
  assert.match(r.stdout, /curl -fsSL https:\/\/agentrq\.com\/install\.sh \| sh\n?$/);
});

const VERIFIED = { [X64]: `sha256:${EMPTY_SHA256}` };
const again = (root, digests = VERIFIED, args = []) => install(digests, { args, env: { MOCK_INSTALL: '1', HOME: path.join(root, 'home') } });
const appImage = (root) => path.join(root, 'home', '.local', 'bin', 'agentrq-tauri');

test('an installed version that matches is left alone, and --force reinstalls it', () => {
  const { root } = install(VERIFIED);
  const { r, downloads } = again(root);
  assert.equal(r.status, 0, r.stderr);
  assert.match(r.stdout, /AgentRQ 1\.2\.3 is already installed/);
  assert.deepEqual(downloads, []);
  assert.equal(again(root, VERIFIED, ['--force']).downloads.length, 1);
});

test('Linux: going back replaces an AppImage the app updated itself, despite the old marker', () => {
  const { root } = install(VERIFIED);
  fs.writeFileSync(appImage(root), 'a newer version');
  const { r } = again(root, VERIFIED, ['--version', TAG]);
  assert.equal(r.status, 0, r.stderr);
  assert.equal(fs.readFileSync(appImage(root), 'utf8'), '');
});

test('Linux: a marker without a working AppImage does not stop the install', () => {
  const { root } = install(VERIFIED);
  fs.unlinkSync(appImage(root));
  assert.equal(again(root).downloads.length, 1);
  fs.chmodSync(appImage(root), 0o644);
  assert.equal(again(root).downloads.length, 1);
  fs.accessSync(appImage(root), fs.constants.X_OK);
});

test('Linux: without a digest the marker cannot prove the installed version', () => {
  const { root } = install(VERIFIED);
  assert.equal(again(root, {}).downloads.length, 1);
});

for (const [arch, name] of [['arm64', 'AgentRQ-Tauri-1.2.3-arm64.dmg'], ['x86_64', 'AgentRQ-Tauri-1.2.3-x64.dmg']]) {
  test(`macOS ${arch}: installs the verified app, quarantine cleared before it is moved into place`, () => {
    const dest = fs.mkdtempSync(path.join(os.tmpdir(), 'Mac Applications '));
    const { r } = run({ arch, names: MAC, osName: 'Darwin', args: ['--dir', dest], env: { MOCK_INSTALL: '1' }, digests: { [name]: `sha256:${EMPTY_SHA256}` } });
    assert.equal(r.status, 0, r.stderr);
    assert.match(r.stdout, /Checksum verified\./);
    const app = path.join(dest, 'AgentRQ.app');
    assert.ok(fs.existsSync(path.join(app, 'Contents', 'MacOS', 'agentrq-tauri')));
    assert.ok(fs.existsSync(path.join(app, 'cleared')));
    assert.deepEqual(fs.readdirSync(dest), ['AgentRQ.app']);
  });
}

test('Windows is pointed at install.ps1', () => {
  const { r, apis } = run({ arch: 'x86_64', names: RENAMED, osName: 'MINGW64_NT-10.0' });
  assert.notEqual(r.status, 0);
  assert.match(r.stderr, /On Windows, run in PowerShell: irm https:\/\/agentrq\.com\/install\.ps1 \| iex/);
  assert.deepEqual(apis, []);
});

test('another unsupported system is pointed at the releases', () => {
  const { r } = run({ arch: 'x86_64', names: RENAMED, osName: 'FreeBSD' });
  assert.notEqual(r.status, 0);
  assert.match(r.stderr, /unsupported system: FreeBSD.*https:\/\/github\.com\/agentrq\/agentrq-desktop\/releases/);
});

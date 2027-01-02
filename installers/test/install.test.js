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
	[ -z "$OPENED_MEANWHILE" ] || : > "$RUNNING"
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
// and clearing quarantine leaves a file behind to look for. The app runs while
// the file $RUNNING exists. An Info.plist value is a file named Info-<key>.
const MAC_TOOLS = {
  pgrep: '[ -f "$RUNNING" ]',
  osascript: 'rm -f "$RUNNING"',
  defaults: 'cat "$2-$3"',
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
function run({ arch, names, args = [], osName = 'Linux', env = {}, digests = {}, pathTail = '/usr/bin:/bin', running = false, cwd, tag = TAG }) {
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
  const assets = names.map((n) => ({ name: n, uploader: { login: 'x', url: 'https://api.github.com/users/x' }, content_type: 'application/octet-stream', digest: digests[n] ?? null, browser_download_url: `${DOWNLOAD.replace(TAG, tag)}/${n}` }));
  const releaseFile = path.join(root, 'release.json');
  fs.writeFileSync(releaseFile, JSON.stringify({ tag_name: tag, assets }));
  const log = path.join(root, 'log');
  fs.writeFileSync(log, '');
  const runningFile = path.join(root, 'running');
  if (running) fs.writeFileSync(runningFile, '');
  const r = spawnSync('sh', [SCRIPT, ...args], {
    env: { HOME: path.join(root, 'home'), PATH: `${bin}:${pathTail}`, RELEASE: releaseFile, LOG: log, TMPDIR: root, ICONS_AT: NATIVE_ICONS, RUNNING: runningFile, ...env },
    cwd,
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

// The last release with the discontinued app, and a file of it.
const OLD_TAG = 'v0.19.25';
const old = (name) => name.replace('1.2.3', '0.19.25');
const OLD_DOWNLOAD = DOWNLOAD.replace(TAG, OLD_TAG);

for (const [label, names, x64, arm64] of [
  ['release', RENAMED, 'AgentRQ-Tauri-1.2.3-x64.AppImage', 'AgentRQ-Tauri-1.2.3-arm64.AppImage'],
  ["Tauri's default", DEFAULTS, 'AgentRQ.Tauri_1.2.3_amd64.AppImage', 'AgentRQ.Tauri_1.2.3_aarch64.AppImage'],
]) {
  for (const [arch, want] of [['x86_64', x64], ['aarch64', arm64]]) {
    for (const order of ['as listed', 'reversed']) {
      test(`Linux ${arch}: picks the ${label} AppImage (${order})`, () => {
        const { downloads } = run({ arch, names: order === 'reversed' ? [...names].reverse() : names });
        assert.deepEqual(downloads, [`DOWNLOAD ${DOWNLOAD}/${want}`]);
      });
    }
    test(`Linux ${arch}: picks the ${label} AppImage beside the discontinued app's`, () => {
      const { downloads } = run({ arch, names: [...ELECTRON, ...names].map(old), tag: OLD_TAG });
      assert.deepEqual(downloads, [`DOWNLOAD ${OLD_DOWNLOAD}/${old(want)}`]);
    });
  }
}

const MAC = ['AgentRQ-Tauri-1.2.3-arm64.dmg', 'AgentRQ-Tauri-1.2.3-x64.dmg'];

for (const [arch, want] of [['arm64', 'AgentRQ-Tauri-1.2.3-arm64.dmg'], ['x86_64', 'AgentRQ-Tauri-1.2.3-x64.dmg']]) {
  for (const order of ['as listed', 'reversed']) {
    test(`macOS ${arch}: picks the disk image for its architecture (${order})`, () => {
      const names = order === 'reversed' ? [...MAC].reverse() : MAC;
      const { downloads } = run({ arch, names, osName: 'Darwin' });
      assert.deepEqual(downloads, [`DOWNLOAD ${DOWNLOAD}/${want}`]);
    });
    test(`macOS ${arch}: never picks the discontinued app's disk image (${order})`, () => {
      const names = ['AgentRQ-1.2.3-arm64.dmg', 'AgentRQ-1.2.3-x64.dmg', ...MAC].map(old);
      const { downloads } = run({ arch, names: order === 'reversed' ? names.reverse() : names, osName: 'Darwin', tag: OLD_TAG });
      assert.deepEqual(downloads, [`DOWNLOAD ${OLD_DOWNLOAD}/${old(want)}`]);
    });
  }
}

test('macOS arm64: picks Tauri\'s default aarch64 name', () => {
  const { downloads } = run({ arch: 'arm64', names: ['AgentRQ.Tauri_1.2.3_x64.dmg', 'AgentRQ.Tauri_1.2.3_aarch64.dmg'], osName: 'Darwin' });
  assert.deepEqual(downloads, [`DOWNLOAD ${DOWNLOAD}/AgentRQ.Tauri_1.2.3_aarch64.dmg`]);
});

// Names without "Tauri", as releases after v1.2.0 have them, among the files
// that come with them.
const PLAIN = ['latest-tauri.json', ...['arm64', 'x64'].flatMap((a) => ['dmg', 'app.tar.gz', 'AppImage', 'AppImage.sig', 'deb'].map((ext) => `AgentRQ-1.2.3-${a}.${ext}`)), 'AgentRQ-1.2.3-x64.exe'];

for (const [osName, arch, want, machine] of [
  ['Linux', 'x86_64', 'AgentRQ-1.2.3-x64.AppImage', 'Linux x64'],
  ['Linux', 'aarch64', 'AgentRQ-1.2.3-arm64.AppImage', 'Linux ARM64'],
  ['Darwin', 'x86_64', 'AgentRQ-1.2.3-x64.dmg', 'Intel Mac'],
  ['Darwin', 'arm64', 'AgentRQ-1.2.3-arm64.dmg', 'Apple Silicon'],
]) {
  for (const order of ['as listed', 'reversed']) {
    test(`${machine}: picks the build named without Tauri (${order})`, () => {
      const names = order === 'reversed' ? [...PLAIN].reverse() : PLAIN;
      const { downloads } = run({ arch, names, osName });
      assert.deepEqual(downloads, [`DOWNLOAD ${DOWNLOAD}/${want}`]);
    });
  }
  test(`${machine}: says what it downloads in words, whatever the file is called`, () => {
    for (const names of [PLAIN, [...MAC, ...RENAMED]]) {
      const { r } = run({ arch, names, osName });
      assert.match(r.stdout, new RegExp(`^Downloading AgentRQ 1\\.2\\.3 for ${machine}\\.\\.\\.$`, 'm'));
      assert.doesNotMatch(r.stdout, /\.dmg|\.AppImage|Tauri/);
    }
  });
}

// Where the order changes: 1.2.0 takes updates only under the Tauri name, so the
// releases after it carry both.
for (const [tag, first] of [['v0.38.0', 'Tauri-'], ['v1.1.9', 'Tauri-'], ['v1.2.0', 'Tauri-'], ['v1.2.1', ''], ['v1.10.0', ''], ['v2.0.0', '']]) {
  test(`${tag} with both names: takes AgentRQ-${first}<version>`, () => {
    const file = (prefix) => `AgentRQ-${prefix}${tag.slice(1)}-arm64.dmg`;
    for (const names of [[file(''), file('Tauri-')], [file('Tauri-'), file('')]]) {
      const { downloads } = run({ arch: 'arm64', names, osName: 'Darwin', tag });
      assert.deepEqual(downloads, [`DOWNLOAD ${DOWNLOAD.replace(TAG, tag)}/${file(first)}`]);
    }
  });
}

test('the discontinued app is never taken for a build an old release lacks', () => {
  const { r, downloads } = run({ arch: 'arm64', names: ['AgentRQ-1.2.3-arm64.dmg', 'AgentRQ-Tauri-1.2.3-x64.dmg'].map(old), osName: 'Darwin', tag: OLD_TAG });
  assert.notEqual(r.status, 0);
  assert.match(r.stderr, /has no macOS arm64 disk image/);
  assert.deepEqual(downloads, []);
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
  const { r, downloads } = run({ arch: 'x86_64', names: ['latest-tauri.json', 'agentrq-desktop_1.2.3_amd64.deb'] });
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
  assert.match(r.stdout, /GitHub lists no checksum for this download; skipping verification\./);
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
    'MimeType=x-scheme-handler/agentrq;x-scheme-handler/agentrq-tauri;',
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

const DMG = 'AgentRQ-Tauri-1.2.3-arm64.dmg';
const mac = (extra = {}) => run({ arch: 'arm64', names: MAC, osName: 'Darwin', digests: { [DMG]: `sha256:${EMPTY_SHA256}` }, ...extra, env: { MOCK_INSTALL: '1', ...extra.env } });
const emptyDir = (name = 'Mac Applications ') => fs.mkdtempSync(path.join(os.tmpdir(), name));

test('macOS: a running app is refused before the download', () => {
  const dest = emptyDir();
  const { r, downloads } = mac({ args: ['--dir', dest], running: true });
  assert.notEqual(r.status, 0);
  assert.match(r.stderr, /AgentRQ is running\. Quit it/);
  assert.deepEqual(downloads, []);
});

test('macOS: an app opened during the download is refused too', () => {
  const dest = emptyDir();
  const { r, downloads } = mac({ args: ['--dir', dest], env: { OPENED_MEANWHILE: '1' } });
  assert.notEqual(r.status, 0);
  assert.match(r.stderr, /AgentRQ is running\. Quit it/);
  assert.equal(downloads.length, 1);
  assert.deepEqual(fs.readdirSync(dest), []);
});

test('macOS: --quit closes a running app and installs', () => {
  const dest = emptyDir();
  const { r } = mac({ args: ['--dir', dest, '--quit'], running: true });
  assert.equal(r.status, 0, r.stderr);
  assert.match(r.stdout, /Quitting AgentRQ\.\.\./);
  assert.deepEqual(fs.readdirSync(dest), ['AgentRQ.app']);
});

function macCopy(dir) {
  const contents = path.join(dir, 'AgentRQ.app', 'Contents');
  fs.mkdirSync(contents, { recursive: true });
  fs.writeFileSync(path.join(contents, 'Info-CFBundleIdentifier'), 'com.agentrq.desktop.tauri\n');
  fs.writeFileSync(path.join(contents, 'Info-CFBundleShortVersionString'), '1.2.3\n');
}

test('macOS: --dir looks for an installed copy only in that folder', () => {
  const home = emptyDir('home-');
  macCopy(path.join(home, 'Applications'));
  const dest = emptyDir();
  const first = mac({ args: ['--dir', dest], env: { HOME: home } });
  assert.equal(first.r.status, 0, first.r.stderr);
  assert.equal(first.downloads.length, 1);
  macCopy(dest);
  const second = mac({ args: ['--dir', dest], env: { HOME: home } });
  assert.match(second.r.stdout, /already installed/);
  assert.deepEqual(second.downloads, []);
});

test('macOS: after --dir, the launch and update lines name that folder', () => {
  const dest = path.join(emptyDir(), "it's here");
  const { r } = mac({ args: ['--dir', dest] });
  assert.equal(r.status, 0, r.stderr);
  const line = (start) => r.stdout.split('\n').find((l) => l.trim().startsWith(start)).trim().slice(start.length);
  // What a shell makes of the printed words, since the path needs quoting.
  const words = (text) => spawnSync('sh', ['-c', `printf '%s\\n' ${text}`], { encoding: 'utf8' }).stdout.split('\n').slice(0, -1);
  assert.deepEqual(words(line('Launch it with: open ')), [path.join(dest, 'AgentRQ.app')]);
  assert.deepEqual(words(line('curl -fsSL https://agentrq.com/install.sh | sh ')), ['-s', '--', '--dir', dest]);
});

test('Linux: a relative --dir is absolute in the launcher entry and the update line', () => {
  const cwd = fs.realpathSync(emptyDir('cwd-'));
  const { r, root } = install(VERIFIED, { args: ['--dir', 'apps'], cwd });
  assert.equal(r.status, 0, r.stderr);
  const entry = fs.readFileSync(path.join(root, 'home', '.local', 'share', 'applications', 'agentrq-tauri.desktop'), 'utf8');
  assert.ok(entry.includes(`Exec=${cwd}/apps/agentrq-tauri %u\n`));
  assert.ok(r.stdout.endsWith(`| sh -s -- --dir '${cwd}/apps'\n`), r.stdout);
});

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

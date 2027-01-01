// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

// Tests for install.ps1, run in PowerShell 7 with the web, process and registry
// commands replaced: which setup program it picks and what it says. CI installs
// the real one on Windows.
// Run with `node --test installers/test/`; skipped where there is no pwsh.
'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { spawnSync } = require('node:child_process');

const SCRIPT = path.join(__dirname, '../install.ps1');
const skip = spawnSync('pwsh', ['-NoProfile', '-Command', 'exit 0']).status !== 0 && 'pwsh not installed';

// A function wins over the cmdlet of the same name. The setup program "ran"
// once Start-Process was called, and only then is a version installed.
const FAKES = `
$global:ran = $false
function global:Invoke-RestMethod { Get-Content -Raw $env:RELEASE | ConvertFrom-Json }
function global:Invoke-WebRequest { param($Uri, $OutFile, [switch]$UseBasicParsing) Write-Host "URL $Uri"; Set-Content -Path $OutFile -Value '' -NoNewline }
function global:Start-Process { $global:ran = $true; [pscustomobject]@{ ExitCode = 0 } }
function global:Get-Process { }
function global:Get-ItemProperty { if ($global:ran) { [pscustomobject]@{ DisplayVersion = $env:VERSION } } }
& $env:SCRIPT
`;

function run(names, arch = 'AMD64', version = '1.2.3') {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'install-ps1-'));
  const release = path.join(root, 'release.json');
  fs.writeFileSync(release, JSON.stringify({ tag_name: `v${version}`, assets: names.map((name) => ({ name, digest: null, browser_download_url: `https://example.test/${name}` })) }));
  const fakes = path.join(root, 'fakes.ps1');
  fs.writeFileSync(fakes, FAKES);
  const r = spawnSync('pwsh', ['-NoProfile', '-File', fakes], {
    env: { ...process.env, RELEASE: release, SCRIPT, VERSION: version, PROCESSOR_ARCHITECTURE: arch, TMPDIR: root, NO_COLOR: '1' },
    encoding: 'utf8',
  });
  const lines = r.stdout.split(/\r?\n/);
  return { r, picked: lines.filter((l) => l.startsWith('URL ')).map((l) => l.slice('URL https://example.test/'.length)), said: lines.filter((l) => !l.startsWith('URL ')).join('\n') };
}

for (const [label, names, arch, want, machine, version = '1.2.3'] of [
  ['the name without Tauri', ['latest-tauri.json', 'AgentRQ-1.2.3-x64.dmg', 'AgentRQ-1.2.3-x64.exe.sig', 'AgentRQ-1.2.3-x64.exe'], 'AMD64', 'AgentRQ-1.2.3-x64.exe', 'Windows x64'],
  ['the Tauri name', ['AgentRQ-Tauri-1.2.3-x64.exe'], 'AMD64', 'AgentRQ-Tauri-1.2.3-x64.exe', 'Windows x64'],
  ['the Tauri name beside the discontinued app', ['AgentRQ-0.19.25-x64.exe', 'AgentRQ-0.19.25-arm64.exe', 'AgentRQ-Tauri-0.19.25-x64.exe'], 'ARM64', 'AgentRQ-Tauri-0.19.25-x64.exe', 'Windows x64', '0.19.25'],
  ['the Tauri name of 1.2.0 with both', ['AgentRQ-1.2.0-x64.exe', 'AgentRQ-Tauri-1.2.0-x64.exe'], 'AMD64', 'AgentRQ-Tauri-1.2.0-x64.exe', 'Windows x64', '1.2.0'],
  ['the name without Tauri of a later release with both', ['AgentRQ-Tauri-1.2.1-x64.exe', 'AgentRQ-1.2.1-x64.exe'], 'AMD64', 'AgentRQ-1.2.1-x64.exe', 'Windows x64', '1.2.1'],
  ['the Arm build when there is one', ['AgentRQ-1.2.3-x64.exe', 'AgentRQ-1.2.3-arm64.exe'], 'ARM64', 'AgentRQ-1.2.3-arm64.exe', 'Windows on Arm'],
]) {
  test(`Windows ${arch}: picks ${label}, and says so in words`, { skip }, () => {
    const { r, picked, said } = run(names, arch, version);
    assert.equal(r.status, 0, r.stdout + r.stderr);
    assert.deepEqual(picked, [want]);
    assert.match(said, new RegExp(`^Downloading AgentRQ ${version.replaceAll('.', '\\.')} for ${machine}\\.\\.\\.$`, 'm'));
    assert.ok(said.includes(`AgentRQ ${version} installed for this user.`));
    assert.doesNotMatch(said, /\.exe|Tauri/);
  });
}

test('Windows: a release without a setup program is refused', { skip }, () => {
  const { r, picked } = run(['latest-tauri.json', 'AgentRQ-1.2.3-x64.dmg']);
  assert.notEqual(r.status, 0);
  assert.match(r.stdout + r.stderr, /has no Windows setup program/);
  assert.deepEqual(picked, []);
});

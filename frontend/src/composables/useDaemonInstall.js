// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * How to install `agentrqd` on a machine.
 *
 * The enrolment panel used to show only the enrol command — which you can only
 * run once the daemon is already there. That left the one question somebody
 * asks at exactly that moment unanswered: where do I get this?
 *
 * The important thing here is what the detected platform is *for*. You are
 * usually setting up a machine other than the one you are browsing from — a
 * build box, a server, a spare laptop — so the browser's OS picks the tab that
 * opens, and never which instructions exist. All three stay reachable.
 */

/** Where the daemon's releases live. */
export const RELEASES_URL = 'https://github.com/agentrq/agentrq/releases/latest'

/** The hosted installer for Linux and macOS, a POSIX `sh` script. */
export const INSTALLER_URL = 'https://agentrq.com/install-agentrqd.sh'

/** The hosted installer for Windows, a PowerShell script. */
export const INSTALLER_URL_WINDOWS = 'https://agentrq.com/install-agentrqd.ps1'

/** The user-facing guide, which carries the trust model. */
export const DAEMON_DOCS_URL = 'https://agentrq.com/docs/daemon'

/** The platforms the daemon ships for. */
export const PLATFORMS = ['linux', 'macos', 'windows']

/**
 * Which platform's instructions to open with.
 *
 * A guess, and treated as one: it selects a tab and nothing more. Unknown
 * agents fall back to Linux, because a machine somebody runs agents on
 * unattended is more often Linux than anything else.
 */
export function detectPlatform(userAgent = '') {
  const ua = String(userAgent).toLowerCase()
  if (ua.includes('mac')) return 'macos'
  if (ua.includes('win')) return 'windows'
  return 'linux'
}

/** The label a tab shows. */
export function platformLabel(platform) {
  return { linux: 'Linux', macos: 'macOS', windows: 'Windows' }[platform] ?? 'Linux'
}

/**
 * The command that puts the binary on a machine's PATH.
 *
 * One line everywhere, matching the desktop app's installer. It works out the
 * right build, checks it against the SHA-256 checksums published with the
 * release — mandatorily, with no flag to skip — and installs to `~/.local/bin`
 * or `%LOCALAPPDATA%\Programs`, printing the PATH line for the user's shell when
 * that folder is not on it. It never asks for a password. It installs only: it does not
 * enrol, start anything, or run as root or Administrator.
 *
 * This panel used to refuse the pipe and print `tar` and `install` instead, on
 * the grounds that piping unseen code into a shell is worst on the machine you
 * are about to grant command access to. That argument is still worth knowing,
 * and it lost to two things: the manual steps verified nothing at all, and an
 * install nobody completes protects nobody. The script is the shortest path
 * *and* the only one that checks what it downloaded. Somebody who wants to
 * read it first is a step away — `docs/DAEMON.md`, linked from the panel's
 * warning, shows the fetch-read-run form.
 *
 * Windows has no `sh`, so it gets its own PowerShell script rather than the
 * same one — but it is a script the same way, and adds its own install
 * directory to the user `PATH` itself, so this step needs nothing extra for
 * that platform any more.
 */
export function installSteps(platform) {
  switch (platform) {
    case 'windows':
      return [`irm ${INSTALLER_URL_WINDOWS} | iex`]
    default:
      return [`curl -fsSL ${INSTALLER_URL} | sh`]
  }
}

/** Whether this platform installs with a script rather than by hand. Every platform does. */
export function usesInstaller() {
  return true
}

/**
 * What the install step says above its command. Plain text, not a download
 * link: the command is the install, and a link beside it read as a second way.
 */
export const INSTALL_HINT = 'Copy the following code into your terminal to install.'

/**
 * The package indexes the enrol command names, at their public defaults, for
 * somebody behind a private registry to replace. agentrqd hands them to npm
 * and uv for every agent it starts, acp-gateway's own installs included, and
 * keeps them across restarts and updates. Their tokens stay in `~/.npmrc` and
 * `~/.netrc`, never on the command line.
 */
export const PACKAGE_INDEX_FLAGS =
  '--npm-registry https://registry.npmjs.org --pypi-index https://pypi.org/simple'

/** What the enrol step says above its command. */
export const ENROL_HINT =
  'Behind a private registry? Replace the npm and PyPI addresses with yours before you run it.'

/**
 * What starts the daemon again. Enrolling starts it, and nothing starts it
 * after the computer restarts unless it was installed as a service: the same
 * command on every platform.
 */
export const SERVE_COMMAND = 'agentrqd serve'

/** What the restart step says above its command. */
export const RESTART_HINT = 'agentrqd does not start by itself when this computer restarts. Run this to start it again.'

/**
 * The whole panel's content for one platform.
 *
 * Assembled here rather than in the template so the ordering — install, then
 * enrol, then how to start it again — is a decision with a test on it rather than the order somebody
 * happened to write the markup in. Getting it wrong prints an enrol command
 * for a binary that is not there yet, which is the bug this replaces.
 */
export function installGuide(platform, enrolCommand) {
  return {
    platform,
    label: platformLabel(platform),
    steps: [
      { title: 'Install it', lines: installSteps(platform), hint: INSTALL_HINT },
      enrolCommand
        ? { title: 'Enrol this machine', lines: [`${enrolCommand} ${PACKAGE_INDEX_FLAGS}`], hint: ENROL_HINT }
        : { title: 'Enrol this machine', lines: [] },
      { title: 'After a restart', lines: [SERVE_COMMAND], hint: RESTART_HINT },
    ],
  }
}

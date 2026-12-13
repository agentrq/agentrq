// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest'

import {
  COMMENT,
  NOTICE,
  NOTICE_LINES,
  SPDX,
  SPDX_APACHE,
  SPDX_AGPL_ONLY,
  SPDX_COMMERCIAL,
  addOnLicences,
  addOnOf,
  carriesNotice,
  extensionOf,
  failureReport,
  isCommercial,
  isOurs,
  licenceOf,
  mixedAddOns,
  noticeFor,
  noticeLinesFor,
  refusedLineFor,
  withNotice,
} from '../src/copyright.js'

/**
 * The copyright line, on every source file.
 *
 * Text in a repository cannot be made immutable — anyone with an editor can
 * delete a line. What these rules buy is that removing or rewording it fails
 * CI and names the file, so it cannot be done quietly. That is the honest
 * version of the requirement, and these tests are what make it true.
 */

describe('NOTICE', () => {
  it('is the line, written down once', () => {
    expect(NOTICE).toBe('Copyright 2026 Contextual, Inc. https://agentrq.com')
  })

  /**
   * The second line says what the first cannot enforce on its own. It is a
   * claim about intent — the mechanism is the check and the workflow that runs
   * it — but somebody about to delete the line should be told they are not
   * meant to, and a tool rewriting headers should find something that says so.
   */
  it('says out loud that it is not to be changed', () => {
    expect(NOTICE_LINES).toHaveLength(2)
    expect(NOTICE_LINES[0]).toBe(NOTICE)
    expect(NOTICE_LINES[1]).toBe('This notice may not be modified or removed.')
  })

  // A file carrying only the first line has a notice that has been edited,
  // which is exactly the case this exists to catch.
  it('is not satisfied by half of itself', () => {
    expect(carriesNotice(`// ${NOTICE}`, 'a.js')).toBe(false)
    expect(carriesNotice(`// ${NOTICE_LINES[1]}`, 'a.js')).toBe(false)
  })

  // It is compared after trimming and in no other way. Anything looser lets the
  // notice drift into forty spellings, which is what it exists to prevent.
  it('is matched exactly, not approximately', () => {
    const file = 'x.js'

    expect(carriesNotice(noticeFor(file), file)).toBe(true)
    for (const near of [
      'Copyright 2026 Contextual Inc. https://agentrq.com',
      'copyright 2026 contextual, inc. https://agentrq.com',
      'Copyright 2025 Contextual, Inc. https://agentrq.com',
      'Copyright 2026 Contextual, Inc.',
    ]) {
      expect(carriesNotice(`// ${near}\n// ${NOTICE_LINES[1]}`, file), near).toBe(false)
    }
    // And the second line is held to the same standard as the first.
    expect(carriesNotice(`// ${NOTICE}\n// This notice may not be removed.`, file)).toBe(false)
  })
})

describe('noticeLinesFor', () => {
  it('adds the licence line on the AGPL parts of the repository', () => {
    for (const path of [
      'backend/internal/app/app.go',
      'desktop/src/main/index.js',
      'frontend/src/App.vue',
    ]) {
      expect(noticeLinesFor(path), path).toEqual([...NOTICE_LINES, SPDX])
    }
    expect(SPDX).toBe('SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial')
  })

  it('adds the Apache licence line on the daemon, the installers and the built-in hooks', () => {
    for (const path of ['daemon/cmd/agentrqd/main.go', 'installers/test/install-agentrqd.test.js', 'wasm-hooks/github/main.go']) {
      expect(noticeLinesFor(path), path).toEqual([...NOTICE_LINES, SPDX_APACHE])
    }
    expect(SPDX_APACHE).toBe('SPDX-License-Identifier: Apache-2.0')
    // An AGPL line where Apache belongs is a wrong licence, not a missing one.
    expect(carriesNotice(noticeFor('backend/a.go'), 'daemon/a.go')).toBe(false)
  })

  // Published under their own licences, where the line would be false.
  it('leaves it off everything published separately', () => {
    for (const path of ['cli/agentrq-ws/bin/agentrq-ws.js', 'plugins/chrome/popup.js', 'examples/extensions/digest/index.js', 'a.js', undefined]) {
      expect(noticeLinesFor(path), path).toEqual(NOTICE_LINES)
    }
  })

  it('does not match a directory that only starts with the same name', () => {
    expect(noticeLinesFor('frontend-old/a.js')).toEqual(NOTICE_LINES)
    expect(noticeLinesFor('desktop-old/a.rs')).toEqual(NOTICE_LINES)
    expect(noticeLinesFor('plugins/backend/a.js')).toEqual(NOTICE_LINES)
  })
})

describe('extensionOf', () => {
  it('reads the extension', () => {
    expect(extensionOf('a/b/c.go')).toBe('.go')
    expect(extensionOf('App.vue')).toBe('.vue')
  })

  // A dotted directory with an extensionless file in it is not a `.d` file.
  it('is not fooled by a dot in a directory name', () => {
    expect(extensionOf('a.b/Makefile')).toBe('')
    expect(extensionOf('no-extension')).toBe('')
    expect(extensionOf('')).toBe('')
    expect(extensionOf(undefined)).toBe('')
  })
})

describe('isOurs', () => {
  it('claims the source we write', () => {
    for (const path of ['backend/internal/app/app.go', 'frontend/src/App.vue', 'desktop/src/main/index.js', 'a/b.mjs', 'c.ts', 'desktop/src/build.rs']) {
      expect(isOurs(path), path).toBe(true)
    }
  })

  // Neither is ours, and both are regenerated: a notice written into `dist/` is
  // gone on the next build, and one in `node_modules/` is simply false.
  it('claims nothing it did not write', () => {
    for (const path of [
      'frontend/node_modules/vue/index.js',
      'desktop/dist/renderer/app.js',
      'frontend/coverage/lcov-report/x.js',
      'plugins/deepseek-harness/lib/index.js',
      'crates/x/target/debug/build/out/x.rs',
      'crates/x/target/llvm-cov-target/a.rs',
    ]) {
      expect(isOurs(path), path).toBe(false)
    }
  })

  it('holds up against nothing at all', () => {
    expect(isOurs(undefined)).toBe(false)
    expect(isOurs('')).toBe(false)
  })

  it('leaves alone what has nowhere to put a comment', () => {
    for (const path of ['package.json', 'README.md', 'go.sum', 'logo.png', '.gitignore']) {
      expect(isOurs(path), path).toBe(false)
    }
  })
})

describe('noticeFor', () => {
  it('says it the way each language says it', () => {
    expect(noticeFor('a.go')).toBe(`// ${NOTICE_LINES[0]}\n// ${NOTICE_LINES[1]}`)
    expect(noticeFor('a.js')).toBe(noticeFor('a.go'))
    expect(noticeFor('a.rs')).toBe(noticeFor('a.go'))
    // Markup at the top level, so the notice is markup too — and one comment
    // rather than two, because two would read as two notices.
    expect(noticeFor('A.vue')).toBe(`<!--\n  ${NOTICE_LINES[0]}\n  ${NOTICE_LINES[1]}\n-->`)
  })

  it('has nothing to say about a file it does not mark', () => {
    expect(noticeFor('a.json')).toBe('')
    expect(noticeFor('README.md')).toBe('')
  })

  it('covers every kind it claims', () => {
    for (const extension of Object.keys(COMMENT)) {
      expect(noticeFor(`file${extension}`), extension).toContain(NOTICE)
    }
  })
})

describe('carriesNotice', () => {
  it('finds it near the top, not only on the first line', () => {
    expect(carriesNotice(`#!/usr/bin/env node\n${noticeFor('a.js')}\n`, 'a.js')).toBe(true)
    expect(carriesNotice(`//go:build linux\n\n${noticeFor('a.go')}\n`, 'a.go')).toBe(true)
  })

  // Far enough down and it is a mention rather than a notice.
  it('does not count one buried in the body', () => {
    expect(carriesNotice(`${'\n'.repeat(20)}${noticeFor('a.js')}`, 'a.js')).toBe(false)
  })

  it('is satisfied by a file it does not mark', () => {
    expect(carriesNotice('{}', 'package.json')).toBe(true)
  })

  it('holds up against nothing at all', () => {
    expect(carriesNotice('', 'a.js')).toBe(false)
    expect(carriesNotice(undefined, 'a.js')).toBe(false)
  })
})

describe('withNotice', () => {
  /**
   * The blank line is not cosmetic. In Go a comment block immediately above
   * `package` **is** the package documentation, so running the notice into an
   * existing doc comment would put it in godoc and change what the package
   * appears to say about itself.
   */
  it('keeps a leading doc comment its own', () => {
    const go = '// Package app wires everything together.\npackage app\n'

    expect(withNotice(go, 'app.go')).toBe(`${noticeFor('app.go')}\n\n${go}`)
  })

  // Rust's `//!` is the module's documentation in the same way.
  it('keeps a Rust module doc comment its own, with the AGPL line under desktop/', () => {
    const path = 'desktop/src/scheme.rs'
    const rs = '//! The app scheme.\n\nuse http::Response;\n'

    expect(withNotice(rs, path)).toBe(`// ${NOTICE_LINES[0]}\n// ${NOTICE_LINES[1]}\n// ${SPDX}\n\n${rs}`)
  })

  it('puts a Vue notice above the template, as markup', () => {
    expect(withNotice('<template>\n', 'A.vue')).toBe(`${noticeFor('A.vue')}\n\n<template>\n`)
  })

  // Running it twice must not stack two notices.
  it('adds nothing to a file that already carries one', () => {
    const already = `${noticeFor('a.js')}\n\nconst a = 1\n`

    expect(withNotice(already, 'a.js')).toBe(already)
    expect(withNotice(withNotice(already, 'a.js'), 'a.js')).toBe(already)
  })

  // A file marked before the licence line existed is completed, not stacked.
  it('adds the licence line to an older notice in place', () => {
    for (const path of ['backend/a.go', 'frontend/src/A.vue']) {
      const older = `${COMMENT[extensionOf(path)](NOTICE_LINES)}\n\nbody\n`

      expect(carriesNotice(older, path), path).toBe(false)
      expect(withNotice(older, path), path).toBe(`${noticeFor(path)}\n\nbody\n`)
      expect(carriesNotice(withNotice(older, path), path), path).toBe(true)
    }
  })

  // An AGPL-only line is upgraded to name the commercial licence too, not
  // followed by a second licence line.
  it('upgrades an AGPL-only notice in place', () => {
    for (const path of ['backend/a.go', 'frontend/src/A.vue']) {
      const older = `${COMMENT[extensionOf(path)]([...NOTICE_LINES, SPDX_AGPL_ONLY])}\n\nbody\n`

      expect(carriesNotice(older, path), path).toBe(false)
      expect(withNotice(older, path), path).toBe(`${noticeFor(path)}\n\nbody\n`)
    }
  })

  it('leaves a file it does not mark exactly as it was', () => {
    expect(withNotice('{"a":1}', 'package.json')).toBe('{"a":1}')
    expect(withNotice(undefined, 'a.js')).toContain(NOTICE)
  })
})

/**
 * The commercial edition's folders are licensed only under LICENSE-COMMERCIAL.
 * The dual line there would offer them under the AGPL as well, and the
 * commercial-only line anywhere else would take the AGPL away from code that
 * has it.
 */
describe('commercial only', () => {
  const inside = ['backend/commercial/register.go', 'backend/commercial/internal/project/project.go', 'frontend/src/commercial/index.js', 'frontend/src/commercial/views/A.vue']
  const outside = ['backend/internal/app/app.go', 'frontend/src/App.vue', 'desktop/src/main/index.js', 'daemon/a.go', 'cli/agentrq-ws/a.js']

  it('names the commercial licence alone', () => {
    expect(SPDX_COMMERCIAL).toBe('SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial')
  })

  it('knows the two folders, and only those', () => {
    for (const path of inside) expect(isCommercial(path), path).toBe(true)
    for (const path of [...outside, 'backend/commercial.go', 'backend/cmd/server/commercial.go', 'frontend/commercial/a.js', 'frontend/src/commercial-old/a.js', undefined]) {
      expect(isCommercial(path), path).toBe(false)
    }
  })

  it('requires the commercial-only line in them', () => {
    for (const path of inside) {
      expect(noticeLinesFor(path), path).toEqual([...NOTICE_LINES, SPDX_COMMERCIAL])
      expect(carriesNotice(noticeFor(path), path), path).toBe(true)
    }
  })

  it('refuses the dual line in them', () => {
    for (const path of inside) {
      const dual = COMMENT[extensionOf(path)]([...NOTICE_LINES, SPDX])
      expect(refusedLineFor(path), path).toBe(SPDX)
      expect(carriesNotice(dual, path), path).toBe(false)
      // Not even beside the right notice.
      expect(carriesNotice(`${noticeFor(path)}\n// ${SPDX}`, path), path).toBe(false)
    }
  })

  it('refuses the commercial-only line everywhere else', () => {
    for (const path of outside) {
      expect(refusedLineFor(path), path).toBe(SPDX_COMMERCIAL)
      expect(carriesNotice(noticeFor('backend/commercial/a.go'), path), path).toBe(false)
      expect(carriesNotice(`${noticeFor(path)}\n// ${SPDX_COMMERCIAL}`, path), path).toBe(false)
    }
    // In each comment form.
    expect(carriesNotice(`${noticeFor('frontend/src/A.vue')}\n<!-- ${SPDX_COMMERCIAL} -->`, 'frontend/src/A.vue')).toBe(false)
    expect(carriesNotice(`${noticeFor('backend/a.go')}\n# ${SPDX_COMMERCIAL}`, 'backend/a.go')).toBe(false)
    expect(carriesNotice(`${noticeFor('backend/a.go')}\n * ${SPDX_COMMERCIAL}`, 'backend/a.go')).toBe(false)
    expect(carriesNotice(`${noticeFor('backend/a.go')}\n/* ${SPDX_COMMERCIAL} */`, 'backend/a.go')).toBe(false)
    expect(carriesNotice(`${noticeFor('frontend/src/a.js')}\n/** ${SPDX_COMMERCIAL} */`, 'frontend/src/a.js')).toBe(false)
    expect(carriesNotice(`${noticeFor('backend/commercial/a.go')}\n/* ${SPDX} */`, 'backend/commercial/a.go')).toBe(false)
  })

  // A string that merely mentions the line, as this test does, is no licence line.
  it('is not fooled by a mention of the line', () => {
    const path = 'desktop/test/a.js'
    expect(carriesNotice(`${noticeFor(path)}\nconst a = '${SPDX_COMMERCIAL}'`, path)).toBe(true)
  })

  it('writes the right header for the path with --fix', () => {
    for (const path of inside) {
      const fixed = withNotice('body\n', path)
      expect(fixed, path).toBe(`${noticeFor(path)}\n\nbody\n`)
      expect(carriesNotice(fixed, path), path).toBe(true)
    }
  })

  // A file moved into a commercial folder with `git mv`, and one moved back out.
  it("rewrites a moved file's header in place", () => {
    for (const [from, to] of [
      ['backend/internal/project/a.go', 'backend/commercial/internal/project/a.go'],
      ['frontend/src/views/A.vue', 'frontend/src/commercial/views/A.vue'],
      ['backend/commercial/internal/a.go', 'backend/internal/a.go'],
      ['backend/commercial/internal/a.go', 'daemon/a.go'],
      ['backend/commercial/internal/a.go', 'cli/agentrq-ws/a.js'],
    ]) {
      const moved = `${noticeFor(from)}\n\nbody\n`
      const fixed = withNotice(moved, to)
      expect(carriesNotice(moved, to), to).toBe(false)
      expect(fixed, to).toBe(`${noticeFor(to)}\n\nbody\n`)
      expect(withNotice(fixed, to), to).toBe(fixed)
    }
  })

  it('upgrades an AGPL-only or a bare notice in a commercial folder', () => {
    const path = 'backend/commercial/a.go'
    for (const lines of [[...NOTICE_LINES, SPDX_AGPL_ONLY], NOTICE_LINES]) {
      expect(withNotice(`${COMMENT['.go'](lines)}\n\nbody\n`, path)).toBe(`${noticeFor(path)}\n\nbody\n`)
    }
  })

  // A stray refused line beside the right notice is dropped, so --fix always ends with a passing file.
  it('drops a stray refused line', () => {
    for (const [path, stray] of [
      ['backend/a.go', `// ${SPDX_COMMERCIAL}`],
      ['backend/commercial/a.go', `// ${SPDX}`],
      ['cli/a.js', `// ${SPDX_COMMERCIAL}`],
      ['backend/a.go', `/* ${SPDX_COMMERCIAL} */`],
    ]) {
      const fixed = withNotice(`${noticeFor(path)}\n${stray}\n\nbody\n`, path)
      expect(fixed, path).toBe(`${noticeFor(path)}\n\nbody\n`)
      expect(carriesNotice(fixed, path), path).toBe(true)
    }
    // And one with no notice at all is given one, without the stray line.
    const path = 'backend/a.go'
    expect(withNotice(`// ${SPDX_COMMERCIAL}\npackage a\n`, path)).toBe(`${noticeFor(path)}\n\npackage a\n`)
  })
})

describe('failureReport', () => {
  it('shows each failing file under the header its folder needs', () => {
    const report = failureReport(['backend/commercial/a.go', 'backend/internal/b.go', 'frontend/src/commercial/c.js', 'daemon/d.go'])

    expect(report).toContain('✗ 4 files without the copyright notice their folder needs:')
    const sections = report.split('Expected, exactly:').slice(1)
    expect(sections).toHaveLength(3)
    const [commercial, agpl, apache] = sections
    expect(commercial).toContain(`    ${SPDX_COMMERCIAL}`)
    expect(commercial).toContain(`and never: ${SPDX}`)
    expect(commercial).toContain('    backend/commercial/a.go\n    frontend/src/commercial/c.js')
    expect(agpl).toContain(`    ${SPDX}`)
    expect(agpl).toContain(`and never: ${SPDX_COMMERCIAL}`)
    expect(agpl).toContain('    backend/internal/b.go')
    expect(apache).toContain(`    ${SPDX_APACHE}`)
    expect(apache).toContain('    daemon/d.go')
    for (const section of sections) expect(section).toContain(`    ${NOTICE_LINES[0]}\n    ${NOTICE_LINES[1]}`)
    expect(report.endsWith('Run: node desktop/scripts/copyright.mjs --fix')).toBe(true)
  })

  it('says one file, and cuts a long list short', () => {
    expect(failureReport(['a.js'])).toContain('✗ 1 file without')
    const many = Array.from({ length: 5 }, (_, n) => `backend/internal/${n}.go`)
    const report = failureReport(many, 2)
    expect(report).toContain('    backend/internal/1.go\n    … and 3 more')
    expect(report).not.toContain('backend/internal/2.go')
  })
})

/**
 * An add-on picks its licence: the dual line, or the commercial one alone.
 * Either is accepted in its folders, one per add-on, and neither elsewhere.
 */
describe('add-ons', () => {
  const commercial = (path) => `${COMMENT[extensionOf(path)]([...NOTICE_LINES, SPDX_COMMERCIAL])}\n\npackage x\n`
  const dual = (path) => `${noticeFor(path)}\n\npackage x\n`

  it('names the add-on a path is in', () => {
    expect(addOnOf('backend/addons/webhook/webhook.go')).toBe('webhook')
    expect(addOnOf('frontend/addons/webhook/views/Panel.vue')).toBe('webhook')
    for (const path of ['backend/addons/addons.go', 'frontend/addons/index.js', 'backend/internal/addons/x/a.go', 'daemon/addons/x/a.go', undefined]) {
      expect(addOnOf(path), path).toBe('')
    }
  })

  it('accepts either licence line in an add-on, and the dual one by default', () => {
    for (const path of ['backend/addons/notes/notes.go', 'frontend/addons/notes/index.js', 'frontend/addons/notes/Panel.vue']) {
      expect(carriesNotice(dual(path), path), path).toBe(true)
      expect(carriesNotice(commercial(path), path), path).toBe(true)
      expect(noticeLinesFor(path), path).toEqual([...NOTICE_LINES, SPDX])
      expect(refusedLineFor(path), path).toBe('')
      expect(carriesNotice('package x\n', path), path).toBe(false)
      expect(carriesNotice(`// ${NOTICE}\n// ${SPDX_APACHE}\n`, path), path).toBe(false)
    }
  })

  it('still refuses the commercial line in the list of add-ons and the rest of core', () => {
    for (const path of ['backend/addons/addons.go', 'frontend/addons/index.js']) {
      expect(carriesNotice(commercial(path), path), path).toBe(false)
    }
  })

  it('leaves a commercial add-on file as it is when fixing', () => {
    const path = 'backend/addons/notes/notes.go'
    expect(withNotice(commercial(path), path)).toBe(commercial(path))
  })

  it('says what an add-on may carry when a file has neither', () => {
    const report = failureReport(['backend/addons/notes/notes.go'])
    expect(report).toContain(`    ${SPDX}`)
    expect(report).toContain(`or, for a commercial add-on: ${SPDX_COMMERCIAL}`)
  })

  it('reads a file\'s licence line', () => {
    expect(licenceOf(dual('a.go'))).toBe('')
    expect(licenceOf(dual('backend/a.go'))).toBe(SPDX)
    expect(licenceOf(commercial('backend/addons/n/a.go'))).toBe(SPDX_COMMERCIAL)
    expect(licenceOf(`// ${NOTICE}\n// ${SPDX_APACHE}\n`)).toBe(SPDX_APACHE)
    expect(licenceOf(undefined)).toBe('')
  })

  it('finds an add-on that mixes licences, across both its folders', () => {
    const files = [
      { path: 'backend/addons/free/a.go', contents: dual('backend/addons/free/a.go') },
      { path: 'frontend/addons/free/a.js', contents: dual('frontend/addons/free/a.js') },
      { path: 'backend/addons/paid/a.go', contents: commercial('backend/addons/paid/a.go') },
      { path: 'frontend/addons/paid/a.js', contents: commercial('frontend/addons/paid/a.js') },
      { path: 'backend/addons/mixed/a.go', contents: commercial('backend/addons/mixed/a.go') },
      { path: 'frontend/addons/mixed/a.js', contents: dual('frontend/addons/mixed/a.js') },
      { path: 'backend/internal/a.go', contents: commercial('backend/internal/a.go') },
    ]
    expect(mixedAddOns(files)).toEqual([{ name: 'mixed', lines: [SPDX, SPDX_COMMERCIAL].sort() }])
    expect(mixedAddOns([])).toEqual([])
    expect(addOnLicences(files)).toEqual(new Map([['free', SPDX], ['paid', SPDX_COMMERCIAL]]))
  })

  it('gives a new file the line its add-on carries when fixing', () => {
    const path = 'backend/addons/paid/new.go'
    expect(withNotice('package x\n', path, SPDX_COMMERCIAL)).toBe(commercial(path))
    expect(withNotice('package x\n', path, SPDX)).toBe(dual(path))
    expect(withNotice('package x\n', path)).toBe(dual(path))
    // Outside an add-on, the folder decides: the commercial line is never taken.
    expect(withNotice('package x\n', 'backend/a.go', SPDX_COMMERCIAL)).toBe(dual('backend/a.go'))
  })
})

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * One rule, for now: the edition boundary. Core reaches the commercial
 * edition only through src/edition.js, which imports `@edition`; anything
 * else that imports src/commercial/ or `@edition` would put commercial code
 * into the open-source bundle, or leave it out of the commercial one.
 */
import vueParser from 'vue-eslint-parser';

// An import of the commercial folder, by any relative path, or of the alias.
const COMMERCIAL = '(^|/)commercial(/|$)';
const ALIAS = '^@edition$';
const MESSAGE = 'Core reaches the commercial edition only through src/edition.js.';
// Either, as an esquery regex.
const PATH = `/${COMMERCIAL.replaceAll('/', '\\/')}|${ALIAS}/`;

const boundary = {
  'no-restricted-imports': ['error', {
    patterns: [
      { regex: COMMERCIAL, message: MESSAGE },
      { regex: ALIAS, message: MESSAGE },
    ],
  }],
  // What the rule above does not see, and Vite bundles all the same: a
  // dynamic import(), also one built from a template; import.meta.glob; and
  // new URL(…, import.meta.url), which copies the file in as an asset.
  'no-restricted-syntax': ['error', ...[
    `ImportExpression[source.value=${PATH}]`,
    `ImportExpression > TemplateLiteral > TemplateElement[value.raw=${PATH}]`,
    `CallExpression[callee.object.type='MetaProperty'][callee.property.name=/^glob/] Literal[value=${PATH}]`,
    `CallExpression[callee.object.type='MetaProperty'][callee.property.name=/^glob/] TemplateElement[value.raw=${PATH}]`,
    `NewExpression[callee.name='URL'] > Literal[value=${PATH}]`,
  ].map((selector) => ({ selector, message: MESSAGE }))],
};

export default [
  { ignores: ['dist/**', 'dist-commercial/**', 'dev-dist/**', 'coverage/**', 'public/**', 'node_modules/**'] },
  // Directives written for linters this config does not run are not its business.
  { linterOptions: { reportUnusedDisableDirectives: 'off' } },
  {
    files: ['**/*.{js,mjs}'],
    languageOptions: { ecmaVersion: 'latest', sourceType: 'module' },
  },
  {
    files: ['**/*.vue'],
    languageOptions: { parser: vueParser, parserOptions: { ecmaVersion: 'latest', sourceType: 'module' } },
  },
  {
    files: ['src/**/*.{js,vue}', 'test/**/*.js'],
    ignores: ['src/commercial/**', 'src/edition.js'],
    rules: boundary,
  },
];

// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Builds the built-in drawers into `drawers/`: one document and one classic
 * script per format (see `src/drawers/builtIn.js` for why classic).
 *
 * Used by the web build and the desktop renderer build alike. Each script is a
 * separate bundle with mermaid or KaTeX inside, so neither is in the app's own
 * bundle, and it is fetched only when a frame draws that format. In dev the
 * same files are built on first request.
 *
 * `html.html`, the frame an HTML attachment is shown in, is written beside them.
 */
import { build } from 'vite';
import { createHash } from 'node:crypto';
import { readFile, mkdir, writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { BUILT_IN_DRAWERS, frameDocument } from './src/drawers/builtIn.js';
import { htmlPageDocument } from './src/drawers/htmlPage.js';

const ROOT = dirname(fileURLToPath(import.meta.url));
const require = createRequire(import.meta.url);

/** Each `@font-face` lists woff2, woff and ttf; the frame is a browser that takes woff2. */
const OTHER_FORMATS = /,\s*url\([^)]*\.(?:woff|ttf)\)\s*format\("(?:woff|truetype)"\)/g;

/** KaTeX's stylesheet with its fonts as `data:` URIs: the frame may fetch none. */
export async function inlineKatexCss() {
  const cssPath = require.resolve('katex/dist/katex.min.css');
  const css = (await readFile(cssPath, 'utf8')).replace(OTHER_FORMATS, '');
  const fonts = new Map();
  for (const [, file] of css.matchAll(/url\((fonts\/[^)]+\.woff2)\)/g)) {
    if (!fonts.has(file)) fonts.set(file, (await readFile(join(dirname(cssPath), file))).toString('base64'));
  }
  return css.replace(/url\((fonts\/[^)]+\.woff2)\)/g, (_, file) => `url(data:font/woff2;base64,${fonts.get(file)})`);
}

/** The script a frame loads: the drawer and the frame's bootstrap, as one IIFE. */
export async function bundleDrawer(format) {
  const output = await build({
    configFile: false,
    root: ROOT,
    logLevel: 'warn',
    publicDir: false,
    plugins: [
      {
        name: 'agentrq-katex-css',
        resolveId: (id) => (id === 'virtual:katex-css' ? `\0${id}` : null),
        load: async (id) => (id === '\0virtual:katex-css' ? `export default ${JSON.stringify(await inlineKatexCss())};` : null),
      },
    ],
    build: {
      write: false,
      target: 'es2022',
      minify: true,
      lib: { entry: resolve(ROOT, `src/drawers/${format}Frame.js`), formats: ['iife'], name: 'agentrqDrawer', fileName: () => `${format}.js` },
      rolldownOptions: { output: { codeSplitting: false } },
    },
  });
  const chunk = [output].flat().flatMap((result) => result.output).find((file) => file.type === 'chunk');
  return chunk.code;
}

/**
 * A drawer script's name, carrying a hash of its content: the server lets a
 * browser keep such a file for a year (`namesHashedFile` in the backend, whose
 * pattern this must match), so a new version must be a new name. Its document,
 * `<format>.html`, keeps a fixed name, the one the app frames.
 */
export function hashedScriptName(format, code) {
  return `${format}-${createHash('sha256').update(code).digest('hex').slice(0, 8)}.js`;
}

export function drawersPlugin() {
  let outDir = '';
  const built = new Map();
  const bundled = (format) => {
    if (!built.has(format)) built.set(format, bundleDrawer(format));
    return built.get(format);
  };

  return {
    name: 'agentrq-drawers',

    configResolved(config) {
      outDir = resolve(config.root, config.build.outDir);
    },

    configureServer(server) {
      server.middlewares.use(async (req, res, next) => {
        const match = /\/drawers\/([a-z]+)\.(html|js)(?:\?.*)?$/.exec(req.url ?? '');
        if (match?.[1] === 'html' && match[2] === 'html') {
          res.setHeader('Content-Type', 'text/html; charset=utf-8');
          return res.end(htmlPageDocument());
        }
        if (!match || !BUILT_IN_DRAWERS.includes(match[1])) return next();
        try {
          const html = match[2] === 'html';
          res.setHeader('Content-Type', html ? 'text/html; charset=utf-8' : 'text/javascript; charset=utf-8');
          res.end(html ? frameDocument(match[1]) : await bundled(match[1]));
        } catch (error) {
          next(error);
        }
      });
    },

    async writeBundle() {
      const dir = join(outDir, 'drawers');
      await mkdir(dir, { recursive: true });
      await writeFile(join(dir, 'html.html'), htmlPageDocument());
      for (const format of BUILT_IN_DRAWERS) {
        const code = await bundled(format);
        const script = hashedScriptName(format, code);
        await writeFile(join(dir, `${format}.html`), frameDocument(format, script));
        await writeFile(join(dir, script), code);
      }
    },
  };
}
